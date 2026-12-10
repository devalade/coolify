package services

// A-12b: the urls field of POST /services and PATCH /services/{uuid}, the Go
// port of ServicesController::applyServiceUrls(). It sets the domain of a
// container and rewrites the SERVICE_URL_/SERVICE_FQDN_ variables of the
// service, as updateCompose() does.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/compose"
	"app/internal/domains"
	"app/internal/envvars"
	"app/models"
)

// a12bApplyNewServiceURLs applies the urls of a create. A rejected url answers
// 422 or 409 and leaves the caller to roll the create back.
func a12bApplyNewServiceURLs(r *web.Request, teamID int64, service *models.Service, body map[string]any) *web.Response {
	value, present := body["urls"]
	if !present || value == nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}

	errors, conflicts := a12bApplyServiceURLs(r.Context(), service, items, teamID, a12bBool(body["force_domain_override"]))
	if len(errors) > 0 {
		return a12bURLValidation(errors)
	}
	if len(conflicts) > 0 {
		return web.JSON(map[string]any{
			"message":   "Domain conflicts detected. Use force_domain_override=true to proceed.",
			"conflicts": conflicts,
			"warning":   "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.",
		}).WithStatus(http.StatusConflict)
	}

	return nil
}

// a12bURLValidation is the 422 of applyServiceUrls(): its errors are a plain
// list, not a field map.
func a12bURLValidation(errors []string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a12bApplyServiceURLs is applyServiceUrls(): it validates the whole list
// first, then sets the domain of every named container.
func a12bApplyServiceURLs(ctx context.Context, service *models.Service, items []any, teamID int64, force bool) ([]string, []map[string]any) {
	collected := make([]string, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		raw := a12bString(entry["url"])
		if strings.TrimSpace(raw) == "" {
			continue
		}
		raw = strings.TrimSuffix(strings.TrimPrefix(raw, ","), ",")
		for _, url := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(url); trimmed != "" {
				collected = append(collected, trimmed)
			}
		}
	}

	errors := domains.ValidateApplicationDomains(strings.Join(collected, ","))
	normalized := domains.NormalizeApplicationDomains(strings.Join(collected, ","))
	var list []string
	if normalized != nil {
		list = domains.ApplicationDomainList(*normalized)
	}
	if duplicates := a12bDuplicates(list); len(duplicates) > 0 && !force {
		errors = append(errors, "The current request contains conflicting URLs across containers: "+
			strings.Join(duplicates, ", ")+". Use force_domain_override=true to proceed.")
	}
	if len(errors) > 0 {
		return errors, nil
	}

	conflicts := make([]map[string]any, 0)
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := a12bString(entry["name"])
		if strings.TrimSpace(name) == "" {
			errors = append(errors, "Service container name is required to apply URLs.")

			continue
		}
		application, err := model.Query[models.ServiceApplication]().
			WhereEq("service_id", service.ID).WhereEq("name", name).WhereNull("deleted_at").First(ctx)
		if db.IsNotFound(err) {
			errors = append(errors, "Service container with '"+name+"' not found.")

			continue
		}
		if err != nil {
			errors = append(errors, fmt.Sprintf("load the container %s of service %s: %v", name, service.UUID, err))

			continue
		}

		raw := a12bString(entry["url"])
		var fqdn *string
		if strings.TrimSpace(raw) != "" {
			if trimmed := domains.NormalizeApplicationDomains(raw); trimmed != nil {
				fqdn = trimmed
			}
			candidates := domains.ApplicationDomainList(a12bStringOrEmpty(fqdn))
			found, hasConflicts := a12bDomainConflicts(ctx, teamID, candidates, application.UUID)
			if hasConflicts && !force {
				conflicts = append(conflicts, found...)

				continue
			}
		}

		if err := model.Update(ctx, &application, db.Values{"fqdn": a12bNullable(fqdn)}); err != nil {
			errors = append(errors, fmt.Sprintf("store the domain of %s: %v", name, err))

			continue
		}
		application.FQDN = fqdn
		if err := a12bUpdateComposeDomainVariables(ctx, service, &application); err != nil {
			errors = append(errors, err.Error())
		}
	}

	if len(errors) > 0 {
		return errors, nil
	}
	if len(conflicts) > 0 {
		return nil, conflicts
	}

	return nil, nil
}

// a12bUpdateComposeDomainVariables rewrites the SERVICE_URL_ and SERVICE_FQDN_
// pairs of a container after its domain changed, as updateCompose() does: only
// the pairs the compose file declares for that container are rewritten.
func a12bUpdateComposeDomainVariables(ctx context.Context, service *models.Service, application *models.ServiceApplication) error {
	declarations := a12bDomainDeclarations(service.DockerComposeRaw, application.Name)
	for _, declaration := range declarations {
		for _, key := range declaration.keys() {
			if _, err := db.Table("environment_variables").
				WhereEq("resourceable_type", models.ServiceMorphName).
				WhereEq("resourceable_id", service.ID).
				WhereEq("key", key).Delete(ctx); err != nil {
				return fmt.Errorf("delete the variable %s of service %s: %w", key, service.UUID, err)
			}
		}
	}
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" {
		return nil
	}

	first := domains.FirstDomainFromList(*application.FQDN)
	urlValue := domains.FqdnWithoutPort(first)
	hostValue := domains.HostWithoutPort(first)
	for _, declaration := range declarations {
		pairs := map[string]string{
			"SERVICE_URL_" + declaration.base:  urlValue,
			"SERVICE_FQDN_" + declaration.base: hostValue,
		}
		for _, port := range declaration.ports {
			pairs["SERVICE_URL_"+declaration.base+"_"+port] = urlValue + ":" + port
			pairs["SERVICE_FQDN_"+declaration.base+"_"+port] = hostValue + ":" + port
		}
		for key, value := range pairs {
			if err := a12bStoreDomainVariable(ctx, service, key, value); err != nil {
				return err
			}
		}
	}

	return nil
}

// a12bDomainDeclaration is one SERVICE_URL_/SERVICE_FQDN_ name of a container,
// with the ports the compose file declares for it.
type a12bDomainDeclaration struct {
	base  string
	ports []string
}

// keys are the variables the declaration owns.
func (d a12bDomainDeclaration) keys() []string {
	keys := []string{"SERVICE_URL_" + d.base, "SERVICE_FQDN_" + d.base}
	for _, port := range d.ports {
		keys = append(keys, "SERVICE_URL_"+d.base+"_"+port, "SERVICE_FQDN_"+d.base+"_"+port)
	}

	return keys
}

// a12bDomainDeclarations reads the SERVICE_URL_/SERVICE_FQDN_ declarations of
// one compose service, grouped by the name they use.
func a12bDomainDeclarations(raw, container string) []a12bDomainDeclaration {
	document, err := compose.ParseComposeDocument(raw)
	if err != nil {
		return nil
	}
	services, ok := document.Root["services"].(map[string]any)
	if !ok {
		return nil
	}
	service, ok := services[container].(map[string]any)
	if !ok {
		return nil
	}

	keys := make([]string, 0)
	switch environment := service["environment"].(type) {
	case map[string]any:
		for key := range environment {
			keys = append(keys, key)
		}
	case []any:
		for _, item := range environment {
			text, ok := item.(string)
			if !ok {
				continue
			}
			key, _, _ := strings.Cut(text, "=")
			keys = append(keys, strings.TrimSpace(key))
		}
	}
	sort.Strings(keys)

	byName := map[string]*a12bDomainDeclaration{}
	order := make([]string, 0, len(keys))
	for _, key := range keys {
		magic := envvars.ParseMagic(key)
		if magic.Command != "URL" && magic.Command != "FQDN" {
			continue
		}
		name := strings.ToLower(magic.Service)
		if name == "" {
			continue
		}
		declaration, exists := byName[name]
		if !exists {
			declaration = &a12bDomainDeclaration{base: magic.Service}
			byName[name] = declaration
			order = append(order, name)
		}
		if magic.Port != nil && !slices.Contains(declaration.ports, *magic.Port) {
			declaration.ports = append(declaration.ports, *magic.Port)
		}
	}

	result := make([]a12bDomainDeclaration, 0, len(order))
	for _, name := range order {
		result = append(result, *byName[name])
	}

	return result
}

// a12bStoreDomainVariable upserts one SERVICE_URL_/SERVICE_FQDN_ row.
func a12bStoreDomainVariable(ctx context.Context, service *models.Service, key, value string) error {
	id := service.ID
	morph := models.ServiceMorphName
	existing, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", service.ID).
		WhereEq("key", key).First(ctx)
	if err == nil {
		if err := model.Update(ctx, &existing, db.Values{"value": value}); err != nil {
			return fmt.Errorf("update the variable %s of service %s: %w", key, service.UUID, err)
		}

		return nil
	}
	if !db.IsNotFound(err) {
		return fmt.Errorf("load the variable %s of service %s: %w", key, service.UUID, err)
	}
	encrypted := a12bEncryptedValue(&value)
	variable := &models.EnvironmentVariable{
		Key:              key,
		Value:            &encrypted,
		ResourceableType: &morph,
		ResourceableID:   &id,
	}
	if err := model.Create(ctx, variable); err != nil {
		return fmt.Errorf("create the variable %s of service %s: %w", key, service.UUID, err)
	}

	return nil
}

// a12bDomainConflicts answers the conflicts of a set of candidate domains.
func a12bDomainConflicts(ctx context.Context, teamID int64, candidates []string, skipUUID string) ([]map[string]any, bool) {
	resources, err := a12bDomainResources(ctx, teamID)
	if err != nil {
		return nil, false
	}
	conflicts, hasConflicts := domains.FindDomainConflicts(candidates, resources, a12bInstanceFQDN(ctx), skipUUID)
	if !hasConflicts {
		return nil, false
	}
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
		if conflict.ResourceUUID == nil && conflict.ResourceType != "instance" {
			entry["resource_link"] = nil
		}
		if conflict.ServiceName != nil {
			entry["service_name"] = *conflict.ServiceName
		}
		payload = append(payload, entry)
	}

	return payload, true
}

// a12bDomainResources loads the resources of the team whose domains a conflict
// check compares against.
func a12bDomainResources(ctx context.Context, teamID int64) ([]domains.Resource, error) {
	applications, err := models.ApplicationsOwnedByTeam(teamID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}
	resources := make([]domains.Resource, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		entries := make([]domains.DomainEntry, 0, 2)
		for _, domain := range application.FQDNs() {
			if strings.TrimSpace(domain) == "" {
				continue
			}
			entries = append(entries, domains.DomainEntry{Domain: strings.TrimRight(domain, "/")})
		}
		resources = append(resources, domains.Resource{
			UUID:    application.UUID,
			Name:    application.Name,
			Type:    "application",
			Domains: entries,
		})
	}

	services, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
	}
	names := make(map[int64]string, len(services))
	ids := make([]int64, 0, len(services))
	for index := range services {
		names[services[index].ID] = services[index].Name
		ids = append(ids, services[index].ID)
	}
	if len(ids) == 0 {
		return resources, nil
	}

	serviceApplications, err := model.Query[models.ServiceApplication]().
		WhereIn("service_id", ids).WhereNull("deleted_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the service applications of team %d: %w", teamID, err)
	}
	for index := range serviceApplications {
		application := &serviceApplications[index]
		entries := make([]domains.DomainEntry, 0, 2)
		if application.FQDN != nil {
			for _, domain := range strings.Split(*application.FQDN, ",") {
				if strings.TrimSpace(domain) == "" {
					continue
				}
				entries = append(entries, domains.DomainEntry{Domain: strings.TrimRight(strings.TrimSpace(domain), "/")})
			}
		}
		resources = append(resources, domains.Resource{
			UUID:    application.UUID,
			Name:    names[application.ServiceID],
			Type:    "service",
			Domains: entries,
		})
	}

	return resources, nil
}

// a12bInstanceFQDN is the domain of the Coolify instance.
func a12bInstanceFQDN(ctx context.Context) string {
	settings, err := model.Query[models.InstanceSettings]().WhereEq("id", 0).First(ctx)
	if err != nil || settings.FQDN == nil {
		return ""
	}

	return *settings.FQDN
}

// a12bDomainErrors is ValidationPatterns::validateApplicationDomains().
func a12bDomainErrors(value string) []string {
	return domains.ValidateApplicationDomains(value)
}

// a12bDuplicates lists the values that appear more than once, sorted.
func a12bDuplicates(values []string) []string {
	counts := make(map[string]int, len(values))
	for _, value := range values {
		counts[value]++
	}
	duplicates := make([]string, 0)
	for value, count := range counts {
		if count > 1 {
			duplicates = append(duplicates, value)
		}
	}
	sort.Strings(duplicates)

	return duplicates
}

func a12bNullable(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func a12bStringOrEmpty(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
