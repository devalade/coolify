package serviceui

import (
	"fmt"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// U08Volume is one Docker volume of a service container.
type U08Volume struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	HostPath  string `json:"hostPath"`
}

// U08FileMount is one file or directory mount of a service container.
type U08FileMount struct {
	UUID        string `json:"uuid"`
	Path        string `json:"path"`
	MountPath   string `json:"mountPath"`
	IsDirectory bool   `json:"isDirectory"`
	IsHostFile  bool   `json:"isHostFile"`
	IsReadOnly  bool   `json:"isReadOnly"`
}

// U08StorageGroup is the storage of one container of the stack.
type U08StorageGroup struct {
	UUID    string         `json:"uuid"`
	Name    string         `json:"name"`
	Kind    string         `json:"kind"`
	Volumes []U08Volume    `json:"volumes"`
	Files   []U08FileMount `json:"files"`
}

// U08Storages answers GET .../service/{service}/storages: the volumes and
// mounts of every container. The page is read-only: a compose stack changes
// its volumes in the compose file, as the PHP screen warns.
func U08Storages(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}
	service, err := u08ServiceView(r, page, applications, databases)
	if err != nil {
		return web.Fail(err)
	}

	groups := make([]U08StorageGroup, 0, len(applications)+len(databases))
	for index := range applications {
		group, err := u08StorageGroup(r, "application", models.ServiceApplicationMorphName, applications[index].ID, applications[index].Name, applications[index].HumanName)
		if err != nil {
			return web.Fail(err)
		}
		groups = append(groups, group)
	}
	for index := range databases {
		group, err := u08StorageGroup(r, "database", models.ServiceDatabaseMorphName, databases[index].ID, databases[index].Name, databases[index].HumanName)
		if err != nil {
			return web.Fail(err)
		}
		groups = append(groups, group)
	}

	return inertia.Render("Service/Storages", inertia.Props{
		"project":     u08ProjectView(page.Project),
		"environment": u08EnvironmentView(page.Environment),
		"service":     service,
		"groups":      groups,
	})
}

func u08StorageGroup(r *web.Request, kind, morph string, id int64, name string, human *string) (U08StorageGroup, error) {
	group := U08StorageGroup{
		UUID:    name,
		Name:    u08PartDisplayName(human, name),
		Kind:    kind,
		Volumes: []U08Volume{},
		Files:   []U08FileMount{},
	}
	resourceID := id

	volumes, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", resourceID).
		OrderBy("name").
		Get(r)
	if err != nil {
		return group, fmt.Errorf("list the volumes of %s %d: %w", kind, id, err)
	}
	for _, volume := range volumes {
		group.Volumes = append(group.Volumes, U08Volume{
			UUID:      volume.UUID,
			Name:      volume.Name,
			MountPath: volume.MountPath,
			HostPath:  u08String(volume.HostPath),
		})
	}

	files, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", resourceID).
		OrderBy("fs_path").
		Get(r)
	if err != nil {
		return group, fmt.Errorf("list the mounts of %s %d: %w", kind, id, err)
	}
	for _, file := range files {
		group.Files = append(group.Files, U08FileMount{
			UUID:        file.UUID,
			Path:        file.FsPath,
			MountPath:   u08String(file.MountPath),
			IsDirectory: file.IsDirectory,
			IsHostFile:  file.IsHostFile,
			IsReadOnly:  !file.IsDirectory && !file.IsHostFile,
		})
	}

	return group, nil
}
