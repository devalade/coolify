// Package destinations serves the Docker network destinations of the REST API,
// as App\Http\Controllers\Api\DestinationsController does. A destination
// belongs to a server of the token team through its parent server.
package destinations

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/middleware"
	"app/models"
)

var a13NetworkPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// a13ReservedNetworks are Docker's built-in networks, which a destination must
// not use.
var a13ReservedNetworks = []string{"bridge", "host", "none"}

// Index answers GET /api/v1/destinations with the standalone destinations
// followed by the swarm destinations of the token team.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	standalone, err := model.Query[models.StandaloneDocker]().
		With("server").
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the destinations of team %d: %w", teamID, err))
	}
	swarm, err := model.Query[models.SwarmDocker]().
		With("server").
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the swarm destinations of team %d: %w", teamID, err))
	}

	rows := make([]map[string]any, 0, len(standalone)+len(swarm))
	for index := range standalone {
		rows = append(rows, a13StandaloneBody(&standalone[index]))
	}
	for index := range swarm {
		rows = append(rows, a13SwarmBody(&swarm[index]))
	}

	return web.JSON(rows)
}

// ServerIndex answers GET /api/v1/servers/{server_uuid}/destinations with the
// destinations attached to one server of the token team.
func ServerIndex(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("server_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return a13Message(http.StatusNotFound, "No query results for model [App\\Models\\Server].")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load server %q: %w", r.PathValue("server_uuid"), err))
	}

	standalone, err := model.Query[models.StandaloneDocker]().
		With("server").
		WhereEq("server_id", server.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the destinations of server %d: %w", server.ID, err))
	}
	swarm, err := model.Query[models.SwarmDocker]().
		With("server").
		WhereEq("server_id", server.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the swarm destinations of server %d: %w", server.ID, err))
	}

	rows := make([]map[string]any, 0, len(standalone)+len(swarm))
	for index := range standalone {
		rows = append(rows, a13StandaloneBody(&standalone[index]))
	}
	for index := range swarm {
		rows = append(rows, a13SwarmBody(&swarm[index]))
	}

	return web.JSON(rows)
}

// Show answers GET /api/v1/destinations/{uuid} with one destination of the
// token team. PHP looks it up as a standalone destination first, then as a
// swarm one, so a missing row reports the SwarmDocker model.
func Show(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	destination, failure := a13Find(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	return web.JSON(destination.body())
}

// Create answers POST /api/v1/servers/{server_uuid}/destinations with the new
// destination of the server.
func Create(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	input, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("server_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return a13Message(http.StatusNotFound, "No query results for model [App\\Models\\Server].")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load server %q: %w", r.PathValue("server_uuid"), err))
	}
	if err := model.Load(r, &server, "settings"); err != nil {
		return web.Fail(fmt.Errorf("load the settings of server %d: %w", server.ID, err))
	}

	name, network, requested, failure := a13DestinationFields(input)
	if failure != nil {
		return failure
	}

	if a13Contains(a13ReservedNetworks, strings.ToLower(network)) {
		return apiresponse.A19ValidationFailed(map[string][]string{
			"network": {"The network name is reserved by Docker. Use a different name."},
		})
	}

	expected := "standalone"
	if server.IsSwarm() {
		expected = "swarm"
	}
	destinationType := expected
	if requested != nil {
		destinationType = *requested
	}
	if destinationType != expected {
		return a13Message(http.StatusUnprocessableEntity, "Destination type must be "+expected+" for this server.")
	}

	if name == "" {
		name = server.Name + "-" + network
	}

	admin, err := a13IsAdminOfCurrentTeam(r)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return apiresponse.A19Forbidden("")
	}

	duplicate, err := a13NetworkExists(r, server.ID, network, destinationType)
	if err != nil {
		return web.Fail(err)
	}
	if duplicate {
		return a13Message(http.StatusConflict, "A destination with this network already exists on the server.")
	}

	// Creating a standalone destination connects the proxy to the network, so
	// it must not be a network that already exists on the server.
	if destinationType == "standalone" {
		if failure := a13ExistingNetwork(r, &server, network); failure != nil {
			return failure
		}

		destination := models.StandaloneDocker{Name: name, Network: network, ServerID: server.ID}
		if err := model.Create(r, &destination); err != nil {
			return web.Fail(fmt.Errorf("create the destination %q: %w", network, err))
		}
		if err := model.Load(r, &destination, "server"); err != nil {
			return web.Fail(fmt.Errorf("load the server of destination %d: %w", destination.ID, err))
		}

		audit.LogRequest(r, "api.destination.created", a13AuditAttrs(teamID, destination.UUID, destination.Name, "standalone", server.UUID), "info")

		return web.JSON(a13StandaloneBody(&destination)).WithStatus(http.StatusCreated)
	}

	destination := models.SwarmDocker{Name: name, Network: network, ServerID: server.ID}
	if err := model.Create(r, &destination); err != nil {
		return web.Fail(fmt.Errorf("create the swarm destination %q: %w", network, err))
	}
	if err := model.Load(r, &destination, "server"); err != nil {
		return web.Fail(fmt.Errorf("load the server of destination %d: %w", destination.ID, err))
	}

	audit.LogRequest(r, "api.destination.created", a13AuditAttrs(teamID, destination.UUID, destination.Name, "swarm", server.UUID), "info")

	return web.JSON(a13SwarmBody(&destination)).WithStatus(http.StatusCreated)
}

// Update answers PATCH /api/v1/destinations/{uuid} with the renamed
// destination. The network cannot be changed through the API.
func Update(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	input, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}

	errors := map[string][]string{}
	name, present := input["name"]
	if !present || name == nil {
		errors["name"] = []string{"This field is required."}
	} else if text, ok := name.(string); !ok {
		errors["name"] = []string{"The name field must be a string."}
	} else if utf8.RuneCountInString(text) > 255 {
		errors["name"] = []string{"The name field must not be greater than 255 characters."}
	}
	for key := range input {
		if key != "name" {
			errors[key] = append(errors[key], "This field is not allowed.")
		}
	}
	if len(errors) > 0 {
		return apiresponse.A19ValidationFailed(errors)
	}

	destination, failure := a13Find(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	allowed, err := a13CanChange(r, destination.serverID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return apiresponse.A19Forbidden("")
	}

	destination.name = input["name"].(string)
	if err := destination.saveName(r); err != nil {
		return web.Fail(fmt.Errorf("update destination %q: %w", destination.uuid, err))
	}

	audit.LogRequest(r, "api.destination.updated", map[string]any{
		"team_id":          teamID,
		"destination_uuid": destination.uuid,
		"destination_name": destination.name,
		"destination_type": destination.kind,
		"server_uuid":      a13StringValue(destination.serverUUID),
		"changed_fields":   []string{"name"},
	}, "info")

	return web.JSON(destination.body())
}

// Destroy answers DELETE /api/v1/destinations/{uuid} with the deletion
// message, after it refuses a destination that still has resources.
func Destroy(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	destination, failure := a13Find(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	allowed, err := a13CanChange(r, destination.serverID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return apiresponse.A19Forbidden("")
	}

	attached, err := a13Attached(r, destination)
	if err != nil {
		return web.Fail(err)
	}
	if attached {
		return a13Message(http.StatusConflict, "Destination has attached resources, detach first.")
	}

	if err := destination.delete(r); err != nil {
		return web.Fail(fmt.Errorf("delete destination %q: %w", destination.uuid, err))
	}

	audit.LogRequest(r, "api.destination.deleted", a13AuditAttrs(teamID, destination.uuid, destination.name, destination.kind, a13StringValue(destination.serverUUID)), "info")

	return web.JSON(map[string]any{"message": "Deleted."})
}

// a13DestinationFields validates the create body and returns the name, the
// network, and the requested type.
func a13DestinationFields(input map[string]any) (string, string, *string, *web.Response) {
	errors := map[string][]string{}

	name := ""
	if value, present := input["name"]; present && value != nil {
		text, ok := value.(string)
		if !ok {
			errors["name"] = []string{"The name field must be a string."}
		} else if utf8.RuneCountInString(text) > 255 {
			errors["name"] = []string{"The name field must not be greater than 255 characters."}
		} else {
			name = text
		}
	}

	network := ""
	if value, present := input["network"]; !present || value == nil {
		errors["network"] = []string{"This field is required."}
	} else if text, ok := value.(string); !ok {
		errors["network"] = []string{"The network field must be a string."}
	} else if utf8.RuneCountInString(text) > 255 {
		errors["network"] = []string{"The network field must not be greater than 255 characters."}
	} else if !a13NetworkPattern.MatchString(text) {
		errors["network"] = []string{"The network field format is invalid."}
	} else {
		network = text
	}

	var requested *string
	if value, present := input["type"]; present && value != nil {
		text, ok := value.(string)
		if !ok || (text != "standalone" && text != "swarm") {
			errors["type"] = []string{"The selected type is invalid."}
		} else {
			requested = &text
		}
	}

	for key := range input {
		switch key {
		case "name", "network", "type":
		default:
			errors[key] = append(errors[key], "This field is not allowed.")
		}
	}

	if len(errors) > 0 {
		return "", "", nil, apiresponse.A19ValidationFailed(errors)
	}

	return name, network, requested, nil
}

// a13ExistingNetwork refuses a standalone network that the server already has.
// A server that is not functional cannot be checked, and answers 400; a server
// that cannot be reached answers 422.
func a13ExistingNetwork(r *web.Request, server *models.Server, network string) *web.Response {
	if !server.IsFunctional() {
		return a13Message(http.StatusBadRequest, "Server is not functional.")
	}

	networks, err := a13ListNetworks(r, server)
	if err != nil {
		return a13Message(http.StatusUnprocessableEntity, "Could not read the Docker networks on the server. Check that the server is reachable and try again.")
	}
	for _, existing := range networks {
		if existing == network {
			return apiresponse.A19ValidationFailed(map[string][]string{
				"network": {"A Docker network with this name already exists on the server. Use a new network name."},
			})
		}
	}

	return nil
}

// a13ListNetworks returns the Docker networks of a functional server. A test
// replaces it, so the handler runs without SSH.
var a13ListNetworks = func(r *web.Request, server *models.Server) ([]string, error) {
	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return nil, err
	}
	result, err := ssh.NewRunner(ssh.DefaultOptions()).Run(r.Context(), target, []string{"docker network ls --format '{{.Name}}'"}, ssh.RunOptions{})
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, 4)
	for _, line := range strings.Split(result.Stdout, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}

	return names, nil
}

// a13NetworkExists reports whether the server already has a destination with
// this network, in the table of the kind that the request creates.
func a13NetworkExists(r *web.Request, serverID int64, network string, kind string) (bool, error) {
	if kind == "swarm" {
		exists, err := model.Query[models.SwarmDocker]().
			WhereEq("server_id", serverID).
			WhereEq("network", network).
			Exists(r)
		if err != nil {
			return false, fmt.Errorf("check the swarm destinations of server %d: %w", serverID, err)
		}

		return exists, nil
	}

	exists, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", serverID).
		WhereEq("network", network).
		Exists(r)
	if err != nil {
		return false, fmt.Errorf("check the destinations of server %d: %w", serverID, err)
	}

	return exists, nil
}

// a13Find loads one destination of the team. The standalone lookup runs first
// and its failure reports the SwarmDocker model, as PHP's firstOrFail fallback
// does.
func a13Find(r *web.Request, teamID int64, uuid string) (*a13Destination, *web.Response) {
	standalone, err := model.Query[models.StandaloneDocker]().
		With("server").
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		WhereEq("uuid", uuid).
		First(r)
	if err == nil {
		found := &a13Destination{kind: "standalone", standalone: &standalone}
		found.resolve()

		return found, nil
	}
	if !db.IsNotFound(err) {
		return nil, web.Fail(fmt.Errorf("load destination %q: %w", uuid, err))
	}

	swarm, swarmErr := model.Query[models.SwarmDocker]().
		With("server").
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(swarmErr) {
		return nil, a13Message(http.StatusNotFound, "No query results for model [App\\Models\\SwarmDocker].")
	}
	if swarmErr != nil {
		return nil, web.Fail(fmt.Errorf("load swarm destination %q: %w", uuid, swarmErr))
	}

	found := &a13Destination{kind: "swarm", swarm: &swarm}
	found.resolve()

	return found, nil
}

// a13Destination is one destination row of either table, so a handler works on
// both through one value.
type a13Destination struct {
	kind       string
	standalone *models.StandaloneDocker
	swarm      *models.SwarmDocker

	serverID   int64
	serverUUID *string
	uuid       string
	name       string
}

func (d *a13Destination) resolve() {
	if d.standalone != nil {
		d.serverID = d.standalone.ServerID
		d.uuid = d.standalone.UUID
		d.name = d.standalone.Name
		if d.standalone.Server != nil {
			uuid := d.standalone.Server.UUID
			d.serverUUID = &uuid
		}

		return
	}
	d.serverID = d.swarm.ServerID
	d.uuid = d.swarm.UUID
	d.name = d.swarm.Name
	if d.swarm.Server != nil {
		uuid := d.swarm.Server.UUID
		d.serverUUID = &uuid
	}
}

func (d *a13Destination) body() map[string]any {
	d.resolve()
	body := map[string]any{
		"uuid":        d.uuid,
		"name":        d.name,
		"type":        d.kind,
		"server_uuid": d.serverUUID,
	}
	if d.standalone != nil {
		body["network"] = d.standalone.Network
		body["created_at"] = d.standalone.CreatedAt
		body["updated_at"] = d.standalone.UpdatedAt

		return body
	}
	body["network"] = d.swarm.Network
	body["created_at"] = d.swarm.CreatedAt
	body["updated_at"] = d.swarm.UpdatedAt

	return body
}

func (d *a13Destination) saveName(r *web.Request) error {
	if d.standalone != nil {
		if err := models.F14Update(r, d.standalone, db.Values{"name": d.name}); err != nil {
			return err
		}
		d.uuid, d.name = d.standalone.UUID, d.standalone.Name

		return nil
	}
	if err := models.F14Update(r, d.swarm, db.Values{"name": d.name}); err != nil {
		return err
	}
	d.uuid, d.name = d.swarm.UUID, d.swarm.Name

	return nil
}

func (d *a13Destination) delete(r *web.Request) error {
	if d.standalone != nil {
		return model.Delete(r, d.standalone)
	}

	return model.Delete(r, d.swarm)
}

// a13Attached reports whether a resource of any kind still runs on the
// destination, as Destination::attachedTo() checks. Every resource names the
// destination in its polymorphic columns.
func a13Attached(r *web.Request, destination *a13Destination) (bool, error) {
	destination.resolve()

	morph := models.StandaloneDockerMorphName
	if destination.kind == "swarm" {
		morph = models.SwarmDockerMorphName
	}

	tables := []string{
		"applications",
		"services",
		"standalone_postgresqls",
		"standalone_redis",
		"standalone_mongodbs",
		"standalone_mysqls",
		"standalone_mariadbs",
		"standalone_keydbs",
		"standalone_dragonflies",
		"standalone_clickhouses",
		"standalone_sqlites",
	}
	for _, table := range tables {
		exists, err := db.Table(table).
			WhereEq("destination_type", morph).
			WhereEq("destination_id", destination.id()).
			Exists(r)
		if err != nil {
			return false, fmt.Errorf("check the resources of destination %s: %w", destination.uuid, err)
		}
		if exists {
			return true, nil
		}
	}

	return false, nil
}

func (d *a13Destination) id() int64 {
	if d.standalone != nil {
		return d.standalone.ID
	}

	return d.swarm.ID
}

// a13CanChange reports whether the user administers the team of the server, as
// the destination policy requires.
func a13CanChange(r *web.Request, serverID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	teamID, err := db.Table("servers").WhereEq("id", serverID).Value[int64](r, "team_id")
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the team of server %d: %w", serverID, err)
	}

	return user.IsAdminOfTeam(r.Context(), teamID)
}

// a13IsAdminOfCurrentTeam reports whether the user administers the team of the
// session, the check that the create policy of a destination makes.
func a13IsAdminOfCurrentTeam(r *web.Request) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil || user.CurrentTeamID == nil {
		return false, nil
	}

	return user.IsAdminOfTeam(r.Context(), *user.CurrentTeamID)
}

func a13StandaloneBody(destination *models.StandaloneDocker) map[string]any {
	var serverUUID *string
	if destination.Server != nil {
		uuid := destination.Server.UUID
		serverUUID = &uuid
	}

	return map[string]any{
		"uuid":        destination.UUID,
		"name":        destination.Name,
		"network":     destination.Network,
		"type":        "standalone",
		"server_uuid": serverUUID,
		"created_at":  destination.CreatedAt,
		"updated_at":  destination.UpdatedAt,
	}
}

func a13SwarmBody(destination *models.SwarmDocker) map[string]any {
	var serverUUID *string
	if destination.Server != nil {
		uuid := destination.Server.UUID
		serverUUID = &uuid
	}

	return map[string]any{
		"uuid":        destination.UUID,
		"name":        destination.Name,
		"network":     destination.Network,
		"type":        "swarm",
		"server_uuid": serverUUID,
		"created_at":  destination.CreatedAt,
		"updated_at":  destination.UpdatedAt,
	}
}

func a13AuditAttrs(teamID int64, uuid string, name string, kind string, serverUUID string) map[string]any {
	return map[string]any{
		"team_id":          teamID,
		"destination_uuid": uuid,
		"destination_name": name,
		"destination_type": kind,
		"server_uuid":      serverUUID,
	}
}

func a13StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func a13Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func a13Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a13InvalidToken answers invalidTokenResponse().
func a13InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}
