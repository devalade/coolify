package applications

// U-10: the persistent storage screen of an application, ported from
// App\Livewire\Project\Service\Storage and
// App\Livewire\Project\Shared\Storages\All. The screen lists the named Docker
// volumes, the file mounts, and the directory mounts of the application, and
// adds, changes, and deletes them.

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/storageui"
	"app/internal/audit"
	"app/internal/resourceops"
	"app/models"
	"app/policies"
)

// U10ApplicationStorages answers GET of the persistent storage screen.
func U10ApplicationStorages(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(http.StatusNotFound)
	}
	props, screen, err := u10ApplicationStoragesProps(r, project, environment, application)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/Storages", inertia.Props{
		"screen": screen,
		"page":   props,
	})
}

// u10ApplicationStoragesProps loads the three storage lists of the screen.
func u10ApplicationStoragesProps(r *web.Request, project *models.Project, environment *models.Environment, application *models.Application) (storageui.U10StoragesProps, U04Screen, error) {
	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return storageui.U10StoragesProps{}, U04Screen{}, err
	}
	canUpdate, err := auth.Allows(r.Context(), u04User(r), policies.UpdateApplication(application))
	if err != nil {
		return storageui.U10StoragesProps{}, U04Screen{}, err
	}
	isCompose := application.BuildPack == models.BuildPackDockerCompose

	props := storageui.U10StoragesProps{
		Project:     storageui.U10Project{UUID: project.UUID, Name: project.Name},
		Environment: storageui.U10Environment{UUID: environment.UUID, Name: environment.Name},
		Resource: storageui.U10Resource{
			UUID:       application.UUID,
			Name:       application.Name,
			Kind:       "application",
			Status:     screen.Application.Status,
			StatusType: screen.Application.StatusType,
			ServerName: screen.Application.Server,
		},
		CanUpdate:              canUpdate,
		IsCompose:              isCompose,
		SupportsPreviewSuffix:  application.GitBased() && application.GitRepository != "",
		DefaultVolumeName:      storageui.U10DefaultVolumeName(application.Name),
		DefaultDirectorySource: resourceops.ApplicationWorkdir(application.UUID),
		Volumes:                []storageui.U10Volume{},
		Files:                  []storageui.U10FileMount{},
		Directories:            []storageui.U10FileMount{},
	}

	additional, err := db.Table("additional_destinations").WhereEq("application_id", application.ID).Exists(r)
	if err != nil {
		return props, screen, fmt.Errorf("check the additional servers of application %s: %w", application.UUID, err)
	}
	if additional {
		props.VolumeUnavailableReason = "Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers."
	}

	volumes, err := u10ApplicationVolumes(r, application)
	if err != nil {
		return props, screen, err
	}
	for index := range volumes {
		volume := &volumes[index]
		readOnly := !canUpdate || isCompose
		props.Volumes = append(props.Volumes, storageui.U10Volume{
			UUID:             volume.UUID,
			Name:             volume.Name,
			MountPath:        volume.MountPath,
			PreviewSuffix:    volume.IsPreviewSuffixEnabled,
			ReadOnly:         readOnly,
			Shared:           volume.StandaloneSqliteID != nil,
			UsedByContainers: []string{},
		})
	}

	files, directories, err := u10ApplicationFileMounts(r, application, canUpdate)
	if err != nil {
		return props, screen, err
	}
	props.Files = files
	props.Directories = directories

	return props, screen, nil
}

func u10ApplicationDir(uuid string) string {
	return resourceops.ApplicationWorkdir(uuid)
}

// u10ApplicationVolumes lists the named volumes of the application by id.
func u10ApplicationVolumes(r *web.Request, application *models.Application) ([]models.LocalPersistentVolume, error) {
	volumes, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the volumes of application %s: %w", application.UUID, err)
	}

	return volumes, nil
}

// u10ApplicationFileMounts splits the file volume rows into files and
// directories, as the two tabs of the screen.
func u10ApplicationFileMounts(r *web.Request, application *models.Application, canUpdate bool) ([]storageui.U10FileMount, []storageui.U10FileMount, error) {
	rows, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the file storages of application %s: %w", application.UUID, err)
	}

	files := []storageui.U10FileMount{}
	directories := []storageui.U10FileMount{}
	for index := range rows {
		row := &rows[index]
		content := ""
		tooLarge := false
		if !row.IsDirectory && !row.IsHostFile && row.Content != nil {
			content = row.Content.Value
			if len(content) > models.LocalFileVolumeMaxContentSize {
				content = ""
				tooLarge = true
			}
		}
		mount := storageui.U10FileMount{
			UUID:            row.UUID,
			FsPath:          row.FsPath,
			MountPath:       u04String(row.MountPath),
			Content:         content,
			ContentTooLarge: tooLarge,
			IsDirectory:     row.IsDirectory,
			IsHostFile:      row.IsHostFile,
			ReadOnly:        !canUpdate,
		}
		if row.IsDirectory {
			directories = append(directories, mount)

			continue
		}
		files = append(files, mount)
	}

	return files, directories, nil
}

// U10ApplicationVolumeCreate answers the "Add volume" form.
func U10ApplicationVolumeCreate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
	if failure != nil {
		return failure
	}
	if failure := u10RequireApplicationComposeFree(r, application); failure != nil {
		return failure
	}
	if reason := u10ApplicationVolumeUnavailable(r, application); reason != "" {
		return web.Invalid("name", reason)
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
		Name:         application.UUID + "-" + name,
		MountPath:    mountPath,
		ResourceID:   &application.ID,
		ResourceType: u04StringPointer(models.ApplicationMorphName),
	}
	duplicate, err := volume.HasDuplicateName(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if duplicate {
		return web.Invalid("name", "The name is in use by another volume of this resource.")
	}
	if err := model.Create(r.Context(), volume); err != nil {
		return web.Fail(fmt.Errorf("create a volume of application %s: %w", application.UUID, err))
	}
	u10AuditStorage(r, "created", project, application, volume.UUID, volume.ID, "persistent", volume.Name, volume.MountPath, "", nil)

	u10FlashToast(r, "success", "Volume added successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationVolumeUpdate answers the edit form of one volume.
func U10ApplicationVolumeUpdate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
	if failure != nil {
		return failure
	}
	if failure := u10RequireApplicationComposeFree(r, application); failure != nil {
		return failure
	}
	volume, failure := u10ApplicationVolumeOf(r, application, r.PathValue("storage_uuid"))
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
	changedFields := u10ChangedVolumeFields(volume, name, mountPath, form.PreviewSuffix)
	if err := model.Update(r.Context(), volume, values); err != nil {
		return web.Fail(fmt.Errorf("update volume %s: %w", volume.UUID, err))
	}
	u10AuditStorage(r, "updated", project, application, volume.UUID, volume.ID, "persistent", volume.Name, mountPath, "", map[string]any{"changed_fields": changedFields})

	u10FlashToast(r, "success", "Storage updated successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationVolumeDelete answers the delete button of one volume.
func U10ApplicationVolumeDelete(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
	if failure != nil {
		return failure
	}
	if failure := u10RequireApplicationComposeFree(r, application); failure != nil {
		return failure
	}
	volume, failure := u10ApplicationVolumeOf(r, application, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if volume.StandaloneSqliteID != nil {
		return web.Invalid("storage", "This volume is connected to a SQLite database. Unlink it on the SQLite database page.")
	}
	exists, err := storageui.U10StorageBackupsExist(r.Context(), models.LocalPersistentVolumeMorphName, volume.ID)
	if err != nil {
		return web.Fail(err)
	}
	if exists {
		return web.Invalid("storage", "Delete this volume backup schedule and its archives before deleting the volume.")
	}
	if err := model.Delete(r.Context(), volume); err != nil {
		return web.Fail(fmt.Errorf("delete volume %s: %w", volume.UUID, err))
	}
	u10AuditStorage(r, "deleted", project, application, volume.UUID, volume.ID, "persistent", volume.Name, volume.MountPath, "", nil)

	u10FlashToast(r, "success", "Storage deleted.")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationFileCreate answers the "Add file" form.
func U10ApplicationFileCreate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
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
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "file storage path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}

	base := u10ApplicationDir(application.UUID)
	hostPath := base + mountPath
	if source := strings.TrimSpace(form.Source); source != "" {
		hostPath, err = u10ResolveHostPath(base, source)
		if err != nil {
			return web.Invalid("source", err.Error())
		}
		if !u10InsideApplicationDir(base, hostPath) {
			return web.Invalid("source", "A mount outside the resource directory is not allowed here.")
		}
	}

	file := &models.LocalFileVolume{
		FsPath:       hostPath,
		MountPath:    &mountPath,
		ResourceID:   &application.ID,
		ResourceType: u04StringPointer(models.ApplicationMorphName),
	}
	if content := form.Content; content != "" {
		encrypted := crypt.NewEncrypted(content)
		file.Content = &encrypted
	}
	if err := model.Create(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("create a file mount of application %s: %w", application.UUID, err))
	}
	u10AuditStorage(r, "created", project, application, file.UUID, file.ID, "file", "", mountPath, file.FsPath, nil)

	u10FlashToast(r, "success", "File mount added successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationHostFileCreate answers the "Add host file" form.
func U10ApplicationHostFileCreate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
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
	source, err := storageui.U10ValidateHostFileMountPath(form.Source, "host file source path")
	if err != nil {
		return web.Invalid("source", err.Error())
	}
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "host file destination path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}
	file := &models.LocalFileVolume{
		FsPath:       source,
		MountPath:    &mountPath,
		IsHostFile:   true,
		ResourceID:   &application.ID,
		ResourceType: u04StringPointer(models.ApplicationMorphName),
	}
	if err := model.Create(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("create a host file mount of application %s: %w", application.UUID, err))
	}
	u10AuditStorage(r, "created", project, application, file.UUID, file.ID, "host_file", "", mountPath, source, nil)

	u10FlashToast(r, "success", "Host file mount added successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationDirectoryCreate answers the "Add directory" form.
func U10ApplicationDirectoryCreate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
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
	base := u10ApplicationDir(application.UUID)
	source, err := u10ResolveHostPath(base, strings.TrimSpace(form.Source))
	if err != nil {
		return web.Invalid("source", err.Error())
	}
	if !u10InsideApplicationDir(base, source) {
		return web.Invalid("source", "A directory outside the resource directory is not allowed here.")
	}
	mountPath, err := storageui.U10ValidateFileMountPath(form.MountPath, "storage destination path")
	if err != nil {
		return web.Invalid("mount_path", err.Error())
	}
	file := &models.LocalFileVolume{
		FsPath:       source,
		MountPath:    &mountPath,
		IsDirectory:  true,
		ResourceID:   &application.ID,
		ResourceType: u04StringPointer(models.ApplicationMorphName),
	}
	if err := model.Create(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("create a directory mount of application %s: %w", application.UUID, err))
	}
	u10AuditStorage(r, "created", project, application, file.UUID, file.ID, "directory", "", mountPath, source, nil)

	u10FlashToast(r, "success", "Directory mount added successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationFileUpdate answers the edit form of one file mount.
func U10ApplicationFileUpdate(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
	if failure != nil {
		return failure
	}
	file, failure := u10ApplicationFileOf(r, application, r.PathValue("storage_uuid"))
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
	u10AuditStorage(r, "updated", project, application, file.UUID, file.ID, u10FileMountKind(file), "", mountPath, file.FsPath, nil)

	u10FlashToast(r, "success", "Storage updated successfully")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationFileDelete answers the delete button of a file or directory.
func U10ApplicationFileDelete(r *web.Request) *web.Response {
	application, project, environment, failure := u10ApplicationStorageTarget(r)
	if failure != nil {
		return failure
	}
	file, failure := u10ApplicationFileOf(r, application, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	exists, err := storageui.U10StorageBackupsExist(r.Context(), models.LocalFileVolumeMorphName, file.ID)
	if err != nil {
		return web.Fail(err)
	}
	if exists {
		return web.Invalid("storage", "Delete this directory backup schedule and its archives before deleting the directory.")
	}
	if err := model.Delete(r.Context(), file); err != nil {
		return web.Fail(fmt.Errorf("delete the file mount %s: %w", file.UUID, err))
	}
	u10AuditStorage(r, "deleted", project, application, file.UUID, file.ID, u10FileMountKind(file), "", u04String(file.MountPath), file.FsPath, nil)

	u10FlashToast(r, "success", "Storage deleted.")

	return web.Redirect(u10ApplicationStoragesHref(project.UUID, environment.UUID, application.UUID))
}

// u10ApplicationStorageTarget loads the route and checks the update policy.
func u10ApplicationStorageTarget(r *web.Request) (*models.Application, *models.Project, *models.Environment, *web.Response) {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return nil, nil, nil, failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return nil, nil, nil, failure
	}

	return application, project, environment, nil
}

// u10RequireApplicationComposeFree refuses a volume write of a Docker Compose
// application, whose volumes come from the compose file.
func u10RequireApplicationComposeFree(r *web.Request, application *models.Application) *web.Response {
	if application.BuildPack == models.BuildPackDockerCompose {
		return web.Invalid("storage", "Volumes of a Docker Compose application are managed by the compose file.")
	}

	return nil
}

// u10ApplicationVolumeUnavailable is Application::persistentStorageUnavailableReason().
func u10ApplicationVolumeUnavailable(r *web.Request, application *models.Application) string {
	exists, err := db.Table("additional_destinations").WhereEq("application_id", application.ID).Exists(r)
	if err != nil || !exists {
		return ""
	}

	return "Applications that use multiple servers cannot have persistent storage because volumes are not shared between servers."
}

func u10ApplicationVolumeOf(r *web.Request, application *models.Application, uuid string) (*models.LocalPersistentVolume, *web.Response) {
	volume, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load volume %s of application %s: %w", uuid, application.UUID, err))
	}

	return &volume, nil
}

func u10ApplicationFileOf(r *web.Request, application *models.Application, uuid string) (*models.LocalFileVolume, *web.Response) {
	file, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the file mount %s of application %s: %w", uuid, application.UUID, err))
	}

	return &file, nil
}

// u10ResolveHostPath is LocalFileVolume::resolveHostPath(): an absolute or
// home-relative path stays as written, a relative path joins the base.
func u10ResolveHostPath(base, value string) (string, error) {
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

func u10InsideApplicationDir(base, path string) bool {
	cleanBase := strings.TrimRight(base, "/") + "/"

	return strings.HasPrefix(path, cleanBase) && !strings.Contains(path, "/../")
}

// u10FlashToast stores the toast of an Inertia page.
func u10FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u10ApplicationStoragesHref(projectUUID, environmentUUID, applicationUUID string) string {
	return u04ApplicationHref(projectUUID, environmentUUID, applicationUUID) + "/persistent-storage"
}

func u10FileMountKind(file *models.LocalFileVolume) string {
	switch {
	case file.IsHostFile:
		return "host_file"
	case file.IsDirectory:
		return "directory"
	default:
		return "file"
	}
}

func u10ChangedVolumeFields(volume *models.LocalPersistentVolume, name, mountPath string, preview bool) []string {
	changed := []string{}
	if volume.Name != name {
		changed = append(changed, "name")
	}
	if volume.MountPath != mountPath {
		changed = append(changed, "mount_path")
	}
	if volume.IsPreviewSuffixEnabled != preview {
		changed = append(changed, "is_preview_suffix_enabled")
	}

	return changed
}

func u10AuditStorage(r *web.Request, action string, project *models.Project, application *models.Application, uuid string, id int64, kind, name, mountPath, hostPath string, extra map[string]any) {
	context := map[string]any{
		"team_id":          project.TeamID,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"storage_uuid":     uuid,
		"storage_id":       id,
		"storage_type":     kind,
		"mount_path":       mountPath,
		"host_path":        hostPath,
	}
	if name != "" {
		context["storage_name"] = name
	}
	for key, value := range extra {
		context[key] = value
	}
	audit.LogRequest(r, "ui.application.storage_"+action, context, "info")
}
