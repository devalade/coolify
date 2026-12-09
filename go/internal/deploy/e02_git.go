package deploy

import (
	"strconv"
	"strings"
)

// E-02: the Git import of the Dockerfile build pack. A public HTTPS repository
// needs no credential options, so the clone is one command. Private sources,
// deploy keys and pull request refs belong to the source helpers (P-13) and are
// not part of this build pack yet.

// e02GitPort is the SSH port of the repository URL. A custom Git port is not
// part of the core model yet, so the default applies.
const e02GitPort = 22

// e02GitSshCommand is gitSshCommand(): the SSH command that git uses inside the
// helper. Run e01GitSshSetupCommand() with the same UUID first. A port of zero
// keeps the port of the repository URL.
func e02GitSshCommand(deploymentUUID string, port int) string {
	command := "ssh -F " + e01GitSshConfigFile(deploymentUUID) +
		" -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4"
	if port > 0 {
		value := strconv.Itoa(port)
		command += " -p " + value + " -o Port=" + value
	}

	return command + " -o LogLevel=ERROR"
}

// e02LsRemoteCommand is gitLsRemoteCommand(): the head of the branch, read
// before the clone so the deployment pins the commit it builds.
func (e *Engine) e02LsRemoteCommand() string {
	ref := "refs/heads/" + e.App.GitBranch

	return `GIT_SSH_COMMAND="` + e02GitSshCommand(e.Deployment.UUID, e02GitPort) + `" git ls-remote -- ` +
		e01EscapeShellValue(e.App.GitRepository) + " " + e01EscapeShellValue(ref)
}

// e02GitImportCommand is generateGitImportCommands() for a public HTTPS
// repository: clone the branch, check out the commit, then update the
// submodules and the LFS objects.
func (e *Engine) e02GitImportCommand(baseDir string, commit string) string {
	settings := e.App.Settings
	command := ""
	if !settings.IsGitLfs {
		command = "export GIT_LFS_SKIP_SMUDGE=1 && "
	}

	depth := ""
	submodules := ""
	if settings.IsGitShallowClone {
		depth = " --depth=1"
	}
	if settings.IsGitSubmodules {
		submodules = " --recurse-submodules"
		if settings.IsGitShallowClone {
			submodules += " --shallow-submodules"
		}
	}

	escapedBaseDir := e01EscapeShellValue(baseDir)
	command += "git clone" + depth + submodules + " -b " + e01EscapeShellValue(e.App.GitBranch) + " -- " +
		e01EscapeShellValue(e.App.GitRepository) + " " + escapedBaseDir

	sshCommand := `GIT_SSH_COMMAND="` + e02GitSshCommand(e.Deployment.UUID, 0) + `"`
	commitToUse := commit
	if commitToUse == "" {
		commitToUse = "HEAD"
	}
	if commitToUse != "HEAD" {
		escapedCommit := e01EscapeShellValue(commitToUse)
		checkout := "git -c advice.detachedHead=false checkout " + escapedCommit + " >/dev/null 2>&1"
		if settings.IsGitShallowClone {
			command += " && cd " + escapedBaseDir + " && echo 'Fetching the commit.' && " + sshCommand +
				" git fetch --depth=1 origin " + escapedCommit + " && " + checkout
		} else {
			command += " && cd " + escapedBaseDir + " && " + sshCommand + " " + checkout
		}
	}

	if settings.IsGitSubmodules {
		submoduleDepth := ""
		if settings.IsGitShallowClone {
			submoduleDepth = "--depth=1"
		}
		command += " && cd " + escapedBaseDir + " && if [ -f .gitmodules ]; then" +
			` sed -i "s#[A-Za-z0-9._-]*@\(.*\):#https://\1/#g" ` + escapedBaseDir + "/" + ".gitmodules || true &&" +
			" echo 'Updating submodules.' && git submodule sync && " + sshCommand +
			" git submodule update --init --recursive " + submoduleDepth + "; fi"
	}

	if settings.IsGitLfs {
		command += " && cd " + escapedBaseDir + " && if git lfs ls-files -n | grep -q .; then" +
			" echo 'Downloading Git LFS objects.' && " + sshCommand + " git lfs pull; fi"
	}

	return command
}

// e02BranchHeadSHA reads the commit of the branch from the output of ls-remote,
// which can carry warning lines, even on the same line before the result.
func e02BranchHeadSHA(output string) string {
	for _, line := range strings.Split(output, "\n") {
		head, _, found := strings.Cut(line, "\t")
		if !found {
			continue
		}
		fields := strings.Fields(head)
		if len(fields) == 0 {
			continue
		}
		if candidate := fields[len(fields)-1]; e02IsCommitSHA(candidate) {
			return candidate
		}
	}

	return ""
}

func e02IsCommitSHA(value string) bool {
	if len(value) != 40 {
		return false
	}
	for _, char := range value {
		isDigit := char >= '0' && char <= '9'
		isLower := char >= 'a' && char <= 'f'
		isUpper := char >= 'A' && char <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}

	return true
}
