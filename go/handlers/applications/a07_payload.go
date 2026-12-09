package applications

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/middleware"
	"app/models"
)

const (
	a07ApplicationMorph      = `App\Models\Application`
	a07StandaloneDockerMorph = `App\Models\StandaloneDocker`
	a07SwarmDockerMorph      = `App\Models\SwarmDocker`
)

// a07ApplicationPayload is the array form of an application as the API returns
// it: the row, its settings, its destination with the destination server, the
// appended server_status, the two additional-destination counts, and the
// hidden command fields only for a token that may read them.
func a07ApplicationPayload(ctx context.Context, application *models.Application, flags middleware.SensitiveFlags, includeSettings bool) (map[string]any, error) {
	if err := model.Load(ctx, application, "settings"); err != nil {
		return nil, fmt.Errorf("load the settings of application %s: %w", application.UUID, err)
	}

	payload, err := a07StructPayload(application)
	if err != nil {
		return nil, err
	}
	delete(payload, "id")
	delete(payload, "settings")
	delete(payload, "environment")
	delete(payload, "private_key")
	delete(payload, "previews")

	if includeSettings {
		if application.Settings != nil {
			settings, err := a07StructPayload(application.Settings)
			if err != nil {
				return nil, err
			}
			for _, key := range []string{"id", "application_id", "created_at", "updated_at"} {
				delete(settings, key)
			}
			payload["settings"] = settings
		} else {
			payload["settings"] = nil
		}
	}

	payload["noindex_domains"] = a07JSONValue(application.NoindexDomains)
	payload["docker_compose_image_overrides"] = a07JSONValue(application.DockerComposeImageOverrides)

	canReadResourceSecrets := flags.CanReadSensitive
	if canReadResourceSecrets {
		a07ExposeApplicationSecrets(payload, application)
		if flags.CanReadServerSensitive {
			// The destination payload below re-exposes the server secrets.
			payload["_a07_expose_server"] = true
		}
	} else {
		delete(payload, "private_key_id")
	}

	destination, server, err := a07ApplicationDestination(ctx, application)
	if err != nil {
		return nil, err
	}
	if destination != nil {
		destinationPayload, err := a07StructPayload(destination)
		if err != nil {
			return nil, err
		}
		delete(destinationPayload, "server")
		if server != nil {
			serverPayload, err := a07ServerPayload(ctx, server, flags.CanReadServerSensitive)
			if err != nil {
				return nil, err
			}
			destinationPayload["server"] = serverPayload
		}
		payload["destination"] = destinationPayload
	} else {
		payload["destination"] = nil
	}
	delete(payload, "_a07_expose_server")

	serverStatus, err := application.ServerStatus(ctx)
	if err != nil {
		return nil, err
	}
	payload["server_status"] = serverStatus

	additionalServers, err := a07AdditionalServers(ctx, application)
	if err != nil {
		return nil, err
	}
	payload["additional_servers"] = additionalServers

	additionalStatuses := make([]string, 0, len(additionalServers))
	for _, extra := range additionalServers {
		if pivot, ok := extra["pivot"].(map[string]any); ok {
			if status, ok := pivot["status"].(string); ok {
				additionalStatuses = append(additionalStatuses, status)
			}
		}
	}
	payload["status"] = application.NormalizedStatusWith(additionalStatuses)

	serverCount, networkCount, err := a07AdditionalDestinationCounts(ctx, application.ID)
	if err != nil {
		return nil, err
	}
	payload["additional_servers_count"] = serverCount
	payload["additional_networks_count"] = networkCount

	return payload, nil
}

// a07ApplicationDestination resolves the polymorphic destination and its
// server, as the destination relation does.
func a07ApplicationDestination(ctx context.Context, application *models.Application) (*models.StandaloneDocker, *models.Server, error) {
	if application.DestinationID == nil || application.DestinationType == nil {
		return nil, nil, nil
	}
	if *application.DestinationType != a07StandaloneDockerMorph {
		return nil, nil, nil
	}

	destination, err := model.Find[models.StandaloneDocker](ctx, *application.DestinationID)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load destination %d: %w", *application.DestinationID, err)
	}

	server, err := model.Find[models.Server](ctx, destination.ServerID)
	if db.IsNotFound(err) {
		return &destination, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}

	return &destination, &server, nil
}

// a07ServerPayload is the array form of a server, with is_coolify_host and
// without the proxy secrets a token that cannot read server secrets hides.
func a07ServerPayload(ctx context.Context, server *models.Server, canReadSecrets bool) (map[string]any, error) {
	if err := model.Load(ctx, server, "settings"); err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	payload, err := a07StructPayload(server)
	if err != nil {
		return nil, err
	}
	delete(payload, "settings")
	payload["is_coolify_host"] = server.IsLocalhost()

	proxy, _ := payload["proxy"].(map[string]any)
	if proxy == nil {
		proxy = map[string]any{}
	}
	if _, ok := proxy["redirect_enabled"]; !ok {
		proxy["redirect_enabled"] = true
	}
	payload["proxy"] = proxy

	if !canReadSecrets {
		if proxy, ok := payload["proxy"].(map[string]any); ok && proxy != nil {
			delete(proxy, "last_saved_proxy_configuration")
			payload["proxy"] = proxy
			delete(payload, "validation_logs")
		}
	}

	if server.Settings != nil {
		settings, err := a07StructPayload(server.Settings)
		if err != nil {
			return nil, err
		}
		delete(settings, "is_build_server")
		delete(settings, "server")
		if cpus, ok := settings["image_scan_cpus"].(string); ok {
			settings["image_scan_cpus"] = a07DecimalNumber(cpus)
		}
		if !canReadSecrets {
			for _, key := range []string{
				"sentinel_token",
				"sentinel_custom_url",
				"logdrain_newrelic_license_key",
				"logdrain_axiom_api_key",
				"logdrain_custom_config",
				"logdrain_custom_config_parser",
				"geoip_maxmind_license_key",
			} {
				delete(settings, key)
			}
		}
		payload["settings"] = settings
	} else {
		payload["settings"] = nil
	}

	return payload, nil
}

// a07AdditionalServers serializes the second servers of the application, each
// with its additional_destinations join row as pivot.
func a07AdditionalServers(ctx context.Context, application *models.Application) ([]map[string]any, error) {
	rows, err := db.Table("additional_destinations").
		WhereEq("application_id", application.ID).
		OrderBy("id").
		Get[a07AdditionalDestinationRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("load the additional destinations of application %d: %w", application.ID, err)
	}

	servers := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		server, err := model.Find[models.Server](ctx, row.ServerID)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load additional server %d: %w", row.ServerID, err)
		}
		payload, err := a07ServerPayload(ctx, &server, false)
		if err != nil {
			return nil, err
		}
		payload["pivot"] = map[string]any{
			"id":                   row.ID,
			"application_id":       row.ApplicationID,
			"standalone_docker_id": row.StandaloneDockerID,
			"server_id":            row.ServerID,
			"status":               row.Status,
			"created_at":           row.CreatedAt,
			"updated_at":           row.UpdatedAt,
		}
		servers = append(servers, payload)
	}

	return servers, nil
}

// a07AdditionalDestinationRow is one additional_destinations row.
type a07AdditionalDestinationRow struct {
	ID                 int64      `db:"id"`
	ApplicationID      int64      `db:"application_id"`
	ServerID           int64      `db:"server_id"`
	StandaloneDockerID int64      `db:"standalone_docker_id"`
	Status             string     `db:"status"`
	CreatedAt          *time.Time `db:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at"`
}

// a07AdditionalDestinationCounts returns the two relation counts that the
// application model appends, one per kind of additional destination.
func a07AdditionalDestinationCounts(ctx context.Context, applicationID int64) (int, int, error) {
	servers, err := db.Table("additional_destinations").
		WhereEq("application_id", applicationID).
		WhereNotNull("server_id").
		Count(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("count the additional servers of application %d: %w", applicationID, err)
	}
	networks, err := db.Table("additional_destinations").
		WhereEq("application_id", applicationID).
		WhereNotNull("standalone_docker_id").
		Count(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("count the additional networks of application %d: %w", applicationID, err)
	}

	return servers, networks, nil
}

// a07ExposeApplicationSecrets re-adds the fields that the model hides for a
// token that may read the secrets of the application.
func a07ExposeApplicationSecrets(payload map[string]any, application *models.Application) {
	visible := map[string]any{
		"install_command":                     application.InstallCommand,
		"build_command":                       application.BuildCommand,
		"start_command":                       application.StartCommand,
		"pre_deployment_command":              application.PreDeploymentCommand,
		"post_deployment_command":             application.PostDeploymentCommand,
		"health_check_command":                application.HealthCheckCommand,
		"health_check_response_text":          application.HealthCheckResponseText,
		"custom_docker_run_options":           application.CustomDockerRunOptions,
		"docker_compose_custom_start_command": application.DockerComposeCustomStartCommand,
		"docker_compose_custom_build_command": application.DockerComposeCustomBuildCommand,
		"custom_nginx_configuration":          application.NginxConfiguration(),
		"custom_labels":                       application.CustomLabels,
		"dockerfile":                          application.Dockerfile,
		"docker_compose":                      application.DockerCompose,
		"docker_compose_raw":                  application.DockerComposeRaw,
		"manual_webhook_secret_github":        a07EncryptedValue(application.ManualWebhookSecretGithub),
		"manual_webhook_secret_gitlab":        a07EncryptedValue(application.ManualWebhookSecretGitlab),
		"manual_webhook_secret_bitbucket":     a07EncryptedValue(application.ManualWebhookSecretBitbucket),
		"manual_webhook_secret_gitea":         a07EncryptedValue(application.ManualWebhookSecretGitea),
		"http_basic_auth_password":            a07EncryptedValue(application.HTTPBasicAuthPassword),
		"git_https_password":                  a07EncryptedValue(application.GitHTTPSPassword),
		"value":                               nil,
		"real_value":                          nil,
	}
	for key, value := range visible {
		payload[key] = value
	}
}

func a07EncryptedValue(value *crypt.Encrypted[string]) *string {
	if value == nil {
		return nil
	}
	text := value.Value

	return &text
}

// a07StructPayload encodes a model to its JSON object, keeping numbers as
// exact decimals so a comparison of two payloads does not lose precision.
func a07StructPayload[T any](value *T) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode a model payload: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	payload := map[string]any{}
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode a model payload: %w", err)
	}

	return payload, nil
}

// a07DecimalNumber turns the "1.00" that a numeric column serializes to into
// the 1 that PHP sends.
func a07DecimalNumber(value string) json.Number {
	trimmed := strings.TrimRight(strings.TrimRight(value, "0"), ".")
	if trimmed == "" || trimmed == "-" {
		return json.Number("0")
	}

	return json.Number(trimmed)
}

// a07JSONValue is the array or null that a JSON column serializes to.
func a07JSONValue[T any](value *db.JSON[T]) any {
	if value == nil {
		return nil
	}

	return value.V
}
