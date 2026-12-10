package databases

// U-06: the general screen of a standalone database. It shows the identity,
// the credentials of the engine, the public access, the container options, and
// the initialization scripts of a PostgreSQL database.

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// U06Project is the project identity of the page breadcrumb.
type U06Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U06Environment is the environment identity of the page breadcrumb.
type U06Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U06DatabaseSummary is the heading of the page.
type U06DatabaseSummary struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	TypeLabel   string `json:"typeLabel"`
	Status      string `json:"status"`
	StatusType  string `json:"statusType"`
	ServerName  string `json:"serverName"`
	IsExited    bool   `json:"isExited"`
	CanStart    bool   `json:"canStart"`
	Description string `json:"description"`
}

// U06PageProps is the page of one database.
type U06PageProps struct {
	Project        U06Project         `json:"project"`
	Environment    U06Environment     `json:"environment"`
	Database       U06DatabaseSummary `json:"database"`
	Details        []U06Field         `json:"details"`
	Credentials    []U06Field         `json:"credentials"`
	Initialization []U06Field         `json:"initialization"`
	Configuration  *U06Field          `json:"configuration"`
	InitScripts    []u06InitScript    `json:"initScripts"`
	HasInitScripts bool               `json:"hasInitScripts"`
	Access         U06Access          `json:"access"`
	Container      U06Container       `json:"container"`
	CanUpdate      bool               `json:"canUpdate"`
	CanDeploy      bool               `json:"canDeploy"`
}

// U06Show answers GET of the database page, the screen of
// App\Livewire\Project\Database\Configuration and the per-engine General
// components.
func U06Show(r *web.Request) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}

	if err := auth.Authorize(r.Context(), policies.ViewDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}
	project, environment, failure := u06RouteRecords(r)
	if failure != nil {
		return failure
	}

	canUpdate, err := u06CanUpdate(r, database)
	if err != nil {
		return web.Fail(err)
	}
	canDeploy, err := u06CanDeploy(r, database)
	if err != nil {
		return web.Fail(err)
	}
	server, err := u06Server(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}
	internalURL, publicURL, err := u06URLs(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}

	serverName := ""
	if server != nil {
		serverName = server.Name
	}

	credentials := database.credentials
	if !canUpdate {
		credentials = u06HideCredentials(credentials)
	}
	configuration := u06ConfigurationField(database, canUpdate)
	description := u06StringValue(database.Description)
	details := []U06Field{
		{Name: "name", Label: "Name", Type: "text", Value: database.Name, Required: true},
		{Name: "description", Label: "Description", Type: "text", Value: description},
		{Name: "image", Label: "Image", Type: "text", Value: database.Image, Required: true, Hint: "Use a published " + database.Label + " image from Docker Hub."},
	}

	props := U06PageProps{
		Project:     U06Project{UUID: project.UUID, Name: project.Name},
		Environment: U06Environment{UUID: environment.UUID, Name: environment.Name},
		Database: U06DatabaseSummary{
			UUID:        database.UUID,
			Name:        database.Name,
			Type:        database.Type,
			TypeLabel:   database.Label,
			Status:      u06StatusWithHealth(database.Status),
			StatusType:  u06StatusType(database.Status),
			ServerName:  serverName,
			IsExited:    strings.HasPrefix(database.Status, "exited"),
			CanStart:    strings.Contains(database.Status, "exited") || strings.Contains(database.Status, "stopped"),
			Description: description,
		},
		Details:        details,
		Credentials:    credentials,
		Initialization: database.initialization,
		Configuration:  configuration,
		InitScripts:    database.InitScripts,
		HasInitScripts: database.Type == "standalone-postgresql",
		Access: U06Access{
			HasAccess:         database.Type != "standalone-sqlite",
			IsPublic:          database.IsPublic,
			PublicPort:        u06Int32Value(database.PublicPort),
			PublicPortTimeout: u06Int32Value(database.PublicPortTimeout),
			PortsMappings:     u06StringValue(database.PortsMappings),
			InternalURL:       internalURL,
			PublicURL:         publicURL,
			SSLEnabled:        database.EnableSSL,
			SSLMode:           database.SSLMode,
		},
		Container: U06Container{
			CustomDockerRunOptions: u06StringValue(database.CustomDockerRunOptions),
			IsLogDrainEnabled:      database.IsLogDrainEnabled,
		},
		CanUpdate: canUpdate,
		CanDeploy: canDeploy,
	}
	if !canUpdate {
		props.Container.CustomDockerRunOptions = ""
	}

	return inertia.Render("Project/Database/Show", inertia.Props{
		"project":        props.Project,
		"environment":    props.Environment,
		"database":       props.Database,
		"details":        props.Details,
		"credentials":    props.Credentials,
		"initialization": props.Initialization,
		"configuration":  props.Configuration,
		"initScripts":    props.InitScripts,
		"hasInitScripts": props.HasInitScripts,
		"access":         props.Access,
		"container":      props.Container,
		"canUpdate":      props.CanUpdate,
		"canDeploy":      props.CanDeploy,
	})
}

// u06RouteRecords loads the project and environment of the route for the
// breadcrumb.
func u06RouteRecords(r *web.Request) (*models.Project, *models.Environment, *web.Response) {
	project, err := model.Query[models.Project]().WhereEq("uuid", r.PathValue("project_uuid")).First(r)
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}
	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	return &project, &environment, nil
}

// u06HideCredentials blanks the secret fields for a member who may not update
// the database, as the PHP components do.
func u06HideCredentials(fields []U06Field) []U06Field {
	hidden := make([]U06Field, 0, len(fields))
	for _, field := range fields {
		if field.Type == "password" {
			field.Value = ""
			field.Placeholder = "Hidden (only admins can view)"
			field.ReadOnly = true
		}
		hidden = append(hidden, field)
	}

	return hidden
}

// u06ConfigurationField is the engine configuration textarea, when the engine
// has one.
func u06ConfigurationField(database *u06Database, canUpdate bool) *U06Field {
	if database.ConfColumn == "" {
		return nil
	}
	field := &U06Field{
		Name:        database.ConfColumn,
		Label:       database.ConfLabel,
		Type:        "textarea",
		Value:       u06StringValue(database.Conf),
		Placeholder: "# max_connections = 200",
	}
	if !canUpdate {
		field.Value = ""
		field.Placeholder = "Hidden (only admins can view)"
		field.ReadOnly = true
	}

	return field
}

// u06StatusWithHealth appends the health part of a container status.
func u06StatusWithHealth(status string) string {
	if strings.Contains(status, ":") {
		return status
	}
	if status == "" {
		return "exited:unhealthy"
	}
	if strings.HasPrefix(status, "running") {
		return status + ":unhealthy"
	}

	return status
}

// u06StatusType maps a status to the badge type of the page.
func u06StatusType(status string) string {
	switch {
	case strings.Contains(status, "running"):
		return "success"
	case strings.Contains(status, "starting"), strings.Contains(status, "restarting"), strings.Contains(status, "degraded"):
		return "warning"
	case strings.Contains(status, "exited"), strings.Contains(status, "stopped"), strings.Contains(status, "failed"):
		return "error"
	}

	return "default"
}

// u06RedirectToDatabase answers the page of the database of the route.
func u06RedirectToDatabase(r *web.Request) *web.Response {
	return web.Redirect("/project/" + r.PathValue("project_uuid") + "/environment/" + r.PathValue("environment_uuid") + "/database/" + r.PathValue("database_uuid"))
}

// u06NotFound is the 404 of a database that does not belong to the team.
func u06NotFound() *web.Response {
	return web.Abort(http.StatusNotFound)
}
