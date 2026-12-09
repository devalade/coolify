package volumeops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// CloneDir is the base of the clone archive directories on a managed server.
const CloneDir = "/data/coolify/clone"

// CloneSpec is one run of VolumeCloneJob or HostPathCloneJob.
type CloneSpec struct {
	// SourceVolume is the Docker volume name that is copied.
	SourceVolume string
	// TargetVolume is the Docker volume name that receives the data.
	TargetVolume string
	// SourcePath and TargetPath are the host paths of a host-path clone.
	SourcePath string
	TargetPath string
	// SameServer is true when both ends are the same server row.
	SameServer bool
	// PersistentVolumeName is the name of the storage row, for the Compose
	// declaration flag.
	PersistentVolumeName string
	// IgnoresComposeDriverOptions is the current value of the flag.
	IgnoresComposeDriverOptions bool
	// ComposeProject is the project name of the resource, empty when the
	// storage has none.
	ComposeProject string
	// Token makes the clone archive directory of a remote copy deterministic.
	Token string
	// LocalTempDir is the directory on the Coolify host of a remote copy.
	LocalTempDir string
	// SourceNonRoot, SourceUser, TargetNonRoot and TargetUser choose the clone
	// directory of each side: a non-root user gets a mktemp directory in
	// /var/tmp, root gets a fixed directory under /data/coolify.
	SourceNonRoot bool
	SourceUser    string
	TargetNonRoot bool
	TargetUser    string
}

// CloneResult is what a clone leaves behind.
type CloneResult struct {
	// RememberDriverOptions is true when the target volume is a plain local
	// volume, so the Compose file declares it without driver options.
	RememberDriverOptions bool
}

// volumeConfiguration is the driver configuration of a source volume.
type volumeConfiguration struct {
	Driver  string
	Options []volumeOption
}

// volumeOption is one driver option of a Docker volume, in the order of the
// inspected JSON.
type volumeOption struct {
	Key   string
	Value string
}

// CloneVolume runs VolumeCloneJob::handle(): copy one Docker volume into
// another, on the same server or through the Coolify host.
func CloneVolume(ctx context.Context, source, target Executor, transfer Transfer, spec CloneSpec) (CloneResult, error) {
	result := CloneResult{}
	if spec.SourceVolume == "" || spec.TargetVolume == "" {
		return result, errors.New("the clone has no volume name")
	}
	// A same-name copy on one server only changes the network destination.
	if spec.SameServer && spec.SourceVolume == spec.TargetVolume {
		return result, nil
	}

	configuration, err := inspectVolume(ctx, source, spec.SourceVolume)
	if err != nil {
		return result, err
	}
	isBind := configuration.isBind()
	targetConfiguration := configuration
	if isBind {
		targetConfiguration = volumeConfiguration{Driver: "local"}
	}
	createTarget := createVolumeCommand(targetConfiguration, spec)

	if spec.SameServer {
		if isBind {
			if _, err := source.Run(ctx, []string{createTarget}); err != nil {
				return result, err
			}
			result.RememberDriverOptions = rememberDriverOptions(spec, targetConfiguration)

			return result, nil
		}

		copyCommand := "docker run --rm -v " + shell(spec.SourceVolume) + ":/source -v " + shell(spec.TargetVolume) +
			":/target alpine sh -c 'cp -a /source/. /target/'"
		if _, err := source.Run(ctx, []string{createTarget, copyCommand}); err != nil {
			return result, err
		}
		result.RememberDriverOptions = rememberDriverOptions(spec, configuration)

		return result, nil
	}

	if target == nil || transfer == nil {
		return result, errors.New("the remote clone has no target server")
	}
	if isBind {
		if _, err := target.Run(ctx, []string{createTarget}); err != nil {
			return result, err
		}
		result.RememberDriverOptions = rememberDriverOptions(spec, targetConfiguration)

		return result, nil
	}

	sourceCloneDir, err := createCloneArchiveDirectory(ctx, source, spec.SourceVolume, spec.SourceNonRoot, spec.SourceUser)
	if err != nil {
		return result, err
	}
	targetCloneDir, err := createCloneArchiveDirectory(ctx, target, spec.SourceVolume, spec.TargetNonRoot, spec.TargetUser)
	if err != nil {
		removeCloneArchiveDirectory(ctx, source, sourceCloneDir)
		return result, err
	}
	defer removeCloneArchiveDirectory(ctx, source, sourceCloneDir)
	defer removeCloneArchiveDirectory(ctx, target, targetCloneDir)

	archiveName := "volume-data.tar.gz"
	localArchive := spec.LocalTempDir + "/" + archiveName
	if spec.LocalTempDir == "" {
		return result, errors.New("the remote clone has no local temporary directory")
	}

	tarCommand := "docker run --rm -v " + shell(spec.SourceVolume) + ":/source -v " + shell(sourceCloneDir) +
		":/clone alpine sh -c 'cd /source && tar czf /clone/" + archiveName + " .'"
	if _, err := source.Run(ctx, []string{tarCommand}); err != nil {
		return result, err
	}

	if err := transfer.Download(ctx, sourceCloneDir+"/"+archiveName, localArchive); err != nil {
		return result, err
	}
	if err := transfer.Upload(ctx, localArchive, targetCloneDir+"/"+archiveName); err != nil {
		return result, err
	}

	extractCommand := "docker run --rm -v " + shell(spec.TargetVolume) + ":/target -v " + shell(targetCloneDir) +
		":/clone alpine sh -c 'cd /target && tar xzf /clone/" + archiveName + "'"
	if _, err := target.Run(ctx, []string{createTarget, extractCommand}); err != nil {
		return result, err
	}
	result.RememberDriverOptions = rememberDriverOptions(spec, configuration)

	return result, nil
}

// CloneHostPath runs HostPathCloneJob::handle(): copy one bind-mount host path
// into another, on the same server or through the Coolify host.
func CloneHostPath(ctx context.Context, source, target Executor, transfer Transfer, spec CloneSpec) error {
	if spec.SameServer && spec.SourcePath == spec.TargetPath {
		return nil
	}
	if source == nil {
		return errors.New("the clone has no source server")
	}

	if spec.SameServer {
		copyCommand := "docker run --rm -v " + shell(spec.SourcePath) + ":/source:ro -v " + shell(spec.TargetPath) +
			":/target alpine sh -c 'cp -a /source/. /target/'"
		_, err := source.Run(ctx, []string{
			"mkdir -p " + shell(dirname(spec.TargetPath)),
			"mkdir -p " + shell(spec.TargetPath),
			copyCommand,
		})

		return err
	}

	if target == nil || transfer == nil {
		return errors.New("the remote clone has no target server")
	}

	archiveName := "hostpath-data.tar.gz"
	localArchive := spec.LocalTempDir + "/" + archiveName
	if spec.LocalTempDir == "" {
		return errors.New("the remote clone has no local temporary directory")
	}

	sourceCloneDir, err := createCloneArchiveDirectory(ctx, source, "hostpath-"+spec.Token, spec.SourceNonRoot, spec.SourceUser)
	if err != nil {
		return err
	}
	targetCloneDir, err := createCloneArchiveDirectory(ctx, target, "hostpath-"+spec.Token, spec.TargetNonRoot, spec.TargetUser)
	if err != nil {
		removeCloneArchiveDirectory(ctx, source, sourceCloneDir)
		return err
	}
	defer removeCloneArchiveDirectory(ctx, source, sourceCloneDir)
	defer removeCloneArchiveDirectory(ctx, target, targetCloneDir)

	tarCommand := "docker run --rm -v " + shell(spec.SourcePath) + ":/source:ro -v " + shell(sourceCloneDir) +
		":/clone alpine sh -c 'cd /source && tar czf /clone/" + archiveName + " .'"
	if _, err := source.Run(ctx, []string{"test -e " + shell(spec.SourcePath), tarCommand}); err != nil {
		return err
	}

	if err := transfer.Download(ctx, sourceCloneDir+"/"+archiveName, localArchive); err != nil {
		return err
	}
	if err := transfer.Upload(ctx, localArchive, targetCloneDir+"/"+archiveName); err != nil {
		return err
	}

	extractCommand := "docker run --rm -v " + shell(spec.TargetPath) + ":/target -v " + shell(targetCloneDir) +
		":/clone alpine sh -c 'cd /target && tar xzf /clone/" + archiveName + "'"
	_, err = target.Run(ctx, []string{
		"mkdir -p " + shell(dirname(spec.TargetPath)),
		"mkdir -p " + shell(spec.TargetPath),
		extractCommand,
	})

	return err
}

// inspectVolume reads the driver and options of a volume. A missing volume
// gives a plain local volume, as Docker creates an empty source volume.
func inspectVolume(ctx context.Context, executor Executor, name string) (volumeConfiguration, error) {
	output, err := executor.Run(ctx, []string{"docker volume inspect " + shell(name) + " 2>/dev/null || echo '[]'"})
	if err != nil {
		return volumeConfiguration{}, err
	}

	return parseVolumeInspection(output), nil
}

// parseVolumeInspection reads `docker volume inspect` JSON.
func parseVolumeInspection(output string) volumeConfiguration {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" || trimmed == "null" {
		return volumeConfiguration{Driver: "local"}
	}

	var entries []struct {
		Driver  string          `json:"Driver"`
		Options json.RawMessage `json:"Options"`
	}
	if err := json.Unmarshal([]byte(trimmed), &entries); err != nil || len(entries) == 0 {
		return volumeConfiguration{Driver: "local"}
	}

	configuration := volumeConfiguration{
		Driver:  entries[0].Driver,
		Options: parseVolumeOptions(entries[0].Options),
	}
	if configuration.Driver == "" {
		configuration.Driver = "local"
	}

	return configuration
}

// parseVolumeOptions reads the option object in its JSON order.
func parseVolumeOptions(raw json.RawMessage) []volumeOption {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}

	decoder := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	token, err := decoder.Token()
	if err != nil {
		return nil
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
		return nil
	}

	options := []volumeOption{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return options
		}
		key, _ := keyToken.(string)

		var value any
		if err := decoder.Decode(&value); err != nil {
			return options
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		options = append(options, volumeOption{Key: key, Value: text})
	}

	return options
}

// isBind reports whether a local volume with `type: none` and `o: bind` is a
// host folder. Copying it would write into that folder.
func (c volumeConfiguration) isBind() bool {
	if c.Driver != "local" {
		return false
	}

	options := map[string]string{}
	for _, option := range c.Options {
		options[option.Key] = option.Value
	}
	if options["type"] != "none" {
		return false
	}
	for _, part := range strings.Split(options["o"], ",") {
		if strings.TrimSpace(part) == "bind" {
			return true
		}
	}

	return false
}

// createVolumeCommand builds the `docker volume create` of the target,
// including the labels Docker Compose puts on a volume it created.
func createVolumeCommand(configuration volumeConfiguration, spec CloneSpec) string {
	command := "docker volume create"
	if configuration.Driver != "local" {
		command += " --driver " + shell(configuration.Driver)
	}
	for _, option := range configuration.Options {
		command += " --opt " + shell(option.Key+"="+option.Value)
	}
	if spec.ComposeProject != "" {
		command += " --label " + shell("com.docker.compose.project="+spec.ComposeProject)
		command += " --label " + shell("com.docker.compose.volume="+spec.TargetVolume)
	}
	command += " " + shell(spec.TargetVolume)

	return "sh -c " + shell(command)
}

// rememberDriverOptions reports whether the target volume needs the name-only
// Compose declaration: a plain local volume that keeps its name.
func rememberDriverOptions(spec CloneSpec, configuration volumeConfiguration) bool {
	if configuration.Driver != "local" || len(configuration.Options) != 0 {
		return false
	}
	if spec.PersistentVolumeName != spec.TargetVolume {
		return false
	}

	return !spec.IgnoresComposeDriverOptions
}

// cloneDirPattern is the path that mktemp may return for a clone directory on
// a non-root server.
var cloneDirPattern = regexp.MustCompile(`^/var/tmp/coolify-clone\.[A-Za-z0-9]{10}$`)

// createCloneArchiveDirectory creates the directory that holds the archive of
// one side of a remote clone.
func createCloneArchiveDirectory(ctx context.Context, executor Executor, name string, nonRoot bool, user string) (string, error) {
	if !nonRoot {
		directory := CloneDir + "/" + name
		_, err := executor.Run(ctx, []string{
			"mkdir -p " + shell(CloneDir),
			"chmod 700 " + shell(CloneDir),
			"mkdir -p " + shell(directory),
			"chmod 700 " + shell(directory),
		})

		return directory, err
	}

	output, err := executor.Run(ctx, []string{"mktemp -d /var/tmp/coolify-clone.XXXXXXXXXX"})
	if err != nil {
		return "", err
	}
	directory := trimOutput(output)
	if !cloneDirPattern.MatchString(directory) {
		return "", errors.New("Could not create a temporary clone directory on the server.")
	}
	if _, err := executor.Run(ctx, []string{"chown " + shell(user) + " " + shell(directory), "chmod 700 " + shell(directory)}); err != nil {
		removeCloneArchiveDirectory(ctx, executor, directory)

		return "", err
	}

	return directory, nil
}

// removeCloneArchiveDirectory removes a clone directory and its archive.
func removeCloneArchiveDirectory(ctx context.Context, executor Executor, directory string) {
	if executor == nil || directory == "" {
		return
	}
	_, _ = executor.Run(ctx, []string{"rm -rf " + shell(directory)})
}
