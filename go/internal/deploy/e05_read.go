package deploy

import (
	"context"
	"crypto/rand"
	"strings"
)

// E-05: Coolify reads the Docker Compose file from the repository on the server
// itself, not in the helper container, so the file is trusted before a command
// uses it. The clone has no working tree, and the file is read from the Git
// objects.

// e05MaxComposeSize is MAX_DOCKER_COMPOSE_SIZE_BYTES.
const e05MaxComposeSize = 5242880

// e05LoadComposeFile is loadComposeFileForDeployment(): read the Compose file
// from the repository and keep its content for the parser.
func (e *Engine) e05LoadComposeFile(ctx context.Context) error {
	if !strings.HasPrefix(e.App.GitRepository, "https://") && !strings.HasPrefix(e.App.GitRepository, "http://") {
		return e01NewDeploymentError("reading the Docker Compose file from a private or SSH repository is not ported yet (E-05)")
	}

	temporary := e05RandomID()
	if _, err := e.run(ctx, e.e05LsRemoteCommand()); err != nil {
		return e01NewDeploymentError("Failed to read Git source. Please verify repository access and try again.")
	}

	output, readErr := e.run(ctx, e.e05ComposeFileReadCommands(temporary)...)
	_, _ = e.runOne(ctx, "rm -rf /tmp/"+temporary)

	if readErr != nil {
		return e01NewDeploymentError("Failed to read the Docker Compose file from the repository. %s", strings.TrimSpace(readErr.Error()))
	}

	content := strings.TrimSpace(output)
	if content == "__COOLIFY_COMPOSE_TOO_LARGE__" || len(content) > e05MaxComposeSize {
		return e01NewDeploymentError("Docker Compose file exceeds the 5 MiB size limit.")
	}
	e.e05State().raw = content

	return nil
}

// e05LsRemoteCommand is gitLsRemoteCommand() for a repository that needs no
// credential.
func (e *Engine) e05LsRemoteCommand() string {
	return "git ls-remote -- " + e01EscapeShellValue(e.App.GitRepository)
}

// e05ComposeFileReadCommands is composeFileReadCommands().
func (e *Engine) e05ComposeFileReadCommands(temporary string) []string {
	checkout := "/tmp/" + temporary + "/checkout"
	composeFile := strings.TrimLeft(strings.TrimRight(e.App.BaseDirectory, "/")+e.e05State().location, "/")
	clone := e.e05ServerCheckoutCommand(checkout)
	submodule := e.e05ComposeSubmoduleCommand(composeFile, checkout)
	enter := ""
	if submodule != "" {
		enter = e05EnterSubmoduleScript()
	}
	readComposeFile := strings.Join([]string{
		"file=" + e01EscapeShellValue(composeFile) + ";",
		enter,
		`git ls-tree HEAD -- "$file" | {`,
		"read -r mode type object path;",
		`case "$mode" in`,
		"100644|100755) ;;",
		`120000) echo 'The Docker Compose file is a symbolic link.' >&2; exit 1 ;;`,
		`*) echo 'No such file' >&2; exit 1 ;;`,
		"esac;",
		`if [ "$(git cat-file -s "$object")" -gt 5242880 ]; then echo '__COOLIFY_COMPOSE_TOO_LARGE__';`,
		`else git cat-file blob "$object"; fi;`,
		"}",
	}, " ")
	cloneScript := "cd /tmp/" + temporary + " || exit 1; " + clone
	if submodule != "" {
		cloneScript += " && " + submodule
	}

	return []string{
		"mkdir -m 700 /tmp/" + temporary,
		"sh -c " + e01EscapeShellValue(cloneScript),
		"sh -c " + e01EscapeShellValue("cd "+checkout+" || exit 1; "+readComposeFile),
	}
}

// e05ServerCheckoutCommand is serverCheckout(): clone the repository without a
// working tree into the checkout of the Compose file read.
func (e *Engine) e05ServerCheckoutCommand(checkout string) string {
	return "exec >&2 && " + e.e05GitCloneCommand(checkout, true)
}

// e05GitCloneCommand is the clone of generateGitImportCommands() for a
// repository that needs no credential: the branch, no checkout, and no
// submodules or LFS objects for a read that only reads one file.
func (e *Engine) e05GitCloneCommand(baseDir string, onlyCheckout bool) string {
	settings := e.App.Settings
	prefix := ""
	if !settings.IsGitLfs || onlyCheckout {
		prefix = "export GIT_LFS_SKIP_SMUDGE=1 && "
	}
	depth := ""
	if settings.IsGitShallowClone {
		depth = " --depth=1"
	}
	submodules := ""
	if settings.IsGitSubmodules {
		submodules = " --recurse-submodules"
		if settings.IsGitShallowClone {
			submodules += " --shallow-submodules"
		}
	}
	command := prefix + "git clone" + depth + submodules
	if onlyCheckout {
		command += " --no-checkout"
	}
	command += " -b " + e01EscapeShellValue(e.App.GitBranch) + " -- " +
		e01EscapeShellValue(e.App.GitRepository) + " " + e01EscapeShellValue(baseDir)
	if onlyCheckout {
		// serverCheckout turns the clone into a quiet one, so the caller reads
		// the Compose file from stdout.
		command = strings.Replace(command, " clone ", " clone --quiet ", 1)
	}

	return command
}

// e05ComposeSubmoduleCommand is composeFileSubmoduleCommand(): fill the index
// without a working tree and clone only the submodule that holds the Compose
// file.
func (e *Engine) e05ComposeSubmoduleCommand(composeFile string, checkout string) string {
	if !e.App.Settings.IsGitSubmodules {
		return ""
	}
	depth := ""
	if e.App.Settings.IsGitShallowClone {
		depth = " --depth=1"
	}

	return "cd " + e01EscapeShellValue(checkout) + " && git read-tree HEAD && " +
		"git ls-files -s | while read -r mode object stage path; do " +
		`if [ "$mode" = 160000 ]; then case ` + e01EscapeShellValue(composeFile) + ` in "$path"/*) ` +
		`git submodule update --init --recursive` + depth + ` -- "$path" >/dev/null || exit 1 ;; esac; fi; done`
}

// e05EnterSubmoduleScript is ComposeIncludeFlattener::enterSubmoduleScript().
func e05EnterSubmoduleScript() string {
	return strings.Join([]string{
		`while sub=$(git ls-tree -r HEAD | while read -r mode type object path; do`,
		`if [ "$mode" = 160000 ]; then case "$file" in "$path"/*) echo "$path"; break ;; esac; fi; done) && [ -n "$sub" ];`,
		`do { cd "$sub" && [ -e .git ]; } || { echo "The Git submodule $sub is not checked out." >&2; exit 1; }; file="${file#"$sub"/}"; done;`,
	}, " ")
}

// e05DockerImporter is the importer of the deployment checkout in the helper
// container: the same clone as the other Git build packs.
func (e *Engine) e05DockerImporter() RepositoryImporter {
	return func(_ context.Context, baseDir string, commit string) ([]string, error) {
		command := e.e02GitImportCommand(baseDir, commit)

		return []string{e01ExecuteInDocker(e.Deployment.UUID, command)}, nil
	}
}

// e05RandomID is new_public_id(): the name of the temporary checkout.
func e05RandomID() string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const length = 24
	buffer := make([]byte, length)
	if _, err := rand.Read(buffer); err != nil {
		return "coolifycomposeread0000"
	}
	id := make([]byte, length)
	for index, value := range buffer {
		id[index] = alphabet[int(value)%len(alphabet)]
	}

	return string(id)
}
