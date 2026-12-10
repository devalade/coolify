package applications

// X-04c: the storage endpoints of an application, which the MCP table calls
// through manage_storage.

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
	x04cAppVolumeNamePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	x04cAppDirectoryPathPattern = regexp.MustCompile(`^/([a-zA-Z0-9._\-/~@+]*)?$`)
	x04cAppParentSegmentPattern = regexp.MustCompile(`(^|/)\.\.(/|$)`)
)

var (
	x04cAppStorageCreateFields = []string{"type", "name", "mount_path", "content", "is_directory", "is_host_file", "fs_path"}
	x04cAppStorageUpdateFields = []string{"uuid", "id", "type", "is_preview_suffix_enabled", "name", "mount_path", "content"}
)

// X04cStorageIndex answers GET /api/v1/applications/{uuid}/storages.
func X04cStorageIndex(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	persistent, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the volumes of application %s: %w", application.UUID, err))
	}
	files, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the file storages of application %s: %w", application.UUID, err))
	}

	persistentBody := make([]any, 0, len(persistent))
	for index := range persistent {
		persistentBody = append(persistentBody, x04cAppPersistentStorageArray(&persistent[index]))
	}
	fileBody := make([]any, 0, len(files))
	for index := range files {
		fileBody = append(fileBody, x04cAppFileStorageArray(&files[index], x04cAppStorageSecrets(r)))
	}

	return web.JSON(map[string]any{
		"persistent_storages": persistentBody,
		"file_storages":       fileBody,
	})
}

// X04cStorageCreate answers POST /api/v1/applications/{uuid}/storages.
func X04cStorageCreate(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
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
	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	kind, _ := input["type"].(string)
	if errors := x04cAppStorageCreateErrors(input, kind); len(errors) > 0 {
		return x04cValidation(errors)
	}

	if kind == "persistent" {
		name, _ := input["name"].(string)
		volume := &models.LocalPersistentVolume{
			Name:         application.UUID + "-" + name,
			MountPath:    x04cAppString(input["mount_path"]),
			ResourceID:   &application.ID,
			ResourceType: x04cAppMorph(),
		}
		duplicate, err := volume.HasDuplicateName(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("check the storage name of application %s: %w", application.UUID, err))
		}
		if duplicate {
			return x04cValidation(map[string][]string{"name": {"The name is in use by another storage of this resource."}})
		}
		if err := model.Create(r, volume); err != nil {
			return web.Fail(fmt.Errorf("create a storage of application %s: %w", application.UUID, err))
		}
		audit.LogRequest(r, "api.application.storage_created", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"storage_uuid":     volume.UUID,
			"storage_type":     kind,
			"mount_path":       volume.MountPath,
		}, "info")

		return web.JSON(x04cAppPersistentStorageArray(volume)).WithStatus(http.StatusCreated)
	}

	file, failure := x04cCreateAppFileStorage(r, application, input)
	if failure != nil {
		return failure
	}
	audit.LogRequest(r, "api.application.storage_created", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"storage_uuid":     file.UUID,
		"storage_type":     kind,
		"mount_path":       x04cDerefString(file.MountPath),
	}, "info")

	return web.JSON(x04cAppFileStorageArray(file, x04cAppStorageSecrets(r))).WithStatus(http.StatusCreated)
}

// X04cStorageUpdate answers PATCH /api/v1/applications/{uuid}/storages.
func X04cStorageUpdate(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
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
	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	kind, _ := input["type"].(string)
	if errors := x04cAppStorageUpdateErrors(input, kind); len(errors) > 0 {
		return x04cValidation(errors)
	}
	identifier, byUUID := x04cAppStorageIdentifier(input)
	if !byUUID && identifier == nil {
		return x04cValidation(map[string][]string{"uuid": {"Either uuid or id is required."}})
	}

	if kind == "persistent" {
		volume, err := x04cAppPersistentStorage(r, application, identifier, byUUID)
		if err != nil {
			return web.Fail(err)
		}
		if volume == nil {
			return x04cMessage(http.StatusNotFound, "Storage not found.")
		}
		if _, present := input["content"]; present {
			return x04cValidation(map[string][]string{"content": {"Field 'content' is not valid for type 'persistent'."}})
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
					return x04cValidation(map[string][]string{"name": {"The name is in use by another storage of this resource."}})
				}
				values["name"] = name
			}
		}
		if value, present := input["mount_path"]; present {
			values["mount_path"] = x04cAppString(value)
		}
		if len(values) > 0 {
			if err := model.Update(r, volume, values); err != nil {
				return web.Fail(fmt.Errorf("update storage %s: %w", volume.UUID, err))
			}
		}
		audit.LogRequest(r, "api.application.storage_updated", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"storage_uuid":     volume.UUID,
			"storage_type":     kind,
			"mount_path":       volume.MountPath,
		}, "info")

		return web.JSON(x04cAppPersistentStorageArray(volume))
	}

	file, err := x04cAppFileStorage(r, application, identifier, byUUID)
	if err != nil {
		return web.Fail(err)
	}
	if file == nil {
		return x04cMessage(http.StatusNotFound, "Storage not found.")
	}
	for _, rejected := range []string{"name", "host_path"} {
		if _, present := input[rejected]; present {
			return x04cValidation(map[string][]string{rejected: {"Field '" + rejected + "' is not valid for type 'file'."}})
		}
	}
	values := db.Values{}
	if flag, present := input["is_preview_suffix_enabled"].(bool); present {
		values["is_preview_suffix_enabled"] = flag
	}
	if value, present := input["mount_path"]; present {
		values["mount_path"] = x04cAppString(value)
	}
	if raw, present := input["content"]; present {
		content, _ := raw.(string)
		if content != x04cAppFileContent(file) && !a08TokenCan(r, "deploy") {
			return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
		}
		values["content"] = content
	}
	if len(values) > 0 {
		if err := model.Update(r, file, values); err != nil {
			return web.Fail(fmt.Errorf("update storage %s: %w", file.UUID, err))
		}
	}
	audit.LogRequest(r, "api.application.storage_updated", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"storage_uuid":     file.UUID,
		"storage_type":     kind,
		"mount_path":       x04cDerefString(file.MountPath),
	}, "info")

	return web.JSON(x04cAppFileStorageArray(file, x04cAppStorageSecrets(r)))
}

// X04cStorageDestroy answers DELETE
// /api/v1/applications/{uuid}/storages/{storage_uuid}.
func X04cStorageDestroy(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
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

	uuid := r.PathValue("storage_uuid")
	volume, err := x04cAppPersistentStorageByUUID(r, application, uuid)
	if err != nil {
		return web.Fail(err)
	}
	if volume != nil {
		if err := model.Delete(r, volume); err != nil {
			return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
		}
		audit.LogRequest(r, "api.application.storage_deleted", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"storage_uuid":     uuid,
			"storage_type":     "persistent",
			"mount_path":       volume.MountPath,
		}, "info")

		return web.JSON(map[string]any{"message": "Storage deleted."})
	}

	file, err := x04cAppFileStorageByUUID(r, application, uuid)
	if err != nil {
		return web.Fail(err)
	}
	if file == nil {
		return x04cMessage(http.StatusNotFound, "Storage not found.")
	}
	if err := model.Delete(r, file); err != nil {
		return web.Fail(fmt.Errorf("delete storage %s: %w", uuid, err))
	}
	audit.LogRequest(r, "api.application.storage_deleted", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"storage_uuid":     uuid,
		"storage_type":     "file",
		"mount_path":       x04cDerefString(file.MountPath),
	}, "info")

	return web.JSON(map[string]any{"message": "Storage deleted."})
}

func x04cCreateAppFileStorage(r *web.Request, application *models.Application, input map[string]any) (*models.LocalFileVolume, *web.Response) {
	for _, rejected := range []string{"name", "host_path"} {
		if _, present := input[rejected]; present {
			return nil, x04cValidation(map[string][]string{rejected: {"Field '" + rejected + "' is not valid for type 'file'."}})
		}
	}
	isDirectory, _ := input["is_directory"].(bool)
	isHostFile, _ := input["is_host_file"].(bool)
	fsPath := x04cAppString(input["fs_path"])
	content, hasContent := input["content"].(string)
	if isDirectory && isHostFile {
		return nil, x04cValidation(map[string][]string{"is_host_file": {"Host file mounts cannot also be directory mounts."}})
	}

	configDir := resourceops.ApplicationConfigDir + "/" + application.UUID
	file := &models.LocalFileVolume{
		ResourceID:   &application.ID,
		ResourceType: x04cAppMorph(),
	}
	mountPath := x04cAppString(input["mount_path"])
	switch {
	case isDirectory:
		if fsPath == "" {
			return nil, x04cValidation(map[string][]string{"fs_path": {"The fs_path field is required for directory mounts."}})
		}
		hostPath, err := x04cAppResolveHostPath(configDir, fsPath)
		if err != nil {
			return nil, x04cValidation(map[string][]string{"fs_path": {err.Error()}})
		}
		path, err := x04cAppValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cValidation(map[string][]string{"fs_path": {err.Error()}})
		}
		if !x04cAppInside(configDir, hostPath) && !a08TokenCan(r, "deploy") {
			return nil, x04cAppDeployForbidden()
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsDirectory = true
	case isHostFile:
		if fsPath == "" {
			return nil, x04cValidation(map[string][]string{"fs_path": {"The fs_path field is required for host file mounts."}})
		}
		if hasContent && content != "" {
			return nil, x04cValidation(map[string][]string{"content": {"Content is not valid for host file mounts."}})
		}
		if _, err := x04cAppValidateMountPath(fsPath); err != nil {
			return nil, x04cValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		path, err := x04cAppValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		file.FsPath = fsPath
		file.MountPath = &path
		file.IsHostFile = true
	default:
		path, err := x04cAppValidateMountPath(mountPath)
		if err != nil {
			return nil, x04cValidation(map[string][]string{"mount_path": {err.Error()}})
		}
		field := "mount_path"
		hostPath, err := x04cAppConfinePath(configDir, path)
		if fsPath != "" {
			field = "fs_path"
			hostPath, err = x04cAppResolveHostPath(configDir, fsPath)
		}
		if err != nil {
			return nil, x04cValidation(map[string][]string{field: {err.Error()}})
		}
		if fsPath != "" && !x04cAppInside(configDir, hostPath) && !a08TokenCan(r, "deploy") {
			return nil, x04cAppDeployForbidden()
		}
		if hasContent && content != "" && !a08TokenCan(r, "deploy") {
			return nil, x04cAppDeployForbidden()
		}
		file.FsPath = hostPath
		file.MountPath = &path
		if hasContent {
			encrypted := crypt.NewEncrypted(content)
			file.Content = &encrypted
		}
	}

	if err := model.Create(r, file); err != nil {
		return nil, web.Fail(fmt.Errorf("create a file storage of application %s: %w", application.UUID, err))
	}

	return file, nil
}

func x04cAppDeployForbidden() *web.Response {
	return web.JSON(map[string]any{
		"message": "Missing required permissions: deploy",
	}).WithStatus(http.StatusForbidden)
}

func x04cAppStorageSecrets(r *web.Request) bool {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return flags.CanReadSensitive
}

func x04cAppPersistentStorageArray(volume *models.LocalPersistentVolume) map[string]any {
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

func x04cAppFileStorageArray(file *models.LocalFileVolume, secrets bool) map[string]any {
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

func x04cAppPersistentStorage(r *web.Request, application *models.Application, identifier any, byUUID bool) (*models.LocalPersistentVolume, error) {
	query := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID)
	if byUUID {
		query = query.WhereEq("uuid", identifier)
	} else {
		query = query.WhereEq("id", identifier)
	}
	volume, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the storage of application %s: %w", application.UUID, err)
	}

	return &volume, nil
}

func x04cAppPersistentStorageByUUID(r *web.Request, application *models.Application, uuid string) (*models.LocalPersistentVolume, error) {
	return x04cAppPersistentStorage(r, application, uuid, true)
}

func x04cAppFileStorage(r *web.Request, application *models.Application, identifier any, byUUID bool) (*models.LocalFileVolume, error) {
	query := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID)
	if byUUID {
		query = query.WhereEq("uuid", identifier)
	} else {
		query = query.WhereEq("id", identifier)
	}
	file, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the file storage of application %s: %w", application.UUID, err)
	}

	return &file, nil
}

func x04cAppFileStorageByUUID(r *web.Request, application *models.Application, uuid string) (*models.LocalFileVolume, error) {
	return x04cAppFileStorage(r, application, uuid, true)
}

func x04cAppStorageCreateErrors(input map[string]any, kind string) map[string][]string {
	errors := x04cAppStorageCommonErrors(input, x04cAppStorageCreateFields, kind, true)
	name := x04cAppString(input["name"])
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

	return errors
}

func x04cAppStorageUpdateErrors(input map[string]any, kind string) map[string][]string {
	errors := x04cAppStorageCommonErrors(input, x04cAppStorageUpdateFields, kind, false)
	if value, present := input["uuid"]; present {
		if _, ok := value.(string); !ok {
			errors["uuid"] = []string{"The uuid field must be a string."}
		}
	}
	if value, present := input["id"]; present {
		if _, ok := value.(float64); !ok {
			errors["id"] = []string{"The id field must be an integer."}
		}
	}

	return errors
}

func x04cAppStorageCommonErrors(input map[string]any, allowed []string, kind string, requireMount bool) map[string][]string {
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
		} else if !x04cAppVolumeNamePattern.MatchString(text) {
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
			} else if _, err := x04cAppValidateMountPath(text); err != nil {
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

func x04cAppStorageIdentifier(input map[string]any) (any, bool) {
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

func x04cAppValidateMountPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("The mount path field is required.")
	}
	if !x04cAppDirectoryPathPattern.MatchString(value) || !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("The mount path must be an absolute path (start with /) and contain only letters, numbers, and . _ - / ~ @ +.")
	}
	if x04cAppParentSegmentPattern.MatchString(value) {
		return "", fmt.Errorf("The mount path must not contain '..' segments.")
	}

	return value, nil
}

func x04cAppResolveHostPath(base, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("The fs_path field is required.")
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~") {
		return trimmed, nil
	}

	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(trimmed, "/"), nil
}

func x04cAppConfinePath(base, value string) (string, error) {
	path, err := x04cAppValidateMountPath(value)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(strings.TrimPrefix(path, "/"), "/"), nil
}

func x04cAppInside(base, path string) bool {
	cleanBase := strings.TrimRight(base, "/") + "/"
	cleanPath := path
	if !strings.HasPrefix(cleanPath, "/") {
		cleanPath = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(cleanPath, "/")
	}

	return strings.HasPrefix(cleanPath, cleanBase) && !strings.Contains(cleanPath, "/../")
}

func x04cAppFileContent(file *models.LocalFileVolume) string {
	if file.Content == nil {
		return ""
	}

	return file.Content.Value
}

func x04cAppString(value any) string {
	text, _ := value.(string)

	return text
}

func x04cAppMorph() *string {
	morph := models.ApplicationMorphName

	return &morph
}
