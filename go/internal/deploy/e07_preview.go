package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// E-07: preview deployments. A preview deploys the head of one pull request to
// its own container, Compose project and configuration directory, and routes
// it through a domain generated from the preview URL template. Every preview
// domain is noindex. A preview always stops the container it replaces before it
// starts the new one.

// Preview is the ApplicationPreview row of a preview deployment.
type Preview struct {
	PullRequestID int32
	// FQDN is the stored preview domain, empty when Coolify generates it from
	// URLTemplate on the first deployment.
	FQDN                string
	URLTemplate         string
	DomainPortOverrides map[string]int
	// DockerComposeDomains is the per-service domain JSON of the preview.
	DockerComposeDomains string
}

// e07Preview returns the preview of this deployment, or nil for a deployment
// of the base branch.
func (e *Engine) e07Preview() *Preview {
	if e.Deployment.PullRequestID == 0 {
		return nil
	}
	if e.Preview == nil {
		e.Preview = &Preview{PullRequestID: e.Deployment.PullRequestID}
	}
	if e.Preview.URLTemplate == "" {
		e.Preview.URLTemplate = e.App.PreviewURLTemplate
	}
	if e.Preview.URLTemplate == "" {
		e.Preview.URLTemplate = "{{pr_id}}.{{domain}}"
	}

	return e.Preview
}

// e07Domains is the domain list of the deployment: the preview domains for a
// preview, the application domains otherwise.
func (e *Engine) e07Domains() string {
	preview := e.e07Preview()
	if preview == nil {
		return e.App.FQDN
	}
	if preview.FQDN == "" {
		preview.FQDN = e07GeneratePreviewFQDN(e.App.FQDN, preview.URLTemplate, preview.PullRequestID, e07RandomID())
	}

	return preview.FQDN
}

// e07Branch is coolifyBranch(): a preview deploys the pull request ref.
func (e *Engine) e07Branch() string {
	if e.Deployment.PullRequestID != 0 {
		return fmt.Sprintf("pull/%d/head", e.Deployment.PullRequestID)
	}

	return e.App.GitBranch
}

// e07LsRemoteRef is the refspec that ls-remote reads. A preview reads the pull
// request ref of its provider; an unknown provider uses the plain GitHub ref
// name, as the PHP job falls back to its local branch.
func (e *Engine) e07LsRemoteRef() string {
	if e.Deployment.PullRequestID == 0 {
		return "refs/heads/" + e.App.GitBranch
	}
	switch e.Deployment.GitType {
	case "github", "gitea":
		return fmt.Sprintf("refs/pull/%d/head", e.Deployment.PullRequestID)
	case "gitlab":
		return fmt.Sprintf("refs/merge-requests/%d/head", e.Deployment.PullRequestID)
	default:
		return fmt.Sprintf("pull/%d/head", e.Deployment.PullRequestID)
	}
}

// e07PreviewImageTag is previewImageTag().
func (e *Engine) e07PreviewImageTag(build bool) string {
	prefix := fmt.Sprintf("pr-%d-", e.Deployment.PullRequestID)
	suffix := ""
	if build {
		suffix = "-build"
	}
	maxLength := 128 - len(prefix) - len(suffix)
	if maxLength < 1 {
		maxLength = 1
	}
	commit := e.Deployment.Commit
	if commit == "" || commit == "HEAD" {
		commit = e.Deployment.UUID
	}
	commit = e07ImageTagPattern.ReplaceAllString(commit, "-")
	if len(commit) > maxLength {
		commit = commit[:maxLength]
	}
	if commit == "" {
		commit = "HEAD"
	}

	return prefix + commit + suffix
}

var e07ImageTagPattern = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// e07GenerateImageNames is generate_image_names() for a preview build. It runs
// before the commit is resolved, so the tag names the deployment when the
// checkout is still HEAD.
func (e *Engine) e07GenerateImageNames() {
	tag := e.e07PreviewImageTag(false)
	e.dockerImageTag = tag
	if e.App.DockerRegistryImageName != "" {
		e.productionImageName = e.App.DockerRegistryImageName + ":" + tag

		return
	}
	e.productionImageName = e.App.UUID + ":" + tag
}

// e07GeneratePreviewFQDN is generatedPreviewDomain(): the preview URL template
// with the host of the application domain and the pull request number.
func e07GeneratePreviewFQDN(applicationFQDN, template string, pullRequestID int32, random string) string {
	domains := e01SplitList(applicationFQDN)
	if len(domains) == 0 {
		return ""
	}
	source := domains[0]
	scheme, host, path := e07SplitDomain(source)
	if path == "/" {
		path = ""
	}
	fqdn := strings.ReplaceAll(template, "{{random}}", random)
	fqdn = strings.ReplaceAll(fqdn, "{{domain}}", host)
	fqdn = strings.ReplaceAll(fqdn, "{{pr_id}}", fmt.Sprintf("%d", pullRequestID))
	if match := e07TemplateSchemePattern.FindStringSubmatch(fqdn); match != nil {
		scheme = strings.ToLower(match[1])
		fqdn = match[2]
	}
	if scheme == "" {
		scheme = "https"
	}

	return scheme + "://" + fqdn + path
}

var e07TemplateSchemePattern = regexp.MustCompile(`(?i)^(https?)://(.*)$`)

// e07SplitDomain splits a domain into its scheme, host and path, ignoring the
// port and any user information.
func e07SplitDomain(domain string) (scheme, host, path string) {
	value := strings.TrimSpace(domain)
	if index := strings.Index(value, "://"); index >= 0 {
		scheme = strings.ToLower(value[:index])
		value = value[index+3:]
	}
	end := len(value)
	if index := strings.IndexAny(value, "/?#"); index >= 0 {
		end = index
	}
	path = value[end:]
	authority := value[:end]
	if index := strings.LastIndex(authority, "@"); index >= 0 {
		authority = authority[index+1:]
	}
	if strings.HasPrefix(authority, "[") {
		if close := strings.Index(authority, "]"); close >= 0 {
			authority = authority[1:close]
		}
	} else if index := strings.LastIndex(authority, ":"); index >= 0 {
		authority = authority[:index]
	}

	return scheme, authority, path
}

// e07RandomID stands in for new_public_id() when a preview URL template uses
// {{random}}.
func e07RandomID() string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return "preview"
	}

	return hex.EncodeToString(buffer)
}

// e07PreviewGitImportCommand is generateGitImportCommands() for an untrusted
// preview: the clone fetches the commit of the pull request, checks it out
// without a credential, and leaves submodule updates to nobody because the
// source may be a fork.
func (e *Engine) e07PreviewGitImportCommand(baseDir string, commit string) string {
	settings := e.App.Settings
	depth := ""
	if settings.IsGitShallowClone {
		depth = " --depth=1"
	}
	escapedBaseDir := e01EscapeShellValue(baseDir)
	lfsPrefix := ""
	if !settings.IsGitLfs {
		lfsPrefix = "export GIT_LFS_SKIP_SMUDGE=1 && "
	}
	command := lfsPrefix + "git clone" + depth + " -b " + e01EscapeShellValue(e.App.GitBranch) + " -- " +
		e01EscapeShellValue(e.App.GitRepository) + " " + escapedBaseDir

	sshCommand := "GIT_SSH_COMMAND=\"" + e02GitSshCommand(e.Deployment.UUID, 0) + "\""
	untrustedSshCommand := "GIT_SSH_COMMAND=\"" + e02GitSshCommand(e.Deployment.UUID, 0) + " -o IdentityFile=none -o IdentitiesOnly=yes\""
	commitToUse := commit
	if commitToUse == "" {
		commitToUse = "HEAD"
	}
	if commitToUse != "HEAD" {
		escapedCommit := e01EscapeShellValue(commitToUse)
		checkout := untrustedSshCommand + " git -c advice.detachedHead=false checkout " + escapedCommit + " >/dev/null 2>&1"
		if settings.IsGitShallowClone {
			command += " && cd " + escapedBaseDir + " && echo 'Fetching the commit.' && " + sshCommand +
				" git fetch --depth=1 origin " + escapedCommit + " && " + checkout
		} else {
			command += " && cd " + escapedBaseDir + " && " + checkout
		}
	}
	if settings.IsGitLfs {
		command += " && cd " + escapedBaseDir + " && if git lfs ls-files -n | grep -q .; then" +
			" echo 'Downloading Git LFS objects.' && " + untrustedSshCommand + " git lfs pull; fi"
	}

	return command
}

// e07PreviewImporter is the RepositoryImporter of a preview.
func (e *Engine) e07PreviewImporter() RepositoryImporter {
	return func(_ context.Context, baseDir string, commit string) ([]string, error) {
		return []string{e01ExecuteInDocker(e.Deployment.UUID, e.e07PreviewGitImportCommand(baseDir, commit))}, nil
	}
}

// e07DeployPreview is deploy_pull_request().
func (e *Engine) e07DeployPreview(ctx context.Context) error {
	e.e07Status(ctx, "in_progress")
	if err := e.e07Run(ctx); err != nil {
		e.e07Status(ctx, "error")

		return e.fail(ctx, err)
	}

	return e.postDeployment(ctx)
}

// e07Run runs the build pack of a preview deployment.
func (e *Engine) e07Run(ctx context.Context) error {
	if e.App.BuildPack == "dockerimage" {
		return e.deployDockerImage(ctx)
	}
	if e.App.BuildPack == "dockercompose" {
		return e01NewDeploymentError("Docker Compose preview deployments are not ported yet (E-05)")
	}

	e.log(fmt.Sprintf("Starting pull request (#%d) deployment of %s:%s to %s.", e.Deployment.PullRequestID, e.App.GitRepository, e.App.GitBranch, e.Server.Name))
	e.e07GenerateImageNames()

	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if e.App.BuildPack == "dockerfile" {
		if err := e.e02CheckGitIfBuildNeeded(ctx); err != nil {
			return err
		}
	} else if err := e.e03CheckGitIfBuildNeeded(ctx); err != nil {
		return err
	}
	saveKnownHosts := func(lines []string) error {
		if e.Hooks.SaveGitSSHKnownHosts == nil {
			return nil
		}

		return e.Hooks.SaveGitSSHKnownHosts(ctx, lines)
	}
	if err := e.CloneRepository(ctx, e.e07PreviewImporter(), saveKnownHosts); err != nil {
		return err
	}
	if err := e.e02CleanupGit(ctx); err != nil {
		return err
	}
	if err := e.validateDeploymentEnvironmentVariableKeys(); err != nil {
		return err
	}
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if e.App.BuildPack == "railpack" {
		if err := e.e03SaveBuildtimeEnvironmentVariables(ctx); err != nil {
			return err
		}
	} else if err := e.e02SaveBuildtimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	buildArgs := e.e02BuildArgs()
	if e.App.BuildPack == "dockerfile" {
		if err := e.e02AddBuildEnvVariablesToDockerfile(ctx); err != nil {
			return err
		}
	}
	var buildErr error
	switch e.App.BuildPack {
	case "dockerfile":
		buildErr = e.e02BuildImage(ctx, buildArgs)
	case "railpack":
		buildErr = e.e03BuildRailpackImage(ctx)
	case "static":
		buildErr = e.e04BuildStaticImage(ctx)
	default:
		buildErr = e01NewDeploymentError("the %s build pack has no preview deployment yet", e.App.BuildPack)
	}
	if buildErr != nil {
		return buildErr
	}
	if scan := e.Hooks.ImageScan; scan != nil && e.App.BuildPack == "dockerfile" {
		_ = scan.RememberDockerfileBaseImage(ctx, e.e02Dockerfile)
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e02PushToDockerRegistry(ctx); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// e07StopPreviewContainer is stop_running_container(force: true) for a preview:
// the preview container itself always stops, together with any container that
// still carries its pull request label.
func (e *Engine) e07StopPreviewContainer(ctx context.Context) error {
	e.log("Removing old containers.")
	containers, err := e.currentApplicationContainers(ctx)
	if err != nil {
		return err
	}
	names := []string{}
	seen := map[string]bool{}
	for _, container := range containers {
		name, _ := container["Names"].(string)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	if !seen[e.containerName] {
		names = append(names, e.containerName)
	}
	for _, name := range names {
		if err := e.gracefulShutdownContainer(ctx, name); err != nil {
			return err
		}
	}

	return nil
}

// e07Status reports the status of the preview to its pull request. A nil hook
// is a no-op for the golden transcript.
func (e *Engine) e07Status(ctx context.Context, status string) {
	if e.Hooks.PreviewStatus == nil || e.e07Preview() == nil {
		return
	}
	if err := e.Hooks.PreviewStatus(ctx, status, e.Deployment.UUID); err != nil {
		e.logWarning("Preview status update failed: " + err.Error())
	}
}
