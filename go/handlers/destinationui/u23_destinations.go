// Package destinationui serves the destination pages: the list, the create
// form, the settings and danger zone of one destination, and the resources
// that run on it. App\Livewire\Destination does the same in the PHP
// application.
package destinationui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/proxy"
	"app/internal/ssh"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U23RunOnServer runs shell commands on a server. A test replaces it, so the
// handlers run without SSH and without touching a Docker network.
var U23RunOnServer = func(ctx context.Context, server *models.Server, commands []string) error {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return fmt.Errorf("find the SSH target of server %s: %w", server.UUID, err)
	}
	if _, err := ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, commands, ssh.RunOptions{}); err != nil {
		return fmt.Errorf("run on server %s: %w", server.UUID, err)
	}

	return nil
}

func u23Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u23TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.RedirectRoute("team.select")
	}

	return teamID, nil
}

// u23Destination is a destination row of either table.
type u23Destination struct {
	standalone *models.StandaloneDocker
	swarm      *models.SwarmDocker
}

func (d *u23Destination) isSwarm() bool { return d.swarm != nil }

func (d *u23Destination) uuid() string {
	if d.swarm != nil {
		return d.swarm.UUID
	}

	return d.standalone.UUID
}

func (d *u23Destination) name() string {
	if d.swarm != nil {
		return d.swarm.Name
	}

	return d.standalone.Name
}

func (d *u23Destination) network() string {
	if d.swarm != nil {
		return d.swarm.Network
	}

	return d.standalone.Network
}

func (d *u23Destination) id() int64 {
	if d.swarm != nil {
		return d.swarm.ID
	}

	return d.standalone.ID
}

func (d *u23Destination) server() *models.Server {
	if d.swarm != nil {
		return d.swarm.Server
	}

	return d.standalone.Server
}

func (d *u23Destination) kind() string {
	if d.swarm != nil {
		return "swarm"
	}

	return "standalone"
}

func (d *u23Destination) morph() string {
	if d.swarm != nil {
		return models.SwarmDockerMorphName
	}

	return models.StandaloneDockerMorphName
}

// u23Find is find_destination_for_current_team: a standalone destination, then
// a Swarm one, of a server of the team. It returns nil when there is none.
func u23Find(ctx context.Context, teamID int64, uuid string) (*u23Destination, error) {
	if uuid == "" {
		return nil, nil
	}
	standalone, err := model.Query[models.StandaloneDocker]().
		With("server").
		Scope(models.StandaloneDockerOwnedByTeam(teamID)).
		WhereEq("uuid", uuid).
		First(ctx)
	if err == nil {
		return &u23Destination{standalone: &standalone}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load destination %q: %w", uuid, err)
	}
	swarm, err := model.Query[models.SwarmDocker]().
		With("server").
		Scope(models.SwarmDockerOwnedByTeam(teamID)).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load swarm destination %q: %w", uuid, err)
	}

	return &u23Destination{swarm: &swarm}, nil
}

func (d *u23Destination) can(r *web.Request, action string) (bool, error) {
	var ability auth.Ability[models.User]
	switch {
	case d.swarm != nil && action == "view":
		ability = policies.ViewSwarmDocker(d.swarm)
	case d.swarm != nil && action == "update":
		ability = policies.UpdateSwarmDocker(d.swarm)
	case d.swarm != nil:
		ability = policies.DeleteSwarmDocker(d.swarm)
	case action == "view":
		ability = policies.ViewStandaloneDocker(d.standalone)
	case action == "update":
		ability = policies.UpdateStandaloneDocker(d.standalone)
	default:
		ability = policies.DeleteStandaloneDocker(d.standalone)
	}

	return auth.Can(r, ability)
}

func (d *u23Destination) auditContext(extra map[string]any) map[string]any {
	context := map[string]any{
		"destination_uuid": d.uuid(), "destination_name": d.name(), "destination_type": d.kind(),
	}
	if server := d.server(); server != nil {
		context["team_id"] = server.TeamID
		context["server_uuid"] = server.UUID
	}
	for key, value := range extra {
		context[key] = value
	}

	return context
}

// u23Attached is attachedTo(): whether a resource still runs on the destination.
func u23Attached(ctx context.Context, d *u23Destination) (bool, error) {
	for _, table := range u23ResourceTables {
		exists, err := db.Table(table.name).
			WhereEq("destination_type", d.morph()).
			WhereEq("destination_id", d.id()).
			Exists(ctx)
		if err != nil {
			return false, fmt.Errorf("check the %s of destination %s: %w", table.name, d.uuid(), err)
		}
		if exists {
			return true, nil
		}
	}

	return false, nil
}

var u23ResourceTables = []struct{ name, kind string }{
	{"applications", "application"},
	{"services", "service"},
	{"standalone_postgresqls", "database"},
	{"standalone_redis", "database"},
	{"standalone_mongodbs", "database"},
	{"standalone_mysqls", "database"},
	{"standalone_mariadbs", "database"},
	{"standalone_keydbs", "database"},
	{"standalone_dragonflies", "database"},
	{"standalone_clickhouses", "database"},
	{"standalone_sqlites", "database"},
}

// u23ListItem is one destination of the list.
type u23ListItem struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Server string `json:"server"`
	Type   string `json:"type"`
}

type u23ServerOption struct {
	UUID    string `json:"uuid"`
	Name    string `json:"name"`
	IsSwarm bool   `json:"isSwarm"`
}

func u23UsableServers(ctx context.Context, teamID int64) ([]models.Server, error) {
	servers, err := model.Query[models.Server]().
		With("settings").
		Scope(models.ServersOwnedByTeam(teamID)).
		Scope(models.U23UsableServers).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the usable servers of team %d: %w", teamID, err)
	}

	return servers, nil
}

// Index answers GET /destinations: the destinations of the usable servers.
func Index(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	servers, err := u23UsableServers(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	items := []u23ListItem{}
	options := []u23ServerOption{}
	for index := range servers {
		server := &servers[index]
		options = append(options, u23ServerOption{UUID: server.UUID, Name: server.Name, IsSwarm: server.IsSwarm()})
		standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).OrderBy("id").Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("list the destinations of server %d: %w", server.ID, err))
		}
		for position := range standalone {
			items = append(items, u23ListItem{UUID: standalone[position].UUID, Name: standalone[position].Name, Server: server.Name, Type: "Standalone Docker"})
		}
		swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).OrderBy("id").Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("list the swarm destinations of server %d: %w", server.ID, err))
		}
		for position := range swarm {
			items = append(items, u23ListItem{UUID: swarm[position].UUID, Name: swarm[position].Name, Server: server.Name, Type: "Docker Swarm"})
		}
	}

	user := models.CurrentUser(r.Context())
	canCreate, err := policies.NewResolver(r.Context()).AllowsTeamWide(r.Context(), user, policies.LevelWrite, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Destination/Index", inertia.Props{
		"destinations": items,
		"servers":      options,
		"canCreate":    canCreate && len(options) > 0,
		"newNetwork":   strings.ToLower(str.Random(24)),
	})
}

// U23DestinationForm is the create form.
type U23DestinationForm struct {
	ServerUUID string `json:"serverUuid"`
	Name       string `json:"name"`
	Network    string `json:"network"`
}

// Rules has no rules: the handler validates with the PHP messages.
func (f *U23DestinationForm) Rules() validation.Rules {
	return validation.For(f)
}

// Store answers POST /destinations.
func Store(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U23DestinationForm]()
	if err != nil {
		return web.Fail(err)
	}

	var errs validation.Errors
	form.Name = strings.TrimSpace(form.Name)
	form.Network = strings.TrimSpace(form.Network)
	if form.Name == "" {
		errs.Add("name", "The name field is required.")
	}
	switch {
	case form.Network == "":
		errs.Add("network", "The network field is required.")
	case utf8.RuneCountInString(form.Network) > 255:
		errs.Add("network", "The network must not be greater than 255 characters.")
	case !models.IsValidDockerNetwork(form.Network):
		errs.Add("network", "The network format is invalid.")
	}
	if form.ServerUUID == "" {
		errs.Add("serverUuid", "The server id field is required.")
	}
	for range errs.All() {
		return web.InvalidErrors(errs)
	}

	servers, err := u23UsableServers(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	var server *models.Server
	for index := range servers {
		if servers[index].UUID == form.ServerUUID {
			server = &servers[index]
		}
	}
	if server == nil {
		// A server of another team, or one that cannot host destinations.
		return web.Abort(404)
	}
	if err := auth.Authorize(r, policies.UpdateServer(server)); err != nil {
		return web.Fail(err)
	}

	taken, err := u23NetworkTaken(r, server, form.Network)
	if err != nil {
		return web.Fail(err)
	}
	if taken {
		return web.Invalid("network", "Network already added to this server.")
	}

	var created u23Destination
	if server.IsSwarm() {
		swarm := models.SwarmDocker{Name: form.Name, Network: form.Network, ServerID: server.ID}
		if err := model.Create(r, &swarm); err != nil {
			return web.Fail(fmt.Errorf("create the swarm destination %q: %w", form.Network, err))
		}
		swarm.Server = server
		created = u23Destination{swarm: &swarm}
	} else {
		standalone := models.StandaloneDocker{Name: form.Name, Network: form.Network, ServerID: server.ID}
		if err := model.Create(r, &standalone); err != nil {
			return web.Fail(fmt.Errorf("create the destination %q: %w", form.Network, err))
		}
		standalone.Server = server
		created = u23Destination{standalone: &standalone}
		// The network is created and joined by the proxy, as the created hook
		// of the model does. A failure here does not undo the destination.
		if err := U23RunOnServer(r, server, []string{proxy.DockerProxyNetworkEnsureCommand(form.Network), proxy.DockerProxyNetworkConnectCommand(form.Network)}); err != nil {
			u23Toast(r, "error", "The destination was added, but its Docker network could not be created: "+err.Error())
		}
	}
	audit.LogRequest(r, "ui.destination.created", created.auditContext(nil), "info")

	return web.Redirect("/destination/" + created.uuid())
}

func u23NetworkTaken(ctx context.Context, server *models.Server, network string) (bool, error) {
	table := "standalone_dockers"
	if server.IsSwarm() {
		table = "swarm_dockers"
	}
	exists, err := db.Table(table).WhereEq("server_id", server.ID).WhereEq("network", network).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("look for the network %s of server %d: %w", network, server.ID, err)
	}

	return exists, nil
}

// U23Destination is a destination as the settings page shows it.
type U23Destination struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	Network    string `json:"network"`
	ServerIP   string `json:"serverIp"`
	ServerName string `json:"serverName"`
	Type       string `json:"type"`
	IsSwarm    bool   `json:"isSwarm"`
	IsDefault  bool   `json:"isDefault"`
	CanUpdate  bool   `json:"canUpdate"`
	CanDelete  bool   `json:"canDelete"`
}

// Show answers GET /destination/{destination_uuid}.
func Show(r *web.Request) *web.Response { return show(r, "general") }

// Danger answers GET /destination/{destination_uuid}/danger.
func Danger(r *web.Request) *web.Response { return show(r, "danger") }

func show(r *web.Request, tab string) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	destination, err := u23Find(r, teamID, r.PathValue("destination_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.RedirectRoute("destination.index")
	}
	allowed, err := destination.can(r, "view")
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}
	view, err := u23View(r, destination)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Destination/Show", inertia.Props{"destination": view, "tab": tab})
}

func u23View(r *web.Request, destination *u23Destination) (U23Destination, error) {
	canUpdate, err := destination.can(r, "update")
	if err != nil {
		return U23Destination{}, err
	}
	canDelete, err := destination.can(r, "delete")
	if err != nil {
		return U23Destination{}, err
	}
	view := U23Destination{
		UUID: destination.uuid(), Name: destination.name(), Network: destination.network(), IsSwarm: destination.isSwarm(),
		Type: "Standalone Docker", IsDefault: destination.network() == "coolify" || destination.id() == 0,
		CanUpdate: canUpdate, CanDelete: canDelete,
	}
	if destination.isSwarm() {
		view.Type = "Docker Swarm"
	}
	if server := destination.server(); server != nil {
		view.ServerIP, view.ServerName = server.IP, server.Name
	}

	return view, nil
}

// U23NameForm is the settings form of a destination.
type U23NameForm struct {
	Name string `json:"name"`
}

// Rules has no rules: the handler validates with the PHP messages.
func (f *U23NameForm) Rules() validation.Rules {
	return validation.For(f)
}

// Update answers PATCH /destination/{destination_uuid}.
func Update(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	destination, err := u23Find(r, teamID, r.PathValue("destination_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.RedirectRoute("destination.index")
	}
	allowed, err := destination.can(r, "update")
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}
	form, err := r.Validate[U23NameForm]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	if name == "" {
		return web.Invalid("name", "The name field is required.")
	}

	changed := name != destination.name()
	if destination.isSwarm() {
		err = model.Update(r, destination.swarm, db.Values{"name": name})
	} else {
		// The default destination is the row with id 0.
		err = models.F14Update(r, destination.standalone, db.Values{"name": name})
	}
	if err != nil {
		return web.Fail(fmt.Errorf("rename destination %s: %w", destination.uuid(), err))
	}
	if changed {
		audit.LogRequest(r, "ui.destination.updated", destination.auditContext(map[string]any{"changed_fields": []string{"name"}}), "info")
	}
	u23Toast(r, "success", "Destination saved.")

	return web.Back()
}

// Destroy answers DELETE /destination/{destination_uuid}. A standalone
// destination with resources on it stays; otherwise its Docker network is
// removed from the server before the row is deleted.
func Destroy(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	destination, err := u23Find(r, teamID, r.PathValue("destination_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.RedirectRoute("destination.index")
	}
	allowed, err := destination.can(r, "delete")
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}
	if destination.id() == 0 || destination.network() == "coolify" {
		u23Toast(r, "error", "The default Coolify destination cannot be deleted.")

		return web.Back()
	}

	server := destination.server()
	if !destination.isSwarm() {
		attached, err := u23Attached(r, destination)
		if err != nil {
			return web.Fail(err)
		}
		if attached {
			u23Toast(r, "error", "You must delete all resources before deleting this destination.")

			return web.Back()
		}
		network := destination.network()
		// Leaving the proxy network may fail when the proxy is not on it.
		_ = U23RunOnServer(r, server, []string{"docker network disconnect " + proxy.ShellQuote(network) + " coolify-proxy"})
		if err := U23RunOnServer(r, server, []string{docker.RemoveNetworkCommand(network)}); err != nil {
			u23Toast(r, "error", "The Docker network could not be removed: "+err.Error())

			return web.Back()
		}
	}

	attrs := destination.auditContext(nil)
	if destination.isSwarm() {
		err = model.Delete(r, destination.swarm)
	} else {
		err = model.Delete(r, destination.standalone)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("delete destination %s: %w", destination.uuid(), err))
	}
	audit.LogRequest(r, "ui.destination.deleted", attrs, "info")

	return web.RedirectRoute("destination.index")
}

// U23Resource is a resource that runs on a destination.
type U23Resource struct {
	UUID        string `json:"uuid"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	URL         string `json:"url"`
}

type u23ResourceRow struct {
	UUID          string `db:"uuid"`
	Name          string `db:"name"`
	EnvironmentID *int64 `db:"environment_id"`
}

type u23EnvironmentRow struct {
	Name      string `db:"name"`
	UUID      string `db:"uuid"`
	ProjectID int64  `db:"project_id"`
}

type u23ProjectRow struct {
	Name string `db:"name"`
	UUID string `db:"uuid"`
}

// Resources answers GET /destination/{destination_uuid}/resources. Only a
// standalone destination has the page; a Swarm one goes to its settings.
func Resources(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	destination, err := u23Find(r, teamID, r.PathValue("destination_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.RedirectRoute("destination.index")
	}
	if destination.isSwarm() {
		return web.Redirect("/destination/" + destination.uuid())
	}
	allowed, err := destination.can(r, "view")
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}

	resources := []U23Resource{}
	for _, table := range u23ResourceTables {
		rows, err := db.Table(table.name).
			WhereEq("destination_type", destination.morph()).
			WhereEq("destination_id", destination.id()).
			OrderBy("name").
			Get[u23ResourceRow](r)
		if err != nil {
			return web.Fail(fmt.Errorf("list the %s of destination %s: %w", table.name, destination.uuid(), err))
		}
		for _, row := range rows {
			resource := U23Resource{UUID: row.UUID, Type: table.kind, Name: row.Name}
			if row.EnvironmentID != nil {
				environment, err := db.Table("environments").WhereEq("id", *row.EnvironmentID).First[u23EnvironmentRow](r)
				if err != nil && !db.IsNotFound(err) {
					return web.Fail(fmt.Errorf("load environment %d: %w", *row.EnvironmentID, err))
				}
				if err == nil {
					project, err := db.Table("projects").WhereEq("id", environment.ProjectID).First[u23ProjectRow](r)
					if err != nil && !db.IsNotFound(err) {
						return web.Fail(fmt.Errorf("load project %d: %w", environment.ProjectID, err))
					}
					if err == nil {
						resource.Project, resource.Environment = project.Name, environment.Name
						resource.URL = "/project/" + project.UUID + "/environment/" + environment.UUID + "/" + table.kind + "/" + row.UUID
					}
				}
			}
			resources = append(resources, resource)
		}
	}

	view, err := u23View(r, destination)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Destination/Show", inertia.Props{"destination": view, "tab": "resources", "resources": resources})
}
