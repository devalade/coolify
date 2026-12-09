package databases

// A-11b: the storage endpoints of a standalone database.

import (
	"fmt"
	"net/http"
	"regexp"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/database"
	"app/models"
)

var (
	a11bVolumeNamePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	a11bDirectoryPathPattern = regexp.MustCompile(`^/([a-zA-Z0-9._\-/~@+]*)?$`)
	a11bParentSegmentPattern = regexp.MustCompile(`(^|/)\.\.(/|$)`)
	a11bStorageCreateFields  = []string{"type", "name", "mount_path", "content", "is_directory", "is_host_file", "fs_path"}
	a11bStorageUpdateFields  = []string{"uuid", "id", "type", "is_preview_suffix_enabled", "name", "mount_path", "content"}
	a11bStorageDeployReason  = "A mount outside the resource directory needs a token with the deploy permission."
	a11bContentDeployReason  = "Coolify writes the file content on the server immediately, so it needs a token with the deploy permission."
)

// A11bStorageIndex answers GET /api/v1/databases/{uuid}/storages.
func A11bStorageIndex(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, _ int64) *web.Response {
		persistent, err := a11bPersistentStorages(r, database)
		if err != nil {
			return web.Fail(err)
		}
		files, err := a11bFileStorages(r, database)
		if err != nil {
			return web.Fail(err)
		}
		secrets := a11CanReadSecrets(r.Context())

		persistentBody := make([]any, 0, len(persistent))
		for index := range persistent {
			array, err := a11bStorageArray(&persistent[index], secrets)
			if err != nil {
				return web.Fail(err)
			}
			persistentBody = append(persistentBody, array)
		}
		fileBody := make([]any, 0, len(files))
		for index := range files {
			array, err := a11bStorageArray(&files[index], secrets)
			if err != nil {
				return web.Fail(err)
			}
			array, err = a11bStorageWithResource(r.Context(), database, array)
			if err != nil {
				return web.Fail(err)
			}
			fileBody = append(fileBody, array)
		}

		return web.JSON(map[string]any{
			"persistent_storages": persistentBody,
			"file_storages":       fileBody,
		})
	})
}

// A11bStorageCreate answers POST /api/v1/databases/{uuid}/storages.
func A11bStorageCreate(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		kind, _ := input["type"].(string)
		if errors := a11bStorageCreateErrors(input, kind); len(errors) > 0 {
			return a11Validation(errors)
		}

		var storage any
		var mountPath string
		switch kind {
		case "persistent":
			name, _ := input["name"].(string)
			volume := &models.LocalPersistentVolume{
				Name:         database.Row.UUID + "-" + name,
				MountPath:    a11bString(input["mount_path"]),
				ResourceID:   &database.ID,
				ResourceType: &database.Morph,
			}
			duplicate, err := volume.HasDuplicateName(r.Context())
			if err != nil {
				return web.Fail(fmt.Errorf("check the storage name of database %s: %w", database.Row.UUID, err))
			}
			if duplicate {
				return a11Validation(map[string]any{"name": []string{"The name is in use by another storage of this resource."}})
			}
			if err := model.Create(r.Context(), volume); err != nil {
				return web.Fail(fmt.Errorf("create a storage of database %s: %w", database.Row.UUID, err))
			}
			storage = volume
			mountPath = volume.MountPath
		default:
			file, failure := a11bCreateFileStorage(r, database, input)
			if failure != nil {
				return failure
			}
			storage = file
			mountPath = a11bDeref(file.MountPath)
		}

		audit.LogRequest(r, "api.database.storage_created", map[string]any{
			"team_id":       teamID,
			"database_uuid": database.Row.UUID,
			"storage_uuid":  a11bStorageUUID(storage),
			"storage_id":    a11bStorageID(storage),
			"storage_type":  kind,
			"mount_path":    mountPath,
		}, "info")

		if volume, ok := storage.(*models.LocalPersistentVolume); ok {
			return web.JSON(a11bCreatedPersistentStorage(volume)).WithStatus(http.StatusCreated)
		}
		array, err := a11bStorageArray(storage, a11CanReadSecrets(r.Context()))
		if err != nil {
			return web.Fail(err)
		}
		array, err = a11bStorageWithResource(r.Context(), database, array)
		if err != nil {
			return web.Fail(err)
		}

		return web.JSON(array).WithStatus(http.StatusCreated)
	})
}

// a11bCreateFileStorage validates and stores a file or directory mount.
func a11bCreateFileStorage(r *web.Request, database a11bDatabase, input map[string]any) (*models.LocalFileVolume, *web.Response) {
	for _, rejected := range []string{"name", "host_path"} {
		if _, present := input[rejected]; present {
			return nil, a11Validation(map[string]any{rejected: []string{"Field '" + rejected + "' is not valid for type 'file'."}})
		}
	}

	isDirectory, _ := a11BoolValue(input, "is_directory")
	isHostFile, _ := a11BoolValue(input, "is_host_file")
	fsPath := a11bString(input["fs_path"])
	content, hasContent := input["content"].(string)
	if isDirectory && isHostFile {
		return nil, a11Validation(map[string]any{"is_host_file": []string{"Host file mounts cannot also be directory mounts."}})
	}

	resourceDirectory := database.DatabaseConfigurationDir()
	file := &models.LocalFileVolume{
		ResourceID:   &database.ID,
		ResourceType: &database.Morph,
	}
	mountPathText := a11bString(input["mount_path"])
	switch {
	case isDirectory:
		if fsPath == "" {
			return nil, a11Validation(map[string]any{"fs_path": []string{"The fs_path field is required for directory mounts."}})
		}
		hostPath, err := a11bResolveHostPath(resourceDirectory, fsPath, "storage source path")
		if err != nil {
			return nil, a11Validation(map[string]any{"fs_path": []string{err.Error()}})
		}
		path, err := a11bValidateFileMountPath(mountPathText, "storage destination path")
		if err != nil {
			return nil, a11Validation(map[string]any{"fs_path": []string{err.Error()}})
		}
		if !a11bInsideResourceDirectory(resourceDirectory, hostPath) && !a11TokenCanDeploy(r) {
			return nil, a11bDeployForbidden(r, a11bStorageDeployReason)
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsDirectory = true
	case isHostFile:
		if fsPath == "" {
			return nil, a11Validation(map[string]any{"fs_path": []string{"The fs_path field is required for host file mounts."}})
		}
		if _, present := input["content"]; present && content != "" {
			return nil, a11Validation(map[string]any{"content": []string{"Content is not valid for host file mounts."}})
		}
		hostPath, err := a11bValidateHostFileMountPath(fsPath, "host file source path")
		if err != nil {
			return nil, a11Validation(map[string]any{"mount_path": []string{err.Error()}})
		}
		path, err := a11bValidateFileMountPath(mountPathText, "host file destination path")
		if err != nil {
			return nil, a11Validation(map[string]any{"mount_path": []string{err.Error()}})
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsHostFile = true
	default:
		path, err := a11bValidateFileMountPath(mountPathText, "file storage path")
		if err != nil {
			return nil, a11Validation(map[string]any{"mount_path": []string{err.Error()}})
		}
		field := "mount_path"
		hostPath, err := a11bConfineFileMountPath(resourceDirectory, path, "file storage path")
		if fsPath != "" {
			field = "fs_path"
			hostPath, err = a11bResolveHostPath(resourceDirectory, fsPath, "file storage source path")
		}
		if err != nil {
			return nil, a11Validation(map[string]any{field: []string{err.Error()}})
		}
		if fsPath != "" && !a11bInsideResourceDirectory(resourceDirectory, hostPath) && !a11TokenCanDeploy(r) {
			return nil, a11bDeployForbidden(r, a11bStorageDeployReason)
		}
		if hasContent && content != "" && !a11TokenCanDeploy(r) {
			return nil, a11bDeployForbidden(r, a11bContentDeployReason)
		}
		file.FsPath = hostPath
		file.MountPath = &path
		if hasContent {
			encrypted := crypt.NewEncrypted(content)
			file.Content = &encrypted
		}
	}

	if err := model.Create(r.Context(), file); err != nil {
		return nil, web.Fail(fmt.Errorf("create a file storage of database %s: %w", database.Row.UUID, err))
	}

	return file, nil
}

// A11bStorageUpdate answers PATCH /api/v1/databases/{uuid}/storages.
func A11bStorageUpdate(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		kind, _ := input["type"].(string)
		if errors := a11bStorageUpdateErrors(input, kind); len(errors) > 0 {
			return a11Validation(errors)
		}
		identifier, byUUID := a11bStorageIdentifier(input)
		if !byUUID && identifier == nil {
			return a11Validation(map[string]any{"uuid": []string{"Either uuid or id is required."}})
		}

		switch kind {
		case "persistent":
			storage, failure := a11bFindPersistentStorage(r, database, identifier, byUUID)
			if failure != nil {
				return failure
			}
			if _, present := input["content"]; present {
				return a11Validation(map[string]any{"content": []string{"Field 'content' is not valid for type 'persistent'."}})
			}
			values := db.Values{}
			if _, present := input["is_preview_suffix_enabled"]; present {
				flag, _ := a11BoolValue(input, "is_preview_suffix_enabled")
				values["is_preview_suffix_enabled"] = flag
			}
			if value, present := input["name"]; present {
				name, _ := value.(string)
				if name != storage.Name {
					storage.Name = name
					duplicate, err := storage.HasDuplicateName(r.Context())
					if err != nil {
						return web.Fail(fmt.Errorf("check the storage name of database %s: %w", database.Row.UUID, err))
					}
					if duplicate {
						return a11Validation(map[string]any{"name": []string{"The name is in use by another storage of this resource."}})
					}
					values["name"] = name
				}
			}
			if value, present := input["mount_path"]; present {
				values["mount_path"] = a11bString(value)
			}
			if len(values) > 0 {
				if err := model.Update(r.Context(), storage, values); err != nil {
					return web.Fail(fmt.Errorf("update storage %s: %w", storage.UUID, err))
				}
			}
			a11bAuditStorage(r, "api.database.storage_updated", teamID, database, storage.UUID, storage.ID, kind, storage.MountPath)

			array, err := a11bStorageArray(storage, a11CanReadSecrets(r.Context()))
			if err != nil {
				return web.Fail(err)
			}
			array, err = a11bStorageWithResource(r.Context(), database, array)
			if err != nil {
				return web.Fail(err)
			}

			return web.JSON(array)
		default:
			storage, failure := a11bFindFileStorage(r, database, identifier, byUUID)
			if failure != nil {
				return failure
			}
			for _, rejected := range []string{"name", "host_path"} {
				if _, present := input[rejected]; present {
					return a11Validation(map[string]any{rejected: []string{"Field '" + rejected + "' is not valid for type 'file'."}})
				}
			}
			values := db.Values{}
			if _, present := input["is_preview_suffix_enabled"]; present {
				flag, _ := a11BoolValue(input, "is_preview_suffix_enabled")
				values["is_preview_suffix_enabled"] = flag
			}
			if value, present := input["mount_path"]; present {
				values["mount_path"] = a11bString(value)
			}
			if raw, present := input["content"]; present {
				content, _ := raw.(string)
				if content != a11bDerefContent(storage) && !a11TokenCanDeploy(r) {
					return a11bDeployForbidden(r, a11bContentDeployReason)
				}
				values["content"] = content
			}
			if len(values) > 0 {
				if err := model.Update(r.Context(), storage, values); err != nil {
					return web.Fail(fmt.Errorf("update storage %s: %w", storage.UUID, err))
				}
			}
			a11bAuditStorage(r, "api.database.storage_updated", teamID, database, storage.UUID, storage.ID, kind, a11bDeref(storage.MountPath))

			array, err := a11bStorageArray(storage, a11CanReadSecrets(r.Context()))
			if err != nil {
				return web.Fail(err)
			}
			array, err = a11bStorageWithResource(r.Context(), database, array)
			if err != nil {
				return web.Fail(err)
			}

			return web.JSON(array)
		}
	})
}

// A11bStorageDestroy answers DELETE /api/v1/databases/{uuid}/storages/{storage_uuid}.
func A11bStorageDestroy(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		uuid := r.PathValue("storage_uuid")
		persistent, err := a11bFindPersistentStorageByUUID(r, database, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if persistent != nil {
			if persistent.StandaloneSqliteID != nil {
				return a11Message(http.StatusUnprocessableEntity, "This volume is mounted by an application. Unlink it on the SQLite database page first.")
			}
			if err := a11bAbortIfStorageBackupsExist(r, models.LocalPersistentVolumeMorphName, persistent.ID); err != nil {
				return a11Message(http.StatusUnprocessableEntity, err.Error())
			}
			if err := model.Delete(r.Context(), persistent); err != nil {
				return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
			}
			a11bAuditStorage(r, "api.database.storage_deleted", teamID, database, uuid, persistent.ID, "persistent", persistent.MountPath)

			return web.JSON(map[string]any{"message": "Storage deleted."})
		}

		file, err := a11bFindFileStorageByUUID(r, database, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if file == nil {
			return a11Message(http.StatusNotFound, "Storage not found.")
		}
		if err := a11bAbortIfStorageBackupsExist(r, models.LocalFileVolumeMorphName, file.ID); err != nil {
			return a11Message(http.StatusUnprocessableEntity, err.Error())
		}
		if err := model.Delete(r.Context(), file); err != nil {
			return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
		}
		a11bAuditStorage(r, "api.database.storage_deleted", teamID, database, uuid, file.ID, "file", a11bDeref(file.MountPath))

		return web.JSON(map[string]any{"message": "Storage deleted."})
	})
}

// a11bStorageCreateErrors is the create validator of the PHP controller.
func a11bStorageCreateErrors(input map[string]any, kind string) map[string]any {
	errors := a11bStorageCommonErrors(input, a11bStorageCreateFields, kind, true)
	name := a11bString(input["name"])
	if kind == "persistent" {
		if name == "" {
			errors["name"] = []string{"The name field is required for persistent storages."}
		}
		for _, field := range []string{"content", "is_directory", "is_host_file", "fs_path"} {
			if _, present := input[field]; present {
				errors[field] = []string{"Field '" + field + "' is not valid for type 'persistent'."}
			}
		}
	}

	return errors
}

// a11bStorageUpdateErrors is the update validator of the PHP controller.
func a11bStorageUpdateErrors(input map[string]any, kind string) map[string]any {
	errors := a11bStorageCommonErrors(input, a11bStorageUpdateFields, kind, false)
	for _, field := range []string{"uuid"} {
		if value, present := input[field]; present {
			if _, ok := value.(string); !ok {
				errors[field] = []string{"The " + a11bFieldName(field) + " field must be a string."}
			}
		}
	}
	if value, present := input["id"]; present {
		if _, ok := a11IntegerValue(value); !ok {
			errors["id"] = []string{"The id field must be an integer."}
		}
	}

	return errors
}

// a11bStorageCommonErrors applies the rules that both storage writes share.
func a11bStorageCommonErrors(input map[string]any, allowed []string, kind string, requireMountPath bool) map[string]any {
	errors := map[string]any{}
	for field := range input {
		known := false
		for _, candidate := range allowed {
			if field == candidate {
				known = true
				break
			}
		}
		if !known {
			errors[field] = []string{"This field is not allowed."}
		}
	}

	rawType, present := input["type"]
	if !present || rawType == nil {
		if requireMountPath {
			errors["type"] = []string{"The type field is required."}
		}
	} else if text, ok := rawType.(string); !ok || (text != "persistent" && text != "file") {
		errors["type"] = []string{"The selected type is invalid."}
	}

	if value, present := input["name"]; present {
		if text, ok := value.(string); !ok {
			errors["name"] = []string{"The name field must be a string."}
		} else if !a11bVolumeNamePattern.MatchString(text) {
			errors["name"] = []string{"The name format is invalid."}
		}
	}

	if value, present := input["mount_path"]; present {
		text, ok := value.(string)
		switch {
		case !ok:
			errors["mount_path"] = []string{"The mount path field must be a string."}
		case kind == "persistent" || requireMountPath:
			if utf8.RuneCountInString(text) > 255 {
				errors["mount_path"] = []string{"The mount path field must not be greater than 255 characters."}
			} else if !a11bDirectoryPathPattern.MatchString(text) {
				errors["mount_path"] = []string{"The mount path must be an absolute path (start with /) and contain only letters, numbers, and . _ - / ~ @ +."}
			} else if a11bParentSegmentPattern.MatchString(text) {
				errors["mount_path"] = []string{"The mount path must not contain '..' segments."}
			}
		}
	} else if requireMountPath {
		errors["mount_path"] = []string{"The mount path field is required."}
	}

	if value, present := input["content"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["content"] = []string{"The content field must be a string."}
		}
	}
	for _, field := range []string{"is_directory", "is_host_file", "is_preview_suffix_enabled"} {
		if value, present := input[field]; present && !a11IsBool(value) {
			errors[field] = []string{"The " + a11bFieldName(field) + " field must be true or false."}
		}
	}
	if value, present := input["fs_path"]; present {
		if _, ok := value.(string); !ok {
			errors["fs_path"] = []string{"The fs path field must be a string."}
		}
	}

	return errors
}

// a11bFindPersistentStorage resolves the persistent storage of an update.
func a11bFindPersistentStorage(r *web.Request, database a11bDatabase, identifier any, byUUID bool) (*models.LocalPersistentVolume, *web.Response) {
	query := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID)
	if byUUID {
		query = query.WhereEq("uuid", identifier)
	} else {
		query = query.WhereEq("id", identifier)
	}
	storage, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, a11Message(http.StatusNotFound, "Storage not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load a storage of database %s: %w", database.Row.UUID, err))
	}

	return &storage, nil
}

// a11bFindFileStorage resolves the file storage of an update.
func a11bFindFileStorage(r *web.Request, database a11bDatabase, identifier any, byUUID bool) (*models.LocalFileVolume, *web.Response) {
	query := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID)
	if byUUID {
		query = query.WhereEq("uuid", identifier)
	} else {
		query = query.WhereEq("id", identifier)
	}
	storage, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, a11Message(http.StatusNotFound, "Storage not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load a storage of database %s: %w", database.Row.UUID, err))
	}

	return &storage, nil
}

func a11bFindPersistentStorageByUUID(r *web.Request, database a11bDatabase, uuid string) (*models.LocalPersistentVolume, error) {
	storage, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load storage %s of database %s: %w", uuid, database.Row.UUID, err)
	}

	return &storage, nil
}

func a11bFindFileStorageByUUID(r *web.Request, database a11bDatabase, uuid string) (*models.LocalFileVolume, error) {
	storage, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load storage %s of database %s: %w", uuid, database.Row.UUID, err)
	}

	return &storage, nil
}

// a11bPersistentStorages lists the volumes of a database by id.
func a11bPersistentStorages(r *web.Request, database a11bDatabase) ([]models.LocalPersistentVolume, error) {
	storages, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID).
		OrderBy("id").
		Get(r.Context())
	if err != nil {
		return nil, fmt.Errorf("load the storages of database %s: %w", database.Row.UUID, err)
	}

	return storages, nil
}

// a11bFileStorages lists the file mounts of a database by id.
func a11bFileStorages(r *web.Request, database a11bDatabase) ([]models.LocalFileVolume, error) {
	storages, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", database.Morph).
		WhereEq("resource_id", database.ID).
		OrderBy("id").
		Get(r.Context())
	if err != nil {
		return nil, fmt.Errorf("load the file storages of database %s: %w", database.Row.UUID, err)
	}

	return storages, nil
}

// a11bAbortIfStorageBackupsExist refuses a delete while a backup schedule of
// the storage still exists.
func a11bAbortIfStorageBackupsExist(r *web.Request, morphName string, id int64) error {
	exists, err := db.Table("scheduled_volume_backups").
		WhereEq("backupable_type", morphName).
		WhereEq("backupable_id", id).
		Exists(r.Context())
	if err != nil {
		return fmt.Errorf("check the backups of storage %d: %w", id, err)
	}
	if exists {
		return fmt.Errorf("Delete this directory backup schedule and its archives before deleting the directory.")
	}

	return nil
}

// a11bAuditStorage writes one storage audit row.
func a11bAuditStorage(r *web.Request, event string, teamID int64, database a11bDatabase, uuid string, id int64, kind, mountPath string) {
	audit.LogRequest(r, event, map[string]any{
		"team_id":       teamID,
		"database_uuid": database.Row.UUID,
		"storage_uuid":  uuid,
		"storage_id":    id,
		"storage_type":  kind,
		"mount_path":    mountPath,
	}, "info")
}

// a11bStorageIdentifier reads the uuid or id of a storage update body.
func a11bStorageIdentifier(input map[string]any) (any, bool) {
	if uuid, ok := input["uuid"].(string); ok && uuid != "" {
		return uuid, true
	}
	if id, present := input["id"]; present {
		if number, ok := a11IntegerValue(id); ok && number != 0 {
			return number, false
		}
	}

	return nil, false
}

func a11bStorageUUID(storage any) any {
	switch value := storage.(type) {
	case *models.LocalPersistentVolume:
		return value.UUID
	case *models.LocalFileVolume:
		return value.UUID
	}

	return nil
}

func a11bStorageID(storage any) any {
	switch value := storage.(type) {
	case *models.LocalPersistentVolume:
		return value.ID
	case *models.LocalFileVolume:
		return value.ID
	}

	return nil
}

func a11bString(value any) string {
	text, _ := value.(string)

	return text
}

func a11bDeref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func a11bDerefContent(storage *models.LocalFileVolume) string {
	if storage.Content == nil {
		return ""
	}

	return storage.Content.Value
}

// a11bFieldName is the field name Laravel prints in a validation message.
func a11bFieldName(field string) string {
	return a11bReplaceUnderscore(field)
}

func a11bReplaceUnderscore(field string) string {
	result := make([]rune, 0, len(field))
	for _, char := range field {
		if char == '_' {
			result = append(result, ' ')

			continue
		}
		result = append(result, char)
	}

	return string(result)
}

// a11bDatabaseConfigurationDir is the configuration directory of a database.
func (d a11bDatabase) DatabaseConfigurationDir() string {
	return database.DatabaseConfigurationDir + "/" + d.Row.UUID
}
