package jobs

// J-04: PushServerUpdateJob is the reconciliation of one Sentinel push. It
// records the container statuses of the server, updates the resources Coolify
// manages, and reports the resources that stopped.
//
// The parts that start or stop containers, the proxy, the log drain, or another
// job belong to tasks that are still open (E-06, E-12, E-14, E-17, E-24). They
// are hooks of the job: a worker passes nil and the job logs what it would have
// dispatched instead of claiming a behavior it does not have yet.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/status"
	"app/models"
	"app/notifications"
)

// j04PushStorageTTL is how long a disk reading stays in the comparison cache.
const j04PushStorageTTL = 10 * time.Minute

// j04PushHighUsageTTL stands in for Cache::forever on the high-usage flag.
const j04PushHighUsageTTL = 365 * 24 * time.Hour

// j04PushResourceSweep lists the standalone database tables that the push
// updates. All of them share the column names the sweep reads and writes.
var j04PushResourceSweep = []struct {
	Model string
	Table string
}{
	{models.StandalonePostgresqlMorphName, "standalone_postgresqls"},
	{models.StandaloneRedisMorphName, "standalone_redis"},
	{models.StandaloneMongodbMorphName, "standalone_mongodbs"},
	{models.StandaloneMysqlMorphName, "standalone_mysqls"},
	{models.StandaloneMariadbMorphName, "standalone_mariadbs"},
	{models.StandaloneKeydbMorphName, "standalone_keydbs"},
	{models.StandaloneDragonflyMorphName, "standalone_dragonflies"},
	{models.StandaloneClickhouseMorphName, "standalone_clickhouses"},
	{models.StandaloneSqliteMorphName, "standalone_sqlites"},
}

// J04PushActions are the effects of one push that another task owns. A nil
// function logs what the job would have done.
type J04PushActions struct {
	StartProxy             func(ctx context.Context, server *models.Server) error
	StartDatabaseProxy     func(ctx context.Context, uuid string) error
	StopDatabaseProxy      func(ctx context.Context, uuid string) error
	StopApplication        func(ctx context.Context, applicationID int64) error
	StopPreview            func(ctx context.Context, previewID int64) error
	StopServiceApplication func(ctx context.Context, applicationID int64) error
	CheckAdditionalServers func(ctx context.Context, applicationID int64) error
	StartLogDrain          func(ctx context.Context, server *models.Server) error
	NotifyResourceStopped  func(ctx context.Context) error
}

// PushServerUpdate is the Go port of PushServerUpdateJob.
type PushServerUpdate struct {
	Server models.Server  `queue:"model"`
	Data   map[string]any `json:"data"`
	// Actions are the effects another task owns. Nil logs them.
	Actions *J04PushActions `json:"-"`
	// LogDrainOutdated reports whether a running log drain container needs a
	// refresh. Nil starts the log drain when the container is missing.
	LogDrainOutdated func(serverUUID string, labels map[string]string) bool `json:"-"`
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time `json:"-"`
}

func (PushServerUpdate) JobOptions() queue.Options {
	// The PHP job owns one lock per server for 30 seconds and drops a push that
	// arrives while another one runs (WithoutOverlapping, dontRelease).
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 30 * time.Second}
}

// j04PushContainer is one container of the Sentinel payload.
type j04PushContainer struct {
	Name         string
	State        string
	HealthStatus *string
	Labels       map[string]string
	RestartCount *int
}

// j04PushDatabase is one row of the standalone database sweep.
type j04PushDatabase struct {
	ID           int64
	Table        string
	UUID         string
	Name         string
	Status       string
	IsPublic     bool
	RestartCount int
}

// Handle runs one push under the per-server overlap lock. The PHP job drops a
// push that arrives while another one runs, so this one does the same.
func (j PushServerUpdate) Handle(ctx context.Context) error {
	if j.Data == nil {
		return fmt.Errorf("the Sentinel push of server %d has no data", j.Server.ID)
	}

	ran, err := cache.Lock("push-server-update-"+j.Server.UUID, 30*time.Second).Run(ctx, func(ctx context.Context) error {
		return j.reconcile(ctx)
	})
	if err != nil {
		return err
	}
	if !ran {
		slog.DebugContext(ctx, "another server update is running; dropping the push", "server_id", j.Server.ID)
	}

	return nil
}

// reconcile is the body of the PHP handle().
func (j PushServerUpdate) reconcile(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "team"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}
	actions := j.Actions
	if actions == nil {
		actions = &J04PushActions{}
	}

	containers, err := j04ParsePushContainers(j.Data)
	if err != nil {
		return err
	}

	usage := j04FilesystemUsage(j.Data)
	if err := j04PushStorageGate(ctx, server, usage); err != nil {
		return err
	}

	complete := j04PushCompleteSnapshot(j.Data)
	if len(containers) == 0 && complete {
		return nil
	}

	// The PHP job returns before loading the resources when the push carries
	// no containers and the snapshot is incomplete.
	if len(containers) == 0 && !complete {
		return nil
	}

	resources, err := j04LoadPushResources(ctx, server)
	if err != nil {
		return err
	}

	state := &j04PushState{
		server:     server,
		containers: containers,
		resources:  resources,
		complete:   complete,
		actions:    actions,
		logDrain:   j.LogDrainOutdated,
		now:        now,
	}

	state.walkContainers(ctx)

	if !complete {
		j04DispatchServiceChecked(ctx, server.TeamID)

		return nil
	}

	state.updateProxyStatus(ctx)
	state.updateNotFoundApplicationStatus(ctx)
	state.updateNotFoundApplicationPreviewStatus(ctx)
	state.updateNotFoundDatabaseStatus(ctx)
	state.updateNotFoundServiceStatus(ctx)
	state.checkAdditionalServers(ctx)
	state.trackPreviewRestartCounts(ctx)
	state.aggregateMultiContainerStatuses(ctx)
	state.aggregateServiceContainerStatuses(ctx)

	if actions.NotifyResourceStopped != nil {
		if err := actions.NotifyResourceStopped(ctx); err != nil {
			slog.WarnContext(ctx, "could not queue the stopped resources notification", "error", err)
		}
	}

	state.checkLogDrainContainer(ctx)

	j04DispatchServiceChecked(ctx, server.TeamID)

	return nil
}

// j04DispatchServiceChecked tells the team pages that the check finished.
func j04DispatchServiceChecked(ctx context.Context, teamID int64) {
	if err := event.Dispatch(ctx, events.ServiceChecked{TeamID: &teamID}); err != nil {
		slog.WarnContext(ctx, "could not broadcast ServiceChecked", "team_id", teamID, "error", err)
	}
}

// j04ParsePushContainers reads the containers array of the payload.
func j04ParsePushContainers(data map[string]any) ([]j04PushContainer, error) {
	raw, ok := data["containers"]
	if !ok || raw == nil {
		return nil, nil
	}

	rows, ok := raw.([]any)
	if !ok {
		// The queue round trip decodes the payload into the same shapes; a
		// containers value of another type is a payload error.
		if typed, direct := raw.([]map[string]any); direct {
			rows = make([]any, len(typed))
			for index := range typed {
				rows[index] = typed[index]
			}
		} else {
			return nil, fmt.Errorf("containers holds %T, not a list", raw)
		}
	}

	containers := make([]j04PushContainer, 0, len(rows))
	for _, row := range rows {
		object, ok := row.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("a container holds %T, not an object", row)
		}
		containers = append(containers, j04PushContainer{
			Name:         j04MapString(object, "name"),
			State:        j04MapStringDefault(object, "state", "exited"),
			HealthStatus: j04MapStringPointer(object, "health_status"),
			Labels:       j04MapLabels(object["labels"]),
			RestartCount: j04MapIntPointer(object, "restart_count"),
		})
	}

	return containers, nil
}

// j04PushContainerStatus is state plus the health part, except for an exited
// container, which keeps only its state.
func j04PushContainerStatus(container j04PushContainer) string {
	if container.State == "exited" {
		return "exited"
	}

	health := "unknown"
	if container.HealthStatus != nil {
		health = *container.HealthStatus
	}

	return container.State + ":" + health
}

// j04PushCompleteSnapshot is data_get(data, 'snapshot.complete', true) !== false.
func j04PushCompleteSnapshot(data map[string]any) bool {
	snapshot, ok := data["snapshot"].(map[string]any)
	if !ok {
		return true
	}
	complete, present := snapshot["complete"]

	return !present || complete != false
}

// j04FilesystemUsage is data_get(data, 'filesystem_usage_root.used_percentage').
func j04FilesystemUsage(data map[string]any) *float64 {
	root, ok := data["filesystem_usage_root"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := root["used_percentage"]
	if !ok || raw == nil {
		return nil
	}

	switch value := raw.(type) {
	case float64:
		return &value
	case int:
		converted := float64(value)

		return &converted
	case json.Number:
		if parsed, err := value.Float64(); err == nil {
			return &parsed
		}
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			return &parsed
		}
	}

	return nil
}

// j04PushStorageGate dispatches the storage check when the disk passed the
// notification threshold with a new reading, and releases the throttle once
// usage recovered.
func j04PushStorageGate(ctx context.Context, server *models.Server, usage *float64) error {
	threshold := 80.0
	if server.Settings != nil {
		threshold = float64(server.Settings.ServerDiskUsageNotificationThreshold)
	}

	storageKey := "storage-check:" + strconv.FormatInt(server.ID, 10)
	highKey := "storage-high:" + strconv.FormatInt(server.ID, 10)

	last, seen, err := cache.Get[any](ctx, storageKey)
	if err != nil {
		return fmt.Errorf("read the stored disk usage: %w", err)
	}

	if usage != nil && *usage >= threshold && (!seen || j04Sprint(last) != j04Sprint(*usage)) {
		if err := cache.Put(ctx, storageKey, *usage, j04PushStorageTTL); err != nil {
			return fmt.Errorf("store the disk usage: %w", err)
		}
		if err := cache.Put(ctx, highKey, true, j04PushHighUsageTTL); err != nil {
			return fmt.Errorf("store the high disk usage flag: %w", err)
		}
		percentage := int(*usage)
		if _, err := queue.Dispatch(ctx, ServerStorageCheck{Server: *server, Percentage: &percentage}); err != nil {
			return fmt.Errorf("queue the storage check: %w", err)
		}

		return nil
	}

	if usage == nil || *usage >= threshold {
		return nil
	}
	if err := cache.Forget(ctx, storageKey); err != nil {
		return fmt.Errorf("clear the stored disk usage: %w", err)
	}

	released, releasedSeen, err := cache.Pull[bool](ctx, highKey)
	if err != nil {
		return fmt.Errorf("release the high disk usage flag: %w", err)
	}
	if !notifications.HighDiskUsageHasRecovered(*usage, threshold) || !releasedSeen || !released {
		return nil
	}
	if _, err := models.ReleaseNotification(ctx, models.ServerMorphName, server.ID, `App\Notifications\Server\HighDiskUsage`); err != nil {
		return fmt.Errorf("release the high disk usage throttle: %w", err)
	}

	return nil
}

// j04Sprint prints a cached reading the way the PHP string cast does.
func j04Sprint(value any) string {
	switch typed := value.(type) {
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case string:
		return typed
	default:
		return fmt.Sprint(value)
	}
}

// j04PushResources are the resources of the server that the push reconciles.
type j04PushResources struct {
	applications            []models.Application
	applicationIDs          []int64
	applicationsWithServers []models.Application
	previews                []models.ApplicationPreview
	services                []models.Service
	serviceApplications     []models.ServiceApplication
	serviceDatabases        []models.ServiceDatabase
	databases               []j04PushDatabase
}

func j04LoadPushResources(ctx context.Context, server *models.Server) (j04PushResources, error) {
	resources := j04PushResources{}

	standaloneDockerIDs, swarmDockerIDs, err := j04DestinationIDs(ctx, server.ID)
	if err != nil {
		return resources, err
	}

	applications, err := j04ApplicationsOfServer(ctx, server, standaloneDockerIDs, swarmDockerIDs)
	if err != nil {
		return resources, err
	}
	resources.applications = applications

	counts, err := j04AdditionalServerCounts(ctx)
	if err != nil {
		return resources, err
	}
	applicationIDs := make([]int64, 0, len(applications))
	for _, application := range applications {
		if counts[application.ID] == 0 {
			applicationIDs = append(applicationIDs, application.ID)
		} else {
			resources.applicationsWithServers = append(resources.applicationsWithServers, application)
		}
	}
	resources.applicationIDs = applicationIDs

	if len(applications) > 0 {
		ids := make([]int64, 0, len(applications))
		for _, application := range applications {
			ids = append(ids, application.ID)
		}
		previews, err := model.Query[models.ApplicationPreview]().
			WhereIn("application_id", ids).
			OrderBy("id").
			Get(ctx)
		if err != nil {
			return resources, fmt.Errorf("load the previews of server %d: %w", server.ID, err)
		}
		resources.previews = previews
	}

	services, err := model.Query[models.Service]().
		WhereEq("server_id", server.ID).
		With("applications", "databases").
		Get(ctx)
	if err != nil {
		return resources, fmt.Errorf("load the services of server %d: %w", server.ID, err)
	}
	resources.services = services
	for index := range services {
		resources.serviceApplications = append(resources.serviceApplications, services[index].Applications...)
		resources.serviceDatabases = append(resources.serviceDatabases, services[index].Databases...)
	}

	databases, err := j04DatabasesOfServer(ctx, standaloneDockerIDs, swarmDockerIDs)
	if err != nil {
		return resources, err
	}
	resources.databases = databases

	return resources, nil
}

// j04DestinationIDs lists the docker destinations of the server.
func j04DestinationIDs(ctx context.Context, serverID int64) ([]int64, []int64, error) {
	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the docker destinations of server %d: %w", serverID, err)
	}
	standaloneIDs := make([]int64, 0, len(standalone))
	for _, destination := range standalone {
		standaloneIDs = append(standaloneIDs, destination.ID)
	}

	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the swarm destinations of server %d: %w", serverID, err)
	}
	swarmIDs := make([]int64, 0, len(swarm))
	for _, destination := range swarm {
		swarmIDs = append(swarmIDs, destination.ID)
	}

	return standaloneIDs, swarmIDs, nil
}

// j04ApplicationsOfServer is loadApplications(): the primary applications of
// the destinations plus the applications that deploy here as an additional
// destination.
func j04ApplicationsOfServer(ctx context.Context, server *models.Server, standaloneDockerIDs, swarmDockerIDs []int64) ([]models.Application, error) {
	applications := []models.Application{}
	if len(standaloneDockerIDs) > 0 || len(swarmDockerIDs) > 0 {
		query := model.Query[models.Application]().WhereNull("deleted_at")
		query = query.WhereGroup(func(query *model.Builder[models.Application]) *model.Builder[models.Application] {
			return query.
				WhereGroup(func(query *model.Builder[models.Application]) *model.Builder[models.Application] {
					return query.WhereEq("destination_type", models.StandaloneDockerMorphName).WhereIn("destination_id", standaloneDockerIDs)
				}).
				OrWhereGroup(func(query *model.Builder[models.Application]) *model.Builder[models.Application] {
					return query.WhereEq("destination_type", models.SwarmDockerMorphName).WhereIn("destination_id", swarmDockerIDs)
				})
		})
		primary, err := query.Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the applications of server %d: %w", server.ID, err)
		}
		applications = append(applications, primary...)
	}

	additionalIDs, err := db.Select[int64](ctx, `select distinct "application_id" from additional_destinations where "server_id" = ?`, server.ID)
	if err != nil {
		return nil, fmt.Errorf("load the additional applications of server %d: %w", server.ID, err)
	}
	if len(additionalIDs) == 0 {
		return applications, nil
	}

	additional, err := model.Query[models.Application]().
		WhereNull("deleted_at").
		WhereIn("id", additionalIDs).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the additional applications of server %d: %w", server.ID, err)
	}

	seen := map[int64]bool{}
	for _, application := range applications {
		seen[application.ID] = true
	}
	for _, application := range additional {
		if !seen[application.ID] {
			applications = append(applications, application)
		}
	}

	return applications, nil
}

// j04AdditionalServerCounts counts the servers each application deploys to
// besides its primary server.
func j04AdditionalServerCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := db.Select[struct {
		ApplicationID int64 `db:"application_id"`
		Servers       int64 `db:"servers"`
	}](ctx, `select "application_id", count(distinct "server_id") as "servers" from additional_destinations group by "application_id"`)
	if err != nil {
		return nil, fmt.Errorf("count the additional destinations: %w", err)
	}

	counts := make(map[int64]int, len(rows))
	for _, row := range rows {
		counts[row.ApplicationID] = int(row.Servers)
	}

	return counts, nil
}

// j04DatabasesOfServer is loadDatabases(): every standalone database that
// deploys to the destinations of the server, without the instance database.
func j04DatabasesOfServer(ctx context.Context, standaloneDockerIDs, swarmDockerIDs []int64) ([]j04PushDatabase, error) {
	if len(standaloneDockerIDs) == 0 && len(swarmDockerIDs) == 0 {
		return nil, nil
	}

	databases := make([]j04PushDatabase, 0)
	for _, resource := range j04PushResourceSweep {
		if len(standaloneDockerIDs) > 0 {
			rows, err := j04SelectDatabases(ctx, resource.Table, models.StandaloneDockerMorphName, standaloneDockerIDs)
			if err != nil {
				return nil, err
			}
			databases = append(databases, rows...)
		}
		if len(swarmDockerIDs) > 0 {
			rows, err := j04SelectDatabases(ctx, resource.Table, models.SwarmDockerMorphName, swarmDockerIDs)
			if err != nil {
				return nil, err
			}
			databases = append(databases, rows...)
		}
	}

	kept := databases[:0]
	for _, database := range databases {
		if database.Table == "standalone_postgresqls" && database.ID == 0 {
			continue
		}
		kept = append(kept, database)
	}

	return kept, nil
}

func j04SelectDatabases(ctx context.Context, table, destinationType string, destinationIDs []int64) ([]j04PushDatabase, error) {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(destinationIDs)), ",")
	query := `select "id", "uuid", "name", "status", "is_public", "restart_count" from "` +
		table + `" where "destination_type" = ? and "destination_id" in (` + placeholders + `)`
	args := make([]any, 0, len(destinationIDs)+1)
	args = append(args, destinationType)
	for _, id := range destinationIDs {
		args = append(args, id)
	}

	rows, err := db.Select[struct {
		ID              int64     `db:"id"`
		UUID            string    `db:"uuid"`
		Name            string    `db:"name"`
		Status          string    `db:"status"`
		IsPublic        bool      `db:"is_public"`
		RestartCount    int32     `db:"restart_count"`
		LastOnlineAt    time.Time `db:"last_online_at"`
		DestinationID   *int64    `db:"destination_id"`
		DestinationType *string   `db:"destination_type"`
	}](ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load the databases of %s: %w", table, err)
	}

	databases := make([]j04PushDatabase, 0, len(rows))
	for _, row := range rows {
		databases = append(databases, j04PushDatabase{
			ID:           row.ID,
			Table:        table,
			UUID:         row.UUID,
			Name:         row.Name,
			Status:       row.Status,
			IsPublic:     row.IsPublic,
			RestartCount: int(row.RestartCount),
		})
	}

	return databases, nil
}

// j04PushState is the reconciliation of one complete push.
type j04PushState struct {
	server          *models.Server
	containers      []j04PushContainer
	resources       j04PushResources
	complete        bool
	actions         *J04PushActions
	logDrain        func(string, map[string]string) bool
	now             time.Time
	foundProxy      bool
	foundLogDrain   bool
	logDrainLabels  map[string]string
	foundApps       map[int64]bool
	foundPreviews   map[string]bool
	foundServices   map[string]bool
	foundDatabases  map[string]bool
	appStatuses     map[int64]map[string]string
	appRestarts     map[int64]map[string]int
	svcStatuses     map[string]map[string]string
	svcRestartCount map[string]map[string]int
	previewRestarts map[string][]int
}

func (s *j04PushState) walkContainers(ctx context.Context) {
	applicationsByID := make(map[int64]*models.Application, len(s.resources.applications))
	applicationsByUUID := make(map[string]*models.Application, len(s.resources.applications))
	for index := range s.resources.applications {
		applicationsByID[s.resources.applications[index].ID] = &s.resources.applications[index]
		applicationsByUUID[s.resources.applications[index].UUID] = &s.resources.applications[index]
	}

	previewsByKey := make(map[string]*models.ApplicationPreview, len(s.resources.previews))
	for index := range s.resources.previews {
		previewsByKey[j04PreviewKey(s.resources.previews[index])] = &s.resources.previews[index]
	}

	servicesByUUID := make(map[string]*models.Service, len(s.resources.services))
	for index := range s.resources.services {
		servicesByUUID[s.resources.services[index].UUID] = &s.resources.services[index]
	}

	databaseByUUID := make(map[string]*j04PushDatabase, len(s.resources.databases))
	for index := range s.resources.databases {
		databaseByUUID[s.resources.databases[index].UUID] = &s.resources.databases[index]
	}

	s.foundApps = map[int64]bool{}
	s.foundPreviews = map[string]bool{}
	s.foundServices = map[string]bool{}
	s.foundDatabases = map[string]bool{}
	s.appStatuses = map[int64]map[string]string{}
	s.appRestarts = map[int64]map[string]int{}
	s.svcStatuses = map[string]map[string]string{}
	s.svcRestartCount = map[string]map[string]int{}
	s.previewRestarts = map[string][]int{}

	foreignApplications, err := j04ForeignApplicationIDs(ctx, s.server, s.containers, applicationsByUUID)
	if err != nil {
		slog.WarnContext(ctx, "could not resolve the foreign application owners", "server_id", s.server.ID, "error", err)
		foreignApplications = map[string]int64{}
	}

	for _, container := range s.containers {
		containerStatus := j04PushContainerStatus(container)
		labels := container.Labels

		if _, managed := labels["coolify.managed"]; !managed {
			continue
		}
		if j04Truthy(labels["com.docker.compose.oneoff"]) {
			continue
		}

		if container.Name == "coolify-log-drain" && j04PushRunning(containerStatus) {
			s.foundLogDrain = true
			s.logDrainLabels = labels
		}

		switch {
		case j04ContainerOfType(labels, "application"):
			applicationID := j04ResolveApplicationID(labels, applicationsByUUID, foreignApplications)
			if applicationID == nil {
				continue
			}
			pullRequestID := labels["coolify.pullRequestId"]
			if pullRequestID == "" {
				pullRequestID = "0"
			}
			if pullRequestID == "0" {
				if application := applicationsByID[*applicationID]; application != nil && (application.ContainerPresent == nil || !*application.ContainerPresent) {
					if err := model.Update(ctx, application, db.Values{"container_present": true}); err != nil {
						slog.WarnContext(ctx, "could not mark the container present", "application_id", *applicationID, "error", err)
					}
					present := true
					application.ContainerPresent = &present
				}
				if j04ContainsInt(s.resources.applicationIDs, *applicationID) {
					s.foundApps[*applicationID] = true
				}
				if containerName := labels["com.docker.compose.service"]; containerName != "" {
					if s.appStatuses[*applicationID] == nil {
						s.appStatuses[*applicationID] = map[string]string{}
					}
					s.appStatuses[*applicationID][containerName] = containerStatus
					if container.RestartCount != nil {
						if s.appRestarts[*applicationID] == nil {
							s.appRestarts[*applicationID] = map[string]int{}
						}
						s.appRestarts[*applicationID][containerName] = *container.RestartCount
					}
				}

				continue
			}

			key := strconv.FormatInt(*applicationID, 10) + ":" + pullRequestID
			if j04PreviewInList(s.resources.previews, key) {
				s.foundPreviews[key] = true
			}
			if preview := previewsByKey[key]; preview != nil && preview.Status != containerStatus {
				if err := model.Update(ctx, preview, db.Values{"status": containerStatus}); err != nil {
					slog.WarnContext(ctx, "could not store the preview status", "preview_id", preview.ID, "error", err)
				}
				preview.Status = containerStatus
			}
			if container.RestartCount != nil {
				s.previewRestarts[key] = append(s.previewRestarts[key], *container.RestartCount)
			}

		case j04ContainerOfType(labels, "service"):
			serviceUUID := j04OwnerUUID(labels, "service")
			service := servicesByUUID[serviceUUID]
			if service == nil {
				continue
			}
			_, sub := j04ResolveServiceSub(service, labels)
			if sub == nil {
				continue
			}

			serviceKey := strconv.FormatInt(service.ID, 10) + ":" + sub.kind + ":" + strconv.FormatInt(sub.id, 10)
			s.foundServices[serviceKey] = true
			containerName := labels["com.docker.compose.service"]
			if containerName == "" {
				continue
			}
			if s.svcStatuses[serviceKey] == nil {
				s.svcStatuses[serviceKey] = map[string]string{}
			}
			s.svcStatuses[serviceKey][containerName] = containerStatus
			if container.RestartCount != nil {
				if s.svcRestartCount[serviceKey] == nil {
					s.svcRestartCount[serviceKey] = map[string]int{}
				}
				s.svcRestartCount[serviceKey][containerName] = *container.RestartCount
			}

		default:
			uuid := labels["com.docker.compose.service"]
			kind := labels["coolify.type"]
			switch {
			case container.Name == "coolify-proxy" && j04PushRunning(containerStatus):
				s.foundProxy = true
			case kind == "service" && j04PushRunning(containerStatus):
				// A Swarm service is tracked through its service containers.
			default:
				database := databaseByUUID[uuid]
				if database == nil || !j04ActiveOrTransient(containerStatus) {
					continue
				}
				s.foundDatabases[uuid] = true
				tcpProxy := database.IsPublic && j04PushRunning(containerStatus)
				s.updateDatabaseStatus(ctx, database, containerStatus, container.RestartCount, tcpProxy)
			}
		}
	}

	// The PHP job also marks every found application as present in one update.
	if len(s.foundApps) > 0 {
		ids := make([]int64, 0, len(s.foundApps))
		for id := range s.foundApps {
			ids = append(ids, id)
		}
		if _, err := model.Query[models.Application]().WhereIn("id", ids).Update(ctx, db.Values{"container_present": true}); err != nil {
			slog.WarnContext(ctx, "could not mark the found applications present", "error", err)
		}
	}
}

// j04PushSub is the service application or database a container belongs to.
type j04PushSub struct {
	kind string
	id   int64
}

// j04ResolveServiceSub is resolveServiceContainerOwner(): the sub type and part
// from the UUID label, then from the compose service name, then the legacy id.
func j04ResolveServiceSub(service *models.Service, labels map[string]string) (string, *j04PushSub) {
	subType := labels["coolify.service.subType"]
	subUUID := labels["coolify.service.subUuid"]
	composeName := labels["com.docker.compose.service"]
	legacy, hasLegacy := j04NumberString(labels["coolify.service.subId"])
	legacyAllowed := subUUID == "" && hasLegacy

	if subType == "database" {
		if part := j04FindServiceDatabase(service.Databases, subUUID, composeName, legacy, legacyAllowed); part != nil {
			return "database", &j04PushSub{kind: "database", id: part.ID}
		}
		// The part may have been converted to an application after the
		// container started: the compose name stays the same.
		if part := j04FindServiceApplication(service.Applications, "", composeName, 0, false); part != nil {
			return "application", &j04PushSub{kind: "application", id: part.ID}
		}

		return subType, nil
	}

	if part := j04FindServiceApplication(service.Applications, subUUID, composeName, legacy, legacyAllowed); part != nil {
		return "application", &j04PushSub{kind: "application", id: part.ID}
	}
	if part := j04FindServiceDatabase(service.Databases, "", composeName, 0, false); part != nil {
		return "database", &j04PushSub{kind: "database", id: part.ID}
	}

	return subType, nil
}

func j04FindServiceApplication(parts []models.ServiceApplication, uuid, name string, legacy int64, legacyAllowed bool) *models.ServiceApplication {
	if uuid != "" {
		for index := range parts {
			if parts[index].UUID == uuid {
				return &parts[index]
			}
		}
	}
	for index := range parts {
		if name != "" && parts[index].Name == name {
			return &parts[index]
		}
	}
	if legacyAllowed {
		for index := range parts {
			if parts[index].ID == legacy {
				return &parts[index]
			}
		}
	}

	return nil
}

func j04FindServiceDatabase(parts []models.ServiceDatabase, uuid, name string, legacy int64, legacyAllowed bool) *models.ServiceDatabase {
	if uuid != "" {
		for index := range parts {
			if parts[index].UUID == uuid {
				return &parts[index]
			}
		}
	}
	for index := range parts {
		if name != "" && parts[index].Name == name {
			return &parts[index]
		}
	}
	if legacyAllowed {
		for index := range parts {
			if parts[index].ID == legacy {
				return &parts[index]
			}
		}
	}

	return nil
}

// updateDatabaseStatus stores the status and restart count of a database, and
// starts or stops the TCP proxy of a public database.
func (s *j04PushState) updateDatabaseStatus(ctx context.Context, database *j04PushDatabase, containerStatus string, restartCount *int, tcpProxy bool) {
	values := db.Values{}
	if database.Status != containerStatus {
		values["status"] = containerStatus
		database.Status = containerStatus
	}
	if restartCount != nil && *restartCount > database.RestartCount {
		values["restart_count"] = *restartCount
		values["last_restart_at"] = s.now
		values["last_restart_type"] = "crash"
		database.RestartCount = *restartCount
	}
	if len(values) > 0 {
		converted := make(map[string]any, len(values))
		for column, value := range values {
			converted[column] = value
		}
		if err := j04UpdateRow(ctx, database.Table, database.ID, converted); err != nil {
			slog.WarnContext(ctx, "could not store the database status", "database", database.UUID, "error", err)
		}
	}

	if !s.complete {
		return
	}

	proxyName := database.UUID + "-proxy"
	proxyFound := false
	for _, container := range s.containers {
		if container.Name == proxyName && container.State == "running" {
			proxyFound = true

			break
		}
	}

	switch {
	case j04PushRunning(containerStatus) && tcpProxy && !proxyFound:
		if s.actions.StartDatabaseProxy != nil {
			if err := s.actions.StartDatabaseProxy(ctx, database.UUID); err != nil {
				slog.WarnContext(ctx, "could not start the TCP proxy", "database", database.UUID, "error", err)
			}
		} else {
			slog.DebugContext(ctx, "the database TCP proxy start belongs to E-12", "database", database.UUID)
		}
	case j04PushRunning(containerStatus) && !tcpProxy && proxyFound:
		if s.actions.StopDatabaseProxy != nil {
			if err := s.actions.StopDatabaseProxy(ctx, database.UUID); err != nil {
				slog.WarnContext(ctx, "could not stop the orphaned TCP proxy", "database", database.UUID, "error", err)
			}
		} else {
			slog.DebugContext(ctx, "the database TCP proxy stop belongs to E-12", "database", database.UUID)
		}
	}
}

// updateProxyStatus starts the proxy when it should run but is not there, and
// records that it runs when the container is found.
func (s *j04PushState) updateProxyStatus(ctx context.Context) {
	if !s.server.IsProxyShouldRun() || e16ProxyTransitionInProgress(ctx, s.server.UUID) {
		return
	}

	if !s.foundProxy {
		if s.actions.StartProxy != nil {
			if err := s.actions.StartProxy(ctx, s.server); err != nil {
				slog.WarnContext(ctx, "could not start the proxy", "server_id", s.server.ID, "error", err)
			}
		} else {
			slog.DebugContext(ctx, "the proxy start belongs to E-14", "server_id", s.server.ID)
		}

		return
	}

	if s.server.Proxy != nil && s.server.Proxy.V != nil {
		if proxyStatus, ok := s.server.Proxy.V["status"].(string); ok && proxyStatus == "running" {
			return
		}
	}
	if err := e16SaveProxyStatus(ctx, s.server, "running"); err != nil {
		slog.WarnContext(ctx, "could not store the proxy status", "server_id", s.server.ID, "error", err)
	}
}

func (s *j04PushState) updateNotFoundApplicationStatus(ctx context.Context) {
	missing := make([]int64, 0)
	for _, id := range s.resources.applicationIDs {
		if !s.foundApps[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}

	if _, err := model.Query[models.Application]().WhereIn("id", missing).Update(ctx, db.Values{
		"status":                "exited",
		"container_present":     false,
		"restart_limit_reached": false,
	}); err != nil {
		slog.WarnContext(ctx, "could not mark the missing applications exited", "error", err)
	}
}

func (s *j04PushState) updateNotFoundApplicationPreviewStatus(ctx context.Context) {
	missing := make([]int64, 0)
	for index := range s.resources.previews {
		preview := &s.resources.previews[index]
		key := j04PreviewKey(*preview)
		if s.foundPreviews[key] || strings.HasPrefix(preview.Status, "exited") {
			continue
		}
		missing = append(missing, preview.ID)
	}
	if len(missing) == 0 {
		return
	}

	if _, err := model.Query[models.ApplicationPreview]().WhereIn("id", missing).Update(ctx, db.Values{"status": "exited"}); err != nil {
		slog.WarnContext(ctx, "could not mark the missing previews exited", "error", err)
	}
}

func (s *j04PushState) updateNotFoundDatabaseStatus(ctx context.Context) {
	for index := range s.resources.databases {
		database := &s.resources.databases[index]
		if s.foundDatabases[database.UUID] {
			continue
		}

		if !strings.HasPrefix(database.Status, "exited") {
			if _, err := db.Exec(ctx, `update "`+database.Table+`" set "status" = ?, "restart_count" = 0, "last_restart_at" = null, "last_restart_type" = null where "id" = ?`, "exited", database.ID); err != nil {
				slog.WarnContext(ctx, "could not mark the missing database exited", "database", database.UUID, "error", err)
			}
		}
		if database.IsPublic {
			if s.actions.StopDatabaseProxy != nil {
				if err := s.actions.StopDatabaseProxy(ctx, database.UUID); err != nil {
					slog.WarnContext(ctx, "could not stop the TCP proxy of a missing database", "database", database.UUID, "error", err)
				}
			}
		}
	}
}

func (s *j04PushState) updateNotFoundServiceStatus(ctx context.Context) {
	missingApplications := make([]int64, 0)
	missingDatabases := make([]int64, 0)
	for index := range s.resources.serviceApplications {
		application := &s.resources.serviceApplications[index]
		if !s.foundServices[j04ServiceKey(application.ServiceID, "application", application.ID)] {
			missingApplications = append(missingApplications, application.ID)
		}
	}
	for index := range s.resources.serviceDatabases {
		database := &s.resources.serviceDatabases[index]
		if !s.foundServices[j04ServiceKey(database.ServiceID, "database", database.ID)] {
			missingDatabases = append(missingDatabases, database.ID)
		}
	}

	if len(missingApplications) > 0 {
		if _, err := model.Query[models.ServiceApplication]().
			WhereIn("id", missingApplications).
			WhereEq("restart_limit_reached", false).
			Where("status", "!=", "exited").
			Update(ctx, db.Values{
				"status":            "exited",
				"restart_count":     0,
				"last_restart_at":   nil,
				"last_restart_type": nil,
			}); err != nil {
			slog.WarnContext(ctx, "could not mark the missing service applications exited", "error", err)
		}
	}

	if len(missingDatabases) > 0 {
		if _, err := model.Query[models.ServiceDatabase]().
			WhereIn("id", missingDatabases).
			Where("status", "!=", "exited").
			Update(ctx, db.Values{"status": "exited"}); err != nil {
			slog.WarnContext(ctx, "could not mark the missing service databases exited", "error", err)
		}
	}
}

func (s *j04PushState) checkAdditionalServers(ctx context.Context) {
	for _, application := range s.resources.applicationsWithServers {
		if s.actions.CheckAdditionalServers != nil {
			if err := s.actions.CheckAdditionalServers(ctx, application.ID); err != nil {
				slog.WarnContext(ctx, "could not check the additional servers", "application_id", application.ID, "error", err)
			}

			continue
		}
		slog.DebugContext(ctx, "the additional server status check belongs to P-14", "application_id", application.ID)
	}
}

func (s *j04PushState) trackPreviewRestartCounts(ctx context.Context) {
	for key, counts := range s.previewRestarts {
		preview := s.previewByKey(key)
		if preview == nil {
			continue
		}
		maximum := 0
		for _, count := range counts {
			if count > maximum {
				maximum = count
			}
		}
		if !j04TrackRestartCount(ctx, previewTableName, preview.ID, int(preview.RestartCount), maximum, int(preview.MaxRestartCount)) {
			continue
		}
		preview.RestartLimitReached = true

		if s.actions.StopPreview != nil {
			if err := s.actions.StopPreview(ctx, preview.ID); err != nil {
				slog.WarnContext(ctx, "could not stop the preview after its restart limit", "preview_id", preview.ID, "error", err)
			}
		}
		s.notifyRestartLimit(ctx, models.ApplicationPreviewMorphName, preview.ID)
	}
}

func (s *j04PushState) aggregateMultiContainerStatuses(ctx context.Context) {
	for id, containerStatuses := range s.appStatuses {
		application := s.applicationByID(id)
		if application == nil {
			continue
		}

		maximum := 0
		restartCountsAvailable := len(s.appRestarts[id]) > 0
		if restartCountsAvailable {
			for _, count := range s.appRestarts[id] {
				if count > maximum {
					maximum = count
				}
			}
			evaluation := status.EvaluateRestartCount(int(application.RestartCount), maximum, int(application.MaxRestartCount), false)
			if evaluation.RestartCountChanged {
				hasCrashRestarts := evaluation.RestartCount > 0
				values := db.Values{"restart_count": evaluation.RestartCount}
				if hasCrashRestarts {
					values["last_restart_at"] = s.now
					values["last_restart_type"] = "crash"
				} else {
					values["last_restart_at"] = nil
					values["last_restart_type"] = nil
				}
				if err := model.Update(ctx, application, values); err != nil {
					slog.WarnContext(ctx, "could not store the restart count", "application_id", application.ID, "error", err)
				}
				application.RestartCount = int32(evaluation.RestartCount)
			}

			if evaluation.RestartLimitReached {
				updated, err := model.Query[models.Application]().
					WhereEq("id", application.ID).
					WhereEq("restart_limit_reached", false).
					Update(ctx, db.Values{"restart_limit_reached": true})
				if err != nil {
					slog.WarnContext(ctx, "could not claim the restart limit", "application_id", application.ID, "error", err)
				}
				claimed := updated == 1

				stillRunning := false
				for _, status := range containerStatuses {
					if !strings.Contains(status, "exited") {
						stillRunning = true

						break
					}
				}
				if claimed || stillRunning {
					if s.actions.StopApplication != nil {
						if err := s.actions.StopApplication(ctx, application.ID); err != nil {
							slog.WarnContext(ctx, "could not stop the application after its restart limit", "application_id", application.ID, "error", err)
						}
					} else {
						slog.DebugContext(ctx, "the application stop belongs to E-06", "application_id", application.ID)
					}
				}
				if claimed {
					s.notifyRestartLimit(ctx, models.ApplicationMorphName, application.ID)
					application.RestartLimitReached = true
				}
			}
		}

		if strings.HasPrefix(application.Status, "exited") && application.RestartLimitReached && j04AllExited(containerStatuses) {
			if err := model.Update(ctx, application, db.Values{"status": "exited"}); err != nil {
				slog.WarnContext(ctx, "could not mark the application exited", "application_id", application.ID, "error", err)
			}

			continue
		}

		excluded := status.ExcludedContainersFromDockerCompose(application.DockerComposeRaw)
		relevant := j04RelevantStatuses(containerStatuses, excluded)
		if len(relevant) == 0 {
			aggregated := status.CalculateExcludedStatusFromStrings(j04StatusValues(containerStatuses))
			if aggregated != "" && application.Status != aggregated {
				if err := model.Update(ctx, application, db.Values{"status": aggregated}); err != nil {
					slog.WarnContext(ctx, "could not store the aggregated status", "application_id", application.ID, "error", err)
				}
				application.Status = aggregated
			}

			continue
		}

		aggregated := status.AggregateFromStrings(relevant, maximum, true)
		if aggregated != "" && application.Status != aggregated {
			if err := model.Update(ctx, application, db.Values{"status": aggregated}); err != nil {
				slog.WarnContext(ctx, "could not store the aggregated status", "application_id", application.ID, "error", err)
			}
			application.Status = aggregated
		}
	}
}

func (s *j04PushState) aggregateServiceContainerStatuses(ctx context.Context) {
	for key, containerStatuses := range s.svcStatuses {
		parts := strings.SplitN(key, ":", 3)
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		serviceID, _ := strconv.ParseInt(parts[0], 10, 64)
		subID, _ := strconv.ParseInt(parts[2], 10, 64)
		service := s.serviceByID(serviceID)
		if service == nil {
			continue
		}

		maximum := 0
		for _, count := range s.svcRestartCount[key] {
			if count > maximum {
				maximum = count
			}
		}

		switch parts[1] {
		case "application":
			application := s.serviceApplicationByID(subID)
			if application == nil {
				continue
			}
			if j04TrackRestartCount(ctx, serviceApplicationTable, application.ID, int(application.RestartCount), maximum, int(application.MaxRestartCount)) {
				application.RestartLimitReached = true
				if s.actions.StopServiceApplication != nil {
					if err := s.actions.StopServiceApplication(ctx, application.ID); err != nil {
						slog.WarnContext(ctx, "could not stop the service application after its restart limit", "application_id", application.ID, "error", err)
					}
				}
				s.notifyRestartLimit(ctx, models.ServiceApplicationMorphName, application.ID)

				continue
			}
			s.saveSubStatus(ctx, serviceApplicationTable, application.ID, &application.Status, service.DockerComposeRaw, containerStatuses, maximum)

		case "database":
			database := s.serviceDatabaseByID(subID)
			if database == nil {
				continue
			}
			s.saveSubStatus(ctx, serviceDatabaseTable, database.ID, &database.Status, service.DockerComposeRaw, containerStatuses, maximum)
		}
	}
}

func (s *j04PushState) saveSubStatus(ctx context.Context, table string, id int64, current *string, composeRaw string, containerStatuses map[string]string, maximum int) {
	excluded := status.ExcludedContainersFromDockerCompose(&composeRaw)
	relevant := j04RelevantStatuses(containerStatuses, excluded)

	var aggregated string
	if len(relevant) == 0 {
		aggregated = status.CalculateExcludedStatusFromStrings(j04StatusValues(containerStatuses))
	} else {
		aggregated = status.AggregateFromStrings(relevant, maximum, true)
	}
	if aggregated == "" || *current == aggregated {
		return
	}

	if table == serviceDatabaseTable {
		database, err := model.Find[models.ServiceDatabase](ctx, id)
		if err != nil {
			slog.WarnContext(ctx, "could not load the service database", "id", id, "error", err)

			return
		}
		if err := model.Update(ctx, &database, db.Values{"status": aggregated}); err != nil {
			slog.WarnContext(ctx, "could not store the aggregated service status", "table", table, "id", id, "error", err)

			return
		}
	} else {
		application, err := model.Find[models.ServiceApplication](ctx, id)
		if err != nil {
			slog.WarnContext(ctx, "could not load the service application", "id", id, "error", err)

			return
		}
		if err := model.Update(ctx, &application, db.Values{"status": aggregated}); err != nil {
			slog.WarnContext(ctx, "could not store the aggregated service status", "table", table, "id", id, "error", err)

			return
		}
	}
	*current = aggregated
}

// checkLogDrainContainer starts the log drain when it is missing or outdated.
func (s *j04PushState) checkLogDrainContainer(ctx context.Context) {
	if !j04FluentBitLogDrainEnabled(s.server) {
		return
	}

	outdated := false
	if s.logDrain != nil {
		outdated = s.logDrain(s.server.UUID, s.logDrainLabels)
	}
	if s.foundLogDrain && !outdated {
		return
	}

	if s.actions.StartLogDrain != nil {
		if err := s.actions.StartLogDrain(ctx, s.server); err != nil {
			slog.WarnContext(ctx, "could not start the log drain", "server_id", s.server.ID, "error", err)
		}

		return
	}
	slog.DebugContext(ctx, "the log drain start belongs to E-17", "server_id", s.server.ID)
}

func (s *j04PushState) notifyRestartLimit(ctx context.Context, morph string, id int64) {
	if err := j04NotifyRestartLimit(ctx, morph, id); err != nil {
		slog.WarnContext(ctx, "could not send the restart limit notification", "resource", morph, "id", id, "error", err)
	}
}

func (s *j04PushState) applicationByID(id int64) *models.Application {
	for index := range s.resources.applications {
		if s.resources.applications[index].ID == id {
			return &s.resources.applications[index]
		}
	}

	return nil
}

func (s *j04PushState) previewByKey(key string) *models.ApplicationPreview {
	for index := range s.resources.previews {
		if j04PreviewKey(s.resources.previews[index]) == key {
			return &s.resources.previews[index]
		}
	}

	return nil
}

func (s *j04PushState) serviceByID(id int64) *models.Service {
	for index := range s.resources.services {
		if s.resources.services[index].ID == id {
			return &s.resources.services[index]
		}
	}

	return nil
}

func (s *j04PushState) serviceApplicationByID(id int64) *models.ServiceApplication {
	for index := range s.resources.serviceApplications {
		if s.resources.serviceApplications[index].ID == id {
			return &s.resources.serviceApplications[index]
		}
	}

	return nil
}

func (s *j04PushState) serviceDatabaseByID(id int64) *models.ServiceDatabase {
	for index := range s.resources.serviceDatabases {
		if s.resources.serviceDatabases[index].ID == id {
			return &s.resources.serviceDatabases[index]
		}
	}

	return nil
}

const (
	serviceApplicationTable = "service_applications"
	serviceDatabaseTable    = "service_databases"
	previewTableName        = "application_previews"
)

// j04ResolveApplicationID is resolveContainerApplicationId().
func j04ResolveApplicationID(labels map[string]string, applications map[string]*models.Application, foreign map[string]int64) *int64 {
	if uuid := j04OwnerUUID(labels, "application"); uuid != "" {
		if application := applications[uuid]; application != nil {
			id := application.ID

			return &id
		}
		if id, ok := foreign[uuid]; ok {
			return &id
		}
	}

	// PHP only reads the name for containers without the UUID label that still
	// carry the numeric id label.
	if j04Filled(labels["coolify.applicationUuid"]) {
		return nil
	}
	if _, hasID := labels["coolify.applicationId"]; !hasID {
		return nil
	}

	// Containers from before the UUID labels name the application UUID as a
	// dash-separated part of the container name.
	names := []string{labels["com.docker.compose.service"], labels["coolify.name"]}
	for uuid, application := range applications {
		if uuid == "" {
			continue
		}
		for _, name := range names {
			if name == "" {
				continue
			}
			if j04DashSeparatedPart(name, uuid) {
				id := application.ID

				return &id
			}
		}
	}

	return nil
}

// j04ForeignApplicationIDs is containerApplicationIdsByUuid(): owners outside
// the applications of this server, in one query.
func j04ForeignApplicationIDs(ctx context.Context, server *models.Server, containers []j04PushContainer, known map[string]*models.Application) (map[string]int64, error) {
	uuids := make([]string, 0)
	for _, container := range containers {
		if !j04ContainerOfType(container.Labels, "application") {
			continue
		}
		uuid := j04OwnerUUID(container.Labels, "application")
		if uuid == "" {
			continue
		}
		if _, exists := known[uuid]; exists {
			continue
		}
		uuids = append(uuids, uuid)
	}
	if len(uuids) == 0 {
		return map[string]int64{}, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(uuids)), ",")
	args := make([]any, 0, len(uuids))
	for _, uuid := range uuids {
		args = append(args, uuid)
	}

	rows, err := db.Select[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `select "id", "uuid" from applications where "uuid" in (`+placeholders+`) and (
		exists (
			select 1 from standalone_dockers where standalone_dockers.id = applications.destination_id
				and applications.destination_type = ? and standalone_dockers.server_id = ?
		) or exists (
			select 1 from swarm_dockers where swarm_dockers.id = applications.destination_id
				and applications.destination_type = ? and swarm_dockers.server_id = ?
		) or exists (
			select 1 from additional_destinations where additional_destinations.application_id = applications.id
				and additional_destinations.server_id = ?
		)
	)`, j04Append(args, models.StandaloneDockerMorphName, server.ID, models.SwarmDockerMorphName, server.ID, server.ID)...)
	if err != nil {
		return nil, err
	}

	owners := make(map[string]int64, len(rows))
	for _, row := range rows {
		owners[row.UUID] = row.ID
	}

	return owners, nil
}

func j04Append(base []any, values ...any) []any {
	result := make([]any, 0, len(base)+len(values))
	result = append(result, base...)

	return append(result, values...)
}

// j04OwnerUUID is containerOwnerUuid().
func j04OwnerUUID(labels map[string]string, resourceType string) string {
	if uuid := labels["coolify."+resourceType+"Uuid"]; j04Filled(uuid) {
		return uuid
	}
	if _, hasID := labels["coolify."+resourceType+"Id"]; !hasID {
		return ""
	}

	legacy := labels["com.docker.compose.project"]
	if legacy == "" {
		legacy = labels["com.docker.stack.namespace"]
	}
	if !j04Filled(legacy) {
		return ""
	}

	return legacy
}

// j04ContainerOfType is isContainerOfType().
func j04ContainerOfType(labels map[string]string, resourceType string) bool {
	if j04Filled(labels["coolify."+resourceType+"Uuid"]) {
		return true
	}

	return j04Filled(labels["coolify."+resourceType+"Id"])
}

// j04DashSeparatedPart reports whether name contains uuid as a dash-separated
// part.
func j04DashSeparatedPart(name, uuid string) bool {
	pattern := `(?:^|-)` + regexp.QuoteMeta(uuid) + `(?:-|$)`
	compiled, err := regexp.Compile(pattern)

	return err == nil && compiled.MatchString(name)
}

// j04TrackRestartCount is HasRestartLimit::trackRestartCount(): it stores a
// changed count and claims the restart limit once.
func j04TrackRestartCount(ctx context.Context, table string, id int64, previous, observed, maximum int) bool {
	evaluation := status.EvaluateRestartCount(previous, observed, maximum, false)

	if evaluation.RestartCountChanged {
		values := map[string]any{"restart_count": evaluation.RestartCount, "last_restart_at": nil, "last_restart_type": nil}
		if evaluation.RestartCount > 0 {
			values["last_restart_at"] = time.Now()
			values["last_restart_type"] = "crash"
		}
		if err := j04UpdateRow(ctx, table, id, values); err != nil {
			slog.WarnContext(ctx, "could not store the restart count", "table", table, "id", id, "error", err)
		}
	}

	if !evaluation.RestartLimitReached {
		return false
	}

	result, err := db.Exec(ctx, `update "`+table+`" set "restart_limit_reached" = true where "id" = ? and "restart_limit_reached" = false`, id)
	if err != nil {
		slog.WarnContext(ctx, "could not claim the restart limit", "table", table, "id", id, "error", err)

		return false
	}
	rows, err := result.RowsAffected()

	return err == nil && rows == 1
}

// j04UpdateRow updates the given columns of one row.
func j04UpdateRow(ctx context.Context, table string, id int64, values map[string]any) error {
	columns := make([]string, 0, len(values))
	args := make([]any, 0, len(values)+1)
	for column, value := range values {
		columns = append(columns, `"`+column+`" = ?`)
		args = append(args, value)
	}
	args = append(args, id)

	_, err := db.Exec(ctx, `update "`+table+`" set `+strings.Join(columns, ", ")+` where "id" = ?`, args...)

	return err
}

// j04NotifyRestartLimit sends the restart limit notification of a resource.
func j04NotifyRestartLimit(ctx context.Context, morph string, id int64) error {
	switch morph {
	case models.ApplicationMorphName:
		application, err := model.Find[models.Application](ctx, id)
		if err != nil {
			return err
		}
		team, err := j04ApplicationTeam(ctx, &application)
		if err != nil || team == nil {
			return err
		}

		return notifications.Queue(ctx, team, notifications.NewRestartLimitReachedForApplication(ctx, &application))

	case models.ApplicationPreviewMorphName:
		preview, err := model.Find[models.ApplicationPreview](ctx, id)
		if err != nil {
			return err
		}
		if err := model.LoadMissing(ctx, &preview, "application"); err != nil {
			return err
		}
		if preview.Application == nil {
			return nil
		}
		team, err := j04ApplicationTeam(ctx, preview.Application)
		if err != nil || team == nil {
			return err
		}

		return notifications.Queue(ctx, team, notifications.NewRestartLimitReachedForPreview(ctx, &preview))

	default:
		return nil
	}
}

// j04ApplicationTeam loads the team of an application through its environment.
func j04ApplicationTeam(ctx context.Context, application *models.Application) (*models.Team, error) {
	if err := model.LoadMissing(ctx, application, "environment.project.team"); err != nil {
		return nil, err
	}
	if application.Environment == nil || application.Environment.Project == nil {
		return nil, nil
	}

	return application.Environment.Project.Team, nil
}

// j04FluentBitLogDrainEnabled is Server::isFluentBitLogDrainEnabled().
func j04FluentBitLogDrainEnabled(server *models.Server) bool {
	settings := server.Settings
	if settings == nil {
		return false
	}

	return settings.IsLogdrainNewrelicEnabled || settings.IsLogdrainAxiomEnabled || settings.IsLogdrainCustomEnabled
}

// j04PreviewKey is "<application id>:<pull request id>".
func j04PreviewKey(preview models.ApplicationPreview) string {
	return strconv.FormatInt(preview.ApplicationID, 10) + ":" + strconv.Itoa(int(preview.PullRequestID))
}

func j04PreviewInList(previews []models.ApplicationPreview, key string) bool {
	for _, preview := range previews {
		if j04PreviewKey(preview) == key {
			return true
		}
	}

	return false
}

func j04ServiceKey(serviceID int64, kind string, id int64) string {
	return strconv.FormatInt(serviceID, 10) + ":" + kind + ":" + strconv.FormatInt(id, 10)
}

func j04PushRunning(value string) bool {
	return strings.Contains(value, "running")
}

// j04ActiveOrTransient is isActiveOrTransient(): running, restarting,
// starting, created and paused describe a container that exists.
func j04ActiveOrTransient(value string) bool {
	for _, state := range []string{"running", "restarting", "starting", "created", "paused"} {
		if strings.Contains(value, state) {
			return true
		}
	}

	return false
}

// j04RelevantStatuses drops the containers the Compose file excludes from
// health checks.
func j04RelevantStatuses(statuses map[string]string, excluded []string) []string {
	skipped := make(map[string]bool, len(excluded))
	for _, name := range excluded {
		skipped[name] = true
	}

	relevant := make([]string, 0, len(statuses))
	for name, value := range statuses {
		if skipped[name] {
			continue
		}
		relevant = append(relevant, value)
	}

	return relevant
}

func j04StatusValues(statuses map[string]string) []string {
	values := make([]string, 0, len(statuses))
	for _, value := range statuses {
		values = append(values, value)
	}

	return values
}

func j04AllExited(statuses map[string]string) bool {
	for _, value := range statuses {
		if !strings.Contains(value, "exited") {
			return false
		}
	}

	return true
}

func j04ContainsInt(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}

	return false
}

// j04Filled is PHP's filled(): a non-empty, non-whitespace string counts.
func j04Filled(value string) bool {
	return strings.TrimSpace(value) != ""
}

// j04Truthy is PHP's truthiness for a label value.
func j04Truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func j04NumberString(value string) (int64, bool) {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)

	return parsed, err == nil
}

func j04MapString(object map[string]any, key string) string {
	value, _ := object[key].(string)

	return value
}

func j04MapStringDefault(object map[string]any, key, fallback string) string {
	if value, ok := object[key].(string); ok && value != "" {
		return value
	}

	return fallback
}

func j04MapStringPointer(object map[string]any, key string) *string {
	if value, ok := object[key].(string); ok {
		return &value
	}

	return nil
}

func j04MapLabels(raw any) map[string]string {
	labels := map[string]string{}
	switch typed := raw.(type) {
	case map[string]string:
		return typed
	case map[string]any:
		for key, value := range typed {
			if text, ok := value.(string); ok {
				labels[key] = text
			} else {
				labels[key] = fmt.Sprint(value)
			}
		}
	case string:
		var decoded map[string]any
		if json.Unmarshal([]byte(typed), &decoded) == nil {
			return j04MapLabels(decoded)
		}
	}

	return labels
}

func j04MapIntPointer(object map[string]any, key string) *int {
	raw, ok := object[key]
	if !ok || raw == nil {
		return nil
	}

	switch value := raw.(type) {
	case float64:
		converted := int(value)
		if float64(converted) == value {
			return &converted
		}
	case int:
		return &value
	case json.Number:
		if parsed, err := value.Int64(); err == nil {
			converted := int(parsed)

			return &converted
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return &parsed
		}
	}

	return nil
}
