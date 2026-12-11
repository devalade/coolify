package servertransfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/phpserialize"
	"app/models"
)

// importProjects imports the projects of the bundle with their environments and
// the resources of each environment.
func (im *e20cImporter) importProjects(ctx context.Context, created map[string]int) error {
	for _, projectPayload := range e20cMaps(e20Get(im.bundle, "projects")) {
		project, err := im.importProject(ctx, projectPayload, created)
		if err != nil {
			return err
		}
		for _, environmentPayload := range e20cMaps(projectPayload["environments"]) {
			environment, err := im.importEnvironment(ctx, environmentPayload, project, created)
			if err != nil {
				return err
			}
			for _, applicationPayload := range e20cMaps(environmentPayload["applications"]) {
				application, err := im.importApplication(ctx, applicationPayload, environment, created)
				if err != nil {
					return err
				}
				im.applicationMap[e20cString(applicationPayload["uuid"])] = application
				created["applications"]++
				created["previews"] += len(e20cMaps(applicationPayload["previews"]))
			}
			for _, databasePayload := range e20cMaps(environmentPayload["databases"]) {
				database, err := im.importDatabase(ctx, databasePayload, environment, created)
				if err != nil {
					return err
				}
				if database != nil {
					im.databaseMap[e20cString(databasePayload["uuid"])] = *database
				}
				created["databases"]++
			}
			for _, servicePayload := range e20cMaps(environmentPayload["services"]) {
				service, err := im.importService(ctx, servicePayload, environment, created)
				if err != nil {
					return err
				}
				im.serviceMap[e20cString(servicePayload["uuid"])] = service
				created["services"]++
			}
			if err := im.importCanvasPositions(ctx, e20cMap(environmentPayload["canvas_positions"]), environment); err != nil {
				return err
			}
			if err := im.importResourceLinks(ctx, e20cMaps(environmentPayload["resource_links"]), environment); err != nil {
				return err
			}
		}
	}

	return nil
}

// e20cProject is the state of an imported project.
type e20cProject struct {
	ID     int64
	UUID   string
	TeamID int64
}

// importProject imports one project, or reuses the project of the team that has
// the same uuid.
func (im *e20cImporter) importProject(ctx context.Context, payload map[string]any, created map[string]int) (*e20cProject, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	existing, err := e20cFirst[models.Project](ctx, model.Query[models.Project]().
		WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
	if err != nil {
		return nil, err
	}
	icon := e20cMap(payload["icon"])
	if existing != nil {
		if err := im.importProjectSharedEnvVars(ctx, e20cMaps(payload["shared_environment_variables"]), existing.ID, im.opts.TeamID); err != nil {
			return nil, err
		}
		if icon != nil && (existing.IconPath == nil || *existing.IconPath == "") {
			im.pendingProjectIcons = append(im.pendingProjectIcons, e20cProjectIcon{ProjectID: existing.ID, ProjectUUID: existing.UUID, ProjectName: existing.Name, Icon: icon})
		}

		return &e20cProject{ID: existing.ID, UUID: existing.UUID, TeamID: existing.TeamID}, nil
	}
	exists, err := e20cExists(ctx, "projects", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	name := e20cString(payload["name"])
	if name == "" {
		name = "project-" + uuid
	}
	values, err := e20cRow(models.Project{}, map[string]any{
		"uuid":        uuid,
		"name":        name,
		"description": payload["description"],
		"team_id":     im.opts.TeamID,
	})
	if err != nil {
		return nil, err
	}
	id, err := db.Table("projects").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert project %s: %w", uuid, err)
	}
	created["projects"]++

	// The PHP creating hook writes the settings row of a project.
	if _, err := db.Table("project_settings").InsertGetID(ctx, db.Values{"project_id": id}); err != nil {
		return nil, fmt.Errorf("create the settings of project %d: %w", id, err)
	}
	// The PHP creating hook of a project writes its first environment.
	if _, err := db.Table("environments").InsertGetID(ctx, db.Values{
		"uuid": e20cNewID(), "name": "production", "project_id": id,
	}); err != nil {
		return nil, fmt.Errorf("create the first environment of project %d: %w", id, err)
	}
	if err := im.importProjectSharedEnvVars(ctx, e20cMaps(payload["shared_environment_variables"]), id, im.opts.TeamID); err != nil {
		return nil, err
	}
	if icon != nil {
		im.pendingProjectIcons = append(im.pendingProjectIcons, e20cProjectIcon{ProjectID: id, ProjectUUID: uuid, ProjectName: name, Icon: icon})
	}

	return &e20cProject{ID: id, UUID: uuid, TeamID: im.opts.TeamID}, nil
}

// importEnvironment imports one environment of a project.
func (im *e20cImporter) importEnvironment(ctx context.Context, payload map[string]any, project *e20cProject, created map[string]int) (*e20cEnvironment, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	byUUID, err := e20cFirst[models.Environment](ctx, model.Query[models.Environment]().
		WhereEq("uuid", uuid).WhereEq("project_id", project.ID))
	if err != nil {
		return nil, err
	}
	if byUUID != nil {
		if err := im.importEnvironmentSharedEnvVars(ctx, e20cMaps(payload["shared_environment_variables"]), byUUID.ID, project.TeamID); err != nil {
			return nil, err
		}

		return &e20cEnvironment{ID: byUUID.ID, UUID: byUUID.UUID, Name: byUUID.Name, TeamID: project.TeamID}, nil
	}

	name := e20cString(payload["name"])
	if name == "" {
		name = "production"
	}
	byName, err := e20cFirst[models.Environment](ctx, model.Query[models.Environment]().
		WhereEq("project_id", project.ID).WhereEq("name", name))
	if err != nil {
		return nil, err
	}
	if byName != nil {
		if im.opts.PreserveUUIDs && uuid != "" {
			exists, err := e20cExists(ctx, "environments", db.Values{"uuid": uuid})
			if err != nil {
				return nil, err
			}
			if !exists {
				if _, err := db.Table("environments").Where("id", "=", byName.ID).Update(ctx, db.Values{"uuid": uuid}); err != nil {
					return nil, err
				}
				byName.UUID = uuid
			}
		}
		if description := e20cString(payload["description"]); description != "" {
			if _, err := db.Table("environments").Where("id", "=", byName.ID).Update(ctx, db.Values{"description": description}); err != nil {
				return nil, err
			}
		}
		if err := im.importEnvironmentSharedEnvVars(ctx, e20cMaps(payload["shared_environment_variables"]), byName.ID, project.TeamID); err != nil {
			return nil, err
		}

		return &e20cEnvironment{ID: byName.ID, UUID: byName.UUID, Name: byName.Name, TeamID: project.TeamID}, nil
	}
	exists, err := e20cExists(ctx, "environments", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	values, err := e20cRow(models.Environment{}, map[string]any{
		"uuid":        uuid,
		"name":        name,
		"description": payload["description"],
		"project_id":  project.ID,
	})
	if err != nil {
		return nil, err
	}
	id, err := db.Table("environments").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert environment %s: %w", uuid, err)
	}
	created["environments"]++
	if err := im.importEnvironmentSharedEnvVars(ctx, e20cMaps(payload["shared_environment_variables"]), id, project.TeamID); err != nil {
		return nil, err
	}

	return &e20cEnvironment{ID: id, UUID: uuid, Name: name, TeamID: project.TeamID}, nil
}

func (im *e20cImporter) importProjectSharedEnvVars(ctx context.Context, variables []map[string]any, projectID, teamID int64) error {
	for _, variable := range variables {
		key := e20cString(variable["key"])
		exists, err := e20cExists(ctx, "shared_environment_variables", db.Values{
			"type": "project", "project_id": projectID, "key": key,
		})
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if err := im.createSharedVariable(ctx, variable, map[string]any{"type": "project", "project_id": projectID, "team_id": teamID}); err != nil {
			return err
		}
	}

	return nil
}

func (im *e20cImporter) importEnvironmentSharedEnvVars(ctx context.Context, variables []map[string]any, environmentID, teamID int64) error {
	for _, variable := range variables {
		key := e20cString(variable["key"])
		exists, err := e20cExists(ctx, "shared_environment_variables", db.Values{
			"type": "environment", "environment_id": environmentID, "key": key,
		})
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if err := im.createSharedVariable(ctx, variable, map[string]any{"type": "environment", "environment_id": environmentID, "team_id": teamID}); err != nil {
			return err
		}
	}

	return nil
}

// importCanvasPositions moves positions that are keyed by a source uuid to the
// uuids that the resources got here.
func (im *e20cImporter) importCanvasPositions(ctx context.Context, positions map[string]any, environment *e20cEnvironment) error {
	imported := map[string]any{}
	for uuid, position := range positions {
		if resource, ok := im.applicationMap[uuid]; ok {
			imported[resource.UUID] = position
			continue
		}
		if resource, ok := im.databaseMap[uuid]; ok {
			imported[resource.UUID] = position
			continue
		}
		if resource, ok := im.serviceMap[uuid]; ok {
			imported[resource.UUID] = position
		}
	}
	if len(imported) == 0 {
		return nil
	}

	existing, err := db.Table("environments").Where("id", "=", environment.ID).Value[*db.JSON[map[string]any]](ctx, "canvas_positions")
	if err != nil && !e20bNotFound(err) {
		return err
	}
	merged := map[string]any{}
	if existing != nil {
		for key, value := range existing.V {
			merged[key] = value
		}
	}
	for key, value := range imported {
		merged[key] = value
	}
	_, err = db.Table("environments").Where("id", "=", environment.ID).Update(ctx, db.Values{"canvas_positions": db.NewJSON(merged)})

	return err
}

// importResourceLinks imports the links that a user drew between two resources
// of the environment.
func (im *e20cImporter) importResourceLinks(ctx context.Context, links []map[string]any, environment *e20cEnvironment) error {
	for _, link := range links {
		source := im.linkedResource(ctx, e20cMap(link["source"]))
		target := im.linkedResource(ctx, e20cMap(link["target"]))
		if source == nil || target == nil || (source.ID == target.ID && source.Morph == target.Morph) || source.EnvironmentID != environment.ID || target.EnvironmentID != environment.ID {
			im.warnings = append(im.warnings, "A link between resources on the canvas of environment "+environment.Name+" was not imported, because one of its resources was not imported.")
			continue
		}
		attributes := db.Values{
			"environment_id": environment.ID,
			"source_type":    source.Morph,
			"source_id":      source.ID,
			"target_type":    target.Morph,
			"target_id":      target.ID,
		}
		exists, err := e20cExists(ctx, "resource_links", attributes)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		label := strings.TrimSpace(e20cString(link["label"]))
		var labelValue any
		if label != "" {
			if utf8.RuneCountInString(label) > 64 {
				label = string([]rune(label)[:64])
			}
			labelValue = label
		}
		attributes["label"] = labelValue
		attributes["created_by"] = nil
		uuid := e20cString(link["uuid"])
		if im.opts.PreserveUUIDs && uuid != "" {
			exists, err := e20cExists(ctx, "resource_links", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if !exists {
				attributes["uuid"] = uuid
			}
		}
		if _, ok := attributes["uuid"]; !ok {
			attributes["uuid"] = e20cNewID()
		}
		if _, err := db.Table("resource_links").InsertGetID(ctx, attributes); err != nil {
			return fmt.Errorf("insert resource link: %w", err)
		}
	}

	return nil
}

// e20cLinkedResource is a link end with the environment it belongs to.
type e20cLinkedResource struct {
	ID            int64
	EnvironmentID int64
	Morph         string
}

func (im *e20cImporter) linkedResource(ctx context.Context, end map[string]any) *e20cLinkedResource {
	uuid := e20cString(end["uuid"])
	var resource e20cResource
	table := ""
	switch e20cString(end["kind"]) {
	case "application":
		resource, _ = im.applicationMap[uuid]
		table = "applications"
	case "database":
		resource, _ = im.databaseMap[uuid]
		for _, dbModel := range e20cDatabaseModels() {
			if dbModel.Morph == resource.Morph {
				table = dbModel.Table
			}
		}
	case "service":
		resource, _ = im.serviceMap[uuid]
		table = "services"
	default:
		return nil
	}
	if resource.ID == 0 {
		return nil
	}
	environmentID := im.environmentOf(ctx, table, resource.ID)

	return &e20cLinkedResource{ID: resource.ID, EnvironmentID: environmentID, Morph: resource.Morph}
}

// environmentOf reads the environment of a resource row.
func (im *e20cImporter) environmentOf(ctx context.Context, table string, id int64) int64 {
	if table == "" {
		return 0
	}
	value, err := db.Table(table).Where("id", "=", id).Value[int64](ctx, "environment_id")
	if err != nil {
		return 0
	}

	return value
}

// e20cApplicationPayload is the state of an imported application.
type e20cApplicationPayload struct {
	Values   db.Values
	UUID     string
	Name     string
	Source   map[string]any
	Warnings []string
}

// e20cTextForHook turns the pointer columns that the application hook normalizes into text.
func e20cTextForHook(values db.Values) {
	for _, column := range []string{"fqdn", "custom_network_aliases", "watch_paths"} {
		if text, ok := values[column].(*string); ok && text != nil {
			values[column] = *text
		}
	}
}

// importApplication writes an application and its children.
func (im *e20cImporter) importApplication(ctx context.Context, payload map[string]any, environment *e20cEnvironment, created map[string]int) (e20cResource, error) {
	destination, err := im.resolveDestination(payload["destination_uuid"])
	if err != nil {
		return e20cResource{}, err
	}
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	uuid, err = im.resolveResourceUUID(ctx, "applications", uuid, "application")
	if err != nil {
		return e20cResource{}, err
	}

	attributes := e20cMapCopy(e20cMap(payload["attributes"]))
	for _, column := range []string{"id", "environment_id", "destination_id", "destination_type", "source_id", "source_type", "private_key_id"} {
		delete(attributes, column)
	}
	if !e20cBool(payload["checks_health_check_response_text"]) {
		attributes["health_check_response_text"] = nil
	}
	attributes["uuid"] = uuid
	attributes["environment_id"] = environment.ID
	attributes["destination_id"] = destination.ID
	attributes["destination_type"] = destination.Type
	status := "exited"
	if im.opts.AdoptMode {
		if text := e20cString(attributes["status"]); text != "" {
			status = text
		}
	}
	attributes["status"] = status
	e20cNormalizeApplicationAttributes(attributes)

	values, err := e20cRow(models.Application{}, attributes)
	if err != nil {
		return e20cResource{}, fmt.Errorf("application %s: %w", uuid, err)
	}

	source := e20cMap(payload["source"])
	if err := im.relinkApplicationSource(ctx, values, source); err != nil {
		return e20cResource{}, err
	}
	if keyID, ok := im.privateKeyMap[e20cString(payload["private_key_uuid"])]; ok {
		values["private_key_id"] = keyID
	}
	name := e20cString(values["name"])
	if name == "" {
		name = uuid
	}
	sourceMissing := e20cBool(payload["had_git_source"]) && values["source_id"] == nil
	if sourceMissing || e20cBool(source["system_wide"]) {
		im.gitSourceApplications = append(im.gitSourceApplications, uuid)
	}
	if sourceMissing {
		label := "git source"
		switch e20cString(source["type"]) {
		case "github_app":
			label = "GitHub App"
		case "gitlab_app":
			label = "GitLab App"
		case "gitea_app":
			label = "Gitea App"
		}
		im.warnings = append(im.warnings, "Application "+name+": its "+label+" was not found on this instance; set the source again.")
	}
	if e20cBool(payload["had_private_key"]) && values["private_key_id"] == nil {
		im.warnings = append(im.warnings, "Application "+name+": its private key was not found on this instance; select the private key again.")
	}

	// The saving hook of the model normalizes the domains, commands, and
	// status of the row, exactly as the PHP import gets through save().
	application := models.Application{}
	e20cPopulate(&application, values)
	updatingValues := db.Values{}
	for column, value := range values {
		updatingValues[column] = value
	}
	// The hook reads these columns as text. A pointer would skip the normalization, and the row would keep the
	// bundle's comma list, which the PHP deploy reads as no aliases (it stores a JSON array).
	e20cTextForHook(updatingValues)
	if err := application.Updating(ctx, updatingValues); err != nil {
		return e20cResource{}, fmt.Errorf("normalize application %s: %w", uuid, err)
	}
	for column, value := range updatingValues {
		values[column] = value
	}
	if application.NoindexDomains != nil {
		empty := db.NewJSON([]string{})
		switch column := values["noindex_domains"].(type) {
		case *db.JSON[[]string]:
			if column == nil {
				values["noindex_domains"] = &empty
			}
		case nil:
			values["noindex_domains"] = &empty
		}
	}
	for _, column := range []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"} {
		if values[column] == nil {
			secret := crypt.Encrypted[string]{Value: e20cRandomSecret()}
			values[column] = &secret
		}
	}

	id, err := db.Table("applications").InsertGetID(ctx, values)
	if err != nil {
		return e20cResource{}, fmt.Errorf("insert application %s: %w", uuid, err)
	}
	resource := e20cResource{ID: id, UUID: uuid, Morph: (&models.Application{}).MorphName()}

	if _, err := db.Table("application_settings").InsertGetID(ctx, db.Values{"application_id": id}); err != nil {
		return e20cResource{}, fmt.Errorf("create the settings of application %d: %w", id, err)
	}
	settings := e20cMap(payload["settings"])
	delete(settings, "id")
	delete(settings, "application_id")
	settingsValues, err := e20cRow(models.ApplicationSetting{}, settings)
	if err != nil {
		return e20cResource{}, err
	}
	if len(settingsValues) > 0 {
		if _, err := db.Table("application_settings").Where("application_id", "=", id).Update(ctx, settingsValues); err != nil {
			return e20cResource{}, err
		}
	}

	// The PHP creating hook gives a Nixpacks application a default variable,
	// which consumes an id before the import replaces the variables.
	if e20cString(attributes["build_pack"]) == "nixpacks" {
		if err := im.insertDefaultNixpacksVariable(ctx, resource); err != nil {
			return e20cResource{}, err
		}
	}
	if _, err := db.Exec(ctx, "delete from environment_variables where resourceable_type = ? and resourceable_id = ?", resource.Morph, id); err != nil {
		return e20cResource{}, err
	}
	if err := im.importEnvVars(ctx, e20cMaps(payload["environment_variables"]), resource, false); err != nil {
		return e20cResource{}, err
	}
	if err := im.importEnvVars(ctx, e20cMaps(payload["environment_variables_preview"]), resource, true); err != nil {
		return e20cResource{}, err
	}
	if err := im.importPersistentStorages(ctx, e20cMaps(payload["persistent_storages"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importFileStorages(ctx, e20cMaps(payload["file_storages"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importScheduledTasks(ctx, e20cMaps(payload["scheduled_tasks"]), "application", id); err != nil {
		return e20cResource{}, err
	}
	if err := im.importTags(ctx, e20cMaps(payload["tags"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importPreviews(ctx, e20cMaps(payload["previews"]), resource, environment); err != nil {
		return e20cResource{}, err
	}
	if err := im.importSecretManagerLink(ctx, e20cMap(payload["secret_manager_link"]), resource, "Application "+name); err != nil {
		return e20cResource{}, err
	}

	return resource, nil
}

// relinkApplicationSource resolves the git source of an application.
func (im *e20cImporter) relinkApplicationSource(ctx context.Context, values db.Values, source map[string]any) error {
	uuid := e20cString(source["uuid"])
	if uuid == "" {
		return nil
	}
	var id int64
	var morph string
	switch e20cString(source["type"]) {
	case "github_app":
		morph = (&models.GithubApp{}).MorphName()
		if mapped, ok := im.githubAppMap[uuid]; ok {
			id = mapped
		} else {
			app, err := e20cFirst[models.GithubApp](ctx, model.Query[models.GithubApp]().
				WhereEq("uuid", uuid).WhereEq("is_system_wide", true))
			if err != nil {
				return err
			}
			if app == nil {
				app, err = e20cFirst[models.GithubApp](ctx, model.Query[models.GithubApp]().
					WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
				if err != nil {
					return err
				}
			}
			if app != nil {
				id = app.ID
			}
		}
	case "gitlab_app":
		morph = (&models.GitlabApp{}).MorphName()
		if mapped, ok := im.gitlabAppMap[uuid]; ok {
			id = mapped
		} else {
			app, err := e20cFirst[models.GitlabApp](ctx, model.Query[models.GitlabApp]().
				WhereEq("uuid", uuid).WhereEq("is_system_wide", true))
			if err != nil {
				return err
			}
			if app == nil {
				app, err = e20cFirst[models.GitlabApp](ctx, model.Query[models.GitlabApp]().
					WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
				if err != nil {
					return err
				}
			}
			if app != nil {
				id = app.ID
			}
		}
	case "gitea_app":
		morph = (&models.GiteaApp{}).MorphName()
		if mapped, ok := im.giteaAppMap[uuid]; ok {
			id = mapped
		} else {
			app, err := e20cFirst[models.GiteaApp](ctx, model.Query[models.GiteaApp]().
				WhereEq("uuid", uuid).WhereEq("is_system_wide", true))
			if err != nil {
				return err
			}
			if app == nil {
				app, err = e20cFirst[models.GiteaApp](ctx, model.Query[models.GiteaApp]().
					WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
				if err != nil {
					return err
				}
			}
			if app != nil {
				id = app.ID
			}
		}
	default:
		return nil
	}
	if id != 0 {
		values["source_type"] = morph
		values["source_id"] = id
	}

	return nil
}

// resolveResourceUUID returns the uuid that the row can use: the original one,
// or a new one when it is taken outside adopt mode.
func (im *e20cImporter) resolveResourceUUID(ctx context.Context, table, uuid, label string) (string, error) {
	exists, err := e20cExists(ctx, table, db.Values{"uuid": uuid})
	if err != nil {
		return "", err
	}
	if !exists {
		return uuid, nil
	}
	if im.opts.AdoptMode {
		return "", fmt.Errorf("the %s UUID %s cannot be used on this instance. Adopt mode needs the same UUID to keep the running containers. If you deleted the %s on this instance, delete it permanently first", label, uuid, label)
	}

	return e20cNewID(), nil
}

// importDatabase writes a standalone database and its children.
func (im *e20cImporter) importDatabase(ctx context.Context, payload map[string]any, environment *e20cEnvironment, created map[string]int) (*e20cResource, error) {
	kind := e20cString(payload["type"])
	if kind == "" {
		kind = "StandalonePostgresql"
	}
	databaseModel, known := e20cDatabaseModels()[kind]
	if !known {
		return nil, fmt.Errorf("unsupported database type: %s", kind)
	}
	destination, err := im.resolveDestination(payload["destination_uuid"])
	if err != nil {
		return nil, err
	}
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	uuid, err = im.resolveResourceUUID(ctx, databaseModel.Table, uuid, "database")
	if err != nil {
		return nil, err
	}

	attributes := e20cMapCopy(e20cMap(payload["attributes"]))
	for _, column := range []string{"id", "environment_id", "destination_id", "destination_type"} {
		delete(attributes, column)
	}
	attributes["uuid"] = uuid
	attributes["environment_id"] = environment.ID
	attributes["destination_id"] = destination.ID
	attributes["destination_type"] = destination.Type
	status := "exited"
	if im.opts.AdoptMode {
		if text := e20cString(attributes["status"]); text != "" {
			status = text
		}
	}
	attributes["status"] = status
	values, err := e20cRow(databaseModel.Prototype, attributes)
	if err != nil {
		return nil, fmt.Errorf("database %s: %w", uuid, err)
	}
	id, err := db.Table(databaseModel.Table).InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert database %s: %w", uuid, err)
	}
	resource := e20cResource{ID: id, UUID: uuid, Morph: databaseModel.Morph}

	if err := im.importEnvVars(ctx, e20cMaps(payload["environment_variables"]), resource, false); err != nil {
		return nil, err
	}
	if err := im.importPersistentStorages(ctx, e20cMaps(payload["persistent_storages"]), resource); err != nil {
		return nil, err
	}
	if err := im.importFileStorages(ctx, e20cMaps(payload["file_storages"]), resource); err != nil {
		return nil, err
	}
	if err := im.importTags(ctx, e20cMaps(payload["tags"]), resource); err != nil {
		return nil, err
	}
	if err := im.importScheduledBackups(ctx, e20cMaps(payload["scheduled_backups"]), resource); err != nil {
		return nil, err
	}
	if err := im.importSecretManagerLink(ctx, e20cMap(payload["secret_manager_link"]), resource, "Database "+e20cString(values["name"])); err != nil {
		return nil, err
	}

	return &resource, nil
}

// importService writes a service and its nested applications and databases.
func (im *e20cImporter) importService(ctx context.Context, payload map[string]any, environment *e20cEnvironment, created map[string]int) (e20cResource, error) {
	destination, err := im.resolveDestination(payload["destination_uuid"])
	if err != nil {
		return e20cResource{}, err
	}
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	uuid, err = im.resolveResourceUUID(ctx, "services", uuid, "service")
	if err != nil {
		return e20cResource{}, err
	}
	attributes := e20cMapCopy(e20cMap(payload["attributes"]))
	for _, column := range []string{"id", "environment_id", "destination_id", "destination_type", "server_id"} {
		delete(attributes, column)
	}
	attributes["uuid"] = uuid
	attributes["environment_id"] = environment.ID
	attributes["server_id"] = im.serverID
	attributes["destination_id"] = destination.ID
	attributes["destination_type"] = destination.Type
	values, err := e20cRow(models.Service{}, attributes)
	if err != nil {
		return e20cResource{}, fmt.Errorf("service %s: %w", uuid, err)
	}
	if text := e20cString(values["name"]); text == "" {
		values["name"] = "service-" + uuid
	}
	id, err := db.Table("services").InsertGetID(ctx, values)
	if err != nil {
		return e20cResource{}, fmt.Errorf("insert service %s: %w", uuid, err)
	}
	resource := e20cResource{ID: id, UUID: uuid, Morph: (&models.Service{}).MorphName()}

	if err := im.importEnvVars(ctx, e20cMaps(payload["environment_variables"]), resource, false); err != nil {
		return e20cResource{}, err
	}
	if err := im.importScheduledTasks(ctx, e20cMaps(payload["scheduled_tasks"]), "service", id); err != nil {
		return e20cResource{}, err
	}
	if err := im.importTags(ctx, e20cMaps(payload["tags"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importSecretManagerLink(ctx, e20cMap(payload["secret_manager_link"]), resource, "Service "+e20cString(values["name"])); err != nil {
		return e20cResource{}, err
	}
	for _, applicationPayload := range e20cMaps(payload["applications"]) {
		application, err := im.importServiceApplication(ctx, applicationPayload, resource)
		if err != nil {
			return e20cResource{}, err
		}
		im.serviceAppMap[e20cString(applicationPayload["uuid"])] = application
	}
	for _, databasePayload := range e20cMaps(payload["databases"]) {
		database, err := im.importServiceDatabase(ctx, databasePayload, resource)
		if err != nil {
			return e20cResource{}, err
		}
		im.serviceDBMap[e20cString(databasePayload["uuid"])] = database
	}

	return resource, nil
}

// importServiceApplication writes one nested application of a service.
func (im *e20cImporter) importServiceApplication(ctx context.Context, payload map[string]any, service e20cResource) (e20cResource, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	exists, err := e20cExists(ctx, "service_applications", db.Values{"uuid": uuid})
	if err != nil {
		return e20cResource{}, err
	}
	if exists {
		uuid = e20cNewID()
	}
	attributes := e20cMapCopy(e20cMap(payload["attributes"]))
	if len(attributes) == 0 {
		attributes = e20cMapCopy(payload)
	}
	for _, column := range []string{"id", "service_id", "created_at", "updated_at", "deleted_at"} {
		delete(attributes, column)
	}
	attributes["service_id"] = service.ID
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "service-app"
	}
	status := "exited:unhealthy"
	if im.opts.AdoptMode {
		if text := e20cString(attributes["status"]); text != "" {
			status = text
		} else if text := e20cString(payload["status"]); text != "" {
			status = text
		} else {
			status = "running:unknown"
		}
	}
	attributes["status"] = status
	attributes["uuid"] = uuid
	values, err := e20cRow(models.ServiceApplication{}, attributes)
	if err != nil {
		return e20cResource{}, fmt.Errorf("service application %s: %w", uuid, err)
	}
	id, err := db.Table("service_applications").InsertGetID(ctx, values)
	if err != nil {
		return e20cResource{}, err
	}
	resource := e20cResource{ID: id, UUID: uuid, Morph: (&models.ServiceApplication{}).MorphName()}
	if err := im.importEnvVars(ctx, e20cMaps(payload["environment_variables"]), resource, false); err != nil {
		return e20cResource{}, err
	}
	if err := im.importPersistentStorages(ctx, e20cMaps(payload["persistent_storages"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importFileStorages(ctx, e20cMaps(payload["file_storages"]), resource); err != nil {
		return e20cResource{}, err
	}

	return resource, nil
}

// importServiceDatabase writes one nested database of a service.
func (im *e20cImporter) importServiceDatabase(ctx context.Context, payload map[string]any, service e20cResource) (e20cResource, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	exists, err := e20cExists(ctx, "service_databases", db.Values{"uuid": uuid})
	if err != nil {
		return e20cResource{}, err
	}
	if exists {
		uuid = e20cNewID()
	}
	attributes := e20cMapCopy(e20cMap(payload["attributes"]))
	if len(attributes) == 0 {
		attributes = e20cMapCopy(payload)
	}
	for _, column := range []string{"id", "service_id", "created_at", "updated_at", "deleted_at"} {
		delete(attributes, column)
	}
	attributes["service_id"] = service.ID
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "service-db"
	}
	status := "exited:unhealthy"
	if im.opts.AdoptMode {
		if text := e20cString(attributes["status"]); text != "" {
			status = text
		} else if text := e20cString(payload["status"]); text != "" {
			status = text
		} else {
			status = "running:unknown"
		}
	}
	attributes["status"] = status
	attributes["uuid"] = uuid
	values, err := e20cRow(models.ServiceDatabase{}, attributes)
	if err != nil {
		return e20cResource{}, fmt.Errorf("service database %s: %w", uuid, err)
	}
	id, err := db.Table("service_databases").InsertGetID(ctx, values)
	if err != nil {
		return e20cResource{}, err
	}
	resource := e20cResource{ID: id, UUID: uuid, Morph: (&models.ServiceDatabase{}).MorphName()}
	if err := im.importPersistentStorages(ctx, e20cMaps(payload["persistent_storages"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importFileStorages(ctx, e20cMaps(payload["file_storages"]), resource); err != nil {
		return e20cResource{}, err
	}
	if err := im.importScheduledBackups(ctx, e20cMaps(payload["scheduled_backups"]), resource); err != nil {
		return e20cResource{}, err
	}

	return resource, nil
}

// importEnvVars writes the variables of one resource, one row per key.
func (im *e20cImporter) importEnvVars(ctx context.Context, variables []map[string]any, resource e20cResource, isPreview bool) error {
	order := []string{}
	byKey := map[string]map[string]any{}
	for _, variable := range variables {
		prefix := "production:"
		if e20cBool(variable["is_preview"]) || isPreview {
			prefix = "preview:"
		}
		key := prefix + e20cString(variable["key"])
		if _, seen := byKey[key]; !seen {
			order = append(order, key)
		}
		byKey[key] = variable
	}
	for _, key := range order {
		variable := byKey[key]
		uuid := e20cString(variable["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "environment_variables", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		attributes := map[string]any{
			"value":                 phpserialize.String(e20cString(variable["value"])),
			"is_literal":            e20cBool(variable["is_literal"]),
			"is_multiline":          e20cBool(variable["is_multiline"]),
			"is_preview":            isPreview || e20cBool(variable["is_preview"]),
			"is_runtime":            e20cBoolDefault(variable, "is_runtime", true),
			"is_buildtime":          e20cBoolDefault(variable, "is_buildtime", true),
			"is_shown_once":         e20cBool(variable["is_shown_once"]),
			"is_shared":             e20cBool(variable["is_shared"]),
			"is_required":           e20cBool(variable["is_required"]),
			"uses_legacy_escaping":  e20cBoolDefault(variable, "uses_legacy_escaping", true),
			"preserve_compose_null": e20cBool(variable["preserve_compose_null"]),
			"comment":               variable["comment"],
			"order":                 variable["order"],
			"resourceable_type":     resource.Morph,
			"resourceable_id":       resource.ID,
			"uuid":                  uuid,
		}
		if version := e20cString(variable["version"]); version != "" {
			attributes["version"] = version
		}
		values, err := e20cRow(models.EnvironmentVariable{}, attributes)
		if err != nil {
			return fmt.Errorf("environment variable %s: %w", e20cString(variable["key"]), err)
		}
		values["key"] = e20cString(variable["key"])
		if _, err := db.Table("environment_variables").InsertGetID(ctx, values); err != nil {
			return fmt.Errorf("insert environment variable %s: %w", e20cString(variable["key"]), err)
		}
	}

	return nil
}

// e20cBoolDefault reads a boolean that defaults to fallback when the key is
// missing.
func e20cBoolDefault(payload map[string]any, key string, fallback bool) bool {
	value, present := payload[key]
	if !present || value == nil {
		return fallback
	}

	return e20cBool(value)
}

// importPersistentStorages writes the volumes of a resource.
func (im *e20cImporter) importPersistentStorages(ctx context.Context, volumes []map[string]any, resource e20cResource) error {
	for _, payload := range volumes {
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "local_persistent_volumes", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		attributes := map[string]any{
			"uuid":                           uuid,
			"name":                           payload["name"],
			"mount_path":                     payload["mount_path"],
			"host_path":                      payload["host_path"],
			"is_preview_suffix_enabled":      e20cBool(payload["is_preview_suffix_enabled"]),
			"ignores_compose_driver_options": e20cBoolDefault(payload, "ignores_compose_driver_options", true),
			"resource_type":                  resource.Morph,
			"resource_id":                    resource.ID,
		}
		values, err := e20cRow(models.LocalPersistentVolume{}, attributes)
		if err != nil {
			return fmt.Errorf("persistent storage %s: %w", uuid, err)
		}
		id, err := db.Table("local_persistent_volumes").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert persistent storage %s: %w", uuid, err)
		}
		volume := e20cVolume{
			Table:     "local_persistent_volumes",
			ID:        id,
			UUID:      uuid,
			Name:      e20cOptionalString(payload["name"]),
			MountPath: e20cOptionalString(payload["mount_path"]),
			Morph:     (&models.LocalPersistentVolume{}).MorphName(),
		}
		im.volumeMap[uuid] = volume
		if original := e20cString(payload["uuid"]); original != "" {
			im.volumeMap[original] = volume
		}
		if sqliteUUID := e20cString(payload["standalone_sqlite_uuid"]); sqliteUUID != "" {
			im.pendingSqliteLinks = append(im.pendingSqliteLinks, e20cSQLiteLink{Volume: volume, SQLiteUUID: sqliteUUID})
		}
	}

	return nil
}

var (
	e20cChownPattern = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_.-]*|[0-9]+)(?::(?:[A-Za-z_][A-Za-z0-9_.-]*|[0-9]+))?$`)
	e20cChmodPattern = regexp.MustCompile(`^[0-7]{3,4}$`)
)

// importFileStorages writes the file mounts of a resource.
func (im *e20cImporter) importFileStorages(ctx context.Context, storages []map[string]any, resource e20cResource) error {
	for _, payload := range storages {
		isHostFile := e20cBool(payload["is_host_file"])
		fsPath := e20cString(payload["fs_path"])
		if isHostFile && (!strings.HasPrefix(fsPath, "/") || strings.Contains(fsPath, "..")) {
			return errors.New("invalid imported host file source path")
		}
		chown := e20cString(payload["chown"])
		if chown != "" && !e20cChownPattern.MatchString(chown) {
			return errors.New("invalid imported file owner")
		}
		chmod := e20cString(payload["chmod"])
		if chmod != "" && !e20cChmodPattern.MatchString(chmod) {
			return errors.New("invalid imported file mode")
		}
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "local_file_volumes", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		hash := sha256.Sum256([]byte(fsPath))
		attributes := map[string]any{
			"uuid":                      uuid,
			"fs_path":                   fsPath,
			"fs_path_hash":              hex.EncodeToString(hash[:]),
			"mount_path":                payload["mount_path"],
			"content":                   payload["content"],
			"is_directory":              e20cBool(payload["is_directory"]),
			"is_host_file":              isHostFile,
			"chown":                     payload["chown"],
			"chmod":                     payload["chmod"],
			"is_based_on_git":           e20cBool(payload["is_based_on_git"]),
			"is_preview_suffix_enabled": e20cBool(payload["is_preview_suffix_enabled"]),
			"resource_type":             resource.Morph,
			"resource_id":               resource.ID,
		}
		values, err := e20cRow(models.LocalFileVolume{}, attributes)
		if err != nil {
			return fmt.Errorf("file storage %s: %w", uuid, err)
		}
		id, err := db.Table("local_file_volumes").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert file storage %s: %w", uuid, err)
		}
		volume := e20cVolume{
			Table:     "local_file_volumes",
			ID:        id,
			UUID:      uuid,
			Name:      e20cOptionalString(payload["mount_path"]),
			MountPath: e20cOptionalString(payload["mount_path"]),
			Morph:     (&models.LocalFileVolume{}).MorphName(),
		}
		im.volumeMap[uuid] = volume
		if original := e20cString(payload["uuid"]); original != "" {
			im.volumeMap[original] = volume
		}
	}

	return nil
}

// importScheduledTasks writes the cron tasks of an application or a service.
func (im *e20cImporter) importScheduledTasks(ctx context.Context, tasks []map[string]any, ownerColumn string, ownerID int64) error {
	for _, payload := range tasks {
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "scheduled_tasks", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		attributes := map[string]any{
			"uuid":      uuid,
			"name":      payload["name"],
			"command":   payload["command"],
			"frequency": payload["frequency"],
			"container": payload["container"],
			"timeout":   payload["timeout"],
			"use_shell": e20cBoolDefault(payload, "use_shell", true),
			"enabled":   e20cBoolDefault(payload, "enabled", true),
			"team_id":   im.opts.TeamID,
		}
		if ownerColumn == "application" {
			attributes["application_id"] = ownerID
		} else {
			attributes["service_id"] = ownerID
		}
		values, err := e20cRow(models.ScheduledTask{}, attributes)
		if err != nil {
			return fmt.Errorf("scheduled task %s: %w", uuid, err)
		}
		if _, err := db.Table("scheduled_tasks").InsertGetID(ctx, values); err != nil {
			return fmt.Errorf("insert scheduled task %s: %w", uuid, err)
		}
	}

	return nil
}

// importTags attaches the tags of a payload to a resource, creating the tags of
// the team that do not exist yet.
func (im *e20cImporter) importTags(ctx context.Context, tags []map[string]any, resource e20cResource) error {
	for _, payload := range tags {
		name := strings.ToLower(strings.TrimSpace(e20cString(payload["name"])))
		if name == "" {
			continue
		}
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		}
		tag, err := e20cFirst[models.Tag](ctx, model.Query[models.Tag]().
			WhereEq("team_id", im.opts.TeamID).WhereEq("name", name))
		if err != nil {
			return err
		}
		var tagID int64
		if tag != nil {
			tagID = tag.ID
		} else {
			exists, err := e20cExists(ctx, "tags", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
			values, err := e20cRow(models.Tag{}, map[string]any{"uuid": uuid, "name": name, "team_id": im.opts.TeamID})
			if err != nil {
				return err
			}
			tagID, err = db.Table("tags").InsertGetID(ctx, values)
			if err != nil {
				return fmt.Errorf("insert tag %s: %w", name, err)
			}
		}
		exists, err := e20cExists(ctx, "taggables", db.Values{"tag_id": tagID, "taggable_type": resource.Morph, "taggable_id": resource.ID})
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if err := db.Table("taggables").Insert(ctx, db.Values{"tag_id": tagID, "taggable_type": resource.Morph, "taggable_id": resource.ID}); err != nil {
			return err
		}
	}

	return nil
}

// importScheduledBackups writes the database backups of a database.
func (im *e20cImporter) importScheduledBackups(ctx context.Context, backups []map[string]any, database e20cResource) error {
	for _, payload := range backups {
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "scheduled_database_backups", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		s3IDs := im.backupS3IDs(payload)
		var primary any
		if len(s3IDs) > 0 {
			primary = s3IDs[0]
		}
		var primaryID *int64
		if len(s3IDs) > 0 {
			primaryID = &s3IDs[0]
		}
		im.warnAboutMissingS3Storage(payload, primaryID, "database "+database.UUID)
		attributes := map[string]any{
			"uuid":                uuid,
			"team_id":             im.opts.TeamID,
			"description":         payload["description"],
			"enabled":             e20cBoolDefault(payload, "enabled", true),
			"save_s3":             e20cBool(payload["save_s3"]) && primary != nil,
			"frequency":           payload["frequency"],
			"databases_to_backup": payload["databases_to_backup"],
			"dump_all":            e20cBool(payload["dump_all"]),
			"database_backup_retention_amount_locally":      e20cIntDefault(payload, "database_backup_retention_amount_locally", 0),
			"database_backup_retention_days_locally":        payload["database_backup_retention_days_locally"],
			"database_backup_retention_max_storage_locally": payload["database_backup_retention_max_storage_locally"],
			"database_backup_retention_amount_s3":           payload["database_backup_retention_amount_s3"],
			"database_backup_retention_days_s3":             payload["database_backup_retention_days_s3"],
			"database_backup_retention_max_storage_s3":      payload["database_backup_retention_max_storage_s3"],
			"timeout":                          payload["timeout"],
			"disable_local_backup":             e20cBool(payload["disable_local_backup"]),
			"missing_backup_notification_days": e20cIntDefault(payload, "missing_backup_notification_days", 0),
			"s3_storage_id":                    primary,
			"database_type":                    database.Morph,
			"database_id":                      database.ID,
		}
		values, err := e20cRow(models.ScheduledDatabaseBackup{}, attributes)
		if err != nil {
			return fmt.Errorf("scheduled backup %s: %w", uuid, err)
		}
		id, err := db.Table("scheduled_database_backups").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert scheduled backup %s: %w", uuid, err)
		}
		for _, storageID := range s3IDs {
			if err := db.Table("scheduled_database_backup_s3_storage").Insert(ctx, db.Values{
				"scheduled_database_backup_id": id, "s3_storage_id": storageID,
			}); err != nil {
				return err
			}
		}
	}

	return nil
}

// backupS3IDs resolves the S3 destinations of a backup, primary first.
func (im *e20cImporter) backupS3IDs(payload map[string]any) []int64 {
	candidates := []string{e20cString(payload["s3_storage_uuid"])}
	for _, uuid := range e20cStrings(payload["s3_storage_uuids"]) {
		candidates = append(candidates, uuid)
	}
	ids := []int64{}
	seen := map[int64]bool{}
	for _, uuid := range candidates {
		if uuid == "" {
			continue
		}
		id, ok := im.s3StorageMap[uuid]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}

	return ids
}

// warnAboutMissingS3Storage warns when the bundle names an S3 storage that the
// import did not create.
func (im *e20cImporter) warnAboutMissingS3Storage(payload map[string]any, s3ID *int64, backupOf string) {
	if !e20cBool(payload["had_s3_storage"]) || s3ID != nil {
		return
	}
	if e20cBool(payload["save_s3"]) {
		im.warnings = append(im.warnings, "Backup of "+backupOf+": S3 upload was turned off because its S3 storage was not found.")
	} else {
		im.warnings = append(im.warnings, "Backup of "+backupOf+": its S3 storage was not found; select it again.")
	}
}

func e20cIntDefault(payload map[string]any, key string, fallback int) int {
	value, present := payload[key]
	if !present || value == nil {
		return fallback
	}

	return e20cInt(value)
}

// importSecretManagerLink writes the secret manager link of a resource.
func (im *e20cImporter) importSecretManagerLink(ctx context.Context, payload map[string]any, resource e20cResource, label string) error {
	if payload == nil {
		return nil
	}
	tokenID := im.importedIntegrationTokenID(
		e20cString(payload["integration_token_uuid"]),
		label+": its secret manager token was not found on this instance; link the secret manager source again.",
	)
	if tokenID == nil {
		return nil
	}
	uuid := e20cString(payload["uuid"])
	if uuid == "" {
		uuid = e20cNewID()
	} else {
		exists, err := e20cExists(ctx, "secret_manager_links", db.Values{"uuid": uuid})
		if err != nil {
			return err
		}
		if exists {
			uuid = e20cNewID()
		}
	}
	values, err := e20cRow(models.SecretManagerLink{}, map[string]any{
		"uuid":                 uuid,
		"resourceable_type":    resource.Morph,
		"resourceable_id":      resource.ID,
		"integration_token_id": *tokenID,
		"settings":             payload["settings"],
	})
	if err != nil {
		return err
	}
	_, err = db.Table("secret_manager_links").InsertGetID(ctx, values)

	return err
}

// importPreviews writes the pull request previews of an application.
func (im *e20cImporter) importPreviews(ctx context.Context, previews []map[string]any, application e20cResource, environment *e20cEnvironment) error {
	for _, payload := range previews {
		uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
		preview, err := e20cFirst[models.ApplicationPreview](ctx, model.Query[models.ApplicationPreview]().
			WhereEq("uuid", uuid))
		if err != nil {
			return err
		}
		if preview == nil {
			if pullRequestID := e20cInt(payload["pull_request_id"]); pullRequestID != 0 {
				preview, err = e20cFirst[models.ApplicationPreview](ctx, model.Query[models.ApplicationPreview]().
					WhereEq("application_id", application.ID).WhereEq("pull_request_id", pullRequestID))
				if err != nil {
					return err
				}
			}
		}
		if preview != nil {
			belongs, err := e20cPreviewBelongsToTeam(ctx, preview.ID, im.opts.TeamID)
			if err != nil {
				return err
			}
			if !belongs {
				return errors.New("an imported preview UUID cannot be used on this instance")
			}
		}
		if preview == nil {
			exists, err := e20cExists(ctx, "application_previews", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}

		fqdn := e20cString(payload["fqdn"])
		if fqdn != "" {
			conflicts, err := e20bList(ctx, model.Query[models.ApplicationPreview]().WhereEq("fqdn", fqdn))
			if err != nil {
				return err
			}
			for i := range conflicts {
				if preview != nil && conflicts[i].ID == preview.ID {
					continue
				}
				belongs, err := e20cPreviewBelongsToTeam(ctx, conflicts[i].ID, im.opts.TeamID)
				if err != nil {
					return err
				}
				if !belongs {
					return errors.New("an imported preview domain conflicts with a preview outside the target team")
				}
			}
			if _, err := db.Table("application_previews").Where("fqdn", "=", fqdn).Update(ctx, db.Values{"fqdn": nil}); err != nil {
				return err
			}
		}

		status := "exited"
		if im.opts.AdoptMode {
			if text := e20cString(payload["status"]); text != "" {
				status = text
			}
		}
		attributes := map[string]any{
			"application_id":                application.ID,
			"pull_request_id":               payload["pull_request_id"],
			"pull_request_html_url":         e20cStringDefault(payload, "pull_request_html_url"),
			"pull_request_issue_comment_id": payload["pull_request_issue_comment_id"],
			"fqdn":                          e20cNullIfEmpty(fqdn),
			"status":                        status,
			"git_type":                      payload["git_type"],
			"docker_compose_domains":        payload["docker_compose_domains"],
			"docker_registry_image_tag":     payload["docker_registry_image_tag"],
			"domain_port_overrides":         payload["domain_port_overrides"],
			"max_restart_count":             e20cIntDefault(payload, "max_restart_count", 0),
			"keeps_production_values":       e20cBool(payload["keeps_production_values"]),
			"is_same_repository":            e20cBool(payload["is_same_repository"]),
			"uuid":                          uuid,
		}
		values, err := e20cRow(models.ApplicationPreview{}, attributes)
		if err != nil {
			return fmt.Errorf("preview %s: %w", uuid, err)
		}
		var id int64
		if preview != nil {
			if _, err := db.Table("application_previews").Where("id", "=", preview.ID).Update(ctx, values); err != nil {
				return err
			}
			id = preview.ID
		} else {
			id, err = db.Table("application_previews").InsertGetID(ctx, values)
			if err != nil {
				return err
			}
		}
		resource := e20cResource{ID: id, UUID: uuid, Morph: (&models.ApplicationPreview{}).MorphName()}
		im.previewMap[e20cString(payload["uuid"])] = resource
		if e20cString(payload["uuid"]) == "" {
			im.previewMap[uuid] = resource
		}

		volumeCount, err := db.Table("local_persistent_volumes").
			Where("resource_type", "=", resource.Morph).
			Where("resource_id", "=", id).
			Count(ctx)
		if err != nil {
			return err
		}
		if preview == nil || volumeCount == 0 {
			if err := im.importPersistentStorages(ctx, e20cMaps(payload["persistent_storages"]), resource); err != nil {
				return err
			}
		}
	}

	return nil
}

func e20cStringDefault(payload map[string]any, key string) string {
	return e20cString(payload[key])
}

func e20cNullIfEmpty(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// e20cPreviewBelongsToTeam reports whether a preview belongs to the team
// through its application.
func e20cPreviewBelongsToTeam(ctx context.Context, previewID, teamID int64) (bool, error) {
	count, err := db.Select[int](ctx, `select count(*) from application_previews p
		join applications a on a.id = p.application_id
		join environments e on e.id = a.environment_id
		join projects pr on pr.id = e.project_id
		where p.id = ? and pr.team_id = ?`, previewID, teamID)
	if err != nil {
		return false, err
	}
	if len(count) == 0 {
		return false, nil
	}

	return count[0] > 0, nil
}

// linkSQLiteVolumes connects volumes to the imported SQLite databases that they
// mount.
func (im *e20cImporter) linkSQLiteVolumes(ctx context.Context) ([]string, error) {
	warnings := []string{}
	for _, link := range im.pendingSqliteLinks {
		database, ok := im.databaseMap[link.SQLiteUUID]
		if !ok || database.Morph != (&models.StandaloneSqlite{}).MorphName() {
			name := link.Volume.UUID
			if link.Volume.Name != nil {
				name = *link.Volume.Name
			}
			warnings = append(warnings, "Volume "+name+" mounts a SQLite database that is not part of this transfer. Coolify does not protect it when that database or its applications are deleted.")
			continue
		}
		if _, err := db.Table("local_persistent_volumes").Where("id", "=", link.Volume.ID).Update(ctx, db.Values{"standalone_sqlite_id": database.ID}); err != nil {
			return nil, err
		}
	}

	return warnings, nil
}

// e20cNormalizeApplicationAttributes applies the accessors of the PHP model to
// the attributes that arrive empty, so the saving hook holds the same values.
func e20cNormalizeApplicationAttributes(attributes map[string]any) {
	for _, column := range []string{"install_command", "build_command", "start_command"} {
		if attributes[column] == nil {
			attributes[column] = ""
		}
	}
	if attributes["base_directory"] == nil {
		attributes["base_directory"] = "/"
	}
	if attributes["publish_directory"] == nil {
		attributes["publish_directory"] = "/"
	}
	if attributes["dockerfile_location"] == nil && e20cString(attributes["build_pack"]) == "dockerfile" {
		attributes["dockerfile_location"] = "/Dockerfile"
	}
}

// insertDefaultNixpacksVariable writes the default Nixpacks variable that the
// PHP creating hook adds, so the sequence advances as it does in PHP.
func (im *e20cImporter) insertDefaultNixpacksVariable(ctx context.Context, resource e20cResource) error {
	for _, preview := range []bool{false, true} {
		values, err := e20cRow(models.EnvironmentVariable{}, map[string]any{
			"uuid":              e20cNewID(),
			"key":               "NIXPACKS_NODE_VERSION",
			"value":             phpserialize.String("22"),
			"is_multiline":      false,
			"is_literal":        false,
			"is_buildtime":      true,
			"is_runtime":        false,
			"is_preview":        preview,
			"resourceable_type": resource.Morph,
			"resourceable_id":   resource.ID,
		})
		if err != nil {
			return err
		}
		if err := db.Table("environment_variables").Insert(ctx, values); err != nil {
			return err
		}
	}

	return nil
}
