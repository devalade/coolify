package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/serveractions"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U15's remaining server pages: advanced, swarm, danger, destinations, the
// Docker cleanup with its executions, and the Docker images.

// U15AdvancedProps is the advanced settings page.
type U15AdvancedProps struct {
	Server    U13ServerSummary    `json:"server"`
	Settings  U15AdvancedSettings `json:"settings"`
	CanManage bool                `json:"canManage"`
}

// U15AdvancedSettings are the fields of the advanced page.
type U15AdvancedSettings struct {
	DiskUsageCheckFrequency string `json:"diskUsageCheckFrequency"`
	DiskUsageThreshold      int32  `json:"diskUsageThreshold"`
	DiskUsageIntervalHours  int32  `json:"diskUsageIntervalHours"`
	ConcurrentBuilds        int32  `json:"concurrentBuilds"`
	DynamicTimeout          int32  `json:"dynamicTimeout"`
	DeploymentQueueLimit    int32  `json:"deploymentQueueLimit"`
	BackupCompressionCPU    int16  `json:"backupCompressionCpu"`
}

// U15AdvancedPage answers GET /server/{server_uuid}/advanced.
func U15AdvancedPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Advanced", inertia.Props{
		"server": u13Summary(server),
		"settings": U15AdvancedSettings{
			DiskUsageCheckFrequency: settings.ServerDiskUsageCheckFrequency,
			DiskUsageThreshold:      settings.ServerDiskUsageNotificationThreshold,
			DiskUsageIntervalHours:  settings.ServerDiskUsageNotificationIntervalHours,
			ConcurrentBuilds:        settings.ConcurrentBuilds,
			DynamicTimeout:          settings.DynamicTimeout,
			DeploymentQueueLimit:    settings.DeploymentQueueLimit,
			BackupCompressionCPU:    settings.BackupCompressionCPUPercentage,
		},
		"canManage": canManage,
	})
}

// U15AdvancedRequest is the advanced settings form.
type U15AdvancedRequest struct {
	DiskUsageCheckFrequency string `json:"diskUsageCheckFrequency"`
	DiskUsageThreshold      int32  `json:"diskUsageThreshold"`
	DiskUsageIntervalHours  int32  `json:"diskUsageIntervalHours"`
	ConcurrentBuilds        int32  `json:"concurrentBuilds"`
	DynamicTimeout          int32  `json:"dynamicTimeout"`
	DeploymentQueueLimit    int32  `json:"deploymentQueueLimit"`
	BackupCompressionCPU    int16  `json:"backupCompressionCpu"`
}

func (f *U15AdvancedRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.DiskUsageThreshold, rule.Required, rule.Between[int32](1, 99)),
		rule.Field(&f.DiskUsageIntervalHours, rule.Required, rule.Between[int32](1, 720)),
		rule.Field(&f.ConcurrentBuilds, rule.Required, rule.Min[int32](1)),
		rule.Field(&f.DynamicTimeout, rule.Required, rule.Min[int32](1)),
		rule.Field(&f.DeploymentQueueLimit, rule.Required, rule.Min[int32](1)),
		rule.Field(&f.BackupCompressionCPU, rule.Required, rule.In[int16](25, 50, 75, 100)),
	)
}

// U15AdvancedSave answers POST /server/{server_uuid}/advanced.
func U15AdvancedSave(r *web.Request) *web.Response {
	form, err := r.Validate[U15AdvancedRequest]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	frequency := strings.TrimSpace(form.DiskUsageCheckFrequency)
	if frequency == "" || !u15ValidSchedule(frequency) {
		return web.Invalid("diskUsageCheckFrequency", "Invalid Cron / Human expression for Disk Usage Check Frequency.")
	}
	values := map[string]any{
		"server_disk_usage_check_frequency":             frequency,
		"server_disk_usage_notification_threshold":      form.DiskUsageThreshold,
		"server_disk_usage_notification_interval_hours": form.DiskUsageIntervalHours,
		"concurrent_builds":                             form.ConcurrentBuilds,
		"dynamic_timeout":                               form.DynamicTimeout,
		"deployment_queue_limit":                        form.DeploymentQueueLimit,
		"backup_compression_cpu_percentage":             form.BackupCompressionCPU,
	}
	if failure := u15SaveSettings(r, server, "ui.server.settings_updated", values); failure != nil {
		return failure
	}
	u13FlashToast(r, "success", "Server updated.")

	return web.Back()
}

// U15SwarmProps is the swarm page.
type U15SwarmProps struct {
	Server         U13ServerSummary `json:"server"`
	IsSwarmManager bool             `json:"isSwarmManager"`
	IsSwarmWorker  bool             `json:"isSwarmWorker"`
	CanUseSwarm    bool             `json:"canUseSwarm"`
	CanManage      bool             `json:"canManage"`
}

// U15SwarmPage answers GET /server/{server_uuid}/swarm.
func U15SwarmPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canUseSwarm, err := u15TeamUsesSwarm(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Swarm", inertia.Props{
		"server":         u13Summary(server),
		"isSwarmManager": settings.IsSwarmManager,
		"isSwarmWorker":  settings.IsSwarmWorker,
		"canUseSwarm":    canUseSwarm,
		"canManage":      canManage,
	})
}

// U15SwarmRequest is the swarm form.
type U15SwarmRequest struct {
	IsSwarmManager bool `json:"isSwarmManager"`
	IsSwarmWorker  bool `json:"isSwarmWorker"`
}

// U15SwarmSave answers POST /server/{server_uuid}/swarm.
func U15SwarmSave(r *web.Request) *web.Response {
	form, err := r.Validate[U15SwarmRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	usesSwarm, err := u15TeamUsesSwarm(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	if !usesSwarm && (form.IsSwarmManager || form.IsSwarmWorker) {
		return web.Invalid("swarm", "Docker Swarm is deprecated and cannot be enabled for new teams.")
	}
	values := map[string]any{
		"is_swarm_manager": form.IsSwarmManager,
		"is_swarm_worker":  form.IsSwarmWorker,
	}
	if failure := u15SaveSettings(r, server, "ui.server.settings_updated", values); failure != nil {
		return failure
	}
	u13FlashToast(r, "success", "Swarm settings updated.")

	return web.Back()
}

// u15TeamUsesSwarm is Team::usesSwarm().
func u15TeamUsesSwarm(ctx context.Context, teamID int64) (bool, error) {
	exists, err := db.Select[bool](ctx, `select exists(
		select 1 from server_settings ss
		join servers s on s.id = ss.server_id
		where s.team_id = ? and s.deleted_at is null and (ss.is_swarm_manager or ss.is_swarm_worker)
	) or exists(
		select 1 from swarm_dockers sd
		join servers s on s.id = sd.server_id
		where s.team_id = ? and s.deleted_at is null
	)`, teamID, teamID)
	if err != nil {
		return false, fmt.Errorf("read whether team %d uses Swarm: %w", teamID, err)
	}

	return len(exists) > 0 && exists[0], nil
}

// U15DangerCheckbox is one option of the danger page.
type U15DangerCheckbox struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	DefaultWarning string `json:"defaultWarning"`
}

// U15ResourceRow is one resource of the server.
type U15ResourceRow struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U15DangerProps is the danger page.
type U15DangerProps struct {
	Server        U13ServerSummary    `json:"server"`
	Resources     []U15ResourceRow    `json:"resources"`
	Detached      []U15ResourceRow    `json:"detached"`
	Checkboxes    []U15DangerCheckbox `json:"checkboxes"`
	CanDelete     bool                `json:"canDelete"`
	IsCoolifyHost bool                `json:"isCoolifyHost"`
	IsTransferred bool                `json:"isTransferred"`
}

// U15DangerPage answers GET /server/{server_uuid}/danger.
func U15DangerPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	resources, err := u15PrimaryResources(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	detached, err := u15DetachedApplications(r.Context(), server, resources)
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := authCan(r, policies.DeleteServer(server))
	if err != nil {
		return web.Fail(err)
	}

	checkboxes := make([]U15DangerCheckbox, 0, 6)
	transferred := server.IsTransferredAway()
	if len(resources) > 0 && !transferred {
		checkboxes = append(checkboxes,
			U15DangerCheckbox{ID: "force_delete_resources", Label: fmt.Sprintf("Delete all resources (%d total): %s", len(resources), u15ResourceNames(resources)), DefaultWarning: "Server cannot be deleted while it has resources."},
			U15DangerCheckbox{ID: "remove_resources_from_server", Label: "Also remove the containers, volumes, and files of these resources from the server", DefaultWarning: "The resources are deleted only from Coolify. Their containers, volumes, and files stay on the server and keep running."},
		)
	}
	if !transferred && len(resources) == 0 {
		checkboxes = append(checkboxes, U15DangerCheckbox{ID: "remove_ssh_key", Label: "Remove the public key of this server's SSH key from ~/.ssh/authorized_keys on the server", DefaultWarning: "The public key stays on the server, so this SSH key can still log in."})
	}
	if !transferred && server.HetznerServerID != nil {
		checkboxes = append(checkboxes, U15DangerCheckbox{ID: "delete_from_hetzner", Label: "Also delete server from Hetzner Cloud", DefaultWarning: "The actual server on Hetzner Cloud will NOT be deleted."})
	}
	if !transferred && server.VultrInstanceID != nil {
		checkboxes = append(checkboxes, U15DangerCheckbox{ID: "delete_from_vultr", Label: "Also delete server from Vultr", DefaultWarning: "The actual server on Vultr will NOT be deleted."})
	}
	if !transferred && server.DigitaloceanDropletID != nil {
		checkboxes = append(checkboxes, U15DangerCheckbox{ID: "delete_from_digitalocean", Label: "Also delete droplet from DigitalOcean", DefaultWarning: "The actual droplet on DigitalOcean will NOT be deleted."})
	}
	if !transferred && server.HostingerVirtualMachineID != nil {
		checkboxes = append(checkboxes, U15DangerCheckbox{ID: "delete_from_hostinger", Label: "Also delete VPS from Hostinger (at the end of the paid period)", DefaultWarning: "The VPS on Hostinger will NOT be deleted, and Hostinger will keep billing for it."})
	}

	return inertia.Render("Server/Danger", inertia.Props{
		"server":        u13Summary(server),
		"resources":     resources,
		"detached":      detached,
		"checkboxes":    checkboxes,
		"canDelete":     canDelete,
		"isCoolifyHost": server.IsCoolifyHost(),
		"isTransferred": transferred,
	})
}

// U15DangerRequest is the delete form.
type U15DangerRequest struct {
	Password                  *string `json:"password"`
	DeleteFromHetzner         bool    `json:"deleteFromHetzner"`
	DeleteFromVultr           bool    `json:"deleteFromVultr"`
	DeleteFromDigitalOcean    bool    `json:"deleteFromDigitalOcean"`
	DeleteFromHostinger       bool    `json:"deleteFromHostinger"`
	ForceDeleteResources      bool    `json:"forceDeleteResources"`
	RemoveResourcesFromServer bool    `json:"removeResourcesFromServer"`
	RemoveSSHKey              bool    `json:"removeSshKey"`
}

// U15DangerDelete answers POST /server/{server_uuid}/danger.
func U15DangerDelete(r *web.Request) *web.Response {
	form, err := r.Validate[U15DangerRequest]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	confirmed, err := u15PasswordConfirmed(r, u15String(form.Password))
	if err != nil {
		return web.Fail(err)
	}
	if !confirmed {
		return web.Invalid("password", "The provided password is incorrect.")
	}
	if err := authAuthorize(r, policies.DeleteServer(server)); err != nil {
		return web.Fail(err)
	}
	if server.IsCoolifyHost() {
		return web.Invalid("server", "The Coolify host server cannot be deleted.")
	}

	resources, err := u15PrimaryResources(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if len(resources) > 0 && !form.ForceDeleteResources {
		return web.Invalid("server", "Server has defined resources. Please delete them first or select \"Delete all resources\".")
	}
	if form.ForceDeleteResources {
		options := jobs.DefaultDeleteResourceOptions()
		options.DeleteFromCoolifyOnly = !form.RemoveResourcesFromServer
		for _, resource := range resources {
			job := jobs.DeleteResource{Kind: resource.Kind, ID: resource.ID, Options: &options}
			if err := job.Handle(r.Context()); err != nil {
				return web.Invalid("server", "Could not delete "+resource.Name+": "+err.Error())
			}
		}
	}

	options := serveractions.E17bDeleteServerOptions{
		DeleteFromHetzner:         form.DeleteFromHetzner && !server.IsTransferredAway(),
		DeleteFromVultr:           form.DeleteFromVultr && !server.IsTransferredAway(),
		DeleteFromDigitalOcean:    form.DeleteFromDigitalOcean && !server.IsTransferredAway(),
		DeleteFromHostinger:       form.DeleteFromHostinger && !server.IsTransferredAway(),
		RemoveResourcesFromServer: form.RemoveResourcesFromServer,
	}
	if err := serveractions.DeleteServer(r.Context(), server, options); err != nil {
		return web.Fail(fmt.Errorf("delete server %d: %w", server.ID, err))
	}
	u15Audit(r, server, "ui.server.deleted", map[string]any{}, "")
	u13FlashToast(r, "success", "Server deleted.")

	return web.RedirectRoute("server.index")
}

// u15PrimaryResources lists the applications, databases, and services that
// belong to the server, as Server::primaryResources does.
func u15PrimaryResources(ctx context.Context, server *models.Server) ([]U15ResourceRow, error) {
	standalone, swarm, err := a03DockerIDs(ctx, server)
	if err != nil {
		return nil, err
	}
	destination := func(query *db.Query) *db.Query {
		if len(standalone) == 0 && len(swarm) == 0 {
			return query.WhereEq("id", int64(-1))
		}

		return query.WhereNull("deleted_at").WhereGroup(func(q *db.Query) *db.Query {
			var group *db.Query
			if len(standalone) > 0 {
				group = q.WhereEq("destination_type", a03StandaloneDocker).WhereIn("destination_id", standalone)
			}
			if len(swarm) > 0 {
				if group == nil {
					group = q.WhereEq("destination_type", a03SwarmDocker).WhereIn("destination_id", swarm)
				} else {
					group = group.OrWhereGroup(func(q *db.Query) *db.Query {
						return q.WhereEq("destination_type", a03SwarmDocker).WhereIn("destination_id", swarm)
					})
				}
			}

			return group
		})
	}
	type row struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
		Name string `db:"name"`
	}
	resources := make([]U15ResourceRow, 0, 8)
	applications, err := destination(db.Table("applications")).Get[row](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of server %d: %w", server.ID, err)
	}
	for _, application := range applications {
		resources = append(resources, U15ResourceRow{Kind: "application", ID: application.ID, UUID: application.UUID, Name: application.Name})
	}
	databases := map[string]string{
		"standalone_postgresqls": "standalone-postgresql",
		"standalone_mysqls":      "standalone-mysql",
		"standalone_mariadbs":    "standalone-mariadb",
		"standalone_mongodbs":    "standalone-mongodb",
		"standalone_redis":       "standalone-redis",
		"standalone_keydbs":      "standalone-keydb",
		"standalone_dragonflies": "standalone-dragonfly",
		"standalone_clickhouses": "standalone-clickhouse",
		"standalone_sqlites":     "standalone-sqlite",
	}
	for table, kind := range databases {
		query := destination(db.Table(table))
		if table == "standalone_postgresqls" {
			query = query.Where("id", "!=", 0)
		}
		rows, err := query.Get[row](ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s of server %d: %w", table, server.ID, err)
		}
		for _, database := range rows {
			resources = append(resources, U15ResourceRow{Kind: kind, ID: database.ID, UUID: database.UUID, Name: database.Name})
		}
	}
	services, err := db.Table("services").WhereEq("server_id", server.ID).WhereNull("deleted_at").Get[row](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of server %d: %w", server.ID, err)
	}
	for _, service := range services {
		resources = append(resources, U15ResourceRow{Kind: "service", ID: service.ID, UUID: service.UUID, Name: service.Name})
	}

	return resources, nil
}

// u15DetachedApplications lists the applications that use the server only as
// an additional destination.
func u15DetachedApplications(ctx context.Context, server *models.Server, primary []U15ResourceRow) ([]U15ResourceRow, error) {
	primaryIDs := make([]int64, 0, len(primary))
	for _, resource := range primary {
		if resource.Kind == "application" {
			primaryIDs = append(primaryIDs, resource.ID)
		}
	}
	query := db.Table("additional_destinations").WhereEq("server_id", server.ID)
	if len(primaryIDs) > 0 {
		query = query.WhereNotIn("application_id", primaryIDs)
	}
	ids, err := query.Pluck[int64](ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("list the additional destinations of server %d: %w", server.ID, err)
	}
	if len(ids) == 0 {
		return []U15ResourceRow{}, nil
	}
	type row struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
		Name string `db:"name"`
	}
	applications, err := db.Table("applications").WhereIn("id", ids).Get[row](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the additional applications of server %d: %w", server.ID, err)
	}
	rows := make([]U15ResourceRow, 0, len(applications))
	for _, application := range applications {
		rows = append(rows, U15ResourceRow{Kind: "application", ID: application.ID, UUID: application.UUID, Name: application.Name})
	}

	return rows, nil
}

// u15ResourceNames joins the names of the resources.
func u15ResourceNames(resources []U15ResourceRow) string {
	names := make([]string, 0, len(resources))
	for _, resource := range resources {
		names = append(names, resource.Name)
	}

	return strings.Join(names, ", ")
}

// U15DestinationView is one destination of the server.
type U15DestinationView struct {
	UUID    string `json:"uuid"`
	Name    string `json:"name"`
	Network string `json:"network"`
	Swarm   bool   `json:"swarm"`
}

// U15DestinationsProps is the destinations page.
type U15DestinationsProps struct {
	Server     U13ServerSummary     `json:"server"`
	Rows       []U15DestinationView `json:"destinations"`
	Available  []string             `json:"available"`
	Functional bool                 `json:"functional"`
	CanManage  bool                 `json:"canManage"`
}

// U15DestinationsPage answers GET /server/{server_uuid}/destinations. With
// ?scan=1 it lists the Docker networks that are not destinations yet.
func U15DestinationsPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := u15Destinations(r.Context(), server.ID, settings.IsSwarmManager || settings.IsSwarmWorker)
	if err != nil {
		return web.Fail(err)
	}
	available := []string{}
	if r.URL.Query().Get("scan") == "1" && server.IsFunctional() {
		available, err = u15ScanNetworks(r, server, rows)
		if err != nil {
			return web.Fail(err)
		}
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Destinations", inertia.Props{
		"server":       u13Summary(server),
		"destinations": rows,
		"available":    available,
		"functional":   server.IsFunctional(),
		"canManage":    canManage,
	})
}

// u15Destinations lists the destinations of the server.
func u15Destinations(ctx context.Context, serverID int64, swarm bool) ([]U15DestinationView, error) {
	rows := []U15DestinationView{}
	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the destinations of server %d: %w", serverID, err)
	}
	for _, destination := range standalone {
		rows = append(rows, U15DestinationView{UUID: destination.UUID, Name: destination.Name, Network: destination.Network})
	}
	swarmRows, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of server %d: %w", serverID, err)
	}
	for _, destination := range swarmRows {
		rows = append(rows, U15DestinationView{UUID: destination.UUID, Name: destination.Name, Network: destination.Network, Swarm: true})
	}
	_ = swarm

	return rows, nil
}

// u15ScanNetworks lists the Docker networks of the server that are not
// destinations yet.
func u15ScanNetworks(r *web.Request, server *models.Server, rows []U15DestinationView) ([]string, error) {
	output, err := u15RunCommand(r.Context(), server, `docker network ls --format "{{json .}}"`)
	if err != nil {
		return nil, fmt.Errorf("list the networks of server %d: %w", server.ID, err)
	}
	existing := map[string]bool{}
	for _, row := range rows {
		existing[row.Network] = true
	}
	available := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name := u15JSONField(line, "Name")
		if name == "" || name == "bridge" || name == "host" || name == "none" || existing[name] {
			continue
		}
		available = append(available, name)
	}

	return available, nil
}

// U15DestinationRequest adds a destination.
type U15DestinationRequest struct {
	Name string `json:"name"`
}

func (f *U15DestinationRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(255)))
}

// U15DestinationStore answers POST /server/{server_uuid}/destinations.
func U15DestinationStore(r *web.Request) *web.Response {
	form, err := r.Validate[U15DestinationRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	swarm := settings.IsSwarmManager || settings.IsSwarmWorker
	if swarm {
		found, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).WhereEq("network", name).Exists(r.Context())
		if err != nil {
			return web.Fail(err)
		}
		if found {
			return web.Invalid("name", "Network already added to this server.")
		}
		destination := models.SwarmDocker{Name: server.Name + "-" + name, Network: name, ServerID: server.ID}
		if err := model.Create(r.Context(), &destination); err != nil {
			return web.Fail(fmt.Errorf("create the destination of server %d: %w", server.ID, err))
		}
		u15AuditDestination(r, server, destination.UUID, destination.Name, "swarm")
	} else {
		found, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).WhereEq("network", name).Exists(r.Context())
		if err != nil {
			return web.Fail(err)
		}
		if found {
			return web.Invalid("name", "Network already added to this server.")
		}
		destination := models.StandaloneDocker{Name: server.Name + "-" + name, Network: name, ServerID: server.ID}
		if err := model.Create(r.Context(), &destination); err != nil {
			return web.Fail(fmt.Errorf("create the destination of server %d: %w", server.ID, err))
		}
		u15AuditDestination(r, server, destination.UUID, destination.Name, "standalone")
	}
	u13FlashToast(r, "success", "Destination added.")

	return web.Redirect("/server/" + server.UUID + "/destinations")
}

// u15AuditDestination records a new destination.
func u15AuditDestination(r *web.Request, server *models.Server, uuid, name, kind string) {
	audit.LogRequest(r, "ui.destination.created", map[string]any{
		"team_id":          server.TeamID,
		"destination_uuid": uuid,
		"destination_name": name,
		"destination_type": kind,
		"server_uuid":      server.UUID,
	}, "")
}

// U15DockerCleanupProps is the Docker cleanup page.
type U15DockerCleanupProps struct {
	Server           U13ServerSummary      `json:"server"`
	Settings         U15CleanupSettings    `json:"settings"`
	Executions       []U15CleanupExecution `json:"executions"`
	Stale            bool                  `json:"stale"`
	LastExecution    string                `json:"lastExecution"`
	SchedulerHealthy bool                  `json:"schedulerHealthy"`
	CanManage        bool                  `json:"canManage"`
}

// U15CleanupSettings is the cleanup schedule.
type U15CleanupSettings struct {
	Frequency             string `json:"frequency"`
	Threshold             int32  `json:"threshold"`
	Force                 bool   `json:"force"`
	DeleteVolumes         bool   `json:"deleteVolumes"`
	DeleteNetworks        bool   `json:"deleteNetworks"`
	DisableImageRetention bool   `json:"disableImageRetention"`
}

// U15CleanupExecution is one cleanup run.
type U15CleanupExecution struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	CleanupLog string `json:"cleanupLog"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt"`
}

// U15DockerCleanupPage answers GET /server/{server_uuid}/docker-cleanup.
func U15DockerCleanupPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	executions, last, stale, err := u15CleanupExecutions(r.Context(), server, settings)
	if err != nil {
		return web.Fail(err)
	}
	healthy, err := cache.Has(r.Context(), "scheduled-job-manager:heartbeat")
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	lastLabel := ""
	if last != nil {
		lastLabel = last.UTC().Format(time.RFC3339)
	}

	return inertia.Render("Server/DockerCleanup", inertia.Props{
		"server": u13Summary(server),
		"settings": U15CleanupSettings{
			Frequency:             settings.DockerCleanupFrequency,
			Threshold:             settings.DockerCleanupThreshold,
			Force:                 settings.ForceDockerCleanup,
			DeleteVolumes:         settings.DeleteUnusedVolumes,
			DeleteNetworks:        settings.DeleteUnusedNetworks,
			DisableImageRetention: settings.DisableApplicationImageRetention,
		},
		"executions":       executions,
		"stale":            stale,
		"lastExecution":    lastLabel,
		"schedulerHealthy": healthy,
		"canManage":        canManage,
	})
}

// u15CleanupExecutions lists the last 20 runs and reports a stalled cleanup.
func u15CleanupExecutions(ctx context.Context, server *models.Server, settings *models.ServerSetting) ([]U15CleanupExecution, *time.Time, bool, error) {
	rows, err := model.Query[models.DockerCleanupExecution]().
		WhereEq("server_id", server.ID).
		OrderByDesc("created_at").
		Limit(20).
		Get(ctx)
	if err != nil {
		return nil, nil, false, fmt.Errorf("list the cleanup executions of server %d: %w", server.ID, err)
	}
	executions := make([]U15CleanupExecution, 0, len(rows))
	var last *time.Time
	for index := range rows {
		row := &rows[index]
		view := U15CleanupExecution{ID: row.ID, Status: string(row.Status), Message: u15String(row.Message), CleanupLog: u15String(row.CleanupLog)}
		if row.CreatedAt != nil {
			view.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
			if last == nil {
				last = row.CreatedAt
			}
		}
		if row.FinishedAt != nil {
			view.FinishedAt = row.FinishedAt.UTC().Format(time.RFC3339)
		}
		executions = append(executions, view)
	}
	stale := false
	if last != nil {
		if interval := u15CronIntervalMinutes(settings.DockerCleanupFrequency); interval > 0 {
			threshold := interval * 2
			if threshold < 10 {
				threshold = 10
			}
			stale = time.Since(*last) > time.Duration(threshold)*time.Minute
		}
	}

	return executions, last, stale, nil
}

// u15CronIntervalMinutes is the time between two runs of a cron expression,
// for the frequency presets and the minute steps the page offers.
func u15CronIntervalMinutes(frequency string) int {
	switch frequency {
	case "every_minute":
		return 1
	case "every_5_minutes":
		return 5
	case "every_10_minutes":
		return 10
	case "every_15_minutes":
		return 15
	case "every_30_minutes":
		return 30
	case "hourly":
		return 60
	case "daily", "0 0 * * *":
		return 24 * 60
	case "weekly":
		return 7 * 24 * 60
	case "monthly":
		return 30 * 24 * 60
	}
	if strings.HasPrefix(frequency, "*/") {
		fields := strings.Fields(frequency)
		if len(fields) == 5 {
			value, err := strconv.Atoi(strings.TrimPrefix(fields[0], "*/"))
			if err == nil && value > 0 {
				return value
			}
		}
	}

	return 0
}

// U15CleanupRequest is the cleanup form.
type U15CleanupRequest struct {
	Frequency             string `json:"frequency"`
	Threshold             int32  `json:"threshold"`
	Force                 bool   `json:"force"`
	DeleteVolumes         bool   `json:"deleteVolumes"`
	DeleteNetworks        bool   `json:"deleteNetworks"`
	DisableImageRetention bool   `json:"disableImageRetention"`
}

func (f *U15CleanupRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Frequency, rule.Required),
		rule.Field(&f.Threshold, rule.Required, rule.Between[int32](1, 99)),
	)
}

// U15DockerCleanupSave answers POST
// /server/{server_uuid}/docker-cleanup/settings.
func U15DockerCleanupSave(r *web.Request) *web.Response {
	form, err := r.Validate[U15CleanupRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	frequency := strings.TrimSpace(form.Frequency)
	if !u15ValidSchedule(frequency) || u15CronIntervalMinutes(frequency) == 0 {
		return web.Invalid("frequency", "Invalid Cron / Human expression for Docker Cleanup Frequency.")
	}
	values := map[string]any{
		"docker_cleanup_frequency":            frequency,
		"docker_cleanup_threshold":            form.Threshold,
		"force_docker_cleanup":                form.Force,
		"delete_unused_volumes":               form.DeleteVolumes,
		"delete_unused_networks":              form.DeleteNetworks,
		"disable_application_image_retention": form.DisableImageRetention,
	}
	if failure := u15SaveSettings(r, server, "ui.server.docker_cleanup.updated", values); failure != nil {
		return failure
	}
	u13FlashToast(r, "success", "Server updated.")

	return web.Back()
}

// U15DockerCleanupRun answers POST /server/{server_uuid}/docker-cleanup/run.
func U15DockerCleanupRun(r *web.Request) *web.Response {
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if _, err := queue.Dispatch(r, jobs.DockerCleanup{
		Server:               *server,
		ManualCleanup:        true,
		DeleteUnusedVolumes:  settings.DeleteUnusedVolumes,
		DeleteUnusedNetworks: settings.DeleteUnusedNetworks,
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the Docker cleanup of server %d: %w", server.ID, err))
	}
	u15Audit(r, server, "ui.server.docker_cleanup_started", map[string]any{
		"delete_unused_volumes":  settings.DeleteUnusedVolumes,
		"delete_unused_networks": settings.DeleteUnusedNetworks,
	}, "")
	u13FlashToast(r, "success", "Manual cleanup job started. Depending on the amount of data, this might take a while.")

	return web.Back()
}

// u15RunCommand runs one command on the server and returns its output.
func u15RunCommand(ctx context.Context, server *models.Server, command string) (string, error) {
	target, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return "", err
	}
	result, err := runner.Run(ctx, target, []string{command}, ssh.RunOptions{MaxAttempts: 1})
	if err != nil {
		return "", err
	}

	return result.Stdout, nil
}

// u15JSONField reads one string field of a JSON object line.
func u15JSONField(line, field string) string {
	var decoded map[string]any
	if json.Unmarshal([]byte(line), &decoded) != nil {
		return ""
	}

	return u15AnyString(decoded[field])
}

// authCan and authAuthorize keep the policy calls short.
func authCan(r *web.Request, ability auth.Ability[models.User]) (bool, error) {
	return auth.Can(r.Context(), ability)
}

func authAuthorize(r *web.Request, ability auth.Ability[models.User]) error {
	return auth.Authorize(r.Context(), ability)
}
