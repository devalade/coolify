package databases

// U-11: the runtime screens of a standalone database: logs, terminal and
// metrics. The shared endpoints live in handlers/runtimeui; this file loads
// the database into the subject they work on and renders the three pages inside
// the database frame.

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/handlers/storageui"
	"app/models"
	"app/policies"
)

// U11DatabasePage is the frame of a database runtime screen.
type U11DatabasePage struct {
	Project     storageui.U10Project     `json:"project"`
	Environment storageui.U10Environment `json:"environment"`
	Resource    storageui.U10Resource    `json:"resource"`
	CanUpdate   bool                     `json:"canUpdate"`
	Base        string                   `json:"base"`
}

// U11DatabaseSubject loads the database of the route for the shared runtime
// endpoints.
func U11DatabaseSubject(r *web.Request) (*runtimeui.U11Subject, *web.Response) {
	subject, _, failure := u11DatabaseLoad(r)

	return subject, failure
}

func u11DatabaseLoad(r *web.Request) (*runtimeui.U11Subject, U11DatabasePage, *web.Response) {
	record, failure := u06Find(r)
	if failure != nil {
		return nil, U11DatabasePage{}, failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewDatabase(record.resource())); err != nil {
		return nil, U11DatabasePage{}, web.Fail(err)
	}
	canUpdate, err := u06CanUpdate(r, record)
	if err != nil {
		return nil, U11DatabasePage{}, web.Fail(err)
	}
	project, environment, failure := u06RouteRecords(r)
	if failure != nil {
		return nil, U11DatabasePage{}, failure
	}
	resource := record.resource()

	subject := &runtimeui.U11Subject{
		Kind:      runtimeui.U11KindDatabase,
		Morph:     resource.MorphName(),
		ID:        record.ID,
		UUID:      record.UUID,
		Name:      record.Name,
		Status:    record.Status,
		CanUpdate: canUpdate,
	}
	if redacts, ok := record.Model.(interface{ RedactsAllEnvValuesInLogs() bool }); ok {
		subject.RedactAll = redacts.RedactsAllEnvValuesInLogs()
	}
	for _, field := range record.credentials {
		if strings.Contains(field.Name, "password") && field.Value != "" {
			subject.LockedValues = append(subject.LockedValues, field.Value)
		}
	}
	table := record.Table
	flags, err := db.Select[bool](r.Context(), "select is_include_timestamps from "+table+" where id = ?", record.ID)
	if err != nil {
		return nil, U11DatabasePage{}, web.Fail(fmt.Errorf("read the timestamp flag of database %s: %w", record.UUID, err))
	}
	subject.IncludeTimestamps = len(flags) > 0 && flags[0]
	id := record.ID
	subject.SaveTimestamps = func(ctx context.Context, _ string, value bool) error {
		if _, err := db.Table(table).Where("id", "=", id).Update(ctx, db.Values{"is_include_timestamps": value}); err != nil {
			return fmt.Errorf("save the timestamp flag of database %s: %w", record.UUID, err)
		}

		return nil
	}

	server, err := u06Server(r.Context(), record)
	if err != nil {
		return nil, U11DatabasePage{}, web.Fail(err)
	}
	serverName := ""
	if server != nil {
		serverName = server.Name
		subject.PrimaryServer = server
		subject.Servers = []*models.Server{server}
	}

	page := U11DatabasePage{
		Project:     storageui.U10Project{UUID: project.UUID, Name: project.Name},
		Environment: storageui.U10Environment{UUID: environment.UUID, Name: environment.Name},
		Resource: storageui.U10Resource{
			UUID:       record.UUID,
			Name:       record.Name,
			Kind:       "database",
			Status:     record.Status,
			StatusType: u06StatusType(record.Status),
			ServerName: serverName,
			TypeLabel:  record.Label,
			Type:       record.Type,
		},
		CanUpdate: canUpdate,
		Base:      "/project/" + project.UUID + "/environment/" + environment.UUID + "/database/" + record.UUID,
	}

	return subject, page, nil
}

// U11DatabaseLogs answers GET of the logs screen.
func U11DatabaseLogs(r *web.Request) *web.Response {
	subject, page, failure := u11DatabaseLoad(r)
	if failure != nil {
		return failure
	}
	query := r.URL.Query()

	return inertia.Render("Project/Database/Logs", inertia.Props{
		"page": page,
		"logs": runtimeui.U11LogsPage{Kind: subject.Kind, Base: page.Base, PullRequestID: query.Get("pull_request_id"), Service: query.Get("service")},
	})
}

// U11DatabaseTerminal answers GET of the terminal screen.
func U11DatabaseTerminal(r *web.Request) *web.Response {
	_, page, failure := u11DatabaseLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Database/Terminal", inertia.Props{
		"page":     page,
		"terminal": runtimeui.U11TerminalPage{Base: page.Base},
	})
}

// U10bDatabaseFiles answers GET of the file browser screen.
func U10bDatabaseFiles(r *web.Request) *web.Response {
	_, page, failure := u11DatabaseLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Database/Files", inertia.Props{
		"page":  page,
		"files": runtimeui.U10bFilesPage{Base: page.Base},
	})
}

// U11DatabaseMetrics answers GET of the metrics screen.
func U11DatabaseMetrics(r *web.Request) *web.Response {
	subject, page, failure := u11DatabaseLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Database/Metrics", inertia.Props{
		"page":    page,
		"metrics": runtimeui.U11MetricsPageOf(subject, page.Base, r.URL.Query().Get("interval")),
	})
}
