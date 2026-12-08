package database

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// e08Base64 encodes file content for a write command.
func e08Base64(content string) string {
	return base64.StdEncoding.EncodeToString([]byte(content))
}

// e08PathConfinementScript resolves both paths like `realpath -m`, with only
// POSIX sh and readlink, and prints OK when the target stays inside the base.
// It is the REMOTE_PATH_CONFINEMENT_SCRIPT of the PHP LocalFileVolume model.
const e08PathConfinementScript = `resolve() {
    path=$1
    rest=
    case $path in /*) ;; *) return 1 ;; esac
    while [ ! -e "$path" ]; do
        if [ -L "$path" ]; then return 1; fi
        rest=/${path##*/}$rest
        path=${path%/*}
        [ -n "$path" ] || path=/
    done
    case "$rest/" in */./*|*/../*) return 1 ;; esac
    path=$(readlink -f "$path") || return 1
    printf "%s\n" "${path%/}$rest"
}
base=$(resolve "$1") || exit 1
target=$(resolve "$2") || exit 1
case $target in "$base"|"$base"/*) echo OK ;; *) echo NOK ;; esac`

// e08FileStateScript prints `<number>:<state>` for each path argument, in
// order. It is the REMOTE_FILE_STATE_SCRIPT of the PHP LocalFileVolume model.
const e08FileStateScript = `i=0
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

// e08RemotePathConfinementCommand is one `sh -c` line with the paths as
// arguments, so the non-root sudo parser only puts sudo in front of it.
func e08RemotePathConfinementCommand(baseDirectory, target string) string {
	return "sh -c " + e08EscapeShellValue(e08PathConfinementScript) + " sh " +
		e08EscapeShellValue(baseDirectory) + " " + e08EscapeShellValue(target)
}

// e08RemoteFileStateCommand is one `sh -c` line with the paths as arguments.
func e08RemoteFileStateCommand(paths []string) string {
	quoted := make([]string, len(paths))
	for index, filePath := range paths {
		quoted[index] = e08EscapeShellValue(filePath)
	}

	return "sh -c " + e08EscapeShellValue(e08FileStateScript) + " sh " + strings.Join(quoted, " ")
}

// e08RemoteFileStates reads the state of each path with one server command.
func e08RemoteFileStates(ctx context.Context, transport Transport, paths []string) ([]string, error) {
	output, err := transport.Run(ctx, []string{e08RemoteFileStateCommand(paths)})
	if err != nil {
		return nil, fmt.Errorf("read the state of %d files: %w", len(paths), err)
	}
	states := make(map[int]string, len(paths))
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		separator := strings.IndexByte(line, ':')
		if separator < 0 {
			continue
		}
		index, parseErr := strconv.Atoi(line[:separator])
		if parseErr != nil {
			continue
		}
		states[index-1] = line[separator+1:]
	}
	result := make([]string, len(paths))
	for index := range paths {
		state, found := states[index]
		if !found {
			state = "unknown"
		}
		result[index] = state
	}

	return result, nil
}

// e08AssertRemotePathIsConfined refuses a path that resolves outside the
// resource directory of the database.
func e08AssertRemotePathIsConfined(ctx context.Context, transport Transport, baseDirectory, target string) error {
	output, err := transport.Run(ctx, []string{e08RemotePathConfinementCommand(baseDirectory, target)})
	if err != nil {
		return fmt.Errorf("check the path %s of the database: %w", target, err)
	}
	if strings.TrimSpace(output) != "OK" {
		return fmt.Errorf("invalid storage path: %s resolves outside %s", target, baseDirectory)
	}

	return nil
}

// e08AssertRemotePathIsNotSymlink refuses a path that is a symbolic link.
func e08AssertRemotePathIsNotSymlink(ctx context.Context, transport Transport, target string) error {
	output, err := transport.Run(ctx, []string{"test -L " + e08EscapeShellValue(target) + " && echo LINK || echo OK"})
	if err != nil {
		return fmt.Errorf("check the path %s of the database: %w", target, err)
	}
	if strings.TrimSpace(output) != "OK" {
		return fmt.Errorf("%s is a symbolic link on the server. Coolify does not write a file through a symbolic link", target)
	}

	return nil
}

// e08StoragePath is the path on the server that a file storage writes.
func e08StoragePath(workdir, fsPath string) string {
	filePath := strings.TrimSpace(fsPath)
	if !strings.HasPrefix(filePath, "/") && !strings.HasPrefix(filePath, "~") {
		filePath = strings.TrimPrefix(filePath, ".")
		filePath = strings.TrimLeft(filePath, "/")
		if filePath == "" {
			return strings.TrimRight(workdir, "/")
		}

		return strings.TrimRight(workdir, "/") + "/" + filePath
	}

	return path.Clean(filePath)
}

// e08WriteFileStorage writes a file storage on the server, as the PHP
// saveStorageOnServer() does for a path inside the resource directory.
func e08WriteFileStorage(ctx context.Context, transport Transport, workdir string, file FileStorage) error {
	target := e08StoragePath(workdir, file.FsPath)
	resourceDirectory := strings.TrimRight(workdir, "/")
	inside := target == resourceDirectory || strings.HasPrefix(target, resourceDirectory+"/")
	if inside {
		if err := e08AssertRemotePathIsConfined(ctx, transport, resourceDirectory, target); err != nil {
			return err
		}
	} else if !file.IsDirectory {
		if err := e08AssertRemotePathIsNotSymlink(ctx, transport, target); err != nil {
			return err
		}
	}

	states, err := e08RemoteFileStates(ctx, transport, []string{target})
	if err != nil {
		return err
	}
	state := states[0]
	if state == "unknown" {
		return fmt.Errorf("cannot check the file %s on the server", target)
	}
	if state == "other" && !file.IsDirectory {
		return fmt.Errorf("a symbolic link or a special file is at %s on the server; Coolify did not write the file", target)
	}

	escaped := e08EscapeShellValue(target)
	commands := []string{}
	if file.IsDirectory {
		commands = append(commands, "mkdir -p "+escaped+" > /dev/null 2>&1 || true")
	} else {
		if parent := e08ParentDirectory(target); parent != "" {
			commands = append(commands, "mkdir -p "+e08EscapeShellValue(parent)+" > /dev/null 2>&1 || true")
		}
		if state == "empty-directory" {
			commands = append(commands, "rmdir "+escaped)
		} else if state == "directory" {
			return fmt.Errorf("a directory that is not empty is at %s on the server; Coolify did not write the file", target)
		}
		if file.Content != "" {
			commands = append(commands, "echo '"+e08Base64(file.Content)+"' | base64 -d | tee "+escaped+" > /dev/null")
		} else {
			commands = append(commands, "touch "+escaped)
		}
		// a+rx instead of +x: +x follows the server umask, so a strict umask
		// leaves the file unreadable for a non-root container user.
		commands = append(commands, "chmod a+rx "+escaped)
		if file.Chown != nil && *file.Chown != "" {
			commands = append(commands, "chown -- "+e08EscapeShellValue(*file.Chown)+" "+escaped)
		}
		if file.Chmod != nil && *file.Chmod != "" {
			commands = append(commands, "chmod -- "+e08EscapeShellValue(*file.Chmod)+" "+escaped)
		}
	}

	if _, err := transport.Run(ctx, commands); err != nil {
		return fmt.Errorf("write %s on the server: %w", target, err)
	}

	return nil
}

func e08ParentDirectory(target string) string {
	index := strings.LastIndexByte(target, '/')
	if index <= 0 {
		return ""
	}

	return target[:index]
}

// e08EnsureContentFiles writes every file storage whose path is missing or is
// an empty directory, and returns the log lines as `echo` commands, exactly as
// the PHP EnsureContentFilesOnServer action does.
func e08EnsureContentFiles(ctx context.Context, transport Transport, workdir string, files []FileStorage) ([]string, error) {
	type candidate struct {
		file FileStorage
		path string
	}
	candidates := make([]candidate, 0, len(files))
	for _, file := range files {
		if file.Content == "" || file.IsDirectory {
			continue
		}
		candidates = append(candidates, candidate{file: file, path: e08StoragePath(workdir, file.FsPath)})
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	paths := make([]string, len(candidates))
	for index, item := range candidates {
		paths[index] = item.path
	}
	states, err := e08RemoteFileStates(ctx, transport, paths)
	if err != nil {
		return nil, err
	}

	commands := []string{}
	toWrite := make([]candidate, 0, len(candidates))
	for index, item := range candidates {
		switch states[index] {
		case "missing", "empty-directory":
			toWrite = append(toWrite, item)
		case "file":
		case "directory":
			commands = append(commands, "echo "+e08EscapeShellValue("Warning: A directory that is not empty is at "+item.path+
				" on the server. Coolify did not write the configuration file for "+item.file.MountPath+
				". Remove the directory on the server, then start the resource again."))
		case "other":
			commands = append(commands, "echo "+e08EscapeShellValue("Warning: A symbolic link or a special file is at "+item.path+
				" on the server. Coolify did not write the configuration file for "+item.file.MountPath+"."))
		default:
			commands = append(commands, "echo "+e08EscapeShellValue("Warning: Coolify cannot check the configuration file "+item.path+" on the server."))
		}
	}
	if len(toWrite) == 0 {
		return commands, nil
	}

	message := "Writing " + strconv.Itoa(len(toWrite)) + " missing configuration files."
	if len(toWrite) == 1 {
		message = "Writing 1 missing configuration file."
	}
	commands = append(commands, "echo "+e08EscapeShellValue(message))

	for _, item := range toWrite {
		if err := e08WriteFileStorage(ctx, transport, workdir, item.file); err != nil {
			commands = append(commands, "echo "+e08EscapeShellValue("Warning: Coolify cannot write the configuration file "+item.path+": "+err.Error()))
		}
	}

	return commands, nil
}
