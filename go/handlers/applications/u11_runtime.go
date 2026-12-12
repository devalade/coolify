package applications

// U-11: the runtime screens of an application: logs, terminal, metrics and
// traffic. The shared endpoints live in handlers/runtimeui; this file loads the
// application into the subject they work on and renders the four pages inside
// the application frame.

import (
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/models"
	"app/policies"
)

// U11ApplicationSubject loads the application of the route for the shared
// runtime endpoints.
func U11ApplicationSubject(r *web.Request) (*runtimeui.U11Subject, *web.Response) {
	subject, _, failure := u11ApplicationLoad(r)

	return subject, failure
}

func u11ApplicationLoad(r *web.Request) (*runtimeui.U11Subject, U04Screen, *web.Response) {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return nil, U04Screen{}, failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return nil, U04Screen{}, web.Fail(err)
	}
	if !allowed {
		return nil, U04Screen{}, web.Abort(404)
	}
	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return nil, screen, web.Fail(err)
	}

	subject := &runtimeui.U11Subject{
		Kind:      runtimeui.U11KindApplication,
		Morph:     models.ApplicationMorphName,
		ID:        application.ID,
		UUID:      application.UUID,
		Name:      application.Name,
		Status:    application.Status,
		CanUpdate: screen.CanUpdate,
		BuildPack: string(application.BuildPack),
		RedactAll: application.RedactsAllEnvValuesInLogs(),
	}
	if application.Settings != nil {
		subject.IncludeTimestamps = application.Settings.IsIncludeTimestamps
		settings := application.Settings
		subject.SaveTimestamps = func(ctx context.Context, _ string, value bool) error {
			if err := model.Update(ctx, settings, db.Values{"is_include_timestamps": value}); err != nil {
				return fmt.Errorf("save the timestamp flag of application %s: %w", application.UUID, err)
			}

			return nil
		}
	}
	if application.GitHTTPSPassword != nil {
		subject.LockedValues = append(subject.LockedValues, application.GitHTTPSPassword.Value)
	}

	server, _, err := u04Destination(r, application)
	if err != nil {
		return nil, screen, web.Fail(err)
	}
	if server != nil {
		primary, err := runtimeui.U11LoadServer(r.Context(), server.ID)
		if err != nil {
			return nil, screen, web.Fail(err)
		}
		subject.PrimaryServer = primary
		if primary != nil {
			subject.Servers = append(subject.Servers, primary)
		}
	}
	additionalIDs, err := db.Select[int64](r.Context(), "select server_id from additional_destinations where application_id = ?", application.ID)
	if err != nil {
		return nil, screen, web.Fail(fmt.Errorf("list the additional servers of application %s: %w", application.UUID, err))
	}
	for _, id := range additionalIDs {
		additional, err := runtimeui.U11LoadServer(r.Context(), id)
		if err != nil {
			return nil, screen, web.Fail(err)
		}
		if additional != nil {
			subject.Servers = append(subject.Servers, additional)
		}
	}

	domains, err := u11ApplicationDomains(r.Context(), application)
	if err != nil {
		return nil, screen, web.Fail(err)
	}
	subject.Domains = domains

	return subject, screen, nil
}

// u11ApplicationDomains is TrafficResource::primaryDomain() and the hosts of
// the compose services and the previews.
func u11ApplicationDomains(ctx context.Context, application *models.Application) (runtimeui.U11Domains, error) {
	domains := runtimeui.U11Domains{Compose: map[string]string{}, ServiceApps: map[string]string{}, Previews: map[int]string{}}
	if host := runtimeui.U11FirstHost(u04String(application.FQDN)); host != "" {
		domains.Primary = &host
	}
	if application.DockerComposeDomains != nil {
		var decoded map[string]struct {
			Domain string `json:"domain"`
		}
		if err := json.Unmarshal([]byte(*application.DockerComposeDomains), &decoded); err == nil {
			for name, config := range decoded {
				if host := runtimeui.U11FirstHost(config.Domain); host != "" {
					domains.Compose[name] = host
					if domains.Primary == nil {
						value := host
						domains.Primary = &value
					}
				}
			}
		}
	}
	previews, err := model.Query[models.ApplicationPreview]().WhereEq("application_id", application.ID).Get(ctx)
	if err != nil {
		return domains, fmt.Errorf("list the previews of application %s: %w", application.UUID, err)
	}
	for index := range previews {
		if host := runtimeui.U11FirstHost(u04String(previews[index].FQDN)); host != "" {
			domains.Previews[int(previews[index].PullRequestID)] = host
		}
	}

	return domains, nil
}

// U11ApplicationLogs answers GET of the logs screen.
func U11ApplicationLogs(r *web.Request) *web.Response {
	subject, screen, failure := u11ApplicationLoad(r)
	if failure != nil {
		return failure
	}
	query := r.URL.Query()

	return inertia.Render("Project/Application/Logs", inertia.Props{
		"screen": screen,
		"logs": runtimeui.U11LogsPage{
			Kind:          subject.Kind,
			Base:          u04ApplicationHref(screen.Project.UUID, screen.Environment.UUID, screen.Application.UUID),
			PullRequestID: query.Get("pull_request_id"),
			Service:       query.Get("service"),
		},
	})
}

// U11ApplicationTerminal answers GET of the terminal screen.
func U11ApplicationTerminal(r *web.Request) *web.Response {
	_, screen, failure := u11ApplicationLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Application/Terminal", inertia.Props{
		"screen":   screen,
		"terminal": runtimeui.U11TerminalPage{Base: u04ApplicationHref(screen.Project.UUID, screen.Environment.UUID, screen.Application.UUID)},
	})
}

// U10bApplicationFiles answers GET of the file browser screen.
func U10bApplicationFiles(r *web.Request) *web.Response {
	_, screen, failure := u11ApplicationLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Application/Files", inertia.Props{
		"screen": screen,
		"files":  runtimeui.U10bFilesPage{Base: u04ApplicationHref(screen.Project.UUID, screen.Environment.UUID, screen.Application.UUID)},
	})
}

// U11ApplicationMetrics answers GET of the metrics screen.
func U11ApplicationMetrics(r *web.Request) *web.Response {
	subject, screen, failure := u11ApplicationLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Application/Metrics", inertia.Props{
		"screen":  screen,
		"metrics": runtimeui.U11MetricsPageOf(subject, u04ApplicationHref(screen.Project.UUID, screen.Environment.UUID, screen.Application.UUID), r.URL.Query().Get("interval")),
	})
}

// U11ApplicationAnalytics answers GET of the traffic screen.
func U11ApplicationAnalytics(r *web.Request) *web.Response {
	subject, screen, failure := u11ApplicationLoad(r)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Application/Analytics", inertia.Props{
		"screen":  screen,
		"traffic": runtimeui.U11TrafficPageOf(subject, u04ApplicationHref(screen.Project.UUID, screen.Environment.UUID, screen.Application.UUID), r.URL.Query().Get("range")),
	})
}
