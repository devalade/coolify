package deploy

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// e03GitLsRemoteRef is the refspec that ls-remote reads for a deployment of the
// base branch. A preview deployment is not part of this task.
func e03GitLsRemoteRef(branch string) string {
	return "refs/heads/" + branch
}

// e03GitSshCommand is gitSshCommand(): the ssh invocation that git uses inside
// the helper container.
func e03GitSshCommand(deploymentUUID string, port int) string {
	command := "ssh -F " + e01GitSshConfigFile(deploymentUUID) +
		" -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4"
	if port > 0 {
		command += fmt.Sprintf(" -p %d -o Port=%d", port, port)
	}

	return command + " -o LogLevel=ERROR"
}

// e03GitLsRemoteCommand is gitLsRemoteCommand() for a public or custom
// repository, without a credentials config option.
func e03GitLsRemoteCommand(deploymentUUID, repository, ref string, port int) string {
	return "GIT_SSH_COMMAND=\"" + e03GitSshCommand(deploymentUUID, port) +
		"\" git ls-remote -- " + e01EscapeShellValue(repository) + " " + e01EscapeShellValue(ref)
}

// e03RepositoryPort is the port that convertGitUrl() reads from the repository,
// 22 when the URL has none.
func e03RepositoryPort(repository string) int {
	if !strings.Contains(repository, "://") {
		return 22
	}
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Port() == "" {
		return 22
	}
	port := 0
	for _, char := range parsed.Port() {
		if char < '0' || char > '9' {
			return 22
		}
		port = port*10 + int(char-'0')
	}
	if port == 0 {
		return 22
	}

	return port
}

// e03CheckGitIfBuildNeeded is check_git_if_build_needed() for a repository
// without an app source: read the branch head so a HEAD deployment knows its
// commit, then keep the host keys that ssh accepted.
func (e *Engine) e03CheckGitIfBuildNeeded(ctx context.Context) error {
	repository := e.App.GitRepository
	if repository == "" {
		return e01NewDeploymentError("the application has no Git repository")
	}
	port := e03RepositoryPort(repository)
	ref := e03GitLsRemoteRef(e.App.GitBranch)

	output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, e03GitLsRemoteCommand(e.Deployment.UUID, repository, ref, port)))
	if err != nil {
		return fmt.Errorf("read the head of %s: %w", ref, err)
	}
	if e03ShouldResolveBranchHeadCommit(e.Deployment) {
		if commit := e03CommitSHAFromLsRemote(output); commit != "" {
			e.Deployment.Commit = commit
		}
	}
	e.e03SetCoolifyVariables()

	return e.e03SaveGitSSHKnownHosts(ctx)
}

// e03SetCoolifyVariables is set_coolify_variables(): the COOLIFY_* environment
// of the commands that start the containers.
func (e *Engine) e03SetCoolifyVariables() {
	variables := ""
	if e.App.Settings.IncludeSourceCommitInBuild {
		variables += "SOURCE_COMMIT=" + e01EscapeShellValue(e.Deployment.Commit) + " "
	}
	domains := e03ValidDomainsFromFqdn(e.App.FQDN)
	if len(domains) > 0 {
		urls := make([]string, 0, len(domains))
		for _, domain := range domains {
			urls = append(urls, e03DomainWithoutPort(domain))
		}
		url := strings.Join(urls, ",")
		fqdn := e.hostsFromFqdn()
		if e.App.ComposeParsingVersion >= 3 {
			variables += "COOLIFY_URL=" + e01EscapeShellValue(url) + " "
			variables += "COOLIFY_FQDN=" + e01EscapeShellValue(fqdn) + " "
		} else {
			variables += "COOLIFY_URL=" + e01EscapeShellValue(fqdn) + " "
			variables += "COOLIFY_FQDN=" + e01EscapeShellValue(url) + " "
		}
	}
	variables += "COOLIFY_BRANCH=" + e01EscapeShellValue(e.App.GitBranch) + " "
	variables += "COOLIFY_RESOURCE_UUID=" + e01EscapeShellValue(e.App.UUID) + " "
	e.coolifyVariables = variables
}

// e03ValidDomainsFromFqdn keeps the entries that read as a domain or URL.
func e03ValidDomainsFromFqdn(fqdn string) []string {
	domains := []string{}
	for _, domain := range e01SplitList(fqdn) {
		if strings.Contains(domain, "/") || strings.Contains(domain, ".") {
			domains = append(domains, domain)
		}
	}

	return domains
}

// e03DomainWithoutPort is Url::fromString($domain)->withPort(null).
func e03DomainWithoutPort(domain string) string {
	scheme := ""
	rest := domain
	if index := strings.Index(rest, "://"); index >= 0 {
		scheme = rest[:index+3]
		rest = rest[index+3:]
	}
	authority := rest
	suffix := ""
	if index := strings.IndexAny(rest, "/?#"); index >= 0 {
		authority = rest[:index]
		suffix = rest[index:]
	}
	if index := strings.LastIndex(authority, ":"); index >= 0 && !strings.Contains(authority[index:], "]") {
		authority = authority[:index]
	}

	return scheme + authority + suffix
}

func e03ShouldResolveBranchHeadCommit(deployment Deployment) bool {
	commit := strings.TrimSpace(deployment.Commit)

	return commit == "" || commit == "HEAD"
}

var e03LsRemoteCommitPattern = regexp.MustCompile(`\b([0-9a-fA-F]{40})\s*\t`)

// e03CommitSHAFromLsRemote reads the first result line of `git ls-remote`.
func e03CommitSHAFromLsRemote(output string) string {
	match := e03LsRemoteCommitPattern.FindStringSubmatch(output)
	if match == nil {
		return ""
	}

	return match[1]
}

// e03SaveGitSSHKnownHosts reads the known_hosts file of the helper and keeps the
// lines that SSH added on first use.
func (e *Engine) e03SaveGitSSHKnownHosts(ctx context.Context) error {
	output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e01GitKnownHostsFile(e.Deployment.UUID)))
	if err != nil {
		return nil
	}
	if e.Hooks.SaveGitSSHKnownHosts == nil {
		return nil
	}
	added := e01NewKnownHostsLines(output, nil)
	if len(added) == 0 {
		return nil
	}
	if err := e.Hooks.SaveGitSSHKnownHosts(ctx, added); err != nil {
		e.logWarning("Could not save the SSH host key: " + err.Error())
	}

	return nil
}

// e03GitImporter is the RepositoryImporter of a public or custom repository.
// Source apps and deploy keys need their credentials from the Git provider
// helpers and are a follow-up.
func (e *Engine) e03GitImporter() RepositoryImporter {
	return func(_ context.Context, baseDir string, commit string) ([]string, error) {
		if e.App.GitSource != "" {
			return nil, e01NewDeploymentError("a %s Git source is not ported yet", e.App.GitSource)
		}
		if e.App.PrivateKeyID != nil && *e.App.PrivateKeyID > 0 {
			return nil, e01NewDeploymentError("deploy-key repositories are not ported yet")
		}

		return []string{e01ExecuteInDocker(e.Deployment.UUID, e.e03GitCloneCommand(baseDir, commit))}, nil
	}
}

// e03GitCloneCommand is generateGitImportCommands() for `deploymentType() ===
// "other"` with a public URL: clone the branch, check out the commit, then
// update submodules and LFS objects.
func (e *Engine) e03GitCloneCommand(baseDir string, commit string) string {
	settings := e.App.Settings
	depthFlag := ""
	submoduleFlags := ""
	if settings.IsGitShallowCloneEnabled {
		depthFlag = " --depth=1"
		submoduleFlags = " --shallow-submodules"
	}
	if settings.IsGitSubmodulesEnabled {
		submoduleFlags = " --recurse-submodules" + submoduleFlags
	}
	if commit == "" {
		commit = "HEAD"
	}

	escapedBaseDir := e01EscapeShellValue(baseDir)
	escapedBranch := e01EscapeShellValue(e.App.GitBranch)
	command := e03GitLfsSkipSmudgePrefix(settings) +
		"git clone" + depthFlag + submoduleFlags + " -b " + escapedBranch + " -- " +
		e01EscapeShellValue(e.App.GitRepository) + " " + escapedBaseDir

	sshCommand := "GIT_SSH_COMMAND=\"" + e03GitSshCommand(e.Deployment.UUID, 0) + "\""
	if commit != "HEAD" {
		escapedCommit := e01EscapeShellValue(commit)
		if settings.IsGitShallowCloneEnabled {
			command += " && cd " + escapedBaseDir + " && echo 'Fetching the commit.' && " + sshCommand +
				" git fetch --depth=1 origin " + escapedCommit +
				" && git -c advice.detachedHead=false checkout " + escapedCommit + " >/dev/null 2>&1"
		} else {
			command += " && cd " + escapedBaseDir + " && " + sshCommand +
				" git -c advice.detachedHead=false checkout " + escapedCommit + " >/dev/null 2>&1"
		}
	}

	if settings.IsGitSubmodulesEnabled {
		command += " && cd " + escapedBaseDir + " && if [ -f .gitmodules ]; then" +
			" sed -i \"s#[A-Za-z0-9._-]*@\\(.*\\):#https://\\1/#g\" " + escapedBaseDir + "/.gitmodules || true &&" +
			" echo 'Updating submodules.' && git submodule sync && " + sshCommand +
			" git submodule update --init --recursive"
		if settings.IsGitShallowCloneEnabled {
			command += " --depth=1"
		}
		command += "; fi"
	}

	if settings.IsGitLfsEnabled {
		command += " && cd " + escapedBaseDir + " && if git lfs ls-files -n | grep -q .; then" +
			" echo 'Downloading Git LFS objects.' && " + sshCommand + " git lfs pull; fi"
	}

	return command
}

// e03GitLfsSkipSmudgePrefix is gitLfsSkipSmudgePrefix(): the helper installs the
// LFS filter system-wide, so a build without LFS objects skips the smudge step.
func e03GitLfsSkipSmudgePrefix(settings ApplicationSettings) string {
	if settings.IsGitLfsEnabled {
		return ""
	}

	return "export GIT_LFS_SKIP_SMUDGE=1 && "
}

// e03CleanupGit is cleanup_git(): the build does not need the history.
func (e *Engine) e03CleanupGit(ctx context.Context) error {
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "rm -fr "+e.basedir+"/.git")); err != nil {
		return fmt.Errorf("remove the Git history: %w", err)
	}

	return nil
}
