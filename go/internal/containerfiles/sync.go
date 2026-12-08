package containerfiles

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// ResourceKind is the morph name of a resource that owns file volumes.
type ResourceKind string

const (
	ResourceApplication        ResourceKind = `App\Models\Application`
	ResourceServiceApplication ResourceKind = `App\Models\ServiceApplication`
	ResourceServiceDatabase    ResourceKind = `App\Models\ServiceDatabase`
)

// ResourceTarget is the server and the working directory of a resource.
type ResourceTarget struct {
	Workdir string
	Server  *models.Server
}

// ResourceTargetFor finds the worker directory and server of a resource.
func ResourceTargetFor(ctx context.Context, kind ResourceKind, id int64) (*ResourceTarget, error) {
	switch kind {
	case ResourceApplication:
		application, err := model.Find[models.Application](ctx, id)
		if err != nil {
			return nil, fmt.Errorf("load application %d: %w", id, err)
		}
		server, err := application.DestinationServer(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the server of application %d: %w", id, err)
		}
		if server == nil {
			return nil, nil
		}

		return &ResourceTarget{Workdir: "/data/coolify/applications/" + application.UUID, Server: server}, nil
	case ResourceServiceApplication, ResourceServiceDatabase:
		serviceID, err := serviceResourceID(ctx, kind, id)
		if err != nil {
			return nil, err
		}
		service, err := model.Find[models.Service](ctx, serviceID)
		if err != nil {
			return nil, fmt.Errorf("load service %d: %w", serviceID, err)
		}
		if service.ServerID == nil {
			return nil, nil
		}
		server, err := model.Query[models.Server]().With("settings").Find(ctx, *service.ServerID)
		if err != nil {
			return nil, fmt.Errorf("load the server of service %d: %w", serviceID, err)
		}

		return &ResourceTarget{Workdir: "/data/coolify/services/" + service.UUID, Server: &server}, nil
	default:
		return nil, fmt.Errorf("unknown resource kind %q", kind)
	}
}

func serviceResourceID(ctx context.Context, kind ResourceKind, id int64) (int64, error) {
	switch kind {
	case ResourceServiceApplication:
		application, err := model.Find[models.ServiceApplication](ctx, id)
		if err != nil {
			return 0, fmt.Errorf("load service application %d: %w", id, err)
		}

		return application.ServiceID, nil
	case ResourceServiceDatabase:
		database, err := model.Find[models.ServiceDatabase](ctx, id)
		if err != nil {
			return 0, fmt.Errorf("load service database %d: %w", id, err)
		}

		return database.ServiceID, nil
	default:
		return 0, fmt.Errorf("unknown service resource kind %q", kind)
	}
}

// RemoteFor opens the transport of a server.
type RemoteFor func(ctx context.Context, server *models.Server) (Remote, error)

// SyncResourceFiles reconciles the file volumes of a resource with its server:
// a configured file that is missing is written on init, an existing directory
// clears the stored content, and a file that is on the server is read back.
// The state probe and the branches are the ones of the PHP helper.
func SyncResourceFiles(ctx context.Context, kind ResourceKind, id int64, isInit bool, remoteFor RemoteFor) error {
	target, err := ResourceTargetFor(ctx, kind, id)
	if err != nil || target == nil {
		return err
	}
	remote, err := remoteFor(ctx, target.Server)
	if err != nil {
		return err
	}

	if isInit {
		if _, err := remote.RunLines(ctx, []string{"mkdir -p -- " + ShellArgument(target.Workdir) + " > /dev/null 2>&1 || true"}, RemoteOptions{}); err != nil {
			return err
		}
	}

	volumes, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", string(kind)).
		WhereEq("resource_id", id).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the file volumes of %s %d: %w", kind, id, err)
	}
	if len(volumes) == 0 {
		return nil
	}

	locations := make([]string, 0, len(volumes))
	for _, volume := range volumes {
		path := strings.TrimSpace(volume.FsPath)
		if strings.HasPrefix(path, "$") {
			// A persisted Compose expression stays as it is.
			locations = append(locations, path)

			continue
		}
		locations = append(locations, volume.ResolvedFsPath(target.Workdir))
	}

	states, err := RemoteFileStates(ctx, remote, locations)
	if err != nil {
		return err
	}

	for index, volume := range volumes {
		state := states[index]
		if state == "other" || state == "unknown" {
			continue
		}
		location := locations[index]
		isDir := state == "directory" || state == "empty-directory"
		outside := !insideDirectory(target.Workdir, location)
		content := ""
		if volume.Content != nil {
			content = volume.Content.Value
		}

		switch {
		case state == "file":
			if err := updateVolumeFlag(ctx, &volume, false); err != nil {
				return err
			}
			if volume.IsBasedOnGit {
				if err := loadVolumeContent(ctx, &volume, remote, location); err != nil {
					return err
				}
			}
		case isDir && !volume.IsDirectory && content != "":
			if !outside && state == "empty-directory" {
				if err := saveVolumeContent(ctx, remote, location, content); err != nil {
					return err
				}
			}
		case isDir:
			if err := updateVolume(ctx, &volume, true, nil); err != nil {
				return err
			}
		case state == "missing" && !isInit:
			continue
		case state == "missing" && !volume.IsDirectory && content != "":
			if outside {
				continue
			}
			if err := updateVolume(ctx, &volume, false, &content); err != nil {
				return err
			}
			if err := saveVolumeContent(ctx, remote, location, content); err != nil {
				return err
			}
		case state == "missing" && volume.IsDirectory:
			if err := updateVolume(ctx, &volume, true, nil); err != nil {
				return err
			}
			if !outside {
				if _, err := remote.RunLines(ctx, []string{"mkdir -p -- " + ShellArgument(location)}, RemoteOptions{}); err != nil {
					return err
				}
			}
		case state == "missing" && !volume.IsDirectory && content == "":
			if err := updateVolume(ctx, &volume, true, nil); err != nil {
				return err
			}
			if !outside {
				if _, err := remote.RunLines(ctx, []string{"mkdir -p -- " + ShellArgument(location)}, RemoteOptions{}); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// updateVolumeFlag stores only the flag, so the content of a file that is on the
// server is not touched.
func updateVolumeFlag(ctx context.Context, volume *models.LocalFileVolume, isDirectory bool) error {
	if err := model.Update(ctx, volume, db.Values{"is_directory": isDirectory}); err != nil {
		return fmt.Errorf("save file volume %d: %w", volume.ID, err)
	}

	return nil
}

func updateVolume(ctx context.Context, volume *models.LocalFileVolume, isDirectory bool, content *string) error {
	values := db.Values{"is_directory": isDirectory}
	if content != nil {
		values["content"] = crypt.NewEncrypted(*content)
	} else {
		values["content"] = nil
	}
	if err := model.Update(ctx, volume, values); err != nil {
		return fmt.Errorf("save file volume %d: %w", volume.ID, err)
	}

	return nil
}

// loadVolumeContent reads a file back from the server, with the placeholders
// the browser shows for a binary or oversized file.
func loadVolumeContent(ctx context.Context, volume *models.LocalFileVolume, remote Remote, path string) error {
	if err := ValidatePath(path, "storage path"); err != nil {
		return err
	}
	escaped := ShellArgument(path)
	output, err := remote.RunLines(ctx, []string{"stat -c%s " + escaped + " 2>/dev/null"}, RemoteOptions{IgnoreErrors: true})
	if err != nil {
		return err
	}
	if size, convErr := strconv.ParseInt(strings.TrimSpace(output), 10, 64); convErr == nil && size > models.LocalFileVolumeMaxContentSize {
		return updateVolume(ctx, volume, false, pointer(models.LocalFileVolumeTooLargePlaceholder))
	}

	output, err = remote.RunLines(ctx, []string{"head -c " + strconv.Itoa(models.LocalFileVolumeMaxContentSize+1) + " " + escaped}, RemoteOptions{IgnoreErrors: true})
	if err != nil {
		return err
	}
	content := output
	if len(content) > models.LocalFileVolumeMaxContentSize {
		return updateVolume(ctx, volume, false, pointer(models.LocalFileVolumeTooLargePlaceholder))
	}
	if strings.ContainsRune(content, 0) || nonPrintable(content) {
		content = models.LocalFileVolumeBinaryPlaceholder
	}

	return updateVolume(ctx, volume, false, &content)
}

func saveVolumeContent(ctx context.Context, remote Remote, path, content string) error {
	if err := ValidatePath(path, "storage path"); err != nil {
		return err
	}
	escaped := ShellArgument(path)
	encoded := base64.StdEncoding.EncodeToString([]byte(content))

	_, err := remote.RunLines(ctx, []string{
		"mkdir -p -- \"$(dirname -- " + escaped + ")\"",
		"echo '" + encoded + "' | base64 -d | tee -- " + escaped,
		"chmod a+rx -- " + escaped,
	}, RemoteOptions{})

	return err
}

func pointer(value string) *string { return &value }

var nonPrintablePattern = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F]`)

func nonPrintable(value string) bool {
	return nonPrintablePattern.MatchString(value)
}

// insideDirectory reports whether path is the directory itself or below it.
func insideDirectory(directory, path string) bool {
	directory = strings.TrimRight(directory, "/")
	if directory == "" {
		return false
	}

	return path == directory || strings.HasPrefix(path, directory+"/")
}

const remoteFileStateScript = `i=0
for path in "$@"; do
    i=$((i + 1))
    if [ -L "$path" ]; then
        if [ -f "$path" ]; then state=file; else state=other; fi
    elif [ -f "$path" ]; then
        state=file
    elif [ -d "$path" ]; then
        state=directory
        if entries=$(ls -A "$path" 2>/dev/null); then
            if [ -z "$entries" ]; then state=empty-directory; fi
        fi
    elif [ -e "$path" ]; then
        state=other
    else
        state=missing
    fi
    printf "%s:%s\n" "$i" "$state"
done`

// RemoteFileStates gets the state of every path with one server command.
func RemoteFileStates(ctx context.Context, remote Remote, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	arguments := make([]string, len(paths))
	for index, path := range paths {
		arguments[index] = ShellArgument(path)
	}
	command := "sh -c " + ShellArgument(remoteFileStateScript) + " sh " + strings.Join(arguments, " ")
	output, err := remote.RunLines(ctx, []string{command}, RemoteOptions{IgnoreErrors: true})
	if err != nil {
		return nil, err
	}

	states := make(map[int]string, len(paths))
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		index, state, found := strings.Cut(line, ":")
		if !found || !isDigits(index) {
			continue
		}
		number, _ := strconv.Atoi(index)
		states[number-1] = state
	}

	result := make([]string, len(paths))
	for index := range paths {
		result[index] = states[index]
		if result[index] == "" {
			result[index] = "unknown"
		}
	}

	return result, nil
}
