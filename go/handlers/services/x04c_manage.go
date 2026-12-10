package services

// X-04c: move and clone of a service, the two service actions that the MCP
// table calls but that the API wave had left.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/policies"
)

var x04cCloneSuffix = regexp.MustCompile(`(?i)(-clone-[a-z0-9]{7,})+$`)

// X04cMove answers POST /api/v1/services/{uuid}/move.
func X04cMove(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return web.Fail(err)
	}

	input, failure := x04cServiceObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cServiceOnlyFields(input, []string{"environment_uuid"}); failure != nil {
		return failure
	}
	environmentUUID, _ := input["environment_uuid"].(string)
	if strings.TrimSpace(environmentUUID) == "" {
		return x04cServiceValidation(map[string][]string{"environment_uuid": {"The environment uuid field is required."}})
	}

	environment, err := model.Query[models.Environment]().
		With("project").
		WhereRelationEq("project.team", "id", teamID).
		WhereEq("uuid", environmentUUID).
		First(r)
	if db.IsNotFound(err) || environment.Project == nil {
		return x04cServiceMessage(http.StatusNotFound, "Target environment not found or not owned by your team.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load environment %s: %w", environmentUUID, err))
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironment(&environment)); err != nil {
		return web.Fail(err)
	}
	if service.EnvironmentID == environment.ID {
		return x04cServiceMessage(http.StatusBadRequest, "Service is already in this environment.")
	}

	oldEnvironment, err := model.Query[models.Environment]().With("project").Find(r.Context(), service.EnvironmentID)
	var oldProjectUUID any
	var oldEnvironmentUUID any
	if err == nil {
		oldEnvironmentUUID = oldEnvironment.UUID
		if oldEnvironment.Project != nil {
			oldProjectUUID = oldEnvironment.Project.UUID
		}
	}
	if err := model.Update(r, service, db.Values{"environment_id": environment.ID}); err != nil {
		return web.Fail(fmt.Errorf("move service %s: %w", service.UUID, err))
	}

	audit.LogRequest(r, "api.service.moved", map[string]any{
		"team_id":               teamID,
		"resource_uuid":         service.UUID,
		"resource_type":         "service",
		"from_project_uuid":     oldProjectUUID,
		"from_environment_uuid": oldEnvironmentUUID,
		"to_project_uuid":       environment.Project.UUID,
		"to_environment_uuid":   environment.UUID,
	}, "info")

	return web.JSON(map[string]any{
		"message":          "Service moved successfully.",
		"uuid":             service.UUID,
		"project_uuid":     environment.Project.UUID,
		"environment_uuid": environment.UUID,
	})
}

// X04cClone answers POST /api/v1/services/{uuid}/clone.
func X04cClone(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return web.Fail(err)
	}
	if service.Environment == nil {
		loaded, err := model.Query[models.Environment]().Find(r.Context(), service.EnvironmentID)
		if err != nil {
			return web.Fail(fmt.Errorf("load the environment of service %s: %w", service.UUID, err))
		}
		service.Environment = &loaded
	}
	if err := auth.Authorize(r.Context(), policies.CreateServiceInEnvironment(service.Environment)); err != nil {
		return web.Fail(err)
	}

	input, failure := x04cServiceObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cServiceOnlyFields(input, []string{"destination_uuid", "name", "clone_volumes"}); failure != nil {
		return failure
	}
	destinationUUID, _ := input["destination_uuid"].(string)
	if strings.TrimSpace(destinationUUID) == "" {
		return x04cServiceValidation(map[string][]string{"destination_uuid": {"The destination uuid field is required."}})
	}
	if value, present := input["name"]; present {
		name, ok := value.(string)
		if !ok || !a12bNamePattern.MatchString(name) || utf8.RuneCountInString(name) < 3 || utf8.RuneCountInString(name) > 255 {
			return x04cServiceValidation(map[string][]string{"name": {"The name format is invalid."}})
		}
	}
	cloneVolumes, _ := input["clone_volumes"].(bool)
	if cloneVolumes && !x04cServiceTokenCan(r, "deploy") {
		return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
	}

	destination, server, failure := x04cServiceDestination(r, teamID, destinationUUID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.PlaceResource(server)); err != nil {
		return web.Fail(err)
	}

	uuid := x04cServicePublicID()
	name := strings.TrimSpace(a12bString(input["name"]))
	if name == "" {
		name = x04cServiceCloneName(service.Name, uuid)
	}

	clone, err := x04cCloneService(r, service, destination, server, uuid, name, cloneVolumes)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.service.cloned", map[string]any{
		"team_id":          teamID,
		"source_uuid":      service.UUID,
		"service_uuid":     clone.UUID,
		"service_name":     clone.Name,
		"destination_uuid": destination.UUID,
		"clone_volumes":    cloneVolumes,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":    clone.UUID,
		"message": "Service cloned.",
	}).WithStatus(http.StatusCreated)
}

// x04cCloneService is clone_service(): the copied row, its tags, tasks,
// variables, secret-manager link, and the child rows that parse() rebuilds.
func x04cCloneService(r *web.Request, source *models.Service, destination *models.StandaloneDocker, server *models.Server, uuid, name string, cloneVolumes bool) (*models.Service, error) {
	teamID := server.TeamID
	loaded, err := model.Query[models.Service]().WhereEq("id", source.ID).First(r)
	if err != nil {
		return nil, fmt.Errorf("load service %s: %w", source.UUID, err)
	}

	clone := loaded
	clone.ID = 0
	clone.UUID = uuid
	clone.Name = name
	clone.DestinationID = &destination.ID
	morph := models.StandaloneDockerMorphName
	clone.DestinationType = &morph
	clone.ServerID = &destination.ServerID
	clone.DeletedAt = nil
	clone.CreatedAt = nil
	clone.UpdatedAt = nil
	clone.Environment = nil
	clone.Server = nil
	clone.Applications = nil
	clone.Databases = nil
	if err := model.Create(r, &clone); err != nil {
		return nil, fmt.Errorf("create the clone of service %s: %w", source.UUID, err)
	}

	tagIDs, err := db.Table("taggables").
		WhereEq("taggable_type", models.ServiceMorphName).
		WhereEq("taggable_id", source.ID).
		Pluck[int64](r.Context(), "tag_id")
	if err != nil {
		return nil, fmt.Errorf("list the tags of service %s: %w", source.UUID, err)
	}
	for _, tagID := range tagIDs {
		if err := db.Table("taggables").Insert(r.Context(), db.Values{
			"tag_id":        tagID,
			"taggable_type": models.ServiceMorphName,
			"taggable_id":   clone.ID,
		}); err != nil {
			return nil, fmt.Errorf("copy tag %d of service %s: %w", tagID, source.UUID, err)
		}
	}

	tasks, err := model.Query[models.ScheduledTask]().WhereEq("service_id", source.ID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the scheduled tasks of service %s: %w", source.UUID, err)
	}
	for index := range tasks {
		task := tasks[index]
		task.ID = 0
		task.UUID = ""
		task.ServiceID = &clone.ID
		task.ApplicationID = nil
		task.TeamID = teamID
		task.CreatedAt = nil
		task.UpdatedAt = nil
		if err := model.Create(r, &task); err != nil {
			return nil, fmt.Errorf("copy scheduled task %s of service %s: %w", tasks[index].UUID, source.UUID, err)
		}
	}

	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", source.ID).
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the variables of service %s: %w", source.UUID, err)
	}
	for index := range variables {
		variable := variables[index]
		variable.ID = 0
		variable.UUID = ""
		variable.ResourceableID = &clone.ID
		resourceType := models.ServiceMorphName
		variable.ResourceableType = &resourceType
		variable.CreatedAt = nil
		variable.UpdatedAt = nil
		if err := model.Create(r, &variable); err != nil {
			return nil, fmt.Errorf("copy variable %s of service %s: %w", variable.Key, source.UUID, err)
		}
	}

	links, err := model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", source.ID).
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the secret manager links of service %s: %w", source.UUID, err)
	}
	for index := range links {
		link := links[index]
		link.ID = 0
		link.UUID = ""
		link.ResourceableID = clone.ID
		link.CreatedAt = nil
		link.UpdatedAt = nil
		if err := model.Create(r, &link); err != nil {
			return nil, fmt.Errorf("copy secret manager link %s of service %s: %w", links[index].UUID, source.UUID, err)
		}
	}

	if err := a12bParseService(r.Context(), &clone); err != nil {
		return nil, fmt.Errorf("parse the clone of service %s: %w", source.UUID, err)
	}
	refreshed, err := model.Query[models.Service]().WhereEq("id", clone.ID).First(r)
	if err != nil {
		return nil, fmt.Errorf("reload the clone of service %s: %w", source.UUID, err)
	}
	clone = refreshed

	sourceApps, err := model.Query[models.ServiceApplication]().WhereEq("service_id", source.ID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of service %s: %w", source.UUID, err)
	}
	newApps, err := model.Query[models.ServiceApplication]().WhereEq("service_id", clone.ID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of the clone of service %s: %w", source.UUID, err)
	}
	sourceDBs, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", source.ID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the databases of service %s: %w", source.UUID, err)
	}
	newDBs, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", clone.ID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the databases of the clone of service %s: %w", source.UUID, err)
	}

	sourceServers := map[string]int64{}
	if sourceServer, err := a12bServiceServer(r.Context(), source); err == nil && sourceServer != nil {
		sourceServers["id"] = sourceServer.ID
	}
	volumeClones := []x04cVolumeClone{}

	for index := range newApps {
		part := &newApps[index]
		if err := model.Update(r, part, db.Values{"status": "exited"}); err != nil {
			return nil, fmt.Errorf("reset the status of service application %s: %w", part.UUID, err)
		}
		sourcePart := x04cServiceApplicationByName(sourceApps, part.Name)
		if sourcePart == nil {
			continue
		}
		if err := x04cCopyServiceFiles(r.Context(), models.ServiceApplicationMorphName, sourcePart.ID, part.ID); err != nil {
			return nil, err
		}
		clones, err := x04cCopyServiceVolumes(r.Context(), models.ServiceApplicationMorphName, sourcePart.ID, part.ID, cloneVolumes)
		if err != nil {
			return nil, err
		}
		volumeClones = append(volumeClones, clones...)
	}
	for index := range newDBs {
		part := &newDBs[index]
		if err := model.Update(r, part, db.Values{"status": "exited"}); err != nil {
			return nil, fmt.Errorf("reset the status of service database %s: %w", part.UUID, err)
		}
		sourcePart := x04cServiceDatabaseByName(sourceDBs, part.Name)
		if sourcePart == nil {
			continue
		}
		if err := x04cCopyServiceFiles(r.Context(), models.ServiceDatabaseMorphName, sourcePart.ID, part.ID); err != nil {
			return nil, err
		}
		clones, err := x04cCopyServiceVolumes(r.Context(), models.ServiceDatabaseMorphName, sourcePart.ID, part.ID, cloneVolumes)
		if err != nil {
			return nil, err
		}
		volumeClones = append(volumeClones, clones...)
		if err := x04cCopyServiceBackups(r.Context(), sourcePart, part, teamID); err != nil {
			return nil, err
		}
	}

	sourceServerID := sourceServers["id"]
	if cloneVolumes && sourceServerID != 0 {
		for _, volume := range volumeClones {
			targetServerID := server.ID
			if _, err := queue.Dispatch(r, jobs.VolumeClone{
				SourceVolume:       volume.Source,
				TargetVolume:       volume.Target,
				SourceServerID:     sourceServerID,
				TargetServerID:     &targetServerID,
				PersistentVolumeID: volume.PersistentVolumeID,
			}); err != nil {
				return nil, fmt.Errorf("queue the copy of volume %s: %w", volume.Source, err)
			}
		}
	}

	return &clone, nil
}

// x04cVolumeClone is one volume whose data a clone copies.
type x04cVolumeClone struct {
	Source             string
	Target             string
	PersistentVolumeID int64
}

// x04cCopyServiceFiles copies the file contents that parse() rebuilt as empty
// directories back from the source part.
func x04cCopyServiceFiles(ctx context.Context, morph string, sourceID, targetID int64) error {
	sourceFiles, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", sourceID).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the file storages of %s %d: %w", morph, sourceID, err)
	}
	if len(sourceFiles) == 0 {
		return nil
	}
	targetFiles, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", targetID).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the file storages of %s %d: %w", morph, targetID, err)
	}
	byMount := map[string]*models.LocalFileVolume{}
	for index := range targetFiles {
		file := &targetFiles[index]
		if file.MountPath != nil {
			byMount[*file.MountPath] = file
		}
	}
	for index := range sourceFiles {
		source := &sourceFiles[index]
		if source.MountPath == nil {
			continue
		}
		target := byMount[*source.MountPath]
		if target == nil {
			continue
		}
		values := db.Values{
			"is_directory": source.IsDirectory,
			"fs_path":      source.FsPath,
		}
		if source.Content != nil {
			values["content"] = source.Content.Value
		}
		if source.Chown != nil {
			values["chown"] = *source.Chown
		}
		if source.Chmod != nil {
			values["chmod"] = *source.Chmod
		}
		if err := model.Update(ctx, target, values); err != nil {
			return fmt.Errorf("copy file storage %s: %w", source.UUID, err)
		}
	}

	return nil
}

// x04cCopyServiceVolumes collects the volume pairs of one part.
func x04cCopyServiceVolumes(ctx context.Context, morph string, sourceID, targetID int64, wanted bool) ([]x04cVolumeClone, error) {
	if !wanted {
		return nil, nil
	}
	source, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", sourceID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the volumes of %s %d: %w", morph, sourceID, err)
	}
	target, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", targetID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the volumes of %s %d: %w", morph, targetID, err)
	}
	byMount := map[string]*models.LocalPersistentVolume{}
	for index := range target {
		volume := &target[index]
		byMount[volume.MountPath] = volume
	}
	clones := []x04cVolumeClone{}
	for index := range source {
		volume := &source[index]
		match := byMount[volume.MountPath]
		if match == nil {
			continue
		}
		clones = append(clones, x04cVolumeClone{
			Source:             volume.Name,
			Target:             match.Name,
			PersistentVolumeID: match.ID,
		})
	}

	return clones, nil
}

// x04cCopyServiceBackups copies the backup schedules of a service database.
func x04cCopyServiceBackups(ctx context.Context, source *models.ServiceDatabase, target *models.ServiceDatabase, teamID int64) error {
	backups, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_id", source.ID).
		WhereEq("database_type", models.ServiceDatabaseMorphName).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the backups of service database %s: %w", source.UUID, err)
	}
	for index := range backups {
		backup := backups[index]
		backup.ID = 0
		backup.UUID = ""
		backup.DatabaseID = target.ID
		backup.DatabaseType = models.ServiceDatabaseMorphName
		backup.TeamID = teamID
		backup.CreatedAt = nil
		backup.UpdatedAt = nil
		backup.LastExecutionAt = nil
		if err := model.Create(ctx, &backup); err != nil {
			return fmt.Errorf("copy backup %s of service database %s: %w", backups[index].UUID, source.UUID, err)
		}
		storages, err := db.Table("scheduled_database_backup_s3_storage").
			WhereEq("scheduled_database_backup_id", backups[index].ID).
			Pluck[int64](ctx, "s3_storage_id")
		if err != nil {
			return fmt.Errorf("list the S3 storages of backup %s: %w", backups[index].UUID, err)
		}
		for _, storageID := range storages {
			if err := db.Table("scheduled_database_backup_s3_storage").Insert(ctx, db.Values{
				"scheduled_database_backup_id": backup.ID,
				"s3_storage_id":                storageID,
			}); err != nil {
				return fmt.Errorf("copy S3 storage %d of backup %s: %w", storageID, backup.UUID, err)
			}
		}
	}

	return nil
}

func x04cServiceApplicationByName(parts []models.ServiceApplication, name string) *models.ServiceApplication {
	for index := range parts {
		if parts[index].Name == name {
			return &parts[index]
		}
	}

	return nil
}

func x04cServiceDatabaseByName(parts []models.ServiceDatabase, name string) *models.ServiceDatabase {
	for index := range parts {
		if parts[index].Name == name {
			return &parts[index]
		}
	}

	return nil
}

// x04cServiceDestination resolves a standalone destination of the team.
func x04cServiceDestination(r *web.Request, teamID int64, uuid string) (*models.StandaloneDocker, *models.Server, *web.Response) {
	destination, err := model.Query[models.StandaloneDocker]().
		WhereEq("uuid", uuid).
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil, x04cServiceMessage(http.StatusNotFound, "Destination not found.")
	}
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load destination %s: %w", uuid, err))
	}
	server, err := model.Query[models.Server]().With("settings").Find(r.Context(), destination.ServerID)
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load server %d: %w", destination.ServerID, err))
	}
	if !server.CanHostResources() {
		return nil, nil, x04cServiceMessage(http.StatusNotFound, "Destination not found.")
	}

	return &destination, &server, nil
}

// x04cServiceCloneName is clone_resource_name().
func x04cServiceCloneName(name, uuid string) string {
	suffix := "-clone-" + uuid
	base := x04cCloneSuffix.ReplaceAllString(name, "")
	limit := 255 - len(suffix)
	if len(base) > limit {
		base = base[:limit]
	}

	return base + suffix
}

func x04cServicePublicID() string {
	return strings.ToLower(str.Random(24))
}

func x04cServiceTokenCan(r *web.Request, ability string) bool {
	token := middleware.CurrentAPIToken(r.Context())

	return token != nil && token.Can(ability)
}

// x04cServiceObject reads a JSON object body.
func x04cServiceObject(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil || !utf8.Valid(raw) {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Empty JSON.")
	}

	return body, nil
}

func x04cServiceOnlyFields(input map[string]any, allowed []string) *web.Response {
	errors := map[string][]string{}
	for field := range input {
		found := false
		for _, candidate := range allowed {
			if field == candidate {
				found = true
				break
			}
		}
		if !found {
			errors[field] = []string{"This field is not allowed."}
		}
	}
	if len(errors) > 0 {
		return x04cServiceValidation(errors)
	}

	return nil
}

func x04cServiceValidation(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{"message": "Validation failed.", "errors": errors}).WithStatus(http.StatusUnprocessableEntity)
}

func x04cServiceMessage(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}
