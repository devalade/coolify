package services

// X-04c: the storage endpoints of a service. A service storage belongs to one
// of the service applications or databases, which the body names with
// resource_uuid on create and which an update or delete finds by storage uuid
// across the parts of the service.

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/resourceops"
	"app/middleware"
	"app/models"
	"app/policies"
)

var (
	x04cVolumeNamePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	x04cDirectoryPathPattern = regexp.MustCompile(`^/([a-zA-Z0-9._\-/~@+]*)?$`)
	x04cParentSegmentPattern = regexp.MustCompile(`(^|/)\.\.(/|$)`)
)

var (
	x04cStorageCreateFields = []string{"type", "resource_uuid", "name", "mount_path", "content", "is_directory", "is_host_file", "fs_path"}
	x04cStorageUpdateFields = []string{"uuid", "id", "type", "is_preview_suffix_enabled", "name", "mount_path", "content"}
)

// X04cStorageIndex answers GET /api/v1/services/{uuid}/storages.
func X04cStorageIndex(r *web.Request) *web.Response {
	return x04cServiceStorageOf(r, policies.ViewService, func(service *models.Service, _ int64) *web.Response {
		parts, err := x04cServiceParts(r, service)
		if err != nil {
			return web.Fail(err)
		}
		persistent := []any{}
		files := []any{}
		secrets := x04cStorageSecrets(r)
		for _, part := range parts {
			storages, err := model.Query[models.LocalPersistentVolume]().
				WhereEq("resource_type", part.Morph).
				WhereEq("resource_id", part.ID).
				OrderBy("id").
				Get(r)
			if err != nil {
				return web.Fail(fmt.Errorf("list the volumes of service %s: %w", service.UUID, err))
			}
			for index := range storages {
				persistent = append(persistent, x04cPersistentStorageArray(&storages[index]))
			}
			fileStorages, err := model.Query[models.LocalFileVolume]().
				WhereEq("resource_type", part.Morph).
				WhereEq("resource_id", part.ID).
				OrderBy("id").
				Get(r)
			if err != nil {
				return web.Fail(fmt.Errorf("list the file storages of service %s: %w", service.UUID, err))
			}
			for index := range fileStorages {
				files = append(files, x04cFileStorageArray(&fileStorages[index], secrets))
			}
		}

		return web.JSON(map[string]any{
			"persistent_storages": persistent,
			"file_storages":       files,
		})
	})
}

// X04cStorageCreate answers POST /api/v1/services/{uuid}/storages.
func X04cStorageCreate(r *web.Request) *web.Response {
	input, failure := x04cServiceBody(r)
	if failure != nil {
		return failure
	}
	kind, _ := input["type"].(string)
	if errors := x04cStorageCreateErrors(input, kind); len(errors) > 0 {
		return x04cServiceValidation(errors)
	}

	return x04cServiceStorageOf(r, policies.UpdateService, func(service *models.Service, teamID int64) *web.Response {
		resourceUUID, _ := input["resource_uuid"].(string)
		part, err := x04cServicePartByUUID(r, service, resourceUUID)
		if err != nil {
			return web.Fail(err)
		}
		if part == nil {
			return x04cServiceMessage(http.StatusNotFound, "Service resource not found.")
		}

		if kind == "persistent" {
			name, _ := input["name"].(string)
			volume := &models.LocalPersistentVolume{
				Name:         part.UUID + "-" + name,
				MountPath:    x04cString(input["mount_path"]),
				ResourceID:   &part.ID,
				ResourceType: &part.Morph,
			}
			duplicate, err := volume.HasDuplicateName(r.Context())
			if err != nil {
				return web.Fail(fmt.Errorf("check the storage name of service %s: %w", service.UUID, err))
			}
			if duplicate {
				return x04cServiceValidation(map[string][]string{"name": {"The name is in use by another storage of this resource."}})
			}
			if err := model.Create(r, volume); err != nil {
				return web.Fail(fmt.Errorf("create a storage of service %s: %w", service.UUID, err))
			}
			audit.LogRequest(r, "api.service.storage_created", map[string]any{
				"team_id":      teamID,
				"service_uuid": service.UUID,
				"storage_uuid": volume.UUID,
				"storage_type": kind,
				"mount_path":   volume.MountPath,
			}, "info")

			return web.JSON(x04cPersistentStorageArray(volume)).WithStatus(http.StatusCreated)
		}

		file, failure := x04cCreateServiceFileStorage(r, service, part, input)
		if failure != nil {
			return failure
		}
		audit.LogRequest(r, "api.service.storage_created", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"storage_uuid": file.UUID,
			"storage_type": kind,
			"mount_path":   x04cDerefString(file.MountPath),
		}, "info")

		return web.JSON(x04cFileStorageArray(file, x04cStorageSecrets(r))).WithStatus(http.StatusCreated)
	})
}

// X04cStorageUpdate answers PATCH /api/v1/services/{uuid}/storages.
func X04cStorageUpdate(r *web.Request) *web.Response {
	input, failure := x04cServiceBody(r)
	if failure != nil {
		return failure
	}
	kind, _ := input["type"].(string)
	if errors := x04cStorageUpdateErrors(input, kind); len(errors) > 0 {
		return x04cServiceValidation(errors)
	}
	identifier, byUUID := x04cStorageIdentifier(input)
	if !byUUID && identifier == nil {
		return x04cServiceValidation(map[string][]string{"uuid": {"Either uuid or id is required."}})
	}

	return x04cServiceStorageOf(r, policies.UpdateService, func(service *models.Service, teamID int64) *web.Response {
		parts, err := x04cServiceParts(r, service)
		if err != nil {
			return web.Fail(err)
		}

		if kind == "persistent" {
			volume, err := x04cFindServicePersistentStorage(r, parts, identifier, byUUID)
			if err != nil {
				return web.Fail(err)
			}
			if volume == nil {
				return x04cServiceMessage(http.StatusNotFound, "Storage not found.")
			}
			if _, present := input["content"]; present {
				return x04cServiceValidation(map[string][]string{"content": {"Field 'content' is not valid for type 'persistent'."}})
			}
			values := db.Values{}
			if flag, present := input["is_preview_suffix_enabled"].(bool); present {
				values["is_preview_suffix_enabled"] = flag
			}
			if value, present := input["name"]; present {
				name, _ := value.(string)
				if name != volume.Name {
					volume.Name = name
					duplicate, err := volume.HasDuplicateName(r.Context())
					if err != nil {
						return web.Fail(err)
					}
					if duplicate {
						return x04cServiceValidation(map[string][]string{"name": {"The name is in use by another storage of this resource."}})
					}
					values["name"] = name
				}
			}
			if value, present := input["mount_path"]; present {
				values["mount_path"] = x04cString(value)
			}
			if len(values) > 0 {
				if err := model.Update(r, volume, values); err != nil {
					return web.Fail(fmt.Errorf("update storage %s: %w", volume.UUID, err))
				}
			}
			audit.LogRequest(r, "api.service.storage_updated", map[string]any{
				"team_id":      teamID,
				"service_uuid": service.UUID,
				"storage_uuid": volume.UUID,
				"storage_type": kind,
				"mount_path":   volume.MountPath,
			}, "info")

			return web.JSON(x04cPersistentStorageArray(volume))
		}

		file, err := x04cFindServiceFileStorage(r, parts, identifier, byUUID)
		if err != nil {
			return web.Fail(err)
		}
		if file == nil {
			return x04cServiceMessage(http.StatusNotFound, "Storage not found.")
		}
		for _, rejected := range []string{"name", "host_path"} {
			if _, present := input[rejected]; present {
				return x04cServiceValidation(map[string][]string{rejected: {"Field '" + rejected + "' is not valid for type 'file'."}})
			}
		}
		values := db.Values{}
		if flag, present := input["is_preview_suffix_enabled"].(bool); present {
			values["is_preview_suffix_enabled"] = flag
		}
		if value, present := input["mount_path"]; present {
			values["mount_path"] = x04cString(value)
		}
		if raw, present := input["content"]; present {
			content, _ := raw.(string)
			if content != x04cFileContent(file) && !x04cServiceTokenCan(r, "deploy") {
				return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
			}
			values["content"] = content
		}
		if len(values) > 0 {
			if err := model.Update(r, file, values); err != nil {
				return web.Fail(fmt.Errorf("update storage %s: %w", file.UUID, err))
			}
		}
		audit.LogRequest(r, "api.service.storage_updated", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"storage_uuid": file.UUID,
			"storage_type": kind,
			"mount_path":   x04cDerefString(file.MountPath),
		}, "info")

		return web.JSON(x04cFileStorageArray(file, x04cStorageSecrets(r)))
	})
}

// X04cStorageDestroy answers DELETE
// /api/v1/services/{uuid}/storages/{storage_uuid}.
func X04cStorageDestroy(r *web.Request) *web.Response {
	return x04cServiceStorageOf(r, policies.DeleteService, func(service *models.Service, teamID int64) *web.Response {
		parts, err := x04cServiceParts(r, service)
		if err != nil {
			return web.Fail(err)
		}
		uuid := r.PathValue("storage_uuid")
		volume, err := x04cFindServicePersistentStorage(r, parts, uuid, true)
		if err != nil {
			return web.Fail(err)
		}
		if volume != nil {
			if err := model.Delete(r, volume); err != nil {
				return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
			}
			audit.LogRequest(r, "api.service.storage_deleted", map[string]any{
				"team_id":      teamID,
				"service_uuid": service.UUID,
				"storage_uuid": uuid,
				"storage_type": "persistent",
				"mount_path":   volume.MountPath,
			}, "info")

			return web.JSON(map[string]any{"message": "Storage deleted."})
		}
		file, err := x04cFindServiceFileStorage(r, parts, uuid, true)
		if err != nil {
			return web.Fail(err)
		}
		if file == nil {
			return x04cServiceMessage(http.StatusNotFound, "Storage not found.")
		}
		if err := model.Delete(r, file); err != nil {
			return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
		}
		audit.LogRequest(r, "api.service.storage_deleted", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"storage_uuid": uuid,
			"storage_type": "file",
			"mount_path":   x04cDerefString(file.MountPath),
		}, "info")

		return web.JSON(map[string]any{"message": "Storage deleted."})
	})
}

// x04cServicePart is one application or database of a service.
type x04cServicePart struct {
	ID    int64
	UUID  string
	Morph string
}

// x04cServiceParts lists the parts of a service.
func x04cServiceParts(r *web.Request, service *models.Service) ([]x04cServicePart, error) {
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of service %s: %w", service.UUID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the databases of service %s: %w", service.UUID, err)
	}
	parts := make([]x04cServicePart, 0, len(applications)+len(databases))
	for index := range applications {
		parts = append(parts, x04cServicePart{ID: applications[index].ID, UUID: applications[index].UUID, Morph: models.ServiceApplicationMorphName})
	}
	for index := range databases {
		parts = append(parts, x04cServicePart{ID: databases[index].ID, UUID: databases[index].UUID, Morph: models.ServiceDatabaseMorphName})
	}

	return parts, nil
}

func x04cServicePartByUUID(r *web.Request, service *models.Service, uuid string) (*x04cServicePart, error) {
	parts, err := x04cServiceParts(r, service)
	if err != nil {
		return nil, err
	}
	for index := range parts {
		if parts[index].UUID == uuid {
			return &parts[index], nil
		}
	}

	return nil, nil
}

// x04cServiceStorageOf loads the service, authorizes the action, and runs it.
func x04cServiceStorageOf(r *web.Request, ability func(*models.Service) auth.Ability[models.User], handle func(*models.Service, int64) *web.Response) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), ability(service)); err != nil {
		return web.Fail(err)
	}

	return handle(service, teamID)
}

// x04cCreateServiceFileStorage stores a file or directory mount of a part.
func x04cCreateServiceFileStorage(r *web.Request, service *models.Service, part *x04cServicePart, input map[string]any) (*models.LocalFileVolume, *web.Response) {
	for _, rejected := range []string{"name", "host_path"} {
		if _, present := input[rejected]; present {
			return nil, x04cServiceValidation(map[string][]string{rejected: {"Field '" + rejected + "' is not valid for type 'file'."}})
		}
	}
	isDirectory, _ := input["is_directory"].(bool)
	isHostFile, _ := input["is_host_file"].(bool)
	fsPath := x04cString(input["fs_path"])
	content, hasContent := input["content"].(string)
	if isDirectory && isHostFile {
		return nil, x04cServiceValidation(map[string][]string{"is_host_file": {"Host file mounts cannot also be directory mounts."}})
	}

	configDir := resourceops.ServiceConfigDir + "/" + service.UUID
	file := &models.LocalFileVolume{
		ResourceID:   &part.ID,
		ResourceType: &part.Morph,
	}
	mountPath := x04cString(input["mount_path"])
	switch {
	case isDirectory:
		if fsPath == "" {
			return nil, x04cServiceValidation(map[string][]string{"fs_path": {"The fs_path field is required for directory mounts."}})
		}
		hostPath, err := x04cResolveHostPath(configDir, fsPath)
		if err != nil {
			return nil, x04cServiceValidation(map[string][]string{"fs_path": {err.Error()}})
		}
		path, err := x04cValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cServiceValidation(map[string][]string{"fs_path": {err.Error()}})
		}
		if !x04cInside(configDir, hostPath) && !x04cServiceTokenCan(r, "deploy") {
			return nil, x04cServiceDeployForbidden()
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsDirectory = true
	case isHostFile:
		if fsPath == "" {
			return nil, x04cServiceValidation(map[string][]string{"fs_path": {"The fs_path field is required for host file mounts."}})
		}
		if hasContent && content != "" {
			return nil, x04cServiceValidation(map[string][]string{"content": {"Content is not valid for host file mounts."}})
		}
		if _, err := x04cValidateMountPath(fsPath); err != nil {
			return nil, x04cServiceValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		path, err := x04cValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cServiceValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		file.FsPath = fsPath
		file.MountPath = &path
		file.IsHostFile = true
	default:
		path, err := x04cValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cServiceValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		field := "mount_path"
		hostPath, err := x04cConfinePath(configDir, path)
		if fsPath != "" {
			field = "fs_path"
			hostPath, err = x04cResolveHostPath(configDir, fsPath)
		}
		if err != nil {
			return nil, x04cServiceValidation(map[string][]string{field: {err.Error()}})
		}
		if fsPath != "" && !x04cInside(configDir, hostPath) && !x04cServiceTokenCan(r, "deploy") {
			return nil, x04cServiceDeployForbidden()
		}
		if hasContent && content != "" && !x04cServiceTokenCan(r, "deploy") {
			return nil, x04cServiceDeployForbidden()
		}
		file.FsPath = hostPath
		file.MountPath = &path
		if hasContent {
			encrypted := crypt.NewEncrypted(content)
			file.Content = &encrypted
		}
	}

	if err := model.Create(r, file); err != nil {
		return nil, web.Fail(fmt.Errorf("create a file storage of service %s: %w", service.UUID, err))
	}

	return file, nil
}

func x04cServiceDeployForbidden() *web.Response {
	return web.JSON(map[string]any{
		"message": "Missing required permissions: deploy",
	}).WithStatus(http.StatusForbidden)
}

// x04cStorageSecrets reports whether the token may read file contents.
func x04cStorageSecrets(r *web.Request) bool {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return flags.CanReadSensitive
}

// x04cPersistentStorageArray is a persistent storage as the API serializes it.
func x04cPersistentStorageArray(volume *models.LocalPersistentVolume) map[string]any {
	return map[string]any{
		"id":                             volume.ID,
		"uuid":                           volume.UUID,
		"name":                           volume.Name,
		"mount_path":                     volume.MountPath,
		"host_path":                      volume.HostPath,
		"container_id":                   volume.ContainerID,
		"resource_type":                  volume.ResourceType,
		"resource_id":                    volume.ResourceID,
		"is_preview_suffix_enabled":      volume.IsPreviewSuffixEnabled,
		"standalone_sqlite_id":           volume.StandaloneSqliteID,
		"ignores_compose_driver_options": volume.IgnoresComposeDriverOptions,
		"created_at":                     volume.CreatedAt,
		"updated_at":                     volume.UpdatedAt,
	}
}

// x04cFileStorageArray is a file storage as the API serializes it.
func x04cFileStorageArray(file *models.LocalFileVolume, secrets bool) map[string]any {
	array := map[string]any{
		"id":                        file.ID,
		"uuid":                      file.UUID,
		"fs_path":                   file.FsPath,
		"mount_path":                file.MountPath,
		"resource_type":             file.ResourceType,
		"resource_id":               file.ResourceID,
		"is_directory":              file.IsDirectory,
		"chown":                     file.Chown,
		"chmod":                     file.Chmod,
		"is_based_on_git":           file.IsBasedOnGit,
		"is_preview_suffix_enabled": file.IsPreviewSuffixEnabled,
		"is_host_file":              file.IsHostFile,
		"fs_path_hash":              file.FsPathHash,
		"variable_fs_path":          file.VariableFsPath,
		"created_at":                file.CreatedAt,
		"updated_at":                file.UpdatedAt,
	}
	if secrets && file.Content != nil {
		array["content"] = file.Content.Value
	}

	return array
}

// x04cFindServicePersistentStorage finds a volume across the parts.
func x04cFindServicePersistentStorage(r *web.Request, parts []x04cServicePart, identifier any, byUUID bool) (*models.LocalPersistentVolume, error) {
	for _, part := range parts {
		query := model.Query[models.LocalPersistentVolume]().
			WhereEq("resource_type", part.Morph).
			WhereEq("resource_id", part.ID)
		if byUUID {
			query = query.WhereEq("uuid", identifier)
		} else {
			query = query.WhereEq("id", identifier)
		}
		volume, err := query.First(r)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load the storage of service part %s: %w", part.UUID, err)
		}

		return &volume, nil
	}

	return nil, nil
}

func x04cFindServiceFileStorage(r *web.Request, parts []x04cServicePart, identifier any, byUUID bool) (*models.LocalFileVolume, error) {
	for _, part := range parts {
		query := model.Query[models.LocalFileVolume]().
			WhereEq("resource_type", part.Morph).
			WhereEq("resource_id", part.ID)
		if byUUID {
			query = query.WhereEq("uuid", identifier)
		} else {
			query = query.WhereEq("id", identifier)
		}
		file, err := query.First(r)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load the file storage of service part %s: %w", part.UUID, err)
		}

		return &file, nil
	}

	return nil, nil
}

// x04cStorageCreateErrors is the create validator.
func x04cStorageCreateErrors(input map[string]any, kind string) map[string][]string {
	errors := x04cStorageCommonErrors(input, x04cStorageCreateFields, kind, true)
	name := x04cString(input["name"])
	if kind == "persistent" && name == "" {
		errors["name"] = []string{"The name field is required for persistent storages."}
	}
	if kind == "persistent" {
		for _, field := range []string{"content", "is_directory", "is_host_file", "fs_path"} {
			if _, present := input[field]; present {
				errors[field] = []string{"Field '" + field + "' is not valid for type 'persistent'."}
			}
		}
	}
	if value, present := input["resource_uuid"]; !present || value == nil {
		errors["resource_uuid"] = []string{"The resource uuid field is required."}
	}

	return errors
}

// x04cStorageUpdateErrors is the update validator.
func x04cStorageUpdateErrors(input map[string]any, kind string) map[string][]string {
	errors := x04cStorageCommonErrors(input, x04cStorageUpdateFields, kind, false)
	for _, field := range []string{"uuid"} {
		if value, present := input[field]; present {
			if _, ok := value.(string); !ok {
				errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " field must be a string."}
			}
		}
	}
	if value, present := input["id"]; present {
		if _, ok := value.(float64); !ok {
			errors["id"] = []string{"The id field must be an integer."}
		}
	}

	return errors
}

func x04cStorageCommonErrors(input map[string]any, allowed []string, kind string, requireMount bool) map[string][]string {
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

	rawType, present := input["type"]
	if !present || rawType == nil {
		if requireMount {
			errors["type"] = []string{"The type field is required."}
		}
	} else if text, ok := rawType.(string); !ok || (text != "persistent" && text != "file") {
		errors["type"] = []string{"The selected type is invalid."}
	}
	if value, present := input["name"]; present {
		if text, ok := value.(string); !ok {
			errors["name"] = []string{"The name field must be a string."}
		} else if !x04cVolumeNamePattern.MatchString(text) {
			errors["name"] = []string{"The name format is invalid."}
		}
	}
	if value, present := input["mount_path"]; present {
		text, ok := value.(string)
		switch {
		case !ok:
			errors["mount_path"] = []string{"The mount path field must be a string."}
		case kind == "persistent" || requireMount:
			if len(text) > 255 {
				errors["mount_path"] = []string{"The mount path field must not be greater than 255 characters."}
			} else if _, err := x04cValidateMountPath(text); err != nil {
				errors["mount_path"] = []string{err.Error()}
			}
		}
	} else if requireMount {
		errors["mount_path"] = []string{"The mount path field is required."}
	}
	if value, present := input["content"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["content"] = []string{"The content field must be a string."}
		}
	}
	for _, field := range []string{"is_directory", "is_host_file", "is_preview_suffix_enabled"} {
		if value, present := input[field]; present {
			if _, ok := value.(bool); !ok {
				errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " field must be true or false."}
			}
		}
	}
	if value, present := input["fs_path"]; present {
		if _, ok := value.(string); !ok {
			errors["fs_path"] = []string{"The fs path field must be a string."}
		}
	}

	return errors
}

// x04cStorageIdentifier reads the uuid or id of an update body.
func x04cStorageIdentifier(input map[string]any) (any, bool) {
	if uuid, ok := input["uuid"].(string); ok && uuid != "" {
		return uuid, true
	}
	if id, present := input["id"]; present {
		if number, ok := id.(float64); ok && number != 0 {
			return int64(number), false
		}
	}

	return nil, false
}

// x04cValidateMountPath is validateFileMountPath().
func x04cValidateMountPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("The mount path field is required.")
	}
	if !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("The mount path must be an absolute path (start with /) and contain only letters, numbers, and . _ - / ~ @ +.")
	}
	if !x04cDirectoryPathPattern.MatchString(value) {
		return "", fmt.Errorf("The mount path must be an absolute path (start with /) and contain only letters, numbers, and . _ - / ~ @ +.")
	}
	if x04cParentSegmentPattern.MatchString(value) {
		return "", fmt.Errorf("The mount path must not contain '..' segments.")
	}

	return value, nil
}

// x04cResolveHostPath resolves a source path inside the service directory.
func x04cResolveHostPath(base, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("The fs_path field is required.")
	}
	if strings.HasPrefix(trimmed, "/") {
		return trimmed, nil
	}
	if strings.HasPrefix(trimmed, "~") {
		return trimmed, nil
	}

	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(trimmed, "/"), nil
}

// x04cConfinePath keeps a relative mount path inside the service directory.
func x04cConfinePath(base, value string) (string, error) {
	path, err := x04cValidateMountPath(value)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(strings.TrimPrefix(path, "/"), "/"), nil
}

// x04cInside reports whether a path stays inside a base directory.
func x04cInside(base, path string) bool {
	cleanBase := strings.TrimRight(base, "/") + "/"
	cleanPath := path
	if !strings.HasPrefix(cleanPath, "/") {
		cleanPath = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(cleanPath, "/")
	}

	return strings.HasPrefix(cleanPath, cleanBase) && !strings.Contains(cleanPath, "/../")
}

func x04cFileContent(file *models.LocalFileVolume) string {
	if file.Content == nil {
		return ""
	}

	return file.Content.Value
}

func x04cString(value any) string {
	text, _ := value.(string)

	return text
}

func x04cDerefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
