package deploy

import (
	"context"
	"fmt"
	"strings"
)

// RepositoryImporter returns the git command lines that import the repository
// at commit into baseDir. The lines come from the Git provider helpers (P-13),
// because they depend on the source type and on the credentials of the
// application.
type RepositoryImporter func(ctx context.Context, baseDir string, commit string) ([]string, error)

// CloneRepository is clone_repository(): import the repository into the
// helper, keep the host keys that SSH accepted, create the workdir, and record
// the commit message. Git build packs call it before they build.
func (e *Engine) CloneRepository(ctx context.Context, importRepository RepositoryImporter, saveKnownHosts func([]string) error) error {
	if importRepository == nil {
		return e01NewDeploymentError("no Git importer for the repository of %s", e.App.UUID)
	}

	e.log("\n----------------------------------------")
	e.log(fmt.Sprintf("Importing %s:%s (commit sha %s) to %s.", e.App.GitRepository, e.App.GitBranch, e.Deployment.Commit, e.basedir))

	commands, err := importRepository(ctx, e.basedir, e.Deployment.Commit)
	if err != nil {
		return fmt.Errorf("generate the Git import commands: %w", err)
	}
	for _, command := range commands {
		if _, err := e.runOne(ctx, command); err != nil {
			return fmt.Errorf("import the repository: %w", err)
		}
	}

	if saveKnownHosts != nil {
		output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e01GitKnownHostsFile(e.Deployment.UUID)))
		if err == nil {
			added := e01NewKnownHostsLines(output, nil)
			if len(added) > 0 {
				if err := saveKnownHosts(added); err != nil {
					e.logWarning("Could not save the SSH host key: " + err.Error())
				}
			}
		}
	}

	if err := e.createWorkdir(ctx); err != nil {
		return err
	}

	message, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cd "+e.basedir+" && git log -1 "+e01EscapeShellValue(e.Deployment.Commit)+" --pretty=%B"))
	if err == nil && strings.TrimSpace(message) != "" && e.Hooks.SaveCommitMessage != nil {
		if err := e.Hooks.SaveCommitMessage(ctx, strings.TrimSpace(message)); err != nil {
			e.logWarning("Could not save the commit message: " + err.Error())
		}
	}

	return nil
}
