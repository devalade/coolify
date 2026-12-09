package services

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/models"
)

// a12ApplicationUpdateFields are the body keys that PATCH
// /services/{uuid}/applications/{app_uuid} accepts.
var a12ApplicationUpdateFields = []string{
	"url",
	"noindex_domains",
	"human_name",
	"description",
	"image",
	"exclude_from_status",
	"is_log_drain_enabled",
	"is_gzip_enabled",
	"traefik_certificate_resolver",
	"is_stripprefix_enabled",
	"is_force_https_enabled",
	"is_permanent_redirect_enabled",
	"redirect",
	"max_restart_count",
}

// ApplicationsIndex answers GET /services/{uuid}/applications with the
// containers of one service.
func ApplicationsIndex(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	applications, err := a12ServiceApplications(r.Context(), service.ID)
	if err != nil {
		return web.Fail(err)
	}

	bodies := make([]map[string]any, 0, len(applications))
	for index := range applications {
		body, err := a12ApplicationPayload(&applications[index], false)
		if err != nil {
			return web.Fail(err)
		}
		bodies = append(bodies, body)
	}

	return web.JSON(bodies)
}

// ApplicationsShow answers GET /services/{uuid}/applications/{app_uuid}.
func ApplicationsShow(r *web.Request) *web.Response {
	application, failure := a12FindApplication(r)
	if failure != nil {
		return failure
	}

	body, err := a12ApplicationPayload(application, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// ApplicationsUpdate answers PATCH /services/{uuid}/applications/{app_uuid}.
func ApplicationsUpdate(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a12FindApplication(r)
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	input, invalid := apiresponse.A16Validate[a12ApplicationUpdate](r, a12ApplicationUpdateFields)
	if invalid != nil {
		return invalid
	}

	values := db.Values{}
	if url, present := input.URL.Get(); present {
		application.SetEditableURLs(url)
		values["fqdn"] = application.FQDN
		values["domain_port_overrides"] = application.DomainPortOverrides
	}
	if domains, present := input.NoindexDomains.Get(); present {
		if domains == nil {
			values["noindex_domains"] = nil
		} else {
			values["noindex_domains"] = db.NewJSON(*domains)
		}
	}
	if humanName, present := input.HumanName.Get(); present {
		values["human_name"] = humanName
	}
	if description, present := input.Description.Get(); present {
		values["description"] = description
	}
	if image, present := input.Image.Get(); present {
		values["image"] = image
	}
	if exclude, present := input.ExcludeFromStatus.Get(); present {
		values["exclude_from_status"] = exclude
	}
	if logDrain, present := input.IsLogDrainEnabled.Get(); present {
		if logDrain {
			server, err := a12ApplicationServer(r, application)
			if err != nil {
				return web.Fail(err)
			}
			if server == nil || !server.IsLogDrainEnabled() {
				return a12ValidationFailed("is_log_drain_enabled", "Log drain is not enabled on the server for this service.")
			}
		}
		values["is_log_drain_enabled"] = logDrain
	}
	if gzip, present := input.IsGzipEnabled.Get(); present {
		values["is_gzip_enabled"] = gzip
	}
	if resolver, present := input.TraefikCertificateResolver.Get(); present {
		if resolver == nil || strings.TrimSpace(*resolver) == "" {
			values["traefik_certificate_resolver"] = nil
		} else {
			values["traefik_certificate_resolver"] = *resolver
		}
	}
	if stripprefix, present := input.IsStripprefixEnabled.Get(); present {
		values["is_stripprefix_enabled"] = stripprefix
	}
	if forceHTTPS, present := input.IsForceHTTPSEnabled.Get(); present {
		values["is_force_https_enabled"] = forceHTTPS
	}
	if permanent, present := input.IsPermanentRedirectEnabled.Get(); present {
		values["is_permanent_redirect_enabled"] = permanent
	}
	if redirect, present := input.Redirect.Get(); present {
		values["redirect"] = redirect
	}
	if maxRestart, present := input.MaxRestartCount.Get(); present {
		values["max_restart_count"] = maxRestart
		values["restart_limit_reached"] = false
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), application, values); err != nil {
			return web.Fail(fmt.Errorf("update service application %s: %w", application.UUID, err))
		}
		refreshed, err := model.Find[models.ServiceApplication](r.Context(), application.ID)
		if err != nil {
			return web.Fail(fmt.Errorf("reload service application %s: %w", application.UUID, err))
		}
		application = &refreshed
	}

	a12Audit(r, "api.service_application.updated", map[string]any{
		"team_id":                  teamID,
		"service_uuid":             r.PathValue("uuid"),
		"service_application_uuid": application.UUID,
		"changed_fields":           a12Keys(values),
	})

	body, err := a12ApplicationPayload(application, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// ApplicationsStart answers POST /services/{uuid}/applications/{app_uuid}/start.
func ApplicationsStart(r *web.Request) *web.Response {
	return a12ApplicationAction(r, "Service application deploy request queued.")
}

// ApplicationsRestart answers POST
// /services/{uuid}/applications/{app_uuid}/restart.
func ApplicationsRestart(r *web.Request) *web.Response {
	return a12ApplicationAction(r, "Service application restart request queued.")
}

// ApplicationsStop answers POST /services/{uuid}/applications/{app_uuid}/stop.
func ApplicationsStop(r *web.Request) *web.Response {
	return a12ApplicationAction(r, "Service application stop request queued.")
}

// a12ApplicationAction runs the checks that the PHP action endpoints make
// before they queue a deploy, restart, or stop of one container.
func a12ApplicationAction(r *web.Request, message string) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a12FindApplication(r)
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	server, err := a12ApplicationServer(r, application)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(http.StatusBadRequest)
	}
	if server.IsSwarm() {
		return web.JSON(map[string]any{"message": "This operation is not supported for Swarm servers yet."}).WithStatus(http.StatusNotImplemented)
	}
	if !server.IsFunctional() {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(http.StatusBadRequest)
	}

	return web.JSON(map[string]any{"message": message})
}

// a12FindApplication resolves the service of the route, then one application
// of it.
func a12FindApplication(r *web.Request) (*models.ServiceApplication, *web.Response) {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return nil, failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return nil, failure
	}

	application, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", r.PathValue("app_uuid")).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.JSON(map[string]any{"message": "Service application not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find service application %s: %w", r.PathValue("app_uuid"), err))
	}

	return &application, nil
}

// a12ApplicationServer loads the server of the service that holds an
// application, through its destination.
func a12ApplicationServer(r *web.Request, application *models.ServiceApplication) (*models.Server, error) {
	service, err := model.Find[models.Service](r.Context(), application.ServiceID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load service %d: %w", application.ServiceID, err)
	}
	destination := a12ServiceDestination(r.Context(), &service)
	if destination == nil {
		return nil, nil
	}
	server, err := model.Find[models.Server](r.Context(), destination.ServerID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}
	if err := model.Load(r.Context(), &server, "settings"); err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	return &server, nil
}

// a12ApplicationUpdate is the body of a service application update. Every
// field is optional.
type a12ApplicationUpdate struct {
	URL                        validation.Sometimes[*string]   `json:"url"`
	NoindexDomains             validation.Sometimes[*[]string] `json:"noindex_domains"`
	HumanName                  validation.Sometimes[*string]   `json:"human_name"`
	Description                validation.Sometimes[*string]   `json:"description"`
	Image                      validation.Sometimes[*string]   `json:"image"`
	ExcludeFromStatus          validation.Sometimes[bool]      `json:"exclude_from_status"`
	IsLogDrainEnabled          validation.Sometimes[bool]      `json:"is_log_drain_enabled"`
	IsGzipEnabled              validation.Sometimes[bool]      `json:"is_gzip_enabled"`
	TraefikCertificateResolver validation.Sometimes[*string]   `json:"traefik_certificate_resolver"`
	IsStripprefixEnabled       validation.Sometimes[bool]      `json:"is_stripprefix_enabled"`
	IsForceHTTPSEnabled        validation.Sometimes[bool]      `json:"is_force_https_enabled"`
	IsPermanentRedirectEnabled validation.Sometimes[bool]      `json:"is_permanent_redirect_enabled"`
	Redirect                   validation.Sometimes[string]    `json:"redirect"`
	MaxRestartCount            validation.Sometimes[int32]     `json:"max_restart_count"`
}

func (f *a12ApplicationUpdate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.HumanName, rule.Max(255)),
		rule.Field(&f.Redirect, rule.In("both", "www", "non-www")),
		rule.Field(&f.MaxRestartCount, rule.Min(0)),
	)
}
