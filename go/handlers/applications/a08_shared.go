package applications

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/domains"
	"app/middleware"
	"app/models"
	"app/policies"
)

// a08FindApplication loads one application of the token team, or answers the
// 404 of every PHP action of the update and environment area.
func a08FindApplication(r *web.Request, teamID int64) (*models.Application, *web.Response) {
	uuid := r.PathValue("uuid")
	application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return nil, web.JSON(map[string]any{"message": "Application not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find application %s: %w", uuid, err))
	}

	return &application, nil
}

// a08TokenCan reports whether the API token carries an ability, the
// $request->user()->tokenCan() check of the PHP controller.
func a08TokenCan(r *web.Request, ability string) bool {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return false
	}

	return token.Can(ability)
}

// a08EnvironmentVariablePayload is one environment variable as
// serializeApiResponse() returns it: the internal columns dropped, and the
// value only for a token that may read it and did not lock the variable.
func a08EnvironmentVariablePayload(r *web.Request, variable *models.EnvironmentVariable) map[string]any {
	payload := map[string]any{
		"uuid":                  variable.UUID,
		"key":                   variable.Key,
		"comment":               variable.Comment,
		"is_preview":            variable.IsPreview,
		"is_literal":            variable.IsLiteral,
		"is_multiline":          variable.IsMultiline,
		"is_runtime":            variable.IsRuntime,
		"is_buildtime":          variable.IsBuildtime,
		"is_shown_once":         variable.IsShownOnce,
		"is_required":           variable.IsRequired,
		"is_shared":             variable.IsShared,
		"is_really_required":    variable.IsReallyRequired(),
		"is_buildpack_control":  variable.IsBuildpackControl(),
		"is_coolify":            variable.IsCoolify(),
		"preserve_compose_null": variable.PreserveComposeNull,
		"order":                 variable.Order,
		"version":               variable.Version,
		"created_at":            variable.CreatedAt,
		"updated_at":            variable.UpdatedAt,
	}
	if !variable.IsShownOnce && a08CanReadVariableValue(r, variable) {
		value := variable.PlainValue()
		payload["value"] = value
		payload["real_value"] = value
	}

	return payload
}

// a08CanReadVariableValue runs the read:sensitive checks of
// canReadResourceSecretsFromApi() for one variable.
func a08CanReadVariableValue(r *web.Request, variable *models.EnvironmentVariable) bool {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	if !flags.HasReadSensitiveAbility {
		return false
	}
	if flags.CanReadSensitive {
		return true
	}
	allowed, err := auth.Can(r.Context(), policies.ViewEnvironmentVariableSensitive(variable))

	return err == nil && allowed
}

// a08DomainResources loads the resources of the team whose domains a conflict
// check compares against, as checkIfDomainIsAlreadyUsedViaAPI() loads them.
func a08DomainResources(ctx context.Context, teamID int64) ([]domains.Resource, error) {
	applications, err := models.ApplicationsOwnedByTeam(teamID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}

	resources := make([]domains.Resource, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		hidden, err := a08ResourceHidden(ctx, func() (bool, error) {
			return auth.Can(ctx, policies.ViewApplication(application))
		})
		if err != nil {
			return nil, err
		}
		resources = append(resources, domains.Resource{
			UUID:    application.UUID,
			Name:    application.Name,
			Type:    "application",
			Hidden:  hidden,
			Domains: a08ApplicationDomainEntries(application),
		})
	}

	serviceIDs, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
	}
	if len(serviceIDs) == 0 {
		return resources, nil
	}

	services, err := model.Query[models.Service]().WhereIn("id", serviceIDs).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of team %d: %w", teamID, err)
	}
	names := make(map[int64]string, len(services))
	for index := range services {
		names[services[index].ID] = services[index].Name
	}

	serviceApplications, err := model.Query[models.ServiceApplication]().
		WhereIn("service_id", serviceIDs).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the service applications of team %d: %w", teamID, err)
	}
	for index := range serviceApplications {
		serviceApplication := &serviceApplications[index]
		hidden, err := a08ResourceHidden(ctx, func() (bool, error) {
			return auth.Can(ctx, policies.ViewServiceApplication(serviceApplication))
		})
		if err != nil {
			return nil, err
		}
		entries := make([]domains.DomainEntry, 0, 2)
		if serviceApplication.FQDN != nil {
			for _, domain := range strings.Split(*serviceApplication.FQDN, ",") {
				if strings.TrimSpace(domain) == "" {
					continue
				}
				entries = append(entries, domains.DomainEntry{Domain: strings.TrimSpace(domain)})
			}
		}
		resources = append(resources, domains.Resource{
			UUID:    serviceApplication.UUID,
			Name:    names[serviceApplication.ServiceID],
			Type:    "service",
			Hidden:  hidden,
			Domains: entries,
		})
	}

	return resources, nil
}

func a08ResourceHidden(ctx context.Context, allows func() (bool, error)) (bool, error) {
	allowed, err := allows()
	if err != nil {
		return false, err
	}

	return !allowed, nil
}

// a08ApplicationDomainEntries is applicationDomainEntries(): the stored
// domains, plus the compose domains of a Docker Compose application.
func a08ApplicationDomainEntries(application *models.Application) []domains.DomainEntry {
	entries := make([]domains.DomainEntry, 0, 2)
	for _, domain := range application.FQDNs() {
		if strings.TrimSpace(domain) == "" {
			continue
		}
		entries = append(entries, domains.DomainEntry{Domain: a08WithoutTrailingSlash(domain)})
	}

	if application.BuildPack != models.BuildPackDockerCompose || application.DockerComposeDomains == nil {
		return entries
	}

	composeDomains := map[string]any{}
	if err := json.Unmarshal([]byte(*application.DockerComposeDomains), &composeDomains); err != nil {
		return entries
	}
	serviceNames := make([]string, 0, len(composeDomains))
	for serviceName := range composeDomains {
		serviceNames = append(serviceNames, serviceName)
	}
	sort.Strings(serviceNames)
	for _, serviceName := range serviceNames {
		entry := composeDomains[serviceName]
		value, ok := domains.ComposeDomainEntryString(entry)
		if !ok {
			continue
		}
		for _, domain := range strings.Split(value, ",") {
			domain = strings.TrimSpace(domain)
			if domain == "" {
				continue
			}
			entries = append(entries, domains.DomainEntry{
				Domain:      a08WithoutTrailingSlash(domain),
				ServiceName: serviceName,
			})
		}
	}

	return entries
}

func a08WithoutTrailingSlash(domain string) string {
	if strings.HasSuffix(domain, "/") {
		return domain[:strings.LastIndex(domain, "/")]
	}

	return domain
}

// a08ConflictPayload is the conflicts array of the 409 answer.
func a08ConflictPayload(conflicts []domains.Conflict) []map[string]any {
	payload := make([]map[string]any, 0, len(conflicts))
	for _, conflict := range conflicts {
		entry := map[string]any{
			"domain":        conflict.Domain,
			"resource_name": conflict.ResourceName,
			"resource_uuid": nil,
			"resource_type": conflict.ResourceType,
			"message":       conflict.Message,
		}
		if conflict.ResourceUUID != nil {
			entry["resource_uuid"] = *conflict.ResourceUUID
		}
		// A hidden conflict reports a null link, as hiddenDomainConflict() does.
		if conflict.ResourceUUID == nil && conflict.ResourceType != "instance" {
			entry["resource_link"] = nil
		}
		if conflict.ServiceName != nil {
			entry["service_name"] = *conflict.ServiceName
		}
		payload = append(payload, entry)
	}

	return payload
}

// a08DomainConflictQuery answers the 422 or 409 of a domain update, or nil
// when the domains do not conflict with another resource.
func a08DomainConflictQuery(ctx context.Context, teamID int64, candidates []string, skipUUID string, force bool) *web.Response {
	resources, err := a08DomainResources(ctx, teamID)
	if err != nil {
		return web.Fail(err)
	}

	conflicts, hasConflicts := domains.FindDomainConflicts(candidates, resources, a08InstanceFQDN(ctx), skipUUID)
	if !hasConflicts || force {
		return nil
	}

	return web.JSON(map[string]any{
		"message":   "Domain conflicts detected. Use force_domain_override=true to proceed.",
		"conflicts": a08ConflictPayload(conflicts),
		"warning":   "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.",
	}).WithStatus(http.StatusConflict)
}

// a08InstanceFQDN returns the domain of the Coolify instance, which cannot be
// used as an application domain either.
func a08InstanceFQDN(ctx context.Context) string {
	settings, err := model.Query[models.InstanceSettings]().WhereEq("id", 0).First(ctx)
	if err != nil || settings.FQDN == nil {
		return ""
	}

	return *settings.FQDN
}

// a08ContainerNamePrefixInUse mirrors
// ApplicationSetting::isContainerNamePrefixInUse(): another application on the
// same server may not carry the same uuid, internal name, or prefix.
func a08ContainerNamePrefixInUse(ctx context.Context, application *models.Application, prefix string) (bool, error) {
	server, err := application.DestinationServer(ctx)
	if err != nil || server == nil {
		return false, err
	}
	destinationIDs, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", server.ID).
		Pluck[int64](ctx, "id")
	if err != nil {
		return false, fmt.Errorf("list the destinations of server %d: %w", server.ID, err)
	}
	if len(destinationIDs) == 0 {
		return false, nil
	}

	applications, err := model.Query[models.Application]().
		WhereIn("destination_id", destinationIDs).
		WhereEq("destination_type", a07StandaloneDockerMorph).
		WhereNull("deleted_at").
		Get(ctx)
	if err != nil {
		return false, fmt.Errorf("list the applications on server %d: %w", server.ID, err)
	}
	for index := range applications {
		candidate := &applications[index]
		if candidate.ID == application.ID {
			continue
		}
		if candidate.UUID == prefix {
			return true, nil
		}
		if err := model.Load(ctx, candidate, "settings"); err != nil {
			return false, fmt.Errorf("load the settings of application %d: %w", candidate.ID, err)
		}
		if candidate.Settings == nil {
			continue
		}
		if candidate.Settings.CustomContainerNamePrefix != nil && *candidate.Settings.CustomContainerNamePrefix == prefix {
			return true, nil
		}
		if candidate.Settings.CustomInternalName != nil && *candidate.Settings.CustomInternalName == prefix {
			return true, nil
		}
	}

	return false, nil
}

// a08DecodeBase64 decodes a base64 value whose decoded bytes must be UTF-8
// text, as isBase64Encoded() and mb_detect_encoding() require.
func a08DecodeBase64(value string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", false
	}

	return string(decoded), true
}

// a08ValidBase64 reports whether a value round-trips through base64, the check
// of isBase64Encoded().
func a08ValidBase64(value string) bool {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return false
	}

	return base64.StdEncoding.EncodeToString(decoded) == value
}

// a08Keys returns the sorted keys of the columns a request wrote.
func a08Keys(values db.Values) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}
