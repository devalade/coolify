package databases

// U-10: the persistent storage screen of a standalone database, ported from
// App\Livewire\Project\Service\Storage and
// App\Livewire\Project\Shared\Storages\All.

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/storageui"
	"app/internal/audit"
	"app/internal/database"
	"app/models"
	"app/policies"
)

// U10DatabaseStorages answers GET of the persistent storage screen.
func U10DatabaseStorages(r *web.Request) *web.Response {
	page, failure := u10DatabaseStorageTarget(r, false)
	if failure != nil {
		return failure
	}

	return inertia.Render("Project/Database/Storages", inertia.Props{
		"page": page,
	})
}

// u10DatabaseStorageTarget loads the database of the route, checks the policy
// of a write, and builds the storage lists.
func u10DatabaseStorageTarget(r *web.Request, write bool) (storageui.U10StoragesProps, *web.Response) {
	record, failure := u06Find(r)
	if failure != nil {
		return storageui.U10StoragesProps{}, failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewDatabase(record.resource())); err != nil {
		return storageui.U10StoragesProps{}, web.Fail(err)
	}
	canUpdate, err := u06CanUpdate(r, record)
	if err != nil {
		return storageui.U10StoragesProps{}, web.Fail(err)
	}
	if write {
		if err := auth.Authorize(r.Context(), policies.UpdateDatabase(record.resource())); err != nil {
			return storageui.U10StoragesProps{}, web.Fail(err)
		}
	}
	project, environment, failure := u06RouteRecords(r)
	if failure != nil {
		return storageui.U10StoragesProps{}, failure
	}

	row := a11bDatabase{
		Row: a10Row{
			Model:         record.Model,
			UUID:          record.UUID,
			DatabaseType:  record.Type,
			EnvironmentID: &record.EnvironmentID,
		},
		Morph: a10MorphOf(record.Type),
		ID:    record.ID,
		Table: record.Table,
	}
	server, err := u06Server(r.Context(), record)
	if err != nil {
		return storageui.U10StoragesProps{}, web.Fail(err)
	}
	serverName := ""
	if server != nil {
		serverName = server.Name
	}
	props := storageui.U10StoragesProps{
		Project:     storageui.U10Project{UUID: project.UUID, Name: project.Name},
		Environment: storageui.U10Environment{UUID: environment.UUID, Name: environment.Name},
		Resource: storageui.U10Resource{
			UUID:       record.UUID,
			Name:       record.Name,
			Kind:       "database",
			Status:     record.Status,
			StatusType: u06StatusType(record.Status),
			ServerName: serverName,
			TypeLabel:  record.Label,
			Type:       record.Type,
		},
		CanUpdate:              canUpdate,
		DefaultVolumeName:      storageui.U10DefaultVolumeName(record.Name),
		DefaultDirectorySource: database.DatabaseConfigurationDir + "/" + record.UUID,
		Volumes:                []storageui.U10Volume{},
		Files:                  []storageui.U10FileMount{},
		Directories:            []storageui.U10FileMount{},
	}

	volumes, err := a11bPersistentStorages(r, row)
	if err != nil {
		return props, web.Fail(err)
	}
	for index := range volumes {
		volume := &volumes[index]
		props.Volumes = append(props.Volumes, storageui.U10Volume{
			UUID:             volume.UUID,
			Name:             volume.Name,
			MountPath:        volume.MountPath,
			PreviewSuffix:    volume.IsPreviewSuffixEnabled,
			ReadOnly:         !canUpdate,
			Shared:           volume.StandaloneSqliteID != nil,
			UsedByContainers: []string{},
		})
	}

	files, err := a11bFileStorages(r, row)
	if err != nil {
		return props, web.Fail(err)
	}
	for index := range files {
		file := &files[index]
		content := ""
		tooLarge := false
		if !file.IsDirectory && !file.IsHostFile && file.Content != nil {
			content = file.Content.Value
			if len(content) > models.LocalFileVolumeMaxContentSize {
				content = ""
				tooLarge = true
			}
		}
		mount := storageui.U10FileMount{
			UUID:            file.UUID,
			FsPath:          file.FsPath,
			MountPath:       a11bDeref(file.MountPath),
			Content:         content,
			ContentTooLarge: tooLarge,
			IsDirectory:     file.IsDirectory,
			IsHostFile:      file.IsHostFile,
			ReadOnly:        !canUpdate,
		}
		if file.IsDirectory {
			props.Directories = append(props.Directories, mount)

			continue
		}
		props.Files = append(props.Files, mount)
	}

	return props, nil
}

// U10DatabaseVolumeCreate answers the "Add volume" form.
func U10DatabaseVolumeCreate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}

	var form struct {
		Name      string `json:"name"`
		MountPath string `json:"mount_path"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	if !storageui.U10ValidVolumeName(name) {
		return web.Invalid("name", "The name must start with a letter or number and contain only letters, numbers, dots, underscores, and dashes.")
	}
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "mount path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}

	volume := &models.LocalPersistentVolume{
		Name:         record.UUID + "-" + name,
		MountPath:    mountPath,
		ResourceID:   &record.ID,
		ResourceType: u10DatabaseMorph(record),
	}
	duplicate, err := volume.HasDuplicateName(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if duplicate {
		return web.Invalid("name", "The name is in use by another volume of this resource.")
	}
	if err := model.Create(r.Context(), volume); err != nil {
		return web.Fail(fmt.Errorf("create a volume of database %s: %w", record.UUID, err))
	}
	u10DatabaseAudit(r, "created", record, volume.UUID, volume.ID, "persistent", volume.Name, volume.MountPath, "", nil)

	u10DatabaseFlashToast(r, "success", "Volume added successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseVolumeUpdate answers the edit form of one volume.
func U10DatabaseVolumeUpdate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	row := u10DatabaseRow(record)
	identifier := r.PathValue("storage_uuid")
	volume, failure := a11bFindPersistentStorage(r, row, identifier, true)
	if failure != nil {
		return failure
	}
	if volume.StandaloneSqliteID != nil {
		return web.Invalid("name", "This volume is connected to a SQLite database. Unlink it on the SQLite database page.")
	}

	var form struct {
		Name          string `json:"name"`
		MountPath     string `json:"mount_path"`
		PreviewSuffix bool   `json:"is_preview_suffix_enabled"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	if !storageui.U10ValidVolumeName(name) {
		return web.Invalid("name", "The name must start with a letter or number and contain only letters, numbers, dots, underscores, and dashes.")
	}
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "mount path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}

	values := db.Values{
		"mount_path":                mountPath,
		"is_preview_suffix_enabled": form.PreviewSuffix,
	}
	if name != volume.Name {
		candidate := *volume
		candidate.Name = name
		duplicate, err := candidate.HasDuplicateName(r.Context())
		if err != nil {
			return web.Fail(err)
		}
		if duplicate {
			return web.Invalid("name", "The name is in use by another volume of this resource.")
		}
		values["name"] = name
	}
	if err := model.Update(r.Context(), volume, values); err != nil {
		return web.Fail(fmt.Errorf("update volume %s: %w", volume.UUID, err))
	}
	u10DatabaseAudit(r, "updated", record, volume.UUID, volume.ID, "persistent", volume.Name, mountPath, "", nil)

	u10DatabaseFlashToast(r, "success", "Storage updated successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseVolumeDelete answers the delete button of one volume.
func U10DatabaseVolumeDelete(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	row := u10DatabaseRow(record)
	volume, failure := a11bFindPersistentStorage(r, row, r.PathValue("storage_uuid"), true)
	if failure != nil {
		return failure
	}
	if volume.StandaloneSqliteID != nil {
		return web.Invalid("storage", "This volume is connected to a SQLite database. Unlink it on the SQLite database page.")
	}
	if err := a11bAbortIfStorageBackupsExist(r, models.LocalPersistentVolumeMorphName, volume.ID); err != nil {
		return web.Invalid("storage", err.Error())
	}
	if err := model.Delete(r.Context(), volume); err != nil {
		return web.Fail(fmt.Errorf("delete volume %s: %w", volume.UUID, err))
	}
	u10DatabaseAudit(r, "deleted", record, volume.UUID, volume.ID, "persistent", volume.Name, volume.MountPath, "", nil)

	u10DatabaseFlashToast(r, "success", "Storage deleted.")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseFileCreate answers the "Add file" form.
func U10DatabaseFileCreate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}

	var form struct {
		MountPath string `json:"mount_path"`
		Content   string `json:"content"`
		Source    string `json:"source"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if failure := u10CreateDatabaseMount(r, record, form.MountPath, form.Source, form.Content, false, false); failure != nil {
		return failure
	}

	u10DatabaseFlashToast(r, "success", "File mount added successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseHostFileCreate answers the "Add host file" form.
func U10DatabaseHostFileCreate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}

	var form struct {
		MountPath string `json:"mount_path"`
		Source    string `json:"source"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if failure := u10CreateDatabaseMount(r, record, form.MountPath, form.Source, "", false, true); failure != nil {
		return failure
	}

	u10DatabaseFlashToast(r, "success", "Host file mount added successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseDirectoryCreate answers the "Add directory" form.
func U10DatabaseDirectoryCreate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}

	var form struct {
		MountPath string `json:"mount_path"`
		Source    string `json:"source"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if failure := u10CreateDatabaseMount(r, record, form.MountPath, form.Source, "", true, false); failure != nil {
		return failure
	}

	u10DatabaseFlashToast(r, "success", "Directory mount added successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// u10CreateDatabaseMount stores a file, directory, or host file mount with the
// rules of the PHP component.
func u10CreateDatabaseMount(r *web.Request, record *u06Database, mountPathText, source, content string, isDirectory, isHostFile bool) *web.Response {
	base := database.DatabaseConfigurationDir + "/" + record.UUID
	file := &models.LocalFileVolume{
		ResourceID:   &record.ID,
		ResourceType: u10DatabaseMorph(record),
	}
	mountPath := strings.TrimSpace(mountPathText)

	switch {
	case isDirectory:
		if strings.TrimSpace(source) == "" {
			return web.Invalid("source", "The source path is required for a directory mount.")
		}
		hostPath, err := u10ResolveDatabaseHostPath(base, source)
		if err != nil {
			return web.Invalid("source", err.Error())
		}
		if !u10InsideDatabaseDir(base, hostPath) {
			return web.Invalid("source", "A directory outside the resource directory is not allowed here.")
		}
		path, err := storageui.U10ValidateFileMountPath(mountPath, "storage destination path")
		if err != nil {
			return web.Invalid("mount_path", err.Error())
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsDirectory = true
	case isHostFile:
		hostPath, err := storageui.U10ValidateHostFileMountPath(source, "host file source path")
		if err != nil {
			return web.Invalid("source", err.Error())
		}
		path, err := storageui.U10ValidateFileMountPath(mountPath, "host file destination path")
		if err != nil {
			return web.Invalid("mount_path", err.Error())
		}
		file.FsPath = hostPath
		file.MountPath = &path
		file.IsHostFile = true
	default:
		path, err := storageui.U10ValidateFileMountPath(mountPath, "file storage path")
		if err != nil {
			return web.Invalid("mount_path", err.Error())
		}
		hostPath := base + path
		if strings.TrimSpace(source) != "" {
			hostPath, err = u10ResolveDatabaseHostPath(base, source)
			if err != nil {
				return web.Invalid("source", err.Error())
			}
			if !u10InsideDatabaseDir(base, hostPath) {
				return web.Invalid("source", "A mount outside the resource directory is not allowed here.")
			}
		}
		file.FsPath = hostPath
		file.MountPath = &path
		if content != "" {
			encrypted := crypt.NewEncrypted(content)
			file.Content = &encrypted
		}
	}

	if err := model.Create(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("create a file mount of database %s: %w", record.UUID, err))
	}
	u10DatabaseAudit(r, "created", record, file.UUID, file.ID, u10DatabaseMountKind(file), "", u10DerefMountPath(file), file.FsPath, nil)

	return nil
}

// U10DatabaseFileUpdate answers the edit form of one file mount.
func U10DatabaseFileUpdate(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	file, failure := a11bFindFileStorage(r, u10DatabaseRow(record), r.PathValue("storage_uuid"), true)
	if failure != nil {
		return failure
	}

	var form struct {
		MountPath       string `json:"mount_path"`
		Content         string `json:"content"`
		ContentEditable bool   `json:"content_editable"`
		PreviewSuffix   bool   `json:"is_preview_suffix_enabled"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "file mount path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}
	values := db.Values{
		"mount_path":                mountPath,
		"is_preview_suffix_enabled": form.PreviewSuffix,
	}
	if !file.IsDirectory && !file.IsHostFile && form.ContentEditable {
		if form.Content == "" {
			values["content"] = nil
		} else {
			encrypted := crypt.NewEncrypted(form.Content)
			values["content"] = &encrypted
		}
	}
	if err := model.Update(r.Context(), file, values); err != nil {
		return web.Fail(fmt.Errorf("update the file mount %s: %w", file.UUID, err))
	}
	u10DatabaseAudit(r, "updated", record, file.UUID, file.ID, u10DatabaseMountKind(file), "", mountPath, file.FsPath, nil)

	u10DatabaseFlashToast(r, "success", "Storage updated successfully")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// U10DatabaseFileDelete answers the delete button of a file or directory.
func U10DatabaseFileDelete(r *web.Request) *web.Response {
	_, failure := u10DatabaseStorageTarget(r, true)
	if failure != nil {
		return failure
	}
	record, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	file, failure := a11bFindFileStorage(r, u10DatabaseRow(record), r.PathValue("storage_uuid"), true)
	if failure != nil {
		return failure
	}
	if err := a11bAbortIfStorageBackupsExist(r, models.LocalFileVolumeMorphName, file.ID); err != nil {
		return web.Invalid("storage", err.Error())
	}
	if err := model.Delete(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("delete the file mount %s: %w", file.UUID, err))
	}
	u10DatabaseAudit(r, "deleted", record, file.UUID, file.ID, u10DatabaseMountKind(file), "", u10DerefMountPath(file), file.FsPath, nil)

	u10DatabaseFlashToast(r, "success", "Storage deleted.")

	return web.Redirect(u10DatabaseStoragesHref(r))
}

// u10DatabaseRow is the loader shape that the A-11b storage helpers expect.
func u10DatabaseRow(record *u06Database) a11bDatabase {
	return a11bDatabase{
		Row: a10Row{
			Model:         record.Model,
			UUID:          record.UUID,
			DatabaseType:  record.Type,
			EnvironmentID: &record.EnvironmentID,
		},
		Morph: a10MorphOf(record.Type),
		ID:    record.ID,
		Table: record.Table,
	}
}

func u10DatabaseMorph(record *u06Database) *string {
	morph := a10MorphOf(record.Type)

	return &morph
}

func u10ResolveDatabaseHostPath(base, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("The source path is required.")
	}
	if err := storageui.U10ValidateShellSafePath(value, "source path"); err != nil {
		return "", err
	}
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") {
		return strings.TrimRight(value, "/"), nil
	}

	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(value, "/"), nil
}

func u10InsideDatabaseDir(base, path string) bool {
	cleanBase := strings.TrimRight(base, "/") + "/"

	return strings.HasPrefix(path, cleanBase) && !strings.Contains(path, "/../")
}

func u10DatabaseFlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u10DatabaseStoragesHref(r *web.Request) string {
	return "/project/" + r.PathValue("project_uuid") + "/environment/" + r.PathValue("environment_uuid") +
		"/database/" + r.PathValue("database_uuid") + "/persistent-storage"
}

func u10DatabaseMountKind(file *models.LocalFileVolume) string {
	switch {
	case file.IsHostFile:
		return "host_file"
	case file.IsDirectory:
		return "directory"
	default:
		return "file"
	}
}

func u10DerefMountPath(file *models.LocalFileVolume) string {
	if file.MountPath == nil {
		return ""
	}

	return *file.MountPath
}

func u10DatabaseAudit(r *web.Request, action string, record *u06Database, uuid string, id int64, kind, name, mountPath, hostPath string, extra map[string]any) {
	context := map[string]any{
		"team_id":       u06TeamID(r),
		"database_uuid": record.UUID,
		"database_name": record.Name,
		"storage_uuid":  uuid,
		"storage_id":    id,
		"storage_type":  kind,
		"mount_path":    mountPath,
		"host_path":     hostPath,
	}
	if name != "" {
		context["storage_name"] = name
	}
	for key, value := range extra {
		context[key] = value
	}
	audit.LogRequest(r, "ui.database.storage_"+action, context, "info")
}
