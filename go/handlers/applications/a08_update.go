package applications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/domains"
	"app/models"
	"app/policies"
)

// Update answers PATCH /api/v1/applications/{uuid} and answers the uuid of the
// updated application.
func Update(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	body, failure := a07Body(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}

	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}
	if err := model.Load(r.Context(), application, "settings"); err != nil {
		return web.Fail(fmt.Errorf("load the settings of application %s: %w", application.UUID, err))
	}

	if a07Bool(body, "use_build_server", false) && (application.Settings == nil || !application.Settings.IsBuildServerEnabled) {
		if err := auth.Authorize(r.Context(), policies.UseBuildServers(teamID)); err != nil {
			return web.Fail(err)
		}
	}
	if a07Present(body, "redact_all_env_values_in_logs") || a07Present(body, "include_coolify_default_variables") {
		if err := auth.Authorize(r.Context(), policies.ManageApplicationEnvironment(application)); err != nil {
			return web.Fail(err)
		}
	}
	if a07Bool(body, "instant_deploy", false) {
		if !a08TokenCan(r, "deploy") && !a08TokenCan(r, "root") {
			return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
		}
		if err := auth.Authorize(r.Context(), policies.DeployApplication(application)); err != nil {
			return web.Fail(err)
		}

		return web.JSON(map[string]any{
			"message": "Instant deploy is not available yet: the deployment queue is ported with A-09.",
		}).WithStatus(http.StatusNotImplemented)
	}
	if a07Present(body, "github_app_uuid") || a07Present(body, "gitea_app_uuid") {
		return web.JSON(map[string]any{
			"message": "Changing the Git source of an application is not available yet.",
		}).WithStatus(http.StatusNotImplemented)
	}

	customNginx, failure := a08DecodeCustomNginx(body)
	if failure != nil {
		return failure
	}
	dockerfile, failure := a08DecodeDockerfile(body, application)
	if failure != nil {
		return failure
	}
	if failure := a08ValidateUpdateData(r, teamID, body, application); failure != nil {
		return failure
	}
	if failure := a08ValidateUpdateFields(body); failure != nil {
		return failure
	}
	dockerComposeDomains, failure := a08DockerComposeDomains(r, teamID, body, application)
	if failure != nil {
		return failure
	}

	server, err := application.DestinationServer(r.Context())
	if err != nil {
		return web.Fail(err)
	}

	settings := a08SettingsValues(body)
	if s, present := settings["custom_container_name_prefix"]; present && s != nil {
		prefix, isString := s.(string)
		if !isString {
			return a07Errors{"custom_container_name_prefix": {
				"The custom container name prefix field must be a string.",
			}}.response()
		}
		slug := str.Slug(prefix)
		if slug == "" {
			settings["custom_container_name_prefix"] = nil
		} else {
			settings["custom_container_name_prefix"] = slug
			if server != nil {
				inUse, err := a08ContainerNamePrefixInUse(r.Context(), application, slug)
				if err != nil {
					return web.Fail(err)
				}
				if inUse {
					return a07Errors{"custom_container_name_prefix": {
						"This container name prefix is already in use by another application.",
					}}.response()
				}
			}
		}
	}
	if internalName, present := settings["custom_internal_name"]; present && internalName != nil {
		consistent := true
		if value, present := settings["is_consistent_container_name_enabled"]; present {
			consistent, _ = value.(bool)
		}
		if !consistent {
			return a07Errors{"custom_internal_name": {
				"Set is_consistent_container_name_enabled to true to use custom_internal_name. Coolify ignores the custom internal name while consistent container naming is turned off.",
			}}.response()
		}
		settings["is_consistent_container_name_enabled"] = true
	}
	if failure := a08ValidateHTTPBasicAuth(body, application); failure != nil {
		return failure
	}

	if len(settings) > 0 {
		if err := model.Update(r.Context(), application.Settings, settings); err != nil {
			return web.Fail(fmt.Errorf("update the settings of application %s: %w", application.UUID, err))
		}
	}

	values := a08ApplicationValues(body)
	if a07Present(body, "custom_nginx_configuration") {
		if customNginx == nil {
			values["custom_nginx_configuration"] = nil
		} else {
			values["custom_nginx_configuration"] = *customNginx
		}
	}
	if dockerfile != nil {
		values["dockerfile"] = *dockerfile
	}
	if dockerComposeDomains != nil {
		values["docker_compose_domains"] = *dockerComposeDomains
	}
	if domainsValue, present := body["domains"]; present {
		if text, ok := domainsValue.(string); ok && server != nil && server.IsProxyShouldRun() {
			if normalized := domains.NormalizeApplicationDomains(text); normalized != nil {
				values["fqdn"] = *normalized
			} else {
				values["fqdn"] = nil
			}
		} else if normalized := a08StringOrNil(domainsValue); normalized != nil {
			values["fqdn"] = *normalized
		} else {
			values["fqdn"] = nil
		}
	}
	if noindex, present := body["noindex_domains"]; present {
		values["noindex_domains"] = a08NoindexDomains(application, noindex, values)
	}
	if passwordPresent := a07Present(body, "git_https_password"); passwordPresent {
		password := a07OptionalString(body, "git_https_password")
		if password == nil {
			values["git_https_password"] = nil
			values["git_https_username"] = nil
		} else {
			values["git_https_password"] = &crypt.Encrypted[string]{Value: *password}
		}
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), application, values); err != nil {
			return web.Fail(fmt.Errorf("update application %s: %w", application.UUID, err))
		}
	}

	changed := a08Keys(values)
	if len(changed) > 0 {
		audit.LogRequest(r, "api.application.updated", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"changed_fields":   changed,
		}, "")
	}

	return web.JSON(map[string]any{"uuid": application.UUID})
}

// a08DecodeCustomNginx runs the base64 check of custom_nginx_configuration and
// returns the configuration text to store.
func a08DecodeCustomNginx(body map[string]any) (*string, *web.Response) {
	raw, present := body["custom_nginx_configuration"]
	if !present || raw == nil {
		return nil, nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil, a07Errors{"custom_nginx_configuration": {
			"The custom_nginx_configuration should be base64 encoded.",
		}}.response()
	}
	decoded, valid := a08DecodeBase64(text)
	if !valid || !utf8.ValidString(decoded) {
		return nil, a07Errors{"custom_nginx_configuration": {
			"The custom_nginx_configuration should be base64 encoded.",
		}}.response()
	}

	return &decoded, nil
}

// a08DecodeDockerfile runs the Dockerfile checks: only a Dockerfile
// application accepts one, and it must be base64 encoded text.
func a08DecodeDockerfile(body map[string]any, application *models.Application) (*string, *web.Response) {
	raw, present := body["dockerfile"]
	if !present {
		return nil, nil
	}
	if application.Dockerfile == nil || strings.TrimSpace(*application.Dockerfile) == "" {
		return nil, a07Errors{"dockerfile": {
			"The dockerfile can only be updated for applications created from a Dockerfile.",
		}}.response()
	}
	text, ok := raw.(string)
	if !ok || !a08ValidBase64(text) {
		return nil, a07Errors{"dockerfile": {"The dockerfile should be base64 encoded."}}.response()
	}
	decoded, valid := a08DecodeBase64(text)
	if !valid || strings.TrimSpace(decoded) == "" || !utf8.ValidString(decoded) {
		return nil, a07Errors{"dockerfile": {"The dockerfile should be base64 encoded."}}.response()
	}

	return &decoded, nil
}

// a08ValidateUpdateData runs validateDataApplications(): the ports mapping
// uniqueness, the custom_labels encoding, and the domain rules.
func a08ValidateUpdateData(r *web.Request, teamID int64, body map[string]any, application *models.Application) *web.Response {
	if mappings, ok := body["ports_mappings"].(string); ok {
		seen := map[string]bool{}
		for _, mapping := range strings.Split(mappings, ",") {
			lastColon := strings.LastIndex(mapping, ":")
			hostBinding := ""
			if lastColon > 0 {
				hostBinding = mapping[:lastColon]
			}
			hostBinding = a07PortProtocolSuffix.ReplaceAllString(hostBinding, "")
			if hostBinding == "" || strings.HasSuffix(hostBinding, ":") {
				continue
			}
			protocol := "tcp"
			if match := a07PortProtocol.FindStringSubmatch(mapping); match != nil {
				protocol = match[1]
			}
			key := hostBinding + "/" + protocol
			if seen[key] {
				return a07Errors{"ports_mappings": {
					"Each host IP, port, and protocol can only be used once.",
				}}.response()
			}
			seen[key] = true
		}
	}

	if labels, ok := body["custom_labels"].(string); ok && !a08ValidBase64(labels) {
		return a07Errors{"custom_labels": {"The custom_labels should be base64 encoded."}}.response()
	}

	domainsValue, present := body["domains"]
	if !present {
		return nil
	}
	server, err := application.DestinationServer(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if server == nil || !server.IsProxyShouldRun() {
		return nil
	}

	validationErrors := domains.ValidateApplicationDomains(domainsValue)
	if len(validationErrors) > 0 {
		return a08DomainsValidationResponse(validationErrors)
	}

	text, ok := domainsValue.(string)
	if !ok {
		return nil
	}
	candidates := domains.ApplicationDomainList(text)
	if len(candidates) == 0 {
		return nil
	}

	return a08DomainConflictQuery(r.Context(), teamID, candidates, application.UUID, a07Bool(body, "force_domain_override", false))
}

func a08DomainsValidationResponse(messages []string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  messages,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a08DockerComposeDomains validates the docker_compose_domains of a Docker
// Compose application and returns the JSON column value to store.
func a08DockerComposeDomains(r *web.Request, teamID int64, body map[string]any, application *models.Application) (*string, *web.Response) {
	raw, present := body["docker_compose_domains"]
	if !present {
		return nil, nil
	}
	if application.DockerComposeRaw == nil || strings.TrimSpace(*application.DockerComposeRaw) == "" {
		return nil, a07Errors{"docker_compose_domains": {
			"Cannot set docker_compose_domains without docker_compose_raw. Reload the compose file from the git repository first.",
		}}.response()
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, a07Errors{"docker_compose_domains": {
			"The docker compose domains field must be an array.",
		}}.response()
	}

	allowed := map[string]bool{"name": true, "domain": true, "redirect": true}
	services := a08ComposeServiceNames(*application.DockerComposeRaw)
	existing := map[string]any{}
	if application.DockerComposeDomains != nil {
		_ = json.Unmarshal([]byte(*application.DockerComposeDomains), &existing)
	}

	stored := map[string]any{}
	urls := make([]string, 0)
	for index, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, a07Errors{fmt.Sprintf("docker_compose_domains.%d", index): {
				"An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.",
			}}.response()
		}
		for key := range entry {
			if !allowed[key] {
				return nil, a07Errors{fmt.Sprintf("docker_compose_domains.%d", index): {
					"An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.",
				}}.response()
			}
		}
		name, _ := entry["name"].(string)
		if name == "" {
			return nil, a07Errors{fmt.Sprintf("docker_compose_domains.%d.name", index): {
				"The docker_compose_domains." + strconv.Itoa(index) + ".name field is required.",
			}}.response()
		}
		if !services[name] {
			continue
		}
		domainValue, _ := entry["domain"].(string)
		for _, candidate := range domains.ApplicationDomainList(domainValue) {
			urls = append(urls, candidate)
		}
		record := map[string]any{"domain": entry["domain"]}
		redirect := ""
		if value, present := entry["redirect"]; present {
			redirect, _ = value.(string)
		} else if previous, ok := existing[name].(map[string]any); ok {
			redirect, _ = previous["redirect"].(string)
		}
		if redirect == "www" || redirect == "non-www" || redirect == "both" {
			record["redirect"] = redirect
		}
		stored[name] = record
	}

	var invalid []string
	for _, candidate := range urls {
		if !domains.IsValidDomainURL(candidate) {
			invalid = append(invalid, "Invalid URL: "+candidate)
			continue
		}
		scheme := domains.SplitDomainURL(candidate).Scheme
		if lower := strings.ToLower(scheme); lower != "http" && lower != "https" {
			invalid = append(invalid, fmt.Sprintf("Invalid URL scheme: %s for URL: %s. Only http and https are supported.", scheme, candidate))
		}
	}
	if len(invalid) > 0 {
		return nil, a07Errors{"docker_compose_domains": invalid}.response()
	}
	if !a07Bool(body, "force_domain_override", false) {
		if duplicates := a08Duplicates(urls); len(duplicates) > 0 {
			return nil, a07Errors{"docker_compose_domains": {
				"The current request contains conflicting URLs: " + strings.Join(duplicates, ", ") + " Use force_domain_override=true to proceed.",
			}}.response()
		}
	}
	if len(urls) > 0 {
		if failure := a08DomainConflictQuery(r.Context(), teamID, urls, application.UUID, a07Bool(body, "force_domain_override", false)); failure != nil {
			return nil, failure
		}
	}
	if len(stored) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("encode the docker compose domains: %w", err))
	}
	value := string(encoded)

	return &value, nil
}
