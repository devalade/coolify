package serviceui

// U-11: the runtime screens of a service: logs, terminal and traffic. The
// shared endpoints live in handlers/runtimeui; this file loads the service
// into the subject they work on and renders the three pages inside the service
// frame.

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/models"
	"app/policies"
)

// U11ServiceSubject loads the service of the route for the shared runtime
// endpoints.
func U11ServiceSubject(r *web.Request) (*runtimeui.U11Subject, *web.Response) {
	subject, _, failure := u11ServiceLoad(r)

	return subject, failure
}

// u11ServicePageData is the frame of a service runtime screen.
type u11ServicePageData struct {
	project     U08Project
	environment U08Environment
	service     U08Service
	base        string
}

func u11ServiceLoad(r *web.Request) (*runtimeui.U11Subject, u11ServicePageData, *web.Response) {
	page, failure := u08Load(r)
	if failure != nil {
		return nil, u11ServicePageData{}, failure
	}
	serviceApplications, serviceDatabases, err := u08Parts(r, page.Service)
	if err != nil {
		return nil, u11ServicePageData{}, web.Fail(err)
	}
	view, err := u08ServiceView(r, page, serviceApplications, serviceDatabases)
	if err != nil {
		return nil, u11ServicePageData{}, web.Fail(err)
	}
	canUpdate, err := auth.Allows(r.Context(), page.User, policies.UpdateService(page.Service))
	if err != nil {
		return nil, u11ServicePageData{}, web.Fail(err)
	}

	service := page.Service
	subject := &runtimeui.U11Subject{
		Kind:      runtimeui.U11KindService,
		Morph:     models.ServiceMorphName,
		ID:        service.ID,
		UUID:      service.UUID,
		Name:      service.Name,
		Status:    view.Status,
		CanUpdate: canUpdate,
		RedactAll: service.RedactsAllEnvValuesInLogs(),
		Domains:   runtimeui.U11Domains{Compose: map[string]string{}, ServiceApps: map[string]string{}, Previews: map[int]string{}},
	}
	for index := range serviceApplications {
		part := &serviceApplications[index]
		subject.Parts = append(subject.Parts, runtimeui.U11ServicePart{
			Name: part.Name, Kind: "application", Running: part.IsRunning(), IncludeTimestamps: part.IsIncludeTimestamps,
		})
		if host := runtimeui.U11FirstHost(u11String(part.FQDN)); host != "" {
			subject.Domains.ServiceApps[part.Name] = host
			if subject.Domains.Primary == nil {
				value := host
				subject.Domains.Primary = &value
			}
		}
	}
	for index := range serviceDatabases {
		part := &serviceDatabases[index]
		subject.Parts = append(subject.Parts, runtimeui.U11ServicePart{
			Name: part.Name, Kind: "database", Running: part.IsRunning(), IncludeTimestamps: part.IsIncludeTimestamps,
		})
	}
	subject.SaveTimestamps = func(ctx context.Context, container string, value bool) error {
		name := strings.TrimSuffix(container, "-"+service.UUID)
		if name == container {
			if cut := strings.LastIndex(container, "-"); cut >= 0 {
				name = container[:cut]
			}
		}
		for _, table := range []string{"service_applications", "service_databases"} {
			updated, err := db.Table(table).
				WhereEq("service_id", service.ID).
				WhereEq("name", name).
				WhereNull("deleted_at").
				Update(ctx, db.Values{"is_include_timestamps": value})
			if err != nil {
				return fmt.Errorf("save the timestamp flag of %s in service %s: %w", name, service.UUID, err)
			}
			if updated > 0 {
				return nil
			}
		}

		return nil
	}

	if service.ServerID != nil {
		server, err := runtimeui.U11LoadServer(r.Context(), *service.ServerID)
		if err != nil {
			return nil, u11ServicePageData{}, web.Fail(err)
		}
		if server != nil {
			subject.PrimaryServer = server
			subject.Servers = []*models.Server{server}
		}
	}

	return subject, u11ServicePageData{
		project:     u08ProjectView(page.Project),
		environment: u08EnvironmentView(page.Environment),
		service:     view,
		base:        u08ServiceHref(page.Project.UUID, page.Environment.UUID, service.UUID),
	}, nil
}

func u11String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// U11ServiceLogs answers GET of the logs screen.
func U11ServiceLogs(r *web.Request) *web.Response {
	subject, page, failure := u11ServiceLoad(r)
	if failure != nil {
		return failure
	}
	query := r.URL.Query()

	return inertia.Render("Service/Logs", inertia.Props{
		"project":     page.project,
		"environment": page.environment,
		"service":     page.service,
		"logs":        runtimeui.U11LogsPage{Kind: subject.Kind, Base: page.base, PullRequestID: query.Get("pull_request_id"), Service: query.Get("service")},
	})
}

// U11ServiceTerminal answers GET of the terminal screen.
func U11ServiceTerminal(r *web.Request) *web.Response {
	_, page, failure := u11ServiceLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Service/Terminal", inertia.Props{
		"project":     page.project,
		"environment": page.environment,
		"service":     page.service,
		"terminal":    runtimeui.U11TerminalPage{Base: page.base},
	})
}

// U10bServiceFiles answers GET of the file browser screen.
func U10bServiceFiles(r *web.Request) *web.Response {
	_, page, failure := u11ServiceLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Service/Files", inertia.Props{
		"project":     page.project,
		"environment": page.environment,
		"service":     page.service,
		"files":       runtimeui.U10bFilesPage{Base: page.base},
	})
}

// U11ServiceAnalytics answers GET of the traffic screen.
func U11ServiceAnalytics(r *web.Request) *web.Response {
	subject, page, failure := u11ServiceLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Service/Analytics", inertia.Props{
		"project":     page.project,
		"environment": page.environment,
		"service":     page.service,
		"traffic":     runtimeui.U11TrafficPageOf(subject, page.base, r.URL.Query().Get("range")),
	})
}
