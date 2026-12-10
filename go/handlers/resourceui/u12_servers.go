package resourceui

// U-12: the servers screen of an application and a standalone database,
// ported from App\Livewire\Project\Shared\Destination. The screen shows the
// primary server and, for an application, lets the user attach more servers,
// make one primary, and detach one. Deploying or stopping one server of an
// application belongs to the deployment queue and is not part of this screen.

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

type u12ServerCard struct {
	NetworkID   int64  `json:"networkId" db:"network_id"`
	NetworkUUID string `json:"networkUuid" db:"network_uuid"`
	Network     string `json:"network" db:"network"`
	ServerID    int64  `json:"serverId" db:"server_id"`
	ServerUUID  string `json:"serverUuid" db:"server_uuid"`
	ServerName  string `json:"serverName" db:"server_name"`
	Status      string `json:"status" db:"status"`
	StatusLabel string `json:"statusLabel" db:"-"`
	StatusType  string `json:"statusType" db:"-"`
}

type u12AvailableNetwork struct {
	NetworkID   int64  `json:"networkId"`
	NetworkUUID string `json:"networkUuid"`
	Name        string `json:"name"`
	Network     string `json:"network"`
	ServerID    int64  `json:"serverId"`
	ServerName  string `json:"serverName"`
}

type u12ServersProps struct {
	IsApplication     bool                  `json:"isApplication"`
	IsCompose         bool                  `json:"isCompose"`
	CanUpdate         bool                  `json:"canUpdate"`
	Primary           u12ServerCard         `json:"primary"`
	Additional        []u12ServerCard       `json:"additional"`
	Available         []u12AvailableNetwork `json:"available"`
	UnavailableReason string                `json:"unavailableReason"`
}

func u12Card(card u12ServerCard) u12ServerCard {
	card.StatusLabel = u12StatusLabel(card.Status)
	card.StatusType = u12StatusType(card.Status)
	if card.Status == "" {
		card.StatusType = "neutral"
	}

	return card
}

func u12ServersSupported(resource *u12Resource) bool {
	return u12ApplicationOrDatabase(resource)
}

// U12Servers answers GET of the servers screen.
func U12Servers(r *web.Request) *web.Response {
	return u12Show(r, u12ServersSupported, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		resource := page.Resource
		canUpdate, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		server, docker, err := u12ServerOf(r.Context(), resource)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		props := u12ServersProps{
			IsApplication: resource.Kind == kindApplication,
			IsCompose:     resource.BuildPack == "dockercompose",
			CanUpdate:     canUpdate,
			Additional:    []u12ServerCard{},
			Available:     []u12AvailableNetwork{},
		}
		primary := u12ServerCard{Status: resource.Status}
		if server != nil {
			primary.ServerID, primary.ServerUUID, primary.ServerName = server.ID, server.UUID, server.Name
		}
		if docker != nil {
			primary.NetworkID, primary.NetworkUUID, primary.Network = docker.ID, docker.UUID, docker.Network
		}
		props.Primary = u12Card(primary)

		if resource.Kind == kindApplication && !props.IsCompose {
			additional, err := u12AdditionalDestinations(r.Context(), resource.ID)
			if err != nil {
				return "", nil, web.Fail(err)
			}
			props.Additional = additional
			props.UnavailableReason, err = u12AdditionalUnavailable(r.Context(), resource, nil, server)
			if err != nil {
				return "", nil, web.Fail(err)
			}
			if props.UnavailableReason == "" {
				props.Available, err = u12AvailableNetworks(r, page, docker, additional)
				if err != nil {
					return "", nil, web.Fail(err)
				}
			}
		}

		return "Project/Shared/Resource/Servers", inertia.Props{"servers": props}, nil
	})
}

func u12AdditionalDestinations(ctx context.Context, applicationID int64) ([]u12ServerCard, error) {
	cards, err := db.Select[u12ServerCard](ctx, `
		select sd.id as network_id, sd.uuid as network_uuid, sd.network as network,
		       s.id as server_id, s.uuid as server_uuid, s.name as server_name,
		       coalesce(ad.status, '') as status
		from additional_destinations ad
		join standalone_dockers sd on sd.id = ad.standalone_docker_id
		join servers s on s.id = ad.server_id
		where ad.application_id = ?
		order by s.name`, applicationID)
	if err != nil {
		return nil, fmt.Errorf("list the additional servers of application %d: %w", applicationID, err)
	}
	for index := range cards {
		cards[index] = u12Card(cards[index])
	}
	if cards == nil {
		cards = []u12ServerCard{}
	}

	return cards, nil
}

// u12AdditionalUnavailable is additionalServersUnavailableReason().
func u12AdditionalUnavailable(ctx context.Context, resource *u12Resource, target, primary *models.Server) (string, error) {
	if resource.BuildPack == "dockercompose" {
		return "Docker Compose applications cannot use multiple servers.", nil
	}
	hasVolumes, err := db.Table("local_persistent_volumes").
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", resource.ID).
		Exists(ctx)
	if err != nil {
		return "", fmt.Errorf("check the volumes of application %d: %w", resource.ID, err)
	}
	if hasVolumes {
		return "Applications with persistent storage cannot use multiple servers because volumes are not shared between servers.", nil
	}
	if target != nil && primary != nil {
		primaryProxy, targetProxy := string(primary.ProxyType()), string(target.ProxyType())
		routing := func(value string) bool { return value == "TRAEFIK" || value == "CADDY" }
		if routing(primaryProxy) && routing(targetProxy) && primaryProxy != targetProxy {
			return fmt.Sprintf("The primary server uses %s and %s uses %s. All servers of an application must use the same proxy, because they share the same proxy labels.", primaryProxy, target.Name, targetProxy), nil
		}
	}

	return "", nil
}

// u12UsableServer is a server that can take a deployment now.
func u12UsableServer(r *web.Request, server *models.Server) bool {
	settings := server.Settings
	if settings == nil || !settings.IsReachable || !settings.IsUsable || settings.ForceDisabled || settings.IsSwarmWorker {
		return false
	}
	if !server.CanHostResources() {
		return false
	}
	allowed, err := auth.Allows(r.Context(), models.CurrentUser(r.Context()), policies.PlaceResource(server))

	return err == nil && allowed
}

func u12AvailableNetworks(r *web.Request, page *u12Page, primaryNetwork *models.StandaloneDocker, additional []u12ServerCard) ([]u12AvailableNetwork, error) {
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", page.TeamID).
		With("settings", "standalone_dockers").
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the servers of team %d: %w", page.TeamID, err)
	}
	attachedServers := map[int64]bool{}
	attachedNetworks := map[int64]bool{}
	if primaryNetwork != nil {
		attachedServers[primaryNetwork.ServerID] = true
		attachedNetworks[primaryNetwork.ID] = true
	}
	for _, card := range additional {
		attachedServers[card.ServerID] = true
		attachedNetworks[card.NetworkID] = true
	}

	available := []u12AvailableNetwork{}
	for index := range servers {
		server := &servers[index]
		if attachedServers[server.ID] || !u12UsableServer(r, server) {
			continue
		}
		for _, network := range server.StandaloneDockers {
			if attachedNetworks[network.ID] {
				continue
			}
			available = append(available, u12AvailableNetwork{
				NetworkID: network.ID, NetworkUUID: network.UUID, Name: network.Name, Network: network.Network,
				ServerID: server.ID, ServerName: server.Name,
			})
		}
	}

	return available, nil
}

func u12ServersHref(page *u12Page) string { return u12Base(page) + "/servers" }

// u12TeamDestination finds a standalone destination of a server of the team.
func u12TeamDestination(r *web.Request, teamID int64, uuid string) (*models.StandaloneDocker, *models.Server, error) {
	destination, err := model.Query[models.StandaloneDocker]().WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load destination %q: %w", uuid, err)
	}
	server, err := model.Query[models.Server]().With("settings").WhereEq("team_id", teamID).WhereEq("id", destination.ServerID).First(r)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}

	return &destination, &server, nil
}

// U12ServersAdd answers the add server button.
func U12ServersAdd(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	var form struct {
		Destination string `json:"destination_uuid"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	destination, server, err := u12TeamDestination(r, page.TeamID, form.Destination)
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.Abort(404)
	}
	if !u12UsableServer(r, server) {
		u12Toast(r, "error", fmt.Sprintf("The server %s cannot take a deployment right now. Check the connection on the server page and try again.", server.Name))

		return web.Redirect(u12ServersHref(page))
	}
	primary, _, err := u12ServerOf(r.Context(), page.Resource)
	if err != nil {
		return web.Fail(err)
	}
	reason, err := u12AdditionalUnavailable(r.Context(), page.Resource, server, primary)
	if err != nil {
		return web.Fail(err)
	}
	if reason != "" {
		u12Toast(r, "error", reason)

		return web.Redirect(u12ServersHref(page))
	}
	if primary != nil && primary.ID == server.ID {
		return web.Invalid("destination_uuid", "A destination on the primary server is already attached.")
	}
	attached, err := db.Table("additional_destinations").
		WhereEq("application_id", page.Resource.ID).
		WhereEq("server_id", server.ID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check the servers of application %s: %w", page.Resource.UUID, err))
	}
	if attached {
		return web.Invalid("destination_uuid", "A destination on this server is already attached.")
	}
	now := date.Now(r.Context())
	if err := db.Table("additional_destinations").Insert(r.Context(), db.Values{
		"application_id":       page.Resource.ID,
		"standalone_docker_id": destination.ID,
		"server_id":            server.ID,
		"created_at":           now,
		"updated_at":           now,
	}); err != nil {
		return web.Fail(fmt.Errorf("attach destination %s to application %s: %w", destination.UUID, page.Resource.UUID, err))
	}
	u12Audit(r, page, "ui.application.destination_added", map[string]any{"destination_uuid": destination.UUID, "server_uuid": server.UUID})
	u12Toast(r, "success", "Server added.")

	return web.Redirect(u12ServersHref(page))
}

type u12ServerForm struct {
	NetworkID int64  `json:"network_id"`
	ServerID  int64  `json:"server_id"`
	Password  string `json:"password"`
}

// U12ServersPromote answers Make primary: the additional destination becomes
// the main one and the old main one becomes an additional destination.
func U12ServersPromote(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	var form u12ServerForm
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	server, err := model.Query[models.Server]().With("settings").WhereEq("team_id", page.TeamID).WhereEq("id", form.ServerID).First(r)
	if db.IsNotFound(err) {
		return web.Abort(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load server %d: %w", form.ServerID, err))
	}
	if !u12UsableServer(r, &server) {
		u12Toast(r, "error", fmt.Sprintf("The server %s cannot take a deployment right now. Check the connection on the server page and try again.", server.Name))

		return web.Redirect(u12ServersHref(page))
	}
	attached, err := db.Table("additional_destinations").
		WhereEq("application_id", page.Resource.ID).
		WhereEq("standalone_docker_id", form.NetworkID).
		WhereEq("server_id", server.ID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check the destination of application %s: %w", page.Resource.UUID, err))
	}
	if !attached {
		return web.Abort(404)
	}
	oldServer, oldDocker, err := u12ServerOf(r.Context(), page.Resource)
	if err != nil {
		return web.Fail(err)
	}
	if oldServer == nil || oldDocker == nil {
		return web.Invalid("network_id", "The application has no main destination to swap with.")
	}

	if err := db.Transaction(r.Context(), func(ctx context.Context) error {
		now := date.Now(ctx)
		if _, err := db.Table("applications").WhereEq("id", page.Resource.ID).Update(ctx, db.Values{
			"destination_id":   form.NetworkID,
			"destination_type": models.StandaloneDockerMorphName,
			"updated_at":       now,
		}); err != nil {
			return fmt.Errorf("set the main destination: %w", err)
		}
		if _, err := db.Table("additional_destinations").
			WhereEq("application_id", page.Resource.ID).
			WhereEq("standalone_docker_id", form.NetworkID).
			WhereEq("server_id", server.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("detach the promoted destination: %w", err)
		}
		if err := db.Table("additional_destinations").Insert(ctx, db.Values{
			"application_id":       page.Resource.ID,
			"standalone_docker_id": oldDocker.ID,
			"server_id":            oldServer.ID,
			"created_at":           now,
			"updated_at":           now,
		}); err != nil {
			return fmt.Errorf("attach the old main destination: %w", err)
		}

		return nil
	}); err != nil {
		return web.Fail(fmt.Errorf("promote the destination of application %s: %w", page.Resource.UUID, err))
	}
	u12Audit(r, page, "ui.application.destination_promoted", map[string]any{"server_uuid": server.UUID})
	u12Toast(r, "success", server.Name+" is now the primary server.")

	return web.Redirect(u12ServersHref(page))
}

// U12ServersRemove answers Remove: it detaches the destination. The containers
// on that server are not stopped by this screen.
func U12ServersRemove(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	var form u12ServerForm
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if !u12PasswordConfirmed(r, form.Password) {
		return web.Invalid("password", "The provided password is incorrect.")
	}
	_, oldDocker, err := u12ServerOf(r.Context(), page.Resource)
	if err != nil {
		return web.Fail(err)
	}
	if oldDocker != nil && oldDocker.ID == form.NetworkID && oldDocker.ServerID == form.ServerID {
		var invalid validation.Errors
		invalid.Add("network_id", "You are trying to remove the main server.")

		return web.InvalidErrors(invalid)
	}
	removed, err := db.Table("additional_destinations").
		WhereEq("application_id", page.Resource.ID).
		WhereEq("standalone_docker_id", form.NetworkID).
		WhereEq("server_id", form.ServerID).
		Delete(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("detach the destination of application %s: %w", page.Resource.UUID, err))
	}
	if removed == 0 {
		return web.Abort(404)
	}
	u12Audit(r, page, "ui.application.destination_removed", map[string]any{"server_id": form.ServerID})
	u12Toast(r, "success", strings.TrimSpace("Server removed."))

	return web.Redirect(u12ServersHref(page))
}
