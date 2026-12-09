package servers

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/ssh"
	"app/models"
)

// a04ReadDockerConfig is DockerRegistryLogins::READ_CONFIG.
const a04ReadDockerConfig = `cat "$HOME/.docker/config.json" 2>/dev/null || true`

// a04RegistryUser is one resource that pulls from or pushes to a registry.
type a04RegistryUser struct {
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	Link     *string `json:"link"`
	Registry string  `json:"registry,omitempty"`
}

// a04RegistryRow is one registry of the list endpoint.
type a04RegistryRow struct {
	Registry string            `json:"registry"`
	LoggedIn bool              `json:"logged_in"`
	Source   *string           `json:"source"`
	Username *string           `json:"username"`
	UsedBy   []a04RegistryUser `json:"used_by"`
}

// a04RegistryLogins reads the Docker logins of a server over SSH. A test can
// replace it, as the A-13 network list does.
var a04RegistryLogins = func(ctx context.Context, server *models.Server) (map[string]docker.RegistryLogin, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return nil, err
	}
	result, err := ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, []string{a04ReadDockerConfig}, ssh.RunOptions{})
	if err != nil {
		return nil, err
	}
	output := result.Stdout

	return docker.ParseRegistryConfig(&output), nil
}

// RegistryIndex answers GET /api/v1/servers/{uuid}/registries.
func RegistryIndex(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a04RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}

	var errorMessage any
	loggedIn := map[string]docker.RegistryLogin{}
	if !server.IsFunctional() {
		errorMessage = "The server is not reachable. Validate the server to read its registry logins."
	} else {
		logins, err := a04RegistryLogins(r.Context(), server)
		if err != nil {
			errorMessage = "Could not read the Docker configuration on this server."
		} else {
			loggedIn = logins
		}
	}

	rows, err := a04RegistryRows(r.Context(), server, loggedIn)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"registries": rows,
		"error":      errorMessage,
	})
}

// LoginRegistry answers POST /api/v1/servers/{uuid}/registries.
func LoginRegistry(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	allowed := []string{"registry", "username", "password"}

	errors := a03Errors{}
	registry := ""
	if raw, present := input["registry"]; !present || raw == nil {
		errors.add("registry", "This field is required.")
	} else if text, isString := raw.(string); !isString {
		errors.add("registry", "The registry field must be a string.")
	} else {
		registry = docker.NormalizeRegistry(text)
		input["registry"] = registry
		if registry == "" {
			errors.add("registry", "This field is required.")
		} else {
			a04MaxRule(errors, "registry", registry, 255)
			if !a04RegistryPattern.MatchString(registry) {
				errors.add("registry", "Enter a registry host, for example ghcr.io or registry.example.com:5000.")
			}
		}
	}

	username := ""
	if raw, present := input["username"]; !present || raw == nil {
		errors.add("username", "This field is required.")
	} else if text, isString := raw.(string); !isString {
		errors.add("username", "The username field must be a string.")
	} else if text == "" {
		errors.add("username", "This field is required.")
	} else {
		username = text
		a04MaxRule(errors, "username", username, 255)
		if strings.ContainsAny(username, " \t\r\n\v\f") {
			errors.add("username", "The username must not contain spaces.")
		}
	}

	password := ""
	if raw, present := input["password"]; !present || raw == nil {
		errors.add("password", "This field is required.")
	} else if text, isString := raw.(string); !isString {
		errors.add("password", "The password field must be a string.")
	} else if text == "" {
		errors.add("password", "This field is required.")
	} else {
		password = text
		a04MaxRule(errors, "password", password, 20000)
	}
	a03RejectUnknownFields(errors, input, allowed)
	if errors.any() {
		return errors.response()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	if !server.IsFunctional() {
		return a04ServerNotReachable()
	}

	command := docker.RegistryLoginCommand(registry, username, password)
	if err := a04RunRegistryCommand(r.Context(), server, command); err != nil {
		a04AuditRegistry(r, server, "login", registry, false)

		return web.JSON(map[string]any{"message": "Login failed: " + a04RedactRegistryError(err.Error(), password)}).WithStatus(400)
	}
	a04AuditRegistry(r, server, "login", registry, true)

	return web.JSON(map[string]any{"message": "Logged in to " + registry + "."})
}

// CheckRegistry answers POST /api/v1/servers/{uuid}/registries/{registry}/check.
func CheckRegistry(r *web.Request) *web.Response {
	registry, failure := a04RegistryFromPath(r)
	if failure != nil {
		return failure
	}

	return a04RunOnRegistry(r, registry, "", "Login check failed", func(server *models.Server) (string, error) {
		if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryCheckLoginCommand(registry)); err != nil {
			return "", err
		}

		return "The login for " + registry + " works.", nil
	})
}

// LogoutRegistry answers DELETE /api/v1/servers/{uuid}/registries/{registry}.
func LogoutRegistry(r *web.Request) *web.Response {
	registry, failure := a04RegistryFromPath(r)
	if failure != nil {
		return failure
	}

	return a04RunOnRegistry(r, registry, "logout", "Logout failed", func(server *models.Server) (string, error) {
		if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryLogoutCommand(registry)); err != nil {
			return "", err
		}

		return "Logged out from " + registry + ".", nil
	})
}

// a04RegistryFromPath normalizes and validates the registry path segment.
func a04RegistryFromPath(r *web.Request) (string, *web.Response) {
	registry := docker.NormalizeRegistry(r.PathValue("registry"))
	if len(registry) > 255 || !a04RegistryPattern.MatchString(registry) {
		return "", a03Errors{"registry": {"Enter a registry host, for example ghcr.io or registry.example.com:5000."}}.response()
	}

	return registry, nil
}

// a04RunOnRegistry is the shared path of the check and logout endpoints.
func a04RunOnRegistry(r *web.Request, registry, auditAction, failure string, operation func(*models.Server) (string, error)) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	if !server.IsFunctional() {
		return a04ServerNotReachable()
	}

	message, err := operation(server)
	if err != nil {
		if auditAction != "" {
			a04AuditRegistry(r, server, auditAction, registry, false)
		}

		return web.JSON(map[string]any{"message": failure + ": " + err.Error()}).WithStatus(400)
	}
	if auditAction != "" {
		a04AuditRegistry(r, server, auditAction, registry, true)
	}

	return web.JSON(map[string]any{"message": message})
}

// a04ServerNotReachable is the body the registry endpoints send for an
// unreachable server.
func a04ServerNotReachable() *web.Response {
	return web.JSON(map[string]any{"message": "The server is not reachable. Validate the server first."}).WithStatus(400)
}

// a04RunRegistryCommand runs one docker command on the server.
func a04RunRegistryCommand(ctx context.Context, server *models.Server, command string) error {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return err
	}
	_, err = ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, []string{command}, ssh.RunOptions{})

	return err
}

// a04RedactRegistryError hides the registry password, and its base64 form,
// from an SSH error, as DockerRegistryLogins::run does.
func a04RedactRegistryError(message, password string) string {
	if password == "" {
		return message
	}
	message = strings.ReplaceAll(message, base64.StdEncoding.EncodeToString([]byte(password)), "***")

	return strings.ReplaceAll(message, password, "***")
}

// a04AuditRegistry records a registry login, check, or logout.
func a04AuditRegistry(r *web.Request, server *models.Server, action, registry string, succeeded bool) {
	level := "info"
	outcome := "success"
	if !succeeded {
		level = "warning"
		outcome = "failed"
	}
	if index := strings.Index(registry, "@"); index >= 0 {
		registry = registry[index+1:]
	}
	audit.LogRequest(r, "api.server.registry_"+action, map[string]any{
		"server_uuid": server.UUID,
		"server_name": server.Name,
		"team_id":     server.TeamID,
		"registry":    registry,
		"outcome":     outcome,
	}, level)
}

// a04RegistryRows combines the saved logins with the registries the resources
// of the server use, one row per registry, sorted by registry.
func a04RegistryRows(ctx context.Context, server *models.Server, loggedIn map[string]docker.RegistryLogin) ([]a04RegistryRow, error) {
	users, err := a04RegistryUsers(ctx, server)
	if err != nil {
		return nil, err
	}

	grouped := map[string][]a04RegistryUser{}
	keys := map[string]bool{}
	for registry := range loggedIn {
		keys[registry] = true
	}
	for _, user := range users {
		grouped[user.Registry] = append(grouped[user.Registry], user)
		keys[user.Registry] = true
	}

	registries := make([]string, 0, len(keys))
	for registry := range keys {
		registries = append(registries, registry)
	}
	sort.Strings(registries)

	rows := make([]a04RegistryRow, 0, len(registries))
	for _, registry := range registries {
		row := a04RegistryRow{Registry: registry, UsedBy: make([]a04RegistryUser, 0, len(grouped[registry]))}
		if login, exists := loggedIn[registry]; exists {
			row.LoggedIn = true
			source := login.Source
			row.Source = &source
			row.Username = login.Username
		}
		for _, user := range grouped[registry] {
			row.UsedBy = append(row.UsedBy, a04RegistryUser{Type: user.Type, Name: user.Name, Link: user.Link})
		}
		rows = append(rows, row)
	}

	return rows, nil
}

// a04RegistryUsers lists every resource of the server that pulls or pushes an
// image, as DockerRegistryLogins::usersOf does.
func a04RegistryUsers(ctx context.Context, server *models.Server) ([]a04RegistryUser, error) {
	standalone, swarm, err := a03DockerIDs(ctx, server)
	if err != nil {
		return nil, err
	}

	users := make([]a04RegistryUser, 0, 8)

	type applicationRow struct {
		ID              int64      `db:"id"`
		UUID            string     `db:"uuid"`
		Name            string     `db:"name"`
		Image           *string    `db:"docker_registry_image_name"`
		EnvironmentID   int64      `db:"environment_id"`
		DestinationType *string    `db:"destination_type"`
		DestinationID   *int64     `db:"destination_id"`
		DeletedAt       *time.Time `db:"deleted_at"`
	}

	primary := func(query *db.Query) *db.Query {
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

	applications, err := primary(db.Table("applications")).Get[applicationRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of server %d: %w", server.ID, err)
	}
	additionalIDs, err := db.Table("additional_destinations").WhereEq("server_id", server.ID).Pluck[int64](ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("list the additional destinations of server %d: %w", server.ID, err)
	}
	if len(additionalIDs) > 0 {
		extra, err := db.Table("applications").WhereIn("id", additionalIDs).Get[applicationRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the additional applications of server %d: %w", server.ID, err)
		}
		applications = append(applications, extra...)
	}
	for _, application := range applications {
		if application.DeletedAt != nil || application.Image == nil || *application.Image == "" {
			continue
		}
		link, err := a04ResourceLink(ctx, application.EnvironmentID, "application", application.UUID)
		if err != nil {
			return nil, err
		}
		users = append(users, a04RegistryUser{
			Type:     "Application",
			Name:     application.Name,
			Link:     link,
			Registry: docker.RegistryFromImage(*application.Image),
		})
	}

	type databaseRow struct {
		ID            int64      `db:"id"`
		UUID          string     `db:"uuid"`
		Name          string     `db:"name"`
		Image         *string    `db:"image"`
		EnvironmentID int64      `db:"environment_id"`
		DeletedAt     *time.Time `db:"deleted_at"`
	}
	tables := []string{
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
		rows, err := primary(db.Table(table)).Get[databaseRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s of server %d: %w", table, server.ID, err)
		}
		for _, row := range rows {
			if row.DeletedAt != nil || row.Image == nil || *row.Image == "" {
				continue
			}
			if table == "standalone_postgresqls" && row.ID == 0 {
				continue
			}
			link, err := a04ResourceLink(ctx, row.EnvironmentID, "database", row.UUID)
			if err != nil {
				return nil, err
			}
			users = append(users, a04RegistryUser{
				Type:     "Database",
				Name:     row.Name,
				Link:     link,
				Registry: docker.RegistryFromImage(*row.Image),
			})
		}
	}

	type serviceRow struct {
		ID            int64      `db:"id"`
		UUID          string     `db:"uuid"`
		Name          string     `db:"name"`
		EnvironmentID int64      `db:"environment_id"`
		DeletedAt     *time.Time `db:"deleted_at"`
	}
	services, err := db.Table("services").
		WhereEq("server_id", server.ID).
		WhereNull("deleted_at").
		Get[serviceRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of server %d: %w", server.ID, err)
	}
	seen := map[string]bool{}
	for _, service := range services {
		if service.DeletedAt != nil {
			continue
		}
		link, err := a04ResourceLink(ctx, service.EnvironmentID, "service", service.UUID)
		if err != nil {
			return nil, err
		}
		containers := []struct {
			table string
		}{
			{"service_applications"},
			{"service_databases"},
		}
		for _, container := range containers {
			type serviceContainerRow struct {
				Image     *string    `db:"image"`
				DeletedAt *time.Time `db:"deleted_at"`
			}
			rows, err := db.Table(container.table).
				WhereEq("service_id", service.ID).
				WhereNull("deleted_at").
				Get[serviceContainerRow](ctx)
			if err != nil {
				return nil, fmt.Errorf("list %s of service %d: %w", container.table, service.ID, err)
			}
			for _, row := range rows {
				if row.DeletedAt != nil || row.Image == nil || *row.Image == "" {
					continue
				}
				registry := docker.RegistryFromImage(*row.Image)
				key := registry + "|" + a04LinkString(link) + "|" + service.Name
				if seen[key] {
					continue
				}
				seen[key] = true
				users = append(users, a04RegistryUser{
					Type:     "Service",
					Name:     service.Name,
					Link:     link,
					Registry: registry,
				})
			}
		}
	}

	return users, nil
}

// a04ResourceLink is the href the resource list of the PHP models returns.
func a04ResourceLink(ctx context.Context, environmentID int64, kind, uuid string) (*string, error) {
	environment, err := db.Table("environments").WhereEq("id", environmentID).First[struct {
		UUID      string `db:"uuid"`
		ProjectID int64  `db:"project_id"`
	}](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load environment %d: %w", environmentID, err)
	}
	project, err := db.Table("projects").WhereEq("id", environment.ProjectID).First[struct {
		UUID string `db:"uuid"`
	}](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
	}

	base := strings.TrimRight(os.Getenv("APP_URL"), "/")
	if base == "" {
		base = "http://localhost"
	}
	link := base + "/project/" + project.UUID + "/environment/" + environment.UUID + "/" + kind + "/" + uuid

	return &link, nil
}

// a04LinkString dereferences a nullable link for the uniqueness key.
func a04LinkString(link *string) string {
	if link == nil {
		return ""
	}

	return *link
}

// a04RegistryPattern is DockerRegistryLogins::REGISTRY_PATTERN.
var a04RegistryPattern = regexp.MustCompile(docker.RegistryPattern)
