package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/middleware"
	"app/models"
)

const a12StandaloneDockerMorph = `App\Models\StandaloneDocker`

// a12ServicePayload is the array form of a service as the API returns it: the
// row without its id, the containers of the stack, the destination server and
// its status. A token that may read resource secrets also sees the compose
// files and the destination, which the PHP controller makes visible.
func a12ServicePayload(ctx context.Context, service *models.Service, flags middleware.SensitiveFlags) (map[string]any, error) {
	body := a12Columns(service)
	delete(body, "id")

	applications, err := a12ServiceApplications(ctx, service.ID)
	if err != nil {
		return nil, err
	}
	applicationBodies := make([]map[string]any, 0, len(applications))
	for index := range applications {
		applicationBody, err := a12ApplicationPayload(&applications[index], true)
		if err != nil {
			return nil, err
		}
		applicationBodies = append(applicationBodies, applicationBody)
	}
	body["applications"] = applicationBodies

	databases, err := a12ServiceDatabases(ctx, service.ID)
	if err != nil {
		return nil, err
	}
	databaseBodies := make([]map[string]any, 0, len(databases))
	for index := range databases {
		databaseBody, err := a12DatabasePayload(&databases[index], true)
		if err != nil {
			return nil, err
		}
		databaseBodies = append(databaseBodies, databaseBody)
	}
	body["databases"] = databaseBodies

	var server *models.Server
	if service.ServerID != nil {
		loaded, err := model.Find[models.Server](ctx, *service.ServerID)
		if err != nil && !db.IsNotFound(err) {
			return nil, fmt.Errorf("load server %d of service %s: %w", *service.ServerID, service.UUID, err)
		}
		if err == nil {
			server = &loaded
			payload, err := a12ServerPayload(ctx, &loaded, false, !flags.CanReadServerSensitive)
			if err != nil {
				return nil, err
			}
			body["server"] = payload
			body["server_status"] = loaded.IsFunctional()
		}
	}
	if server == nil {
		body["server"] = nil
		body["server_status"] = false
	}

	status, err := a12ServiceStatus(ctx, service, applications, databases)
	if err != nil {
		return nil, err
	}
	body["status"] = status

	if flags.CanReadSensitive {
		if compose := service.DockerCompose; compose != nil {
			body["docker_compose"] = *compose
		} else {
			body["docker_compose"] = nil
		}
		body["docker_compose_raw"] = service.DockerComposeRaw

		if destination := a12ServiceDestination(ctx, service); destination != nil {
			dpayload := a12Columns(destination)
			if destinationServer, err := model.Find[models.Server](ctx, destination.ServerID); err == nil {
				spayload, err := a12ServerPayload(ctx, &destinationServer, flags.CanReadServerSensitive, !flags.CanReadServerSensitive)
				if err != nil {
					return nil, err
				}
				dpayload["server"] = spayload
			}
			body["destination"] = dpayload
		}
	}

	return body, nil
}

// a12ServiceDestination resolves the destination of a service when it points
// at a standalone Docker network, as the destination relation does.
func a12ServiceDestination(ctx context.Context, service *models.Service) *models.StandaloneDocker {
	if service.DestinationType == nil || *service.DestinationType != a12StandaloneDockerMorph || service.DestinationID == nil {
		return nil
	}

	destination, err := model.Find[models.StandaloneDocker](ctx, *service.DestinationID)
	if err != nil {
		return nil
	}

	return &destination
}

// a12ApplicationPayload is the array form of one application container. The
// model hides the DNS cache and the port overrides, and appends the editable
// url the domain editor shows.
func a12ApplicationPayload(application *models.ServiceApplication, includeID bool) (map[string]any, error) {
	body := a12Columns(application)
	delete(body, "domain_dns_statuses")
	delete(body, "domain_port_overrides")
	if !includeID {
		delete(body, "id")
	}
	body["url"] = application.URL()

	return body, nil
}

// a12DatabasePayload is the array form of one database container. Its id and
// service id are internal, so the API hides them.
func a12DatabasePayload(database *models.ServiceDatabase, includeID bool) (map[string]any, error) {
	body := a12Columns(database)
	if !includeID {
		delete(body, "id")
		delete(body, "service_id")
	}

	return body, nil
}

// a12ServerPayload is the array form of a server: the proxy with its redirect
// default, the settings without the build-server flag, and is_coolify_host.
// The Sentinel and log drain secrets stay hidden unless the token may read
// server secrets.
func a12ServerPayload(ctx context.Context, server *models.Server, exposeSecrets bool, hideServerSecrets bool) (map[string]any, error) {
	body := a12Columns(server)
	delete(body, "settings")
	body["is_coolify_host"] = server.IsLocalhost()

	proxy := map[string]any{}
	if server.Proxy != nil && server.Proxy.V != nil {
		for key, value := range server.Proxy.V {
			proxy[key] = value
		}
	}
	if _, present := proxy["redirect_enabled"]; !present {
		proxy["redirect_enabled"] = true
	}
	body["proxy"] = proxy

	if hideServerSecrets {
		delete(proxy, "last_saved_proxy_configuration")
		delete(body, "validation_logs")
	}

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if db.IsNotFound(err) {
		body["settings"] = nil

		return body, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	settingsBody := a12Columns(&settings)
	delete(settingsBody, "is_build_server")
	settingsBody["image_scan_cpus"] = a12DecimalNumber(settings.ImageScanCPUs.String())
	if exposeSecrets {
		settingsBody["sentinel_token"] = a12EncryptedValue(settings.SentinelToken)
		settingsBody["logdrain_custom_config"] = a12EncryptedValue(settings.LogdrainCustomConfig)
	} else {
		for _, key := range []string{
			"sentinel_custom_url",
			"logdrain_newrelic_license_key",
			"logdrain_axiom_api_key",
			"logdrain_custom_config_parser",
		} {
			delete(settingsBody, key)
		}
	}
	body["settings"] = settingsBody

	return body, nil
}

// a12DecimalNumber turns a stored "1.00" decimal into the number 1 that PHP
// sends.
func a12DecimalNumber(value string) json.Number {
	trimmed := strings.TrimRight(strings.TrimRight(value, "0"), ".")
	if trimmed == "" || trimmed == "-" {
		return json.Number("0")
	}

	return json.Number(trimmed)
}

func a12EncryptedValue(value *crypt.Encrypted[string]) *string {
	if value == nil {
		return nil
	}
	plain := value.Value

	return &plain
}

// a12Columns is the JSON object of a model: every column the PHP model
// serializes, without its relationships.
func a12Columns[T any](value *T) map[string]any {
	return apiresponse.A16Columns(value, false)
}

// a12ServiceApplications lists the containers of a service by id, the order of
// the has-many relation.
func a12ServiceApplications(ctx context.Context, serviceID int64) ([]models.ServiceApplication, error) {
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", serviceID).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of service %d: %w", serviceID, err)
	}

	return applications, nil
}

// a12ServiceDatabases lists the database containers of a service by id.
func a12ServiceDatabases(ctx context.Context, serviceID int64) ([]models.ServiceDatabase, error) {
	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", serviceID).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the databases of service %d: %w", serviceID, err)
	}

	return databases, nil
}

// a12ServiceStatus is the aggregate status of the containers of a service, as
// Service::getStatusAttribute() computes it. P-14 replaces this with the shared
// status package.
func a12ServiceStatus(ctx context.Context, service *models.Service, applications []models.ServiceApplication, databases []models.ServiceDatabase) (string, error) {
	starting, err := a12ServiceIsStarting(ctx, service.UUID)
	if err != nil {
		return "", err
	}
	if starting {
		return "starting:unhealthy", nil
	}

	type part struct {
		status             string
		excluded           bool
		removedFromCompose bool
	}
	parts := make([]part, 0, len(applications)+len(databases))
	for _, application := range applications {
		parts = append(parts, part{
			status:             application.Status,
			excluded:           application.ExcludeFromStatus,
			removedFromCompose: application.IsRemovedFromCompose,
		})
	}
	for _, database := range databases {
		parts = append(parts, part{
			status:             database.Status,
			excluded:           database.ExcludeFromStatus,
			removedFromCompose: database.IsRemovedFromCompose,
		})
	}

	included := make([]string, 0, len(parts))
	hasNonExcluded := false
	for _, item := range parts {
		if item.removedFromCompose {
			continue
		}
		if item.excluded || strings.Contains(item.status, ":excluded") {
			continue
		}
		hasNonExcluded = true
		included = append(included, a12StatusWithoutExcluded(item.status))
	}

	aggregated := ""
	if len(included) > 0 {
		aggregated = a12AggregateStatus(included)
	}
	status, health, hasHealth := a12SplitStatus(aggregated)
	if !hasNonExcluded && status == "" {
		excluded := make([]string, 0, len(parts))
		for _, item := range parts {
			if item.removedFromCompose {
				continue
			}
			if !item.excluded && !strings.Contains(item.status, ":excluded") {
				continue
			}
			excluded = append(excluded, a12StatusWithoutExcluded(item.status))
		}
		if len(excluded) == 0 {
			return "unknown:unknown:excluded", nil
		}
		excludedStatus, excludedHealth, hasExcludedHealth := a12SplitStatus(a12AggregateStatus(excluded))
		if excludedStatus != "" && hasExcludedHealth && excludedHealth != "" {
			return excludedStatus + ":" + excludedHealth + ":excluded", nil
		}
		if excludedStatus == "" && !hasExcludedHealth {
			return "unknown:unknown:excluded", nil
		}

		return "exited", nil
	}
	if status == "" {
		return "unknown:unknown:excluded", nil
	}
	if !hasHealth {
		return status, nil
	}

	return status + ":" + health, nil
}

// a12StatusWithoutExcluded removes the :excluded suffix before aggregation.
func a12StatusWithoutExcluded(status string) string {
	if index := strings.Index(status, ":excluded"); index >= 0 {
		return status[:index]
	}

	return status
}

// a12SplitStatus splits an aggregated status into its status and health. The
// second return value reports whether the aggregate carried a health at all.
func a12SplitStatus(aggregated string) (string, string, bool) {
	if aggregated == "" {
		return "", "", false
	}
	status, health, found := strings.Cut(aggregated, ":")
	if !found {
		return status, "", false
	}

	return status, health, true
}

// a12AggregateStatus is ContainerStatusAggregator::aggregateFromStrings() with
// its default preserveRestarting false. An empty list aggregates to "exited".
func a12AggregateStatus(statuses []string) string {
	if len(statuses) == 0 {
		return "exited"
	}

	var (
		hasRunning        bool
		hasRestarting     bool
		hasUnhealthy      bool
		hasUnknown        bool
		hasHealthStarting bool
		hasExited         bool
		hasStarting       bool
		hasPaused         bool
		hasDead           bool
		hasDegraded       bool
	)
	for _, status := range statuses {
		switch {
		case strings.Contains(status, "degraded"):
			hasDegraded = true
			if strings.Contains(status, "unhealthy") {
				hasUnhealthy = true
			}
		case strings.Contains(status, "restarting"):
			hasRestarting = true
		case strings.Contains(status, "running"):
			hasRunning = true
			if strings.Contains(status, "unhealthy") {
				hasUnhealthy = true
			}
			if strings.Contains(status, "unknown") {
				hasUnknown = true
			}
			if strings.Contains(status, "starting") {
				hasHealthStarting = true
			}
		case strings.Contains(status, "exited"):
			hasExited = true
		case strings.Contains(status, "created"), strings.Contains(status, "starting"):
			hasStarting = true
		case strings.Contains(status, "paused"):
			hasPaused = true
		case strings.Contains(status, "dead"), strings.Contains(status, "removing"):
			hasDead = true
		}
	}

	switch {
	case hasDegraded:
		return "degraded:unhealthy"
	case hasRestarting:
		return "degraded:unhealthy"
	case hasRunning && hasExited:
		return "degraded:unhealthy"
	case hasRunning && hasStarting:
		return "starting:unknown"
	case hasRunning:
		switch {
		case hasUnhealthy:
			return "running:unhealthy"
		case hasHealthStarting:
			return "running:starting"
		case hasUnknown:
			return "running:unknown"
		default:
			return "running:healthy"
		}
	case hasDead:
		return "degraded:unhealthy"
	case hasPaused:
		return "paused:unknown"
	case hasStarting:
		return "starting:unknown"
	default:
		return "exited"
	}
}

// a12ServiceIsStarting reports whether a start or restart of the service is
// still queued or in progress, as ResourceStartActivity::latestRunning() does.
func a12ServiceIsStarting(ctx context.Context, uuid string) (bool, error) {
	type activity struct {
		Properties *db.JSON[map[string]any] `db:"properties"`
		CreatedAt  *time.Time               `db:"created_at"`
		UpdatedAt  *time.Time               `db:"updated_at"`
	}

	latest, err := db.Table("activity_log").
		WhereRaw("properties->>'type_uuid' = ?", uuid).
		OrderByDesc("created_at").
		First[activity](ctx)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the start activity of service %s: %w", uuid, err)
	}
	if latest.Properties == nil {
		return false, nil
	}

	status, _ := latest.Properties.V["status"].(string)
	if status != "queued" && status != "in_progress" {
		return false, nil
	}

	lastProgress := latest.UpdatedAt
	if lastProgress == nil {
		lastProgress = latest.CreatedAt
	}
	if lastProgress == nil {
		return false, nil
	}
	staleAfter := 900 * time.Second
	if status == "queued" {
		staleAfter = 600 * time.Second
	}
	operation, _ := latest.Properties.V["operation"].(string)
	if operation == "database_import" {
		staleAfter = 7200 * time.Second
	}

	return time.Since(*lastProgress) < staleAfter, nil
}

// a12LoadServiceParts loads the application and database containers of a
// service, for a caller that computes the aggregate status.
func a12LoadServiceParts(r *web.Request, service *models.Service) ([]models.ServiceApplication, []models.ServiceDatabase, error) {
	applications, err := a12ServiceApplications(r.Context(), service.ID)
	if err != nil {
		return nil, nil, err
	}
	databases, err := a12ServiceDatabases(r.Context(), service.ID)
	if err != nil {
		return nil, nil, err
	}

	return applications, databases, nil
}
