package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/database"
	"app/internal/resourceops"
	"app/internal/serviceops"
	"app/models"
	"app/notifications"
)

// DeleteResource is App\Jobs\DeleteResourceJob: it removes a resource from its
// server and then its rows from Coolify. A resource can always be deleted from
// Coolify, also when its server does not answer, so a remote failure only tells
// the team what may remain.
type DeleteResource struct {
	// Kind is the PHP type(): application, application-preview, service, or a
	// standalone database type.
	Kind string
	ID   int64
	// Options nil uses the PHP defaults, which delete everything.
	Options *DeleteResourceOptions
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec resourceops.Transport `json:"-"`
	// Notify tells the team that remote resources may remain. Nil sends a
	// GeneralNotification on the team's channels.
	Notify func(ctx context.Context, teamID int64, message string) `json:"-"`
	// CleanupDeployment stops the helper container of a cancelled deployment.
	// Nil keeps the helper container for CleanupHelperContainersJob.
	CleanupDeployment func(ctx context.Context, deploymentUUID string, serverID int64) `json:"-"`
	// NextAfterCancel starts the next queued deployment of a server whose build
	// slot a cancelled deployment freed. Nil leaves that to the queue worker.
	NextAfterCancel func(ctx context.Context, serverIDs []int64) `json:"-"`
	// DeleteBackupFiles deletes the backup files of the resource and returns
	// the errors. Nil leaves the files, as PHP does when it cannot delete them.
	DeleteBackupFiles func(ctx context.Context) []string `json:"-"`
}

// DeleteResourceOptions are the choices of the Delete button.
type DeleteResourceOptions struct {
	DeleteVolumes           bool
	DeleteConnectedNetworks bool
	DeleteConfigurations    bool
	DeleteBackups           bool
	DeleteFromCoolifyOnly   bool
}

// DefaultDeleteResourceOptions are the PHP constructor defaults.
func DefaultDeleteResourceOptions() DeleteResourceOptions {
	return DeleteResourceOptions{
		DeleteVolumes:           true,
		DeleteConnectedNetworks: true,
		DeleteConfigurations:    true,
	}
}

// JobOptions matches the PHP job: the high queue.
func (DeleteResource) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 30 * time.Minute}
}

func (o DeleteResourceOptions) remoteOptions() resourceops.Options {
	return resourceops.Options{
		DeleteVolumes:           o.DeleteVolumes,
		DeleteConnectedNetworks: o.DeleteConnectedNetworks,
		DeleteConfigurations:    o.DeleteConfigurations,
	}
}

func (j DeleteResource) options() DeleteResourceOptions {
	if j.Options == nil {
		return DefaultDeleteResourceOptions()
	}

	return *j.Options
}

// Handle deletes the resource of Kind and ID.
func (j DeleteResource) Handle(ctx context.Context) error {
	switch j.Kind {
	case "application-preview":
		return j.deletePreview(ctx)
	case "application":
		return j.deleteApplication(ctx)
	case "service":
		return j.deleteService(ctx)
	}
	if _, ok := e26DatabaseKinds[j.Kind]; ok {
		return j.deleteDatabase(ctx)
	}

	return fmt.Errorf("delete resource %d: unknown kind %q", j.ID, j.Kind)
}

// deleteApplication is the application branch: cancel its deployments, stop and
// remove its containers, then remove its rows.
func (j DeleteResource) deleteApplication(ctx context.Context) error {
	application, err := model.Query[models.Application]().With("settings", "environment").Find(ctx, j.ID)
	if err != nil {
		return fmt.Errorf("load application %d: %w", j.ID, err)
	}
	options := j.options()

	if !options.DeleteFromCoolifyOnly {
		teamID, _ := e26TeamIDOfApplication(ctx, application.ID)
		j.cancelActiveDeployments(ctx, application.ID, 0, teamID)

		server, err := application.DestinationServer(ctx)
		if err != nil {
			return err
		}
		transport, err := j.transportFor(server)
		if err != nil {
			return err
		}
		target := e26ApplicationTargetFor(ctx, &application, server)
		if err := j.deleteRemote(ctx, transport, target, options.remoteOptions()); err != nil {
			j.notifyRemoteFailure(ctx, teamID, application.Name, err)
		}
	}

	j.deleteBackupFiles(ctx)
	// The servers come from the destination rows, which the deletion removes.
	var maintenanceServers []models.Server
	if application.IsMaintenanceEnabled {
		maintenanceServers, _ = application.MaintenanceServers(ctx)
	}
	if err := e26DeleteApplicationRows(ctx, application.ID, options); err != nil {
		return err
	}
	j.syncMaintenance(ctx, maintenanceServers)

	return nil
}

// deletePreview is the preview branch. A preview without an application or a
// server only loses its rows.
func (j DeleteResource) deletePreview(ctx context.Context) error {
	preview, err := model.Query[models.ApplicationPreview]().With("application").Find(ctx, j.ID)
	if err != nil {
		return fmt.Errorf("load application preview %d: %w", j.ID, err)
	}
	application := preview.Application
	if application == nil {
		return e26DeletePreviewRows(ctx, preview.ID)
	}

	// Ensure the preview is soft deleted, as the screen may have done already.
	if preview.DeletedAt == nil {
		now := date.Now(ctx)
		if _, err := db.Table("application_previews").WhereEq("id", preview.ID).Update(ctx, db.Values{"deleted_at": now}); err != nil {
			return err
		}
	}

	teamID, _ := e26TeamIDOfApplication(ctx, application.ID)
	j.cancelActiveDeployments(ctx, application.ID, int(preview.PullRequestID), teamID)

	server, err := application.DestinationServer(ctx)
	if err != nil {
		return err
	}
	if !j.options().DeleteFromCoolifyOnly && server != nil {
		transport, err := j.transportFor(server)
		if err != nil {
			return err
		}
		target := e26ApplicationTargetFor(ctx, application, server)
		target.Preview = &resourceops.Preview{PullRequestID: int(preview.PullRequestID)}
		if err := j.deleteRemote(ctx, transport, target, j.options().remoteOptions()); err != nil {
			j.notifyRemoteFailure(ctx, teamID, application.Name, err)
		}
	}

	if err := e26DeletePreviewRows(ctx, preview.ID); err != nil {
		return err
	}

	return nil
}

// deleteService is the service branch: stop the stack, remove its containers,
// volumes, networks and configuration, then its rows.
func (j DeleteResource) deleteService(ctx context.Context) error {
	service, err := model.Query[models.Service]().With("applications", "databases", "environment.project").Find(ctx, j.ID)
	if err != nil {
		return fmt.Errorf("load service %d: %w", j.ID, err)
	}
	options := j.options()

	if !options.DeleteFromCoolifyOnly {
		server, err := e26ServiceServer(ctx, &service)
		if err != nil {
			return err
		}
		transport, err := j.transportFor(server)
		if err != nil {
			return err
		}
		target := &resourceops.ServiceTarget{Service: e26ServiceFor(ctx, &service, server)}
		if err := j.deleteRemote(ctx, transport, target, options.remoteOptions()); err != nil {
			teamID := int64(0)
			if project, err := e26ProjectOfEnvironment(ctx, service.EnvironmentID); err == nil {
				teamID = project.TeamID
			}
			j.notifyRemoteFailure(ctx, teamID, service.Name, err)
		}
	}

	j.deleteBackupFiles(ctx)
	var maintenanceServers []models.Server
	if service.IsMaintenanceEnabled {
		maintenanceServers, _ = ServiceMaintenanceServers(ctx, &service)
	}
	if err := e26DeleteServiceRows(ctx, &service); err != nil {
		return err
	}
	j.syncMaintenance(ctx, maintenanceServers)

	return nil
}

// deleteDatabase is the standalone database branch.
func (j DeleteResource) deleteDatabase(ctx context.Context) error {
	kind := e26DatabaseKinds[j.Kind]
	options := j.options()

	databaseUUID, databaseName, destinationType, destinationID, environmentID, err := e26DatabaseRow(ctx, kind.table, j.ID)
	if err != nil {
		return fmt.Errorf("load %s %d: %w", j.Kind, j.ID, err)
	}
	if !options.DeleteFromCoolifyOnly {
		server, err := e26DestinationServer(ctx, destinationType, destinationID)
		if err != nil {
			return err
		}
		transport, err := j.transportFor(server)
		if err != nil {
			return err
		}
		storages, err := e26PersistentStorages(ctx, kind.morph, j.ID)
		if err != nil {
			return err
		}
		target := &resourceops.DatabaseTarget{Database: database.LifecycleTarget{
			Type:               j.Kind,
			UUID:               databaseUUID,
			Name:               databaseName,
			Server:             e26DatabaseServer(server),
			IsPublic:           e26DatabaseIsPublic(ctx, kind.table, j.ID),
			PersistentStorages: e26DatabaseStorages(ctx, kind.morph, j.ID, storages),
		}}
		if err := j.deleteRemote(ctx, transport, target, options.remoteOptions()); err != nil {
			if project, err := e26ProjectOfEnvironment(ctx, environmentID); err == nil {
				j.notifyRemoteFailure(ctx, project.TeamID, databaseName, err)
			}
		}
	}

	j.deleteBackupFiles(ctx)
	if err := e26DeleteDatabaseRows(ctx, kind.table, kind.morph, j.ID); err != nil {
		return err
	}

	return nil
}

func (j DeleteResource) transportFor(server *models.Server) (resourceops.Transport, error) {
	if j.Exec != nil {
		return j.Exec, nil
	}
	if server == nil {
		return nil, nil
	}

	return e26SSHTransportFor(server)
}

func (j DeleteResource) deleteRemote(ctx context.Context, transport resourceops.Transport, target resourceops.RemoteTarget, options resourceops.Options) error {
	return resourceops.Delete(ctx, transport, target, options)
}

func (j DeleteResource) notifyRemoteFailure(ctx context.Context, teamID int64, name string, err error) {
	message := fmt.Sprintf("'%s' was removed from Coolify, but its Docker resources could not be removed from the server and may still exist there. Error: %s", name, err.Error())
	if j.Notify != nil {
		j.Notify(ctx, teamID, message)

		return
	}
	if teamID == 0 {
		return
	}
	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		return
	}
	if err := notifications.Queue(ctx, &team, notifications.GeneralNotification{Message: message, Success: false}); err != nil {
		slog.WarnContext(ctx, "could not tell the team that a deleted resource may remain", "team_id", teamID, "error", err)
	}
}

func (j DeleteResource) deleteBackupFiles(ctx context.Context) {
	options := j.options()
	if options.DeleteFromCoolifyOnly || !options.DeleteBackups {
		return
	}
	if j.DeleteBackupFiles == nil {
		slog.WarnContext(ctx, "backup files of a deleted resource are left in place", "kind", j.Kind, "id", j.ID)

		return
	}
	if errors := j.DeleteBackupFiles(ctx); len(errors) > 0 {
		slog.WarnContext(ctx, "some backup files of a deleted resource could not be deleted", "kind", j.Kind, "id", j.ID, "errors", errors)
	}
}

// syncMaintenance removes the maintenance route of the deleted resource from the
// servers it ran on. A failure is only logged: the resource is already gone.
func (j DeleteResource) syncMaintenance(ctx context.Context, servers []models.Server) {
	if len(servers) == 0 {
		return
	}
	if err := SyncMaintenanceServers(ctx, servers); err != nil {
		slog.WarnContext(ctx, "maintenance page cleanup failed while deleting a resource", "kind", j.Kind, "id", j.ID, "error", err)
	}
}

// cancelActiveDeployments cancels the queued and running deployments of an
// application, or of one pull request when pullRequestID is not zero. The
// cancelled deployments free their build slots for other applications.
func (j DeleteResource) cancelActiveDeployments(ctx context.Context, applicationID int64, pullRequestID int, teamID int64) {
	query := db.Table("application_deployment_queues").
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereIn("status", []string{"queued", "in_progress"})
	if pullRequestID != 0 {
		query = query.WhereEq("pull_request_id", pullRequestID)
	}
	active, err := query.Get[e26DeploymentRow](ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not read the active deployments of a deleted resource", "application_id", applicationID, "error", err)

		return
	}

	serverIDs := []int64{}
	for _, deployment := range active {
		entries := append(e26DeploymentLogs(deployment.Logs), e26CancelledLogEntry(ctx))
		encoded, err := json.Marshal(entries)
		if err != nil {
			continue
		}
		if _, err := db.Table("application_deployment_queues").WhereEq("id", deployment.ID).Update(ctx, db.Values{
			"status":      "cancelled-by-user",
			"finished_at": date.Now(ctx),
			"logs":        string(encoded),
		}); err != nil {
			slog.WarnContext(ctx, "could not cancel a deployment of a deleted resource", "deployment_id", deployment.ID, "error", err)

			continue
		}
		if deployment.ServerID != nil {
			serverIDs = append(serverIDs, *deployment.ServerID)
		}
		if j.CleanupDeployment != nil {
			j.CleanupDeployment(ctx, deployment.DeploymentUUID, int64ValuePointer(deployment.ServerID))
		}
	}
	if teamID != 0 && j.NextAfterCancel != nil {
		j.NextAfterCancel(ctx, serverIDs)
	}
}

type e26DeploymentRow struct {
	ID             int64   `db:"id"`
	DeploymentUUID string  `db:"deployment_uuid"`
	ServerID       *int64  `db:"server_id"`
	Logs           *string `db:"logs"`
}

func e26DeploymentLogs(stored *string) []any {
	if stored == nil || *stored == "" {
		return []any{}
	}
	entries := []any{}
	if err := json.Unmarshal([]byte(*stored), &entries); err != nil {
		return []any{}
	}

	return entries
}

func e26CancelledLogEntry(ctx context.Context) map[string]any {
	return map[string]any{
		"command":   nil,
		"output":    "Deployment cancelled: the application was deleted.",
		"type":      "stderr",
		"timestamp": date.Now(ctx).UTC().Format(time.RFC3339),
		"hidden":    false,
		"batch":     0,
		"order":     0,
	}
}

func int64ValuePointer(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}

// e26DatabaseKind is one standalone database type.
type e26DatabaseKind struct {
	table string
	morph string
}

var e26DatabaseKinds = map[string]e26DatabaseKind{
	"standalone-postgresql": {"standalone_postgresqls", models.StandalonePostgresqlMorphName},
	"standalone-mysql":      {"standalone_mysqls", models.StandaloneMysqlMorphName},
	"standalone-mariadb":    {"standalone_mariadbs", models.StandaloneMariadbMorphName},
	"standalone-mongodb":    {"standalone_mongodbs", models.StandaloneMongodbMorphName},
	"standalone-redis":      {"standalone_redis", models.StandaloneRedisMorphName},
	"standalone-keydb":      {"standalone_keydbs", models.StandaloneKeydbMorphName},
	"standalone-dragonfly":  {"standalone_dragonflies", models.StandaloneDragonflyMorphName},
	"standalone-clickhouse": {"standalone_clickhouses", models.StandaloneClickhouseMorphName},
	"standalone-sqlite":     {"standalone_sqlites", models.StandaloneSqliteMorphName},
}

func e26DatabaseRow(ctx context.Context, table string, id int64) (uuid, name, destinationType string, destinationID, environmentID int64, err error) {
	rows, err := db.Select[e26DatabaseRecord](ctx,
		"select uuid, name, destination_type, destination_id, coalesce(environment_id, 0) as environment_id from "+table+" where id = ?", id)
	if err != nil {
		return "", "", "", 0, 0, err
	}
	if len(rows) == 0 {
		return "", "", "", 0, 0, &db.NotFoundError{Table: table}
	}
	row := rows[0]

	return row.UUID, row.Name, row.DestinationType, row.DestinationID, row.EnvironmentID, nil
}

type e26DatabaseRecord struct {
	UUID            string `db:"uuid"`
	Name            string `db:"name"`
	DestinationType string `db:"destination_type"`
	DestinationID   int64  `db:"destination_id"`
	EnvironmentID   int64  `db:"environment_id"`
}

func e26DatabaseIsPublic(ctx context.Context, table string, id int64) bool {
	rows, err := db.Select[int](ctx, "select count(*) from "+table+" where id = ? and is_public = true", id)

	return err == nil && len(rows) > 0 && rows[0] > 0
}

// e26DatabaseServer reads the server of a database row.
func e26DatabaseServer(server *models.Server) database.Server {
	if server == nil {
		return database.Server{IsFunctional: false}
	}
	dockerVersion := (*string)(nil)
	if server.Settings != nil {
		dockerVersion = server.Settings.DockerVersion
	}

	return database.Server{
		UUID:          server.UUID,
		Name:          server.Name,
		IP:            server.IP,
		User:          server.User,
		DockerVersion: dockerVersion,
		IsFunctional:  server.IsFunctional(),
	}
}

func e26DatabaseStorages(ctx context.Context, morphName string, resourceID int64, storages []e26StorageRow) []database.PersistentStorage {
	result := make([]database.PersistentStorage, 0, len(storages))
	for _, storage := range storages {
		if e26StorageIsShared(ctx, morphName, resourceID, storage) {
			continue
		}
		result = append(result, database.PersistentStorage{Name: storage.Name, HostPath: storage.HostPath})
	}

	return result
}

// e26StorageIsShared is LocalPersistentVolume::isSharedWithAnotherResource().
func e26StorageIsShared(ctx context.Context, morphName string, resourceID int64, storage e26StorageRow) bool {
	if storage.StandaloneSqliteID != nil {
		return true
	}
	if morphName != models.StandaloneSqliteMorphName {
		return false
	}
	count, err := db.Select[int](ctx,
		"select count(*) from local_persistent_volumes where standalone_sqlite_id = ? and name = ?", resourceID, storage.Name)

	return err == nil && len(count) > 0 && count[0] > 0
}

// e26PersistentStorages reads the volume rows of a resource.
func e26PersistentStorages(ctx context.Context, morphName string, id int64) ([]e26StorageRow, error) {
	return db.Select[e26StorageRow](ctx,
		"select id, name, host_path, coalesce(is_preview_suffix_enabled, true) as is_preview_suffix_enabled, standalone_sqlite_id from local_persistent_volumes where resource_type = ? and resource_id = ? order by id",
		morphName, id)
}

type e26StorageRow struct {
	ID                     int64   `db:"id"`
	Name                   string  `db:"name"`
	HostPath               *string `db:"host_path"`
	IsPreviewSuffixEnabled bool    `db:"is_preview_suffix_enabled"`
	StandaloneSqliteID     *int64  `db:"standalone_sqlite_id"`
}

// e26ApplicationTargetFor builds the remote target of an application.
func e26ApplicationTargetFor(ctx context.Context, application *models.Application, server *models.Server) *resourceops.ApplicationTarget {
	target := resourceops.NewApplicationTarget(application.UUID, application.Name, string(application.BuildPack), e26RemoteServer(server))
	if application.Settings != nil {
		target.StopGracePeriodSeconds = application.Settings.StopGracePeriodSeconds()
	}
	if additional, err := application.AdditionalServerRecords(ctx); err == nil {
		for index := range additional {
			target.AdditionalServers = append(target.AdditionalServers, e26RemoteServer(&additional[index]))
		}
	}
	if storages, err := e26PersistentStorages(ctx, models.ApplicationMorphName, application.ID); err == nil {
		for _, storage := range storages {
			target.PersistentStorages = append(target.PersistentStorages, resourceops.Storage{
				Name:                      storage.Name,
				HostPath:                  storage.HostPath,
				IsPreviewSuffixEnabled:    storage.IsPreviewSuffixEnabled,
				SharedWithAnotherResource: storage.StandaloneSqliteID != nil,
			})
		}
	}
	if previews, err := e26PreviewPullRequests(ctx, application.ID); err == nil {
		for _, pullRequestID := range previews {
			target.Previews = append(target.Previews, resourceops.Preview{PullRequestID: pullRequestID})
		}
	}

	return target
}

func e26PreviewPullRequests(ctx context.Context, applicationID int64) ([]int, error) {
	rows, err := db.Select[int](ctx, "select pull_request_id from application_previews where application_id = ? order by pull_request_id", applicationID)
	if err != nil {
		return nil, err
	}

	return rows, nil
}

// e26ServiceFor builds the E-13 view of a service.
func e26ServiceFor(ctx context.Context, service *models.Service, server *models.Server) serviceops.Service {
	network := "coolify"
	if destination, err := e26Destination(ctx, service.DestinationType, service.DestinationID); err == nil && destination != nil && destination.Network != "" {
		network = destination.Network
	}
	result := serviceops.Service{
		UUID:                   service.UUID,
		Name:                   service.Name,
		ComposeRaw:             service.DockerComposeRaw,
		ConnectToDockerNetwork: service.ConnectToDockerNetwork,
		Network:                network,
		Server: serviceops.Server{
			IP:            e26ServerIP(server),
			Name:          e26ServerName(server),
			User:          e26ServerUser(server),
			DockerVersion: e26ServerDockerVersion(server),
			IsFunctional:  server != nil && server.IsFunctional(),
			Swarm:         server != nil && server.IsSwarm(),
		},
	}
	if service.Environment != nil {
		result.EnvironmentName = service.Environment.Name
		if service.Environment.Project != nil {
			result.ProjectName = service.Environment.Project.Name
		}
	}
	for _, application := range service.Applications {
		part := serviceops.Application{UUID: application.UUID, Name: application.Name}
		if storages, err := e26PersistentStorages(ctx, models.ServiceApplicationMorphName, application.ID); err == nil {
			for _, storage := range storages {
				part.PersistentStorages = append(part.PersistentStorages, serviceops.PersistentStorage{Name: storage.Name, MountPath: ""})
			}
		}
		result.Applications = append(result.Applications, part)
	}
	for _, database := range service.Databases {
		part := serviceops.Database{UUID: database.UUID, Name: database.Name}
		if storages, err := e26PersistentStorages(ctx, models.ServiceDatabaseMorphName, database.ID); err == nil {
			for _, storage := range storages {
				part.PersistentStorages = append(part.PersistentStorages, serviceops.PersistentStorage{Name: storage.Name, MountPath: ""})
			}
		}
		result.Databases = append(result.Databases, part)
	}

	return result
}

func e26ServiceServer(ctx context.Context, service *models.Service) (*models.Server, error) {
	if service.Server != nil {
		return service.Server, nil
	}
	if service.ServerID != nil {
		server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, *service.ServerID)
		if err == nil {
			return &server, nil
		}
	}

	if service.DestinationType == nil || service.DestinationID == nil {
		return nil, nil
	}

	return e26DestinationServer(ctx, *service.DestinationType, *service.DestinationID)
}

func e26Destination(ctx context.Context, destinationType *string, destinationID *int64) (*models.StandaloneDocker, error) {
	if destinationType == nil || destinationID == nil {
		return nil, nil
	}
	if *destinationType == models.SwarmDockerMorphName {
		return nil, nil
	}
	if *destinationType != models.StandaloneDockerMorphName {
		return nil, nil
	}
	destination, err := model.Find[models.StandaloneDocker](ctx, *destinationID)
	if err != nil {
		return nil, err
	}

	return &destination, nil
}

// e26DestinationServer resolves the server of a polymorphic destination.
func e26DestinationServer(ctx context.Context, destinationType string, destinationID int64) (*models.Server, error) {
	var serverID int64
	switch destinationType {
	case models.StandaloneDockerMorphName:
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err != nil {
			return nil, err
		}
		serverID = destination.ServerID
	case models.SwarmDockerMorphName:
		destination, err := model.Find[models.SwarmDocker](ctx, destinationID)
		if err != nil {
			return nil, err
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}
	server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, serverID)
	if err != nil {
		return nil, err
	}

	return &server, nil
}

func e26ProjectOfEnvironment(ctx context.Context, environmentID int64) (*models.Project, error) {
	environment, err := model.Find[models.Environment](ctx, environmentID)
	if err != nil {
		return nil, err
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		return nil, err
	}

	return &project, nil
}

func e26TeamIDOfApplication(ctx context.Context, applicationID int64) (int64, error) {
	rows, err := db.Select[int64](ctx, "select p.team_id from applications a join environments e on e.id = a.environment_id join projects p on p.id = e.project_id where a.id = ?", applicationID)
	if err != nil || len(rows) == 0 {
		return 0, err
	}

	return rows[0], nil
}

func e26ServerIP(server *models.Server) string {
	if server == nil {
		return ""
	}

	return server.IP
}

func e26ServerName(server *models.Server) string {
	if server == nil {
		return ""
	}

	return server.Name
}

func e26ServerUser(server *models.Server) string {
	if server == nil {
		return "root"
	}

	return server.User
}

func e26ServerDockerVersion(server *models.Server) *string {
	if server == nil || server.Settings == nil {
		return nil
	}

	return server.Settings.DockerVersion
}

// e26DeleteApplicationRows removes the rows of an application. It is the
// forceDeleting hook of the PHP model plus DeleteResourceJob's own deletes.
func e26DeleteApplicationRows(ctx context.Context, applicationID int64, options DeleteResourceOptions) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := e26DeleteVolumeBackupSchedules(ctx, models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		// The PHP forceDeleting hook deletes the storage rows also when the
		// user kept the volumes on the server.
		if err := e26DeleteOwned(ctx, "local_persistent_volumes", "resource_type", "resource_id", models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "local_file_volumes", "resource_type", "resource_id", models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "application_settings", "", "application_id", "", applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "environment_variables", "resourceable_type", "resourceable_id", models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "secret_manager_links", "resourceable_type", "resourceable_id", models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "scheduled_tasks", "", "application_id", "", applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "taggables", "taggable_type", "taggable_id", models.ApplicationMorphName, applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "application_previews", "", "application_id", "", applicationID); err != nil {
			return err
		}
		if err := e26DeleteOwnedValue(ctx, "application_deployment_queues", "", "application_id", "", strconv.FormatInt(applicationID, 10)); err != nil {
			return err
		}

		return e26DeleteOwned(ctx, "applications", "", "id", "", applicationID)
	})
}

// e26DeletePreviewRows removes the rows of a preview.
func e26DeletePreviewRows(ctx context.Context, previewID int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := e26DeleteVolumeBackupSchedules(ctx, models.ApplicationPreviewMorphName, previewID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "local_persistent_volumes", "resource_type", "resource_id", models.ApplicationPreviewMorphName, previewID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "local_file_volumes", "resource_type", "resource_id", models.ApplicationPreviewMorphName, previewID); err != nil {
			return err
		}

		return e26DeleteOwned(ctx, "application_previews", "", "id", "", previewID)
	})
}

// e26DeleteServiceRows removes the rows of a service stack and of its parts.
func e26DeleteServiceRows(ctx context.Context, service *models.Service) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := e26DeleteVolumeBackupSchedules(ctx, models.ServiceMorphName, service.ID); err != nil {
			return err
		}
		for _, application := range service.Applications {
			if err := e26DeleteVolumeBackupSchedules(ctx, models.ServiceApplicationMorphName, application.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "local_persistent_volumes", "resource_type", "resource_id", models.ServiceApplicationMorphName, application.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "local_file_volumes", "resource_type", "resource_id", models.ServiceApplicationMorphName, application.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "service_applications", "", "id", "", application.ID); err != nil {
				return err
			}
		}
		for _, database := range service.Databases {
			if err := e26DeleteVolumeBackupSchedules(ctx, models.ServiceDatabaseMorphName, database.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "local_persistent_volumes", "resource_type", "resource_id", models.ServiceDatabaseMorphName, database.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "local_file_volumes", "resource_type", "resource_id", models.ServiceDatabaseMorphName, database.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "scheduled_database_backups", "database_type", "database_id", models.ServiceDatabaseMorphName, database.ID); err != nil {
				return err
			}
			if err := e26DeleteOwned(ctx, "service_databases", "", "id", "", database.ID); err != nil {
				return err
			}
		}
		if err := e26DeleteOwned(ctx, "scheduled_tasks", "", "service_id", "", service.ID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "environment_variables", "resourceable_type", "resourceable_id", models.ServiceMorphName, service.ID); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "taggables", "taggable_type", "taggable_id", models.ServiceMorphName, service.ID); err != nil {
			return err
		}

		return e26DeleteOwned(ctx, "services", "", "id", "", service.ID)
	})
}

// e26DeleteDatabaseRows removes the rows of a standalone database.
func e26DeleteDatabaseRows(ctx context.Context, table, morphName string, id int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := e26DeleteVolumeBackupSchedules(ctx, morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "local_persistent_volumes", "resource_type", "resource_id", morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "local_file_volumes", "resource_type", "resource_id", morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "ssl_certificates", "resource_type", "resource_id", morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "scheduled_database_backups", "database_type", "database_id", morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "environment_variables", "resourceable_type", "resourceable_id", morphName, id); err != nil {
			return err
		}
		if err := e26DeleteOwned(ctx, "taggables", "taggable_type", "taggable_id", morphName, id); err != nil {
			return err
		}

		return e26DeleteOwned(ctx, table, "", "id", "", id)
	})
}

// e26DeleteOwned deletes the rows of a table that belong to a resource.
func e26DeleteOwned(ctx context.Context, table, typeColumn, idColumn, morphName string, id int64) error {
	return e26DeleteOwnedValue(ctx, table, typeColumn, idColumn, morphName, id)
}

func e26DeleteOwnedValue(ctx context.Context, table, typeColumn, idColumn, morphName string, id any) error {
	query := db.Table(table).WhereEq(idColumn, id)
	if typeColumn != "" {
		query = query.WhereEq(typeColumn, morphName)
	}
	if _, err := query.Delete(ctx); err != nil {
		return fmt.Errorf("delete %s of %v: %w", table, id, err)
	}

	return nil
}

// e26DeleteVolumeBackupSchedules deletes the storage backup schedules of the
// volume and file rows of a resource, so the scheduler stops backing up volumes
// that no longer exist.
func e26DeleteVolumeBackupSchedules(ctx context.Context, morphName string, id int64) error {
	persistent, err := e26PersistentStorages(ctx, morphName, id)
	if err != nil {
		return err
	}
	storageIDs := make([]int64, 0, len(persistent))
	for _, storage := range persistent {
		storageIDs = append(storageIDs, storage.ID)
	}
	fileIDs, err := db.Select[int64](ctx, "select id from local_file_volumes where resource_type = ? and resource_id = ?", morphName, id)
	if err != nil {
		return err
	}
	storageIDs = append(storageIDs, fileIDs...)
	if len(storageIDs) == 0 {
		return nil
	}

	_, err = db.Table("scheduled_volume_backups").
		WhereIn("backupable_type", []string{models.LocalPersistentVolumeMorphName, models.LocalFileVolumeMorphName}).
		WhereIn("backupable_id", storageIDs).
		Delete(ctx)
	if err != nil {
		return fmt.Errorf("delete the storage backup schedules of %s %d: %w", morphName, id, err)
	}

	return nil
}
