package databases

// A-11b: POST /api/v1/databases/{uuid}/clone.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/models"
)

// a11bCloneSuffix matches the suffixes that earlier clones added to a name.
var a11bCloneSuffix = regexp.MustCompile(`(?i)(-clone-[a-z0-9]{7,})+$`)

// a11bCloneFields is the body of a clone request.
var a11bCloneFields = []string{"destination_uuid", "name", "clone_volumes"}

// A11bClone answers POST /api/v1/databases/{uuid}/clone: it copies the row, its
// storages, its backup schedules, and its variables to a new database on the
// destination. Volume data is copied by a queued job when the request asks for
// it.
func A11bClone(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	errors := map[string]any{}
	destinationUUID, ok := input["destination_uuid"].(string)
	if !ok || destinationUUID == "" {
		errors["destination_uuid"] = []string{"The destination uuid field is required."}
	}
	if value, present := input["name"]; present && value != nil {
		if name, ok := value.(string); !ok {
			errors["name"] = []string{"The name field must be a string."}
		} else {
			errors = a10NameErrors(errors, name)
		}
	}
	if value, present := input["clone_volumes"]; present && !a11IsBool(value) {
		errors["clone_volumes"] = []string{"The clone volumes field must be true or false."}
	}
	for field := range input {
		if !a11ContainsString(a11bCloneFields, field) {
			errors[field] = []string{"This field is not allowed."}
		}
	}
	if len(errors) > 0 {
		return a11Validation(errors)
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		cloneVolumes, _ := a11BoolValue(input, "clone_volumes")
		if cloneVolumes {
			if forbidden := a11bDeployForbidden(r, "Cloning volume data stops and starts the source resource, so it needs a token with the deploy permission."); forbidden != nil {
				return forbidden
			}
		}

		destinationType, destinationID, failure := a11bCloneDestination(r, teamID, destinationUUID)
		if failure != nil {
			return failure
		}

		uuid := a11bNewPublicID()
		name := a11bString(input["name"])
		if name == "" {
			name = a11bCloneName(a11RowName(database.Row), uuid)
		}

		newID, err := a11bReplicateDatabase(r, database, uuid, name, destinationType, destinationID)
		if err != nil {
			return web.Fail(err)
		}

		if err := a11bCopyTags(r, database, newID); err != nil {
			return web.Fail(err)
		}
		volumes, err := a11bCopyStorages(r, database, newID, uuid, cloneVolumes)
		if err != nil {
			return web.Fail(err)
		}
		if err := a11bCopyBackups(r, database, newID, teamID); err != nil {
			return web.Fail(err)
		}
		if err := a11bCopyVariables(r, database, newID); err != nil {
			return web.Fail(err)
		}

		if cloneVolumes && len(volumes) > 0 {
			sourceServer, err := a11ServerOf(r.Context(), database.Row)
			if err != nil {
				return web.Fail(err)
			}
			targetServer, err := a11bServerOfDestination(r.Context(), destinationType, destinationID)
			if err != nil {
				return web.Fail(err)
			}
			if sourceServer != nil && targetServer != nil {
				for _, volume := range volumes {
					targetServerID := targetServer.ID
					if _, err := queue.Dispatch(r, jobs.VolumeClone{
						SourceVolume:       volume.Source,
						TargetVolume:       volume.Target,
						SourceServerID:     sourceServer.ID,
						TargetServerID:     &targetServerID,
						PersistentVolumeID: volume.ID,
					}); err != nil {
						slog.WarnContext(r.Context(), "volume clone job failed on the sync queue",
							"database", uuid, "volume", volume.Target, "error", err)
					}
				}
			}
		}

		audit.LogRequest(r, "api.database.cloned", map[string]any{
			"team_id":          teamID,
			"source_uuid":      database.Row.UUID,
			"database_uuid":    uuid,
			"database_name":    name,
			"destination_uuid": destinationUUID,
			"clone_volumes":    cloneVolumes,
		}, "info")

		return web.JSON(map[string]any{
			"uuid":    uuid,
			"message": "Database cloned.",
		}).WithStatus(http.StatusCreated)
	})
}

// a11bCloneDestination resolves the destination of the clone and checks that
// its server may host resources.
func a11bCloneDestination(r *web.Request, teamID int64, uuid string) (string, int64, *web.Response) {
	servers := model.Query[models.Server]().WhereEq("team_id", teamID).Select("id")
	standalone, err := model.Query[models.StandaloneDocker]().
		WhereIn("server_id", servers).
		WhereEq("uuid", uuid).
		With("server.settings").
		First(r)
	if err == nil && standalone.Server != nil && standalone.Server.CanHostResources() {
		return models.StandaloneDockerMorphName, standalone.ID, nil
	}
	if err != nil && !db.IsNotFound(err) {
		return "", 0, web.Fail(fmt.Errorf("load destination %s: %w", uuid, err))
	}

	swarm, err := model.Query[models.SwarmDocker]().
		WhereIn("server_id", servers).
		WhereEq("uuid", uuid).
		With("server.settings").
		First(r)
	if err == nil && swarm.Server != nil && swarm.Server.CanHostResources() {
		return models.SwarmDockerMorphName, swarm.ID, nil
	}
	if err != nil && !db.IsNotFound(err) {
		return "", 0, web.Fail(fmt.Errorf("load destination %s: %w", uuid, err))
	}

	return "", 0, a11Message(http.StatusNotFound, "Destination not found.")
}

// a11bServerOfDestination loads the server of a destination row.
func a11bServerOfDestination(ctx context.Context, destinationType string, destinationID int64) (*models.Server, error) {
	if destinationType == models.StandaloneDockerMorphName {
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, destination.ServerID)
		if err != nil {
			return nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
		}

		return &server, nil
	}
	destination, err := model.Find[models.SwarmDocker](ctx, destinationID)
	if err != nil {
		return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
	}
	server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, destination.ServerID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}

	return &server, nil
}

// a11bReplicateDatabase copies every column of the database into a new row with
// the new uuid, name, destination, and the status "exited".
func a11bReplicateDatabase(r *web.Request, database a11bDatabase, uuid, name, destinationType string, destinationID int64) (int64, error) {
	columns, err := db.Select[string](r.Context(),
		`select column_name from information_schema.columns
		 where table_schema = 'public' and table_name = ?
		   and column_name not in ('id', 'uuid', 'name', 'status', 'started_at', 'destination_type', 'destination_id', 'created_at', 'updated_at', 'deleted_at')
		 order by ordinal_position`, database.Table)
	if err != nil {
		return 0, fmt.Errorf("read the columns of %s: %w", database.Table, err)
	}
	selectColumns := make([]string, 0, len(columns)+8)
	for _, column := range columns {
		selectColumns = append(selectColumns, `"`+column+`"`)
	}
	query := `insert into ` + database.Table + ` (uuid, name, status, started_at, destination_type, destination_id, created_at, updated_at, ` +
		strings.Join(selectColumns, ", ") + `)
		select ?, ?, 'exited', null, ?, ?, ?, ?, ` + strings.Join(selectColumns, ", ") + `
		from ` + database.Table + ` where id = ? returning id`
	now := date.Now(r.Context())
	id, err := db.SelectOne[int64](r.Context(), query, uuid, name, destinationType, destinationID, now, now, database.ID)
	if err != nil {
		return 0, fmt.Errorf("clone database %s: %w", database.Row.UUID, err)
	}

	return id, nil
}

// a11bCopyTags links the clone to the tags of the source.
func a11bCopyTags(r *web.Request, database a11bDatabase, newID int64) error {
	tags, err := a11bTagsOf(r, database)
	if err != nil {
		return err
	}
	for _, tag := range tags {
		if err := db.Table("taggables").Insert(r.Context(), db.Values{
			"tag_id":        tag.ID,
			"taggable_type": database.Morph,
			"taggable_id":   newID,
		}); err != nil {
			return fmt.Errorf("copy tag %d to clone %d: %w", tag.ID, newID, err)
		}
	}

	return nil
}

// a11bCloneVolume is one volume of the clone that the request asked to fill.
type a11bCloneVolume struct {
	Source string
	Target string
	ID     int64
}

// a11bCopyStorages copies the persistent volumes and the file mounts of the
// source to the clone. It returns the volumes whose data the request asked to
// copy.
func a11bCopyStorages(r *web.Request, database a11bDatabase, newID int64, uuid string, cloneVolumes bool) ([]a11bCloneVolume, error) {
	persistent, err := a11bPersistentStorages(r, database)
	if err != nil {
		return nil, err
	}
	volumes := make([]a11bCloneVolume, 0, len(persistent))
	for index := range persistent {
		source := &persistent[index]
		name := a11bCloneVolumeName(source.Name, database.Row.UUID, uuid)
		volume := &models.LocalPersistentVolume{
			Name:                        name,
			MountPath:                   source.MountPath,
			HostPath:                    source.HostPath,
			ContainerID:                 source.ContainerID,
			ResourceType:                source.ResourceType,
			ResourceID:                  &newID,
			IsPreviewSuffixEnabled:      source.IsPreviewSuffixEnabled,
			IgnoresComposeDriverOptions: source.IgnoresComposeDriverOptions,
		}
		if err := model.Create(r.Context(), volume); err != nil {
			return nil, fmt.Errorf("clone storage %s: %w", source.Name, err)
		}
		if cloneVolumes {
			volumes = append(volumes, a11bCloneVolume{Source: source.Name, Target: volume.Name, ID: volume.ID})
		}
	}

	files, err := a11bFileStorages(r, database)
	if err != nil {
		return nil, err
	}
	for index := range files {
		source := &files[index]
		file := &models.LocalFileVolume{
			FsPath:                 source.FsPath,
			MountPath:              source.MountPath,
			Content:                source.Content,
			ResourceType:           source.ResourceType,
			ResourceID:             &newID,
			IsDirectory:            source.IsDirectory,
			Chown:                  source.Chown,
			Chmod:                  source.Chmod,
			IsBasedOnGit:           source.IsBasedOnGit,
			IsPreviewSuffixEnabled: source.IsPreviewSuffixEnabled,
			IsHostFile:             source.IsHostFile,
			VariableFsPath:         source.VariableFsPath,
		}
		if err := model.Create(r.Context(), file); err != nil {
			return nil, fmt.Errorf("clone file storage %s: %w", source.FsPath, err)
		}
	}

	return volumes, nil
}

// a11bCopyBackups copies the backup schedules of the source, with their S3
// destinations.
func a11bCopyBackups(r *web.Request, database a11bDatabase, newID, teamID int64) error {
	backups, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", database.Morph).
		WhereEq("database_id", database.ID).
		Get(r.Context())
	if err != nil {
		return fmt.Errorf("load the backup schedules of database %s: %w", database.Row.UUID, err)
	}
	for index := range backups {
		source := backups[index]
		backup := source
		backup.ID = 0
		backup.UUID = ""
		backup.CreatedAt = nil
		backup.UpdatedAt = nil
		backup.LastExecutionAt = nil
		backup.DatabaseID = newID
		backup.DatabaseType = database.Morph
		backup.TeamID = teamID
		if err := model.Create(r.Context(), &backup); err != nil {
			return fmt.Errorf("clone backup schedule %s: %w", source.UUID, err)
		}

		links, err := db.Select[models.BackupS3StorageLink](r.Context(),
			`select s3_storage_id from scheduled_database_backup_s3_storage where scheduled_database_backup_id = ?`, source.ID)
		if err != nil {
			return fmt.Errorf("load the S3 storages of backup %s: %w", source.UUID, err)
		}
		for _, link := range links {
			if err := db.Table("scheduled_database_backup_s3_storage").Insert(r.Context(), db.Values{
				"scheduled_database_backup_id": backup.ID,
				"s3_storage_id":                link.S3StorageID,
			}); err != nil {
				return fmt.Errorf("link the S3 storage %d to clone backup %s: %w", link.S3StorageID, backup.UUID, err)
			}
		}
	}

	return nil
}

// a11bCopyVariables copies the environment variables of the source.
func a11bCopyVariables(r *web.Request, database a11bDatabase, newID int64) error {
	variables, err := a11bEnvironmentVariables(r.Context(), database)
	if err != nil {
		return err
	}
	for index := range variables {
		source := variables[index]
		morph := database.Morph
		variable := &models.EnvironmentVariable{
			Key:                 source.Key,
			Value:               source.Value,
			IsPreview:           source.IsPreview,
			IsShownOnce:         source.IsShownOnce,
			IsMultiline:         source.IsMultiline,
			IsLiteral:           source.IsLiteral,
			Order:               source.Order,
			IsRequired:          source.IsRequired,
			IsRuntime:           source.IsRuntime,
			IsBuildtime:         source.IsBuildtime,
			Comment:             source.Comment,
			UsesLegacyEscaping:  source.UsesLegacyEscaping,
			PreserveComposeNull: source.PreserveComposeNull,
			ResourceableType:    &morph,
			ResourceableID:      &newID,
		}
		if err := model.Create(r.Context(), variable); err != nil {
			return fmt.Errorf("clone environment variable %s: %w", source.Key, err)
		}
	}

	return nil
}

// a11bCloneName is clone_resource_name(): the source name without the suffixes
// of earlier clones, then the new suffix.
func a11bCloneName(name, uuid string) string {
	suffix := "-clone-" + uuid
	base := a11bCloneSuffix.ReplaceAllString(name, "")
	limit := 255 - len(suffix)
	if len(base) > limit {
		base = base[:limit]
	}

	return base + suffix
}

// a11bCloneVolumeName is the name of a cloned persistent volume.
func a11bCloneVolumeName(name, sourceUUID, uuid string) string {
	for _, prefix := range []string{
		"postgres-data-", "mysql-data-", "redis-data-", "clickhouse-data-", "mariadb-data-",
		"mongodb-data-", "keydb-data-", "dragonfly-data-", "sqlite-data-",
	} {
		if strings.HasPrefix(name, prefix) {
			return prefix + uuid
		}
	}
	if strings.HasPrefix(name, sourceUUID) {
		return strings.Replace(name, sourceUUID, uuid, 1)
	}

	return uuid + "-" + name
}
