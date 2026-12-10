package services

// A-12b: POST /api/v1/services. The create reads a one-click template or a
// compose file, then parses it into the containers of the stack, the way
// ServicesController::create_service() does.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/compose"
	"app/middleware"
	"app/models"
	"app/policies"
)

var (
	// a12bNamePattern is ValidationPatterns::NAME_PATTERN.
	a12bNamePattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	// a12bDescriptionPattern is ValidationPatterns::DESCRIPTION_PATTERN.
	a12bDescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\- _.,!?()'"+=*@/&]+$`)
)

// a12bCreateFields are the body keys that POST /services accepts.
var a12bCreateFields = []string{
	"type", "name", "description", "project_uuid", "environment_name",
	"environment_uuid", "server_uuid", "destination_uuid", "instant_deploy",
	"docker_compose_raw", "connect_to_docker_network", "urls",
	"force_domain_override", "is_container_label_escape_enabled",
	"redact_all_env_values_in_logs", "tags",
}

// a12bTemplatesThatNeedThePredefinedNetwork is
// NEEDS_TO_CONNECT_TO_PREDEFINED_NETWORK.
var a12bTemplatesThatNeedThePredefinedNetwork = map[string]bool{
	"pgadmin":       true,
	"databasus":     true,
	"redis-insight": true,
}

// Create answers POST /api/v1/services.
func Create(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	body, failure := a12bDecodeCreate(r)
	if failure != nil {
		return failure
	}

	token := middleware.CurrentAPIToken(r.Context())
	if a12bBool(body["instant_deploy"]) && (token == nil || (!token.Can("deploy") && !token.Can("root"))) {
		return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
	}

	if errors := a12bCreateErrors(body); len(errors) > 0 {
		return a12bValidation(errors)
	}
	if failure := a12bValidateTags(body); failure != nil {
		return failure
	}

	serviceType, _ := body["type"].(string)
	composeRaw, _ := body["docker_compose_raw"].(string)
	if strings.TrimSpace(serviceType) != "" && strings.TrimSpace(composeRaw) != "" {
		return web.JSON(map[string]any{
			"message": "You cannot provide both service type and docker_compose_raw. Use one or the other.",
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	environmentName, _ := body["environment_name"].(string)
	environmentUUID, _ := body["environment_uuid"].(string)
	if strings.TrimSpace(environmentName) == "" && strings.TrimSpace(environmentUUID) == "" {
		return web.JSON(map[string]any{
			"message": "You need to provide at least one of environment_name or environment_uuid.",
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	projectUUID, _ := body["project_uuid"].(string)
	serverUUID, _ := body["server_uuid"].(string)

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).WhereEq("uuid", projectUUID).First(r)
	if db.IsNotFound(err) {
		return a12bMessage(http.StatusNotFound, "Project not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the project of the create: %w", err))
	}

	environment, found, err := a12bEnvironment(r.Context(), project.ID, environmentName, environmentUUID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a12bMessage(http.StatusNotFound, "Environment not found.")
	}
	if err := auth.Authorize(r.Context(), policies.CreateServiceInEnvironment(&environment)); err != nil {
		return web.Fail(err)
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).WhereEq("uuid", serverUUID).With("settings").First(r)
	if db.IsNotFound(err) {
		return a12bMessage(http.StatusNotFound, "Server not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the server of the create: %w", err))
	}
	if err := auth.Authorize(r.Context(), policies.PlaceResource(&server)); err != nil {
		return web.Fail(err)
	}
	if !server.CanHostResources() {
		return a12bValidation(map[string][]string{
			"server_uuid": {"The specified server is configured as a build server and cannot host resources."},
		})
	}

	destination, failure := a12bDestination(r, &server, a12bString(body["destination_uuid"]))
	if failure != nil {
		return failure
	}

	if strings.TrimSpace(serviceType) != "" {
		return a12bCreateFromTemplate(r, teamID, body, &environment, &server, destination, serviceType)
	}

	return a12bCreateFromCompose(r, teamID, body, &environment, &server, destination, composeRaw)
}

// a12bCreateFromTemplate is the one-click branch of create_service().
func a12bCreateFromTemplate(r *web.Request, teamID int64, body map[string]any, environment *models.Environment, server *models.Server, destination a12bChosenDestination, serviceType string) *web.Response {
	templates, keys, _ := a12bServiceTemplates(r.Context())
	resolved := a12bResolveServiceTemplateKey(serviceType, templates)
	template, found := templates[resolved]
	if !found {
		return web.JSON(map[string]any{
			"message":             "Invalid service type.",
			"valid_service_types": keys,
		}).WithStatus(http.StatusNotFound)
	}
	if template.Compose == nil || strings.TrimSpace(*template.Compose) == "" {
		return web.JSON(map[string]any{
			"message":             "Service not found.",
			"valid_service_types": keys,
		}).WithStatus(http.StatusNotFound)
	}

	decoded, err := base64.StdEncoding.DecodeString(*template.Compose)
	if err != nil {
		return a12bValidation(map[string][]string{"docker_compose_raw": {"The docker_compose_raw should be base64 encoded."}})
	}
	dockerComposeRaw := string(decoded)
	if failure := a12bValidateCompose(r.Context(), dockerComposeRaw); failure != nil {
		return failure
	}

	serverID := server.ID
	destinationID := destination.ID
	destinationType := destination.Morph
	service := &models.Service{
		Name:             resolved + "-" + str.Random(10),
		DockerComposeRaw: dockerComposeRaw,
		EnvironmentID:    environment.ID,
		ServiceType:      &resolved,
		ServerID:         &serverID,
		DestinationID:    &destinationID,
		DestinationType:  &destinationType,
	}
	service.ConnectToDockerNetwork = a12bTemplatesThatNeedThePredefinedNetwork[resolved] || a12bBool(body["connect_to_docker_network"])
	if err := model.Create(r.Context(), service); err != nil {
		return web.Fail(fmt.Errorf("create the service of template %s: %w", resolved, err))
	}

	name, _ := body["name"].(string)
	if strings.TrimSpace(name) == "" {
		name = resolved + "-" + service.UUID
	}
	values := db.Values{"name": name}
	if description, present := body["description"]; present {
		values["description"] = a12bStringOrNil(description)
	}
	if err := model.Update(r.Context(), service, values); err != nil {
		return web.Fail(fmt.Errorf("name the service of template %s: %w", resolved, err))
	}
	service.Name = name
	if failure := a12bStoreCreateToggles(r, service, body); failure != nil {
		return failure
	}

	if template.Envs != nil {
		if failure := a12bCreateTemplateEnvs(r.Context(), service, *template.Envs); failure != nil {
			return failure
		}
	}

	if failure := a12bParseOrFail(r, service); failure != nil {
		return failure
	}
	if failure := a12bApplyPrerequisites(r.Context(), service, resolved); failure != nil {
		return failure
	}
	if failure := a12bApplyNewServiceURLs(r, teamID, service, body); failure != nil {
		a12bRollbackService(r.Context(), service)

		return failure
	}
	if failure := a12bAttachTags(r, service, body["tags"], teamID); failure != nil {
		return failure
	}
	if a12bBool(body["instant_deploy"]) {
		a12bDispatchLifecycle(r, service, "start", false, false)
	}

	return a12bCreated(r, teamID, service, resolved, a12bBool(body["instant_deploy"]))
}

// a12bCreateFromCompose is the docker_compose_raw branch of create_service().
func a12bCreateFromCompose(r *web.Request, teamID int64, body map[string]any, environment *models.Environment, server *models.Server, destination a12bChosenDestination, composeRaw string) *web.Response {
	decoded, ok := a12DecodeBase64Compose(&composeRaw)
	if !ok || decoded == nil {
		return a12bValidation(map[string][]string{"docker_compose_raw": {"The docker_compose_raw should be base64 encoded."}})
	}
	if failure := a12bValidateCompose(r.Context(), *decoded); failure != nil {
		return failure
	}

	name, _ := body["name"].(string)
	if strings.TrimSpace(name) == "" {
		name = "service-" + str.Random(10)
	}
	serverID := server.ID
	destinationID := destination.ID
	destinationType := destination.Morph
	service := &models.Service{
		Name:                   name,
		DockerComposeRaw:       *decoded,
		EnvironmentID:          environment.ID,
		ServerID:               &serverID,
		DestinationID:          &destinationID,
		DestinationType:        &destinationType,
		ConnectToDockerNetwork: a12bBool(body["connect_to_docker_network"]),
	}
	if description, present := body["description"]; present {
		service.Description = a12bStringOrNil(description)
	}
	if err := model.Create(r.Context(), service); err != nil {
		return web.Fail(fmt.Errorf("create the service of the request: %w", err))
	}
	if failure := a12bStoreCreateToggles(r, service, body); failure != nil {
		return failure
	}

	if failure := a12bParseOrFail(r, service); failure != nil {
		return failure
	}
	if failure := a12bApplyNewServiceURLs(r, teamID, service, body); failure != nil {
		a12bRollbackService(r.Context(), service)

		return failure
	}
	if failure := a12bAttachTags(r, service, body["tags"], teamID); failure != nil {
		return failure
	}
	if a12bBool(body["instant_deploy"]) {
		a12bDispatchLifecycle(r, service, "start", false, false)
	}

	return a12bCreated(r, teamID, service, "", a12bBool(body["instant_deploy"]))
}

// a12bCreated audits the create and answers the uuid and domains of the new
// service, as the controller does.
func a12bCreated(r *web.Request, teamID int64, service *models.Service, serviceType string, instantDeploy bool) *web.Response {
	audit.LogRequest(r, "api.service.created", map[string]any{
		"team_id":        teamID,
		"service_uuid":   service.UUID,
		"service_name":   service.Name,
		"service_type":   serviceType,
		"instant_deploy": instantDeploy,
	}, "info")

	domains, err := a12ServiceDomains(r.Context(), service.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"uuid": service.UUID, "domains": domains}).WithStatus(http.StatusCreated)
}

// a12bRollbackService removes a service whose create failed after its rows were
// written, as the DB::transaction of create_service() does.
func a12bRollbackService(ctx context.Context, service *models.Service) {
	applications, _ := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).Pluck[int64](ctx, "id")
	databases, _ := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).Pluck[int64](ctx, "id")
	for _, id := range applications {
		_, _ = db.Table("local_persistent_volumes").WhereEq("resource_type", models.ServiceApplicationMorphName).
			WhereEq("resource_id", id).Delete(ctx)
		_, _ = db.Table("local_file_volumes").WhereEq("resource_type", models.ServiceApplicationMorphName).
			WhereEq("resource_id", id).Delete(ctx)
	}
	for _, id := range databases {
		_, _ = db.Table("local_persistent_volumes").WhereEq("resource_type", models.ServiceDatabaseMorphName).
			WhereEq("resource_id", id).Delete(ctx)
		_, _ = db.Table("local_file_volumes").WhereEq("resource_type", models.ServiceDatabaseMorphName).
			WhereEq("resource_id", id).Delete(ctx)
	}
	_, _ = db.Table("service_applications").WhereEq("service_id", service.ID).Delete(ctx)
	_, _ = db.Table("service_databases").WhereEq("service_id", service.ID).Delete(ctx)
	_, _ = db.Table("environment_variables").
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", service.ID).Delete(ctx)
	_, _ = db.Table("services").WhereEq("id", service.ID).Delete(ctx)
}

// a12bParseOrFail parses the stored compose of a new or updated service.
func a12bParseOrFail(r *web.Request, service *models.Service) *web.Response {
	if err := a12bParseService(r.Context(), service); err != nil {
		return web.Fail(err)
	}

	return nil
}

// a12bValidateCompose runs validateDockerComposeForInjection(): the file must
// decode to YAML with a services section.
func a12bValidateCompose(_ context.Context, raw string) *web.Response {
	document, err := compose.ParseComposeDocument(raw)
	if err != nil {
		return a12bValidation(map[string][]string{
			"docker_compose_raw": {"Invalid YAML format: " + err.Error()},
		})
	}
	services, ok := document.Root["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return a12bValidation(map[string][]string{
			"docker_compose_raw": {`Docker Compose file must contain a "services" section`},
		})
	}

	return nil
}

// a12bCreateTemplateEnvs writes the env file of a template, generating the
// SERVICE_* values with generateEnvValue().
func a12bCreateTemplateEnvs(ctx context.Context, service *models.Service, encoded string) *web.Response {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	morph := models.ServiceMorphName
	for _, line := range strings.Split(string(decoded), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		stored := value
		if strings.Contains(value, "SERVICE_") {
			command := value
			if index := strings.Index(command, "SERVICE_"); index >= 0 {
				command = command[index+len("SERVICE_"):]
				if cut := strings.LastIndex(command, "_"); cut >= 0 {
					command = command[:cut]
				}
			}
			if generated, ok := a12bGenerateEnvValue(command); ok {
				stored = generated
			}
		}
		id := service.ID
		encrypted := a12bEncryptedValue(&stored)
		variable := &models.EnvironmentVariable{
			Key:              key,
			Value:            &encrypted,
			ResourceableType: &morph,
			ResourceableID:   &id,
		}
		existing, err := model.Query[models.EnvironmentVariable]().
			WhereEq("resourceable_type", morph).
			WhereEq("resourceable_id", service.ID).
			WhereEq("key", key).First(ctx)
		if err == nil {
			if err := model.Update(ctx, &existing, db.Values{"value": stored}); err != nil {
				return web.Fail(fmt.Errorf("update the template variable %s: %w", key, err))
			}

			continue
		}
		if !db.IsNotFound(err) {
			return web.Fail(fmt.Errorf("load the template variable %s: %w", key, err))
		}
		if err := model.Create(ctx, variable); err != nil {
			return web.Fail(fmt.Errorf("create the template variable %s: %w", key, err))
		}
	}

	return nil
}

// a12bApplyPrerequisites is applyServiceApplicationPrerequisites(): a few
// templates need gzip or the strip prefix off on one of their containers.
func a12bApplyPrerequisites(ctx context.Context, service *models.Service, serviceType string) *web.Response {
	disableGzip := map[string][]string{"beszel": {"beszel"}}
	disableStrip := map[string][]string{
		"appwrite": {"appwrite", "appwrite-console", "appwrite-realtime"},
		"rybbit":   {"rybbit_backend"},
	}
	for _, name := range disableGzip[serviceType] {
		application, err := model.Query[models.ServiceApplication]().
			WhereEq("service_id", service.ID).WhereEq("name", name).First(ctx)
		if err != nil {
			continue
		}
		if err := model.Update(ctx, &application, db.Values{"is_gzip_enabled": false}); err != nil {
			return web.Fail(fmt.Errorf("disable gzip on %s: %w", name, err))
		}
	}
	for _, name := range disableStrip[serviceType] {
		application, err := model.Query[models.ServiceApplication]().
			WhereEq("service_id", service.ID).WhereEq("name", name).First(ctx)
		if err != nil {
			continue
		}
		if err := model.Update(ctx, &application, db.Values{"is_stripprefix_enabled": false}); err != nil {
			return web.Fail(fmt.Errorf("disable the strip prefix on %s: %w", name, err))
		}
	}

	return nil
}

// a12bStoreCreateToggles stores the create flags the request sets. The columns
// default to true, so a false value must be written by the query builder: the
// model write skips a field that equals the row it holds.
func a12bStoreCreateToggles(r *web.Request, service *models.Service, body map[string]any) *web.Response {
	values := db.Values{}
	for _, field := range []string{"is_container_label_escape_enabled", "redact_all_env_values_in_logs"} {
		if value, present := body[field]; present {
			values[field] = a12bBool(value)
		}
	}
	if len(values) == 0 {
		return nil
	}
	if _, err := db.Table("services").WhereEq("id", service.ID).Update(r.Context(), values); err != nil {
		return web.Fail(fmt.Errorf("store the flags of service %s: %w", service.UUID, err))
	}
	// The parser reads the flags, so the row it holds must show what the table
	// now has.
	loaded, err := model.Find[models.Service](r.Context(), service.ID)
	if err != nil {
		return web.Fail(fmt.Errorf("reload service %s: %w", service.UUID, err))
	}
	*service = loaded

	return nil
}

// a12bChosenDestination is the destination a create runs on.
type a12bChosenDestination struct {
	ID    int64
	UUID  string
	Morph string
}

// a12bDestination picks the destination of a server, as create_service() does:
// one destination is used as is, several need a destination_uuid.
func a12bDestination(r *web.Request, server *models.Server, destinationUUID string) (a12bChosenDestination, *web.Response) {
	destinations, err := a12bDestinations(r.Context(), server.ID)
	if err != nil {
		return a12bChosenDestination{}, web.Fail(err)
	}
	if len(destinations) == 0 {
		return a12bChosenDestination{}, a12bMessage(http.StatusBadRequest, "Server has no destinations.")
	}
	if len(destinations) > 1 && strings.TrimSpace(destinationUUID) == "" {
		return a12bChosenDestination{}, a12bMessage(http.StatusBadRequest, "Server has multiple destinations and you do not set destination_uuid.")
	}
	if len(destinations) == 1 {
		return destinations[0], nil
	}
	for _, destination := range destinations {
		if destination.UUID == destinationUUID {
			return destination, nil
		}
	}

	return a12bChosenDestination{}, a12bValidation(map[string][]string{
		"destination_uuid": {"Provided destination_uuid does not belong to the specified server."},
	})
}

// a12bDestinations lists the destinations of a server, standalone first, as
// Server::destinations() concatenates them.
func a12bDestinations(ctx context.Context, serverID int64) ([]a12bChosenDestination, error) {
	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the destinations of server %d: %w", serverID, err)
	}
	destinations := make([]a12bChosenDestination, 0, len(standalone))
	for _, destination := range standalone {
		destinations = append(destinations, a12bChosenDestination{ID: destination.ID, UUID: destination.UUID, Morph: models.StandaloneDockerMorphName})
	}
	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the swarm destinations of server %d: %w", serverID, err)
	}
	for _, destination := range swarm {
		destinations = append(destinations, a12bChosenDestination{ID: destination.ID, UUID: destination.UUID, Morph: models.SwarmDockerMorphName})
	}

	return destinations, nil
}

// a12bEnvironment finds the environment of a project by name first, then by
// uuid, as create_service() does.
func a12bEnvironment(ctx context.Context, projectID int64, name, uuid string) (models.Environment, bool, error) {
	if strings.TrimSpace(name) != "" {
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", projectID).WhereEq("name", name).First(ctx)
		if err == nil {
			return environment, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Environment{}, false, fmt.Errorf("load the environment %q: %w", name, err)
		}
	}
	if strings.TrimSpace(uuid) != "" {
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", projectID).WhereEq("uuid", uuid).First(ctx)
		if err == nil {
			return environment, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Environment{}, false, fmt.Errorf("load the environment %q: %w", uuid, err)
		}
	}

	return models.Environment{}, false, nil
}

// a12bDecodeCreate reads the JSON body of the create, and answers the PHP
// "Invalid request." bodies.
func a12bDecodeCreate(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, a12bInvalidRequest("Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil || !utf8.Valid(raw) {
		return nil, a12bInvalidRequest("Invalid JSON.")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, a12bInvalidRequest("Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return nil, a12bInvalidRequest("Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, a12bInvalidRequest("Empty JSON.")
	}

	return body, nil
}

// a12bCreateErrors is the validator of create_service() with the messages of
// ValidationPatterns.
func a12bCreateErrors(body map[string]any) map[string][]string {
	errors := map[string][]string{}

	for field := range body {
		if !a12bFieldAllowed(field, a12bCreateFields) {
			errors[field] = []string{"This field is not allowed."}
		}
	}

	hasType := a12bString(body["type"]) != ""
	hasCompose := a12bString(body["docker_compose_raw"]) != ""
	if !hasType && !hasCompose {
		errors["type"] = []string{"The type field is required when docker compose raw is not present."}
		errors["docker_compose_raw"] = []string{"The docker compose raw field is required when type is not present."}
	}
	if _, present := body["project_uuid"]; !present || a12bString(body["project_uuid"]) == "" {
		errors["project_uuid"] = []string{"The project uuid field is required."}
	}
	if _, present := body["server_uuid"]; !present || a12bString(body["server_uuid"]) == "" {
		errors["server_uuid"] = []string{"The server uuid field is required."}
	}
	a12bValidateName(body, errors)
	a12bValidateDescription(body, errors)
	a12bValidateURLs(body, errors)

	return errors
}

func a12bFieldAllowed(field string, allowed []string) bool {
	for _, name := range allowed {
		if name == field {
			return true
		}
	}

	return false
}

// a12bValidateName applies ValidationPatterns::nameRules(false, 3, 255, false).
func a12bValidateName(body map[string]any, errors map[string][]string) {
	value, present := body["name"]
	if !present || value == nil {
		return
	}
	name, ok := value.(string)
	if !ok {
		errors["name"] = []string{"The name must be a string."}

		return
	}
	length := utf8.RuneCountInString(name)
	if length < 3 {
		errors["name"] = []string{"The name must be at least 3 characters."}

		return
	}
	if length > 255 {
		errors["name"] = []string{"The name may not be greater than 255 characters."}

		return
	}
	if !a12bNamePattern.MatchString(name) {
		errors["name"] = []string{"The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +"}
	}
}

// a12bValidateDescription applies ValidationPatterns::descriptionRules().
func a12bValidateDescription(body map[string]any, errors map[string][]string) {
	value, present := body["description"]
	if !present || value == nil {
		return
	}
	description, ok := value.(string)
	if !ok {
		errors["description"] = []string{"The description must be a string."}

		return
	}
	if utf8.RuneCountInString(description) > 255 {
		errors["description"] = []string{"The description may not be greater than 255 characters."}

		return
	}
	if !a12bDescriptionPattern.MatchString(description) {
		errors["description"] = []string{"The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &"}
	}
}

// a12bValidateURLs applies the urls rules of both branches of create_service().
func a12bValidateURLs(body map[string]any, errors map[string][]string) {
	value, present := body["urls"]
	if !present || value == nil {
		return
	}
	items, ok := value.([]any)
	if !ok {
		errors["urls"] = []string{"The urls must be an array."}

		return
	}
	for index, item := range items {
		field := fmt.Sprintf("urls.%d", index)
		entry, ok := item.(map[string]any)
		if !ok {
			errors[field] = []string{"The " + field + " must be an array."}

			continue
		}
		for name := range entry {
			if name != "name" && name != "url" {
				errors[field] = []string{"An item in the urls array has invalid fields. Only name and url fields are supported."}
			}
		}
		if _, present := entry["name"]; !present || a12bString(entry["name"]) == "" {
			errors[field+".name"] = []string{"The " + field + ".name field is required."}
		}
		if url, ok := entry["url"].(string); ok && url != "" {
			for _, message := range a12bDomainErrors(url) {
				errors[field+".url"] = append(errors[field+".url"], message)
			}
		}
	}
}

// a12bInvalidRequest is the PHP "Invalid request." body.
func a12bInvalidRequest(reason string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// a12bMessage is a JSON error with one message.
func a12bMessage(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a12bValidation is the PHP 422 body of a failed validator.
func a12bValidation(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a12bString reads a string field of the body.
func a12bString(value any) string {
	text, _ := value.(string)

	return text
}

func a12bStringOrNil(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}

func a12bBool(value any) bool {
	flag, _ := value.(bool)

	return flag
}

// a12bValidateTags is validateTagsParameter(): a tag name is a string of at
// least two characters after sanitizing.
func a12bValidateTags(body map[string]any) *web.Response {
	value, present := body["tags"]
	if !present || value == nil {
		return nil
	}
	names, ok := value.([]any)
	if !ok {
		return a12bValidation(map[string][]string{"tags": {"The tags must be an array."}})
	}
	for _, raw := range names {
		name, ok := raw.(string)
		if !ok {
			return a12bValidation(map[string][]string{"tags": {"Each tag must be a string."}})
		}
		if utf8.RuneCountInString(strings.TrimSpace(a12bStripHTML(name))) < 2 {
			return a12bValidation(map[string][]string{"tags": {"Each tag name must be at least 2 characters after sanitization."}})
		}
	}

	return nil
}

// a12bAttachTags links the tags of the request to the service, creating the
// missing ones of the team.
func a12bAttachTags(r *web.Request, service *models.Service, value any, teamID int64) *web.Response {
	names, ok := value.([]any)
	if !ok || len(names) == 0 {
		return nil
	}
	for _, raw := range names {
		name, _ := raw.(string)
		name = strings.ToLower(strings.TrimSpace(a12bStripHTML(name)))
		if name == "" {
			continue
		}
		tag, _, err := model.FirstOrCreate[models.Tag](r.Context(), db.Values{"team_id": teamID, "name": name}, db.Values{})
		if err != nil {
			return web.Fail(fmt.Errorf("create the tag %q: %w", name, err))
		}
		exists, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_type", models.ServiceMorphName).
			WhereEq("taggable_id", service.ID).Exists(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("check the tag %q of service %s: %w", name, service.UUID, err))
		}
		if exists {
			continue
		}
		if err := db.Table("taggables").Insert(r.Context(), db.Values{
			"tag_id":        tag.ID,
			"taggable_type": models.ServiceMorphName,
			"taggable_id":   service.ID,
		}); err != nil {
			return web.Fail(fmt.Errorf("link the tag %q to service %s: %w", name, service.UUID, err))
		}
	}

	return nil
}

// a12bStripHTML removes tags the way PHP strip_tags does for a tag name.
func a12bStripHTML(value string) string {
	var builder strings.Builder
	inTag := false
	for _, char := range value {
		switch {
		case char == '<':
			inTag = true
		case char == '>':
			inTag = false
		case !inTag:
			builder.WriteRune(char)
		}
	}

	return builder.String()
}
