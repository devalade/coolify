package backup

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"app/internal/docker"
	"app/models"
)

// RcloneContainerLabel is the Docker label of an rclone container, so the
// cleanup job removes the containers of jobs that ended.
const RcloneContainerLabel = "coolify.type=rclone"

// RcloneConfigPath is where the storage config is written inside the rclone
// container.
const RcloneConfigPath = "/tmp/rclone.conf"

const (
	rcloneDefaultLifetimeSeconds = 86400
	rcloneLifetimeMarginSeconds  = 300
)

// RcloneTransfer builds the commands that copy backup files between a server
// and an SFTP, FTPS, or WebDAV storage with rclone in a container on the
// server. It does not run them: the caller sends them through the SSH
// connection of the server.
type RcloneTransfer struct {
	Storage   *models.S3Storage
	Server    *models.Server
	Container string
	// Image is the rclone image that the container runs. The caller resolves
	// it with RcloneImage from the instance settings.
	Image string
}

// RcloneImage picks the rclone image. The default image follows the registry
// setting of the instance, as the helper image does; Docker Hub and the GitHub
// Container Registry publish the same rclone digest. An image from another
// registry is used as given. effectiveRegistryURL is the registry that
// coolifyRegistryUrl() resolves for the instance.
func RcloneImage(configuredImage, configuredRegistryURL, effectiveRegistryURL string) string {
	registry := configuredRegistryURL
	if registry == "" {
		registry = "docker.io"
	}

	prefix := registry + "/rclone/rclone:"
	if !strings.HasPrefix(configuredImage, prefix) {
		return configuredImage
	}

	if effectiveRegistryURL == "" {
		effectiveRegistryURL = "docker.io"
	}

	return effectiveRegistryURL + "/rclone/rclone:" + strings.TrimPrefix(configuredImage, prefix)
}

// StartCommands builds the commands that start the rclone container and keep
// it idle until the transfer ends. files maps a host path to a container path;
// each file is mounted read-only. timeout is the timeout of the job, after
// which the container stops itself.
func (r *RcloneTransfer) StartCommands(files map[string]string, network *string, timeout *int) ([]string, error) {
	if r.Image == "" {
		return nil, errors.New("start rclone container: the rclone image is missing")
	}

	options := ""
	for _, source := range p15SortedKeys(files) {
		options += " " + docker.ReadOnlyFileMountOption(source, files[source])
	}
	if network != nil {
		options += " --network " + docker.EscapeShellValue(*network)
	}

	lifetime := rcloneDefaultLifetimeSeconds
	if timeout != nil {
		lifetime = *timeout + rcloneLifetimeMarginSeconds
	}

	return []string{
		r.RemoveCommand(),
		"docker run -d --rm --name " + docker.EscapeShellValue(r.Container) + " --label " + RcloneContainerLabel + options +
			" --entrypoint sleep " + docker.EscapeShellValue(r.Image) + " " + strconv.Itoa(lifetime) + " >/dev/null",
	}, nil
}

// UploadCommand builds the command that copies a local file to the storage.
func (r *RcloneTransfer) UploadCommand(localPath, remoteFile string) (string, error) {
	remotePath, err := r.remotePath(remoteFile)
	if err != nil {
		return "", err
	}

	return r.rcloneCommand("copyto", localPath, remotePath), nil
}

// UploadFailureCommands builds the commands that stop a failed upload and
// delete its partial file. rclone writes "<name>.<8 hex digits>.partial" and
// renames it at the end, so this deletes the partial files of this file only.
func (r *RcloneTransfer) UploadFailureCommands(remoteFile string) ([]string, error) {
	remotePath, err := r.remotePath(remoteFile)
	if err != nil {
		return nil, err
	}

	separator := strings.LastIndex(remotePath, "/")
	directory := models.RcloneRemote + ":"
	name := strings.TrimPrefix(remotePath, models.RcloneRemote+":")
	if separator >= 0 {
		directory = remotePath[:separator]
		name = remotePath[separator+1:]
	}

	return []string{
		// An upload that timed out can still run in the container; stop it
		// before its partial file is deleted.
		"docker exec " + docker.EscapeShellValue(r.Container) + " pkill -x rclone >/dev/null 2>&1 || true",
		r.rcloneCommand("delete", directory, "--max-depth", "1", "--include", "/"+p15AddCSlashes(name)+"."+strings.Repeat("[0-9a-f]", 8)+".partial"),
	}, nil
}

// DownloadCommand builds the command that copies a file from the storage to a
// local path.
func (r *RcloneTransfer) DownloadCommand(remoteFile, localPath string) (string, error) {
	remotePath, err := r.remotePath(remoteFile)
	if err != nil {
		return "", err
	}

	return r.rcloneCommand("copyto", remotePath, localPath), nil
}

// RemoveCommand builds the command that removes the container, treating a
// missing one as success so a replayed job does not fail.
func (r *RcloneTransfer) RemoveCommand() string {
	return "docker rm -f " + docker.EscapeShellValue(r.Container) + " >/dev/null 2>&1 || true"
}

// WriteConfigCommand builds the command that writes the storage config through
// the stdin of the SSH process, so the password is in the arguments of no
// process on Coolify or on the server.
func (r *RcloneTransfer) WriteConfigCommand() string {
	prefix := ""
	if r.Server != nil && r.Server.IsNonRoot() {
		prefix = "sudo "
	}

	return prefix + "docker exec -i " + docker.EscapeShellValue(r.Container) +
		" sh -c " + docker.EscapeShellValue("umask 077 && cat > "+RcloneConfigPath)
}

func (r *RcloneTransfer) remotePath(file string) (string, error) {
	if r.Storage == nil {
		return "", fmt.Errorf("rclone path of %q: the storage is missing", file)
	}

	return r.Storage.RcloneRemotePath(file)
}

func (r *RcloneTransfer) rcloneCommand(arguments ...string) string {
	command := "docker exec " + docker.EscapeShellValue(r.Container) + " rclone --config " + RcloneConfigPath + " --contimeout 15s"
	for _, argument := range arguments {
		command += " " + docker.EscapeShellValue(argument)
	}

	return command
}

// p15AddCSlashes escapes the characters that rclone treats as a glob, the way
// PHP's addcslashes does.
func p15AddCSlashes(value string) string {
	var escaped strings.Builder
	for _, character := range value {
		switch character {
		case '\\', '*', '?', '[', ']', '{', '}':
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(character)
	}

	return escaped.String()
}

func p15SortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}
