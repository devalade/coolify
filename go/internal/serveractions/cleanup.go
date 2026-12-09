package serveractions

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"app/internal/docker"
)

// CleanupJobTimeout is the timeout of a queued cleanup, shared with the job.
const CleanupJobTimeout = 600

// CleanupRemoteDeadline is the time budget for all remote commands of one
// cleanup. It stays below CleanupJobTimeout, so a slow server fails with an
// error instead of the worker killing the job.
const CleanupRemoteDeadline = 540

// BuildCacheKeptLogCommand is the log entry of a skipped build cache prune.
const BuildCacheKeptLogCommand = "docker builder prune, docker buildx prune"

// serverImage is one line of `docker images --format`.
type serverImage struct {
	Repository string
	Tag        string
	CreatedAt  string
}

// CleanupApplication is one application of the server that cleanup keeps
// images for.
type CleanupApplication struct {
	UUID                    string
	DockerRegistryImageName *string
	// DockerImagesToKeep is ApplicationSetting::docker_images_to_keep, or 2
	// when the row has no value.
	DockerImagesToKeep *int32
}

// Repository is the repository name that cleanup matches, as PHP reads it.
func (a CleanupApplication) Repository() string {
	if a.DockerRegistryImageName != nil && *a.DockerRegistryImageName != "" {
		return *a.DockerRegistryImageName
	}

	return a.UUID
}

// ImagesToKeep is the number of regular images that stay for rollback.
func (a CleanupApplication) ImagesToKeep(disableRetention bool) int {
	if disableRetention {
		return 0
	}
	if a.DockerImagesToKeep != nil {
		return int(*a.DockerImagesToKeep)
	}

	return 2
}

// CleanupOptions is the state of one server cleanup.
type CleanupOptions struct {
	Applications []CleanupApplication
	// DeployingApplicationUUIDs holds the applications with a queued or
	// running deployment. Their images all stay.
	DeployingApplicationUUIDs       map[string]bool
	DisableImageRetention           bool
	ActiveDeploymentUUID            *string
	DeleteUnusedVolumes             bool
	DeleteUnusedNetworks            bool
	PruneBuildCacheDuringDeployment bool
	HelperVersion                   string
	// HelperImage is coolifyHelperImage(), for example docker.io/coollabsio/coolify-helper.
	HelperImage string
	// RcloneImage is RcloneTransfer::image().
	RcloneImage string
	// BuildxMetadataVolume is railpackBuildxMetadataVolume($server).
	BuildxMetadataVolume string
	// Redact cleans a command output before it reaches the log. The PHP
	// helper redacts secrets; nil keeps the output unchanged.
	Redact func(string) string
	// Now is the clock of the deadline. nil uses time.Now.
	Now func() time.Time
}

// CleanupDeadlineError means the cleanup ran out of its remote command budget.
type CleanupDeadlineError struct{ Seconds int }

func (e *CleanupDeadlineError) Error() string {
	return fmt.Sprintf("Docker cleanup did not finish within %d seconds. The remaining cleanup commands were not run.", e.Seconds)
}

// CleanupLogEntry is one executed command and its output.
type CleanupLogEntry struct {
	Command string `json:"command"`
	Output  string `json:"output"`
}

// Cleanup removes unused Docker containers, images and build caches of the
// server, as CleanupDocker::handle() does.
func Cleanup(ctx context.Context, exec Executor, options CleanupOptions) ([]CleanupLogEntry, error) {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	deadline := now().Add(CleanupRemoteDeadline * time.Second)
	redact := options.Redact
	if redact == nil {
		redact = func(value string) string { return value }
	}

	run := func(command string) (string, error) {
		remaining := int(deadline.Sub(now()).Seconds())
		if remaining < 1 {
			return "", &CleanupDeadlineError{Seconds: CleanupRemoteDeadline}
		}

		return exec.Execute(ctx, []string{command}, ExecOptions{Timeout: time.Duration(remaining) * time.Second, MaxAttempts: 1})
	}

	cleanupLog := []CleanupLogEntry{}

	applicationCleanupLog, err := cleanupApplicationImages(run, options)
	if err != nil {
		return cleanupLog, err
	}
	cleanupLog = append(cleanupLog, applicationCleanupLog...)

	imagePruneCommand := buildImagePruneCommand(options.Applications, options.HelperVersion, options.RcloneImage)
	commands := []string{
		buildContainerPruneCommand(),
		imagePruneCommand,
	}

	if options.PruneBuildCacheDuringDeployment || options.ActiveDeploymentUUID == nil {
		commands = append(commands,
			"docker builder prune -af",
			docker.RailpackBuilderHelperCommand(options.BuildxMetadataVolume, options.HelperImage+":"+options.HelperVersion, docker.RailpackBuilderPruneScript()),
		)
	} else {
		cleanupLog = append(cleanupLog, CleanupLogEntry{
			Command: BuildCacheKeptLogCommand,
			Output:  "Skipped: the build cache was not pruned because deployment " + *options.ActiveDeploymentUUID + " is queued or running on this server.",
		})
	}

	commands = append(commands, buildCoolifyImageCleanupCommand(options.HelperVersion))

	if options.DeleteUnusedVolumes {
		commands = append(commands, "docker volume prune -af")
	}
	if options.DeleteUnusedNetworks {
		commands = append(commands, "docker network prune -f")
	}

	for _, command := range commands {
		output, err := run(command)
		if err != nil {
			// PHP ignores a failed single command (throwError false), except a
			// passed deadline.
			var deadline *CleanupDeadlineError
			if errors.As(err, &deadline) {
				return cleanupLog, err
			}

			continue
		}
		cleanupLog = append(cleanupLog, CleanupLogEntry{Command: command, Output: redact(output)})
	}

	return cleanupLog, nil
}

// DiskUsage is Server::getDiskUsage(): the root filesystem usage in percent,
// without the percent sign.
func DiskUsage(ctx context.Context, exec Executor) (string, error) {
	return exec.Execute(ctx, []string{"df / --output=pcent | tr -cd 0-9"}, ExecOptions{MaxAttempts: 1})
}

// BuildCacheKeptReason is CleanupDocker::buildCacheKeptReason().
func BuildCacheKeptReason(cleanupLog []CleanupLogEntry) string {
	for _, entry := range cleanupLog {
		if entry.Command == BuildCacheKeptLogCommand {
			return entry.Output
		}
	}

	return ""
}

// cleanupApplicationImages removes old application images while the N most
// recent images of each application stay for rollback.
func cleanupApplicationImages(run func(string) (string, error), options CleanupOptions) ([]CleanupLogEntry, error) {
	if len(options.Applications) == 0 {
		return nil, nil
	}

	cleanupLog := []CleanupLogEntry{}

	containerOutput, err := run("docker ps -a --format '{{.Names}}#{{.Image}}' 2>/dev/null || true")
	if err != nil {
		containerOutput = ""
	}
	containerImages := map[string]bool{}
	for _, line := range strings.Split(containerOutput, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "#", 2)
		if len(parts) < 2 {
			continue
		}
		containerImages[parts[1]] = true
	}

	imagesOutput, err := run("docker images --format '{{.Repository}}#{{.Tag}}#{{.CreatedAt}}' 2>/dev/null || true")
	if err != nil {
		imagesOutput = ""
	}
	serverImages := []serverImage{}
	for _, line := range strings.Split(imagesOutput, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "#", 3)
		repository, tag, createdAt := "", "", ""
		if len(parts) > 0 {
			repository = parts[0]
		}
		if len(parts) > 1 {
			tag = parts[1]
		}
		if len(parts) > 2 {
			createdAt = parts[2]
		}
		if tag == "" || tag == "<none>" {
			continue
		}
		serverImages = append(serverImages, serverImage{Repository: repository, Tag: tag, CreatedAt: createdAt})
	}

	imagesToDelete := []string{}

	for _, application := range options.Applications {
		if options.DeployingApplicationUUIDs[application.UUID] {
			continue
		}
		repository := application.Repository()
		imagesToKeep := application.ImagesToKeep(options.DisableImageRetention)

		groups := groupImagesByRepository(serverImages, repository)
		for _, images := range groups {
			currentTags := map[string]bool{}
			for _, image := range images {
				if containerImages[image.Repository+":"+image.Tag] {
					currentTags[image.Tag] = true
				}
			}

			prImages := []serverImage{}
			buildImages := []serverImage{}
			regularImages := []serverImage{}
			for _, image := range images {
				switch {
				case strings.HasPrefix(image.Tag, "pr-"):
					prImages = append(prImages, image)
				case strings.HasSuffix(image.Tag, "-build"):
					buildImages = append(buildImages, image)
				default:
					regularImages = append(regularImages, image)
				}
			}

			sortedRegular := []serverImage{}
			for _, image := range regularImages {
				if !currentTags[image.Tag] {
					sortedRegular = append(sortedRegular, image)
				}
			}
			sort.SliceStable(sortedRegular, func(i, j int) bool {
				return sortedRegular[i].CreatedAt > sortedRegular[j].CreatedAt
			})

			keptTags := map[string]bool{}
			for index, image := range sortedRegular {
				if index >= imagesToKeep {
					break
				}
				keptTags[image.Tag] = true
			}
			for tag := range currentTags {
				keptTags[tag] = true
			}

			for _, image := range prImages {
				imagesToDelete = append(imagesToDelete, image.Repository+":"+image.Tag)
			}
			for index, image := range sortedRegular {
				if index >= imagesToKeep {
					imagesToDelete = append(imagesToDelete, image.Repository+":"+image.Tag)
				}
			}
			for _, image := range buildImages {
				kept := strings.TrimSuffix(image.Tag, "-build")
				if !keptTags[kept] {
					imagesToDelete = append(imagesToDelete, image.Repository+":"+image.Tag)
				}
			}
		}
	}

	for _, command := range imageRemovalCommands(uniqueStrings(imagesToDelete)) {
		output, err := run(command)
		if err != nil {
			output = "Images removed or were in use"
		}
		cleanupLog = append(cleanupLog, CleanupLogEntry{Command: command, Output: outputForLog(options, output)})
	}

	return cleanupLog, nil
}

func outputForLog(options CleanupOptions, output string) string {
	if options.Redact != nil {
		return options.Redact(output)
	}

	return output
}

// groupImagesByRepository keeps the images whose repository starts with the
// application repository and has no slash behind it, grouped by repository in
// the order of their first appearance.
func groupImagesByRepository(images []serverImage, repository string) [][]serverImage {
	groups := [][]serverImage{}
	index := map[string]int{}
	for _, image := range images {
		if !strings.HasPrefix(image.Repository, repository) {
			continue
		}
		if strings.Contains(strings.TrimPrefix(image.Repository, repository), "/") {
			continue
		}
		position, ok := index[image.Repository]
		if !ok {
			position = len(groups)
			index[image.Repository] = position
			groups = append(groups, nil)
		}
		groups[position] = append(groups[position], image)
	}

	return groups
}

// imageRemovalCommands deletes the images in chunks of 100. An image in use
// fails silently, and docker rmi continues with the next image.
func imageRemovalCommands(imageRefs []string) []string {
	commands := []string{}
	for start := 0; start < len(imageRefs); start += 100 {
		end := start + 100
		if end > len(imageRefs) {
			end = len(imageRefs)
		}
		quoted := make([]string, 0, end-start)
		for _, ref := range imageRefs[start:end] {
			quoted = append(quoted, quote(ref))
		}
		commands = append(commands, "docker rmi "+strings.Join(quoted, " ")+" 2>/dev/null || true")
	}

	return commands
}

// buildContainerPruneCommand removes stopped Coolify containers, except the
// proxy and the containers of databases, applications and services.
func buildContainerPruneCommand() string {
	return "docker ps -a --filter status=created --filter status=exited --filter status=dead --filter label=coolify.managed=true --format '{{.ID}} coolify.proxy={{.Label \"coolify.proxy\"}} coolify.type={{.Label \"coolify.type\"}}' | " +
		"grep -v -E 'coolify\\.proxy=true |coolify\\.type=(database|application|service)$' | " +
		"awk '{print $1}' | xargs -r docker rm"
}

// buildCoolifyImageCleanupCommand removes unused images of the Coolify helper,
// realtime and sentinel from any registry. The current helper version stays.
func buildCoolifyImageCleanupCommand(helperImageVersion string) string {
	return "docker images --format '{{.Repository}}:{{.Tag}}' | " +
		"grep -E '(^|/)coollabsio/(coolify-helper|coolify-realtime|sentinel):' | " +
		"grep -v -E ':<none>$|(^|/)coollabsio/coolify-helper:" + escapeRegex(helperImageVersion) + "$' | " +
		"xargs -r docker rmi 2>/dev/null || true"
}

// buildImagePruneCommand prunes unused images while keeping application image
// repositories and the current Coolify infrastructure images.
func buildImagePruneCommand(applications []CleanupApplication, helperImageVersion, rcloneImage string) string {
	commands := []string{"docker image prune -f"}

	appExcludePatterns := make([]string, 0, len(applications))
	for _, application := range applications {
		appExcludePatterns = append(appExcludePatterns, escapeRegex(application.Repository()))
	}

	infraExcludePattern := "(^|/)coollabsio/coolify-helper:" + escapeRegex(helperImageVersion) + "$"
	if rcloneImage != "" {
		infraExcludePattern = "(" + infraExcludePattern + ")|(" + imageListPattern(rcloneImage) + ")"
	}

	grepCommands := "grep -v '<none>'"
	if len(appExcludePatterns) > 0 {
		grepCommands += " | grep -v -E " + quote("^("+strings.Join(appExcludePatterns, "|")+")[_:@].+")
	}
	grepCommands += " | grep -v -E " + quote(infraExcludePattern)

	commands = append(commands, "docker images --digests --format '{{if eq .Tag \"<none>\"}}{{.Repository}}@{{.Digest}}{{else}}{{.Repository}}:{{.Tag}}{{end}}' | "+
		grepCommands+" | "+
		"xargs -r -I {} sh -c 'docker inspect --format \"{{index .Config.Labels \\\"coolify.managed\\\"}}\" \"{}\" 2>/dev/null | grep -q true || docker rmi \"{}\" 2>/dev/null' || true")

	return strings.Join(commands, " && ")
}

// imageListPattern matches an image reference as `docker images` lists it,
// with any registry prefix.
func imageListPattern(image string) string {
	if strings.Contains(image, "@") {
		return "@" + escapeRegex(image[strings.LastIndex(image, "@")+1:]) + "$"
	}

	name := registryPrefixPattern.ReplaceAllString(image, "")
	name = libraryPrefixPattern.ReplaceAllString(name, "")
	base := name
	if index := strings.LastIndex(name, "/"); index >= 0 {
		base = name[index+1:]
	}
	if !strings.Contains(base, ":") {
		name += ":latest"
	}

	return "(^|/)" + escapeRegex(name) + "$"
}

var (
	regexSpecialCharacters = regexp.MustCompile(`([.\\+*?\[\]^$(){}|])`)
	registryPrefixPattern  = regexp.MustCompile(`^[^/]*[.:][^/]*/|^localhost/`)
	libraryPrefixPattern   = regexp.MustCompile(`^library/`)
)

func escapeRegex(value string) string {
	return regexSpecialCharacters.ReplaceAllString(value, `\$1`)
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}
