package githubrunner

import (
	"encoding/base64"
	"strconv"
	"strings"

	"app/models"
)

// SecretsDirectory holds the runner secrets on a server. It is root-only.
const SecretsDirectory = "/data/coolify/github-runners"

// Labels that find the runner containers of Coolify on a server.
const (
	Label          = "coolify.githubRunner"
	ExecutionLabel = "coolify.githubRunnerExecution"
)

// DefaultDindImage is config('constants.github_runner.dind_image'): the Docker
// sidecar of a runner that needs its own daemon.
const DefaultDindImage = "docker:29.8-dind"

// Group id of "docker" and the user of the runner image, which must own the
// work volume so the runner can write into it.
const (
	runnerDockerGID = 123
	runnerUID       = 1001
	pidsLimit       = 4096
	hookPath        = "/home/runner/coolify-job-started.sh"
)

// PullRequestEvents are the workflow run events that a runner refuses unless
// its config allows pull request jobs.
var PullRequestEvents = []string{
	"pull_request",
	"pull_request_target",
	"pull_request_review",
	"pull_request_review_comment",
}

// Container builds the remote shell commands of one ephemeral runner. Every
// command is a single line that is safe for the sudo parser of a non-root
// server. The host Docker socket is never mounted.
type Container struct {
	Execution *models.GithubRunnerExecution
	Config    *models.GithubRunnerConfig
	Server    *models.Server
}

// NameFor is the base name of the Docker resources of an execution.
func NameFor(executionUUID string) string {
	return "coolify-runner-" + executionUUID
}

// Name is the container name of the runner.
func (c *Container) Name() string {
	return NameFor(c.Execution.UUID)
}

// DindName is the container name of the Docker sidecar.
func (c *Container) DindName() string {
	return c.Name() + "-dind"
}

// UsesDind reports whether the runner gets its own Docker daemon.
func (c *Container) UsesDind() bool {
	return c.Config.DockerMode != models.RunnerDockerNone
}

// PrepareCommands creates the network and volumes, pulls the missing images,
// and starts the Docker sidecar.
func (c *Container) PrepareCommands() []string {
	name := c.Name()
	labels := c.labelFlags()
	commands := []string{
		"docker network create " + labels + " " + name,
		c.pullOrUseLocal(c.Config.RunnerImageOrDefault()),
	}

	if !c.UsesDind() {
		return commands
	}

	for _, volume := range []string{"sock", "work", "externals"} {
		commands = append(commands, "docker volume create "+labels+" "+name+"-"+volume)
	}
	commands = append(commands, c.pullIfMissing(DefaultDindImage))
	isolation := "--privileged"
	if c.Config.DockerMode == models.RunnerDockerSysbox {
		isolation = "--runtime=sysbox-runc"
	}
	commands = append(commands,
		"docker run -d "+isolation+
			" --name "+c.DindName()+" --network "+name+" "+labels+" "+c.limitFlags()+
			" "+c.sharedVolumeFlags()+" "+
			shellArg(DefaultDindImage)+
			" dockerd --host=unix:///var/run/docker.sock --group="+strconv.Itoa(runnerDockerGID),
	)

	return commands
}

// DockerReadyCommand prints the version of the sidecar Docker daemon once it
// accepts connections.
func (c *Container) DockerReadyCommand() string {
	return "docker exec " + c.DindName() + " docker version --format '{{.Server.Version}}'"
}

// StartCommands writes the JIT config to a root-only env file, starts the
// runner, and deletes the file. The secret never appears on a command line
// that another user of the host can read: it travels as a base64 argument of a
// shell that creates the file with umask 077.
func (c *Container) StartCommands(encodedJITConfig string) []string {
	name := c.Name()
	envFile := c.envFile()
	environment := base64.StdEncoding.EncodeToString([]byte("ACTIONS_RUNNER_INPUT_JITCONFIG=" + encodedJITConfig + "\n"))

	commands := []string{
		"mkdir -p " + SecretsDirectory,
		// umask 077 creates the file as 0600; rm drops a world-readable file
		// left by an interrupted start.
		"sh -c 'umask 077 && rm -f " + envFile + " && echo " + environment + " | base64 -d > " + envFile + "'",
	}

	runnerFlags := "--name " + name + " --network " + name + " " + c.labelFlags() + " " + c.limitFlags() + " --env-file " + envFile
	if !c.Config.AllowsPullRequests() {
		hookFile := hookFileFor(c.Execution.UUID)
		commands = append(commands, "echo "+base64.StdEncoding.EncodeToString([]byte(PullRequestHookScript()))+" | base64 -d | tee "+hookFile+" > /dev/null")
		commands = append(commands, "chmod 644 "+hookFile)
		runnerFlags += " -v " + hookFile + ":" + hookPath + ":ro -e ACTIONS_RUNNER_HOOK_JOB_STARTED=" + hookPath
	}
	if c.UsesDind() {
		commands = append(commands, "docker exec "+c.DindName()+" chown "+strconv.Itoa(runnerUID)+":"+strconv.Itoa(runnerDockerGID)+" /home/runner/_work")
		runnerFlags += " -e DOCKER_HOST=unix:///var/run/docker.sock -e RUNNER_WAIT_FOR_DOCKER_IN_SECONDS=120 " + c.sharedVolumeFlags()
	}
	commands = append(commands, "docker run -d "+runnerFlags+" "+shellArg(c.Config.RunnerImageOrDefault())+" /home/runner/run.sh")
	commands = append(commands, "rm -f "+envFile)

	return commands
}

// CleanupCommands removes every Docker resource and the secret file of a
// runner. Missing resources are ignored.
func CleanupCommands(executionUUID string) []string {
	name := NameFor(executionUUID)

	return []string{
		"docker rm -f -v " + name + " " + name + "-dind > /dev/null 2>&1 || true",
		"docker volume rm " + name + "-sock " + name + "-work " + name + "-externals > /dev/null 2>&1 || true",
		"docker network rm " + name + " > /dev/null 2>&1 || true",
		"rm -f " + SecretsDirectory + "/" + executionUUID + ".env " + hookFileFor(executionUUID),
	}
}

// PullRequestHookScript is the job-started hook that fails pull request jobs
// before any step runs. GitHub gives a runner any queued job with matching
// labels, so the check must run in the runner. An unknown event fails closed.
func PullRequestHookScript() string {
	return "#!/bin/bash\n" +
		"case \"${GITHUB_EVENT_NAME:-}\" in\n" +
		"  " + strings.Join(PullRequestEvents, "|") + "|\"\")\n" +
		"    echo \"::error::This Coolify runner does not run pull request jobs. Allow pull request jobs in the GitHub runner settings of the server to run them.\"\n" +
		"    exit 1\n" +
		"    ;;\n" +
		"esac\n" +
		"exit 0\n"
}

// ListCommand lists the runner containers as "<execution uuid> <container name>
// <state>" lines.
func ListCommand() string {
	return "docker ps -a --filter label=" + Label + "=true --format '{{.Label \"" + ExecutionLabel + "\"}} {{.Names}} {{.State}}'"
}

func hookFileFor(executionUUID string) string {
	return SecretsDirectory + "/" + executionUUID + "-job-started.sh"
}

func (c *Container) envFile() string {
	return SecretsDirectory + "/" + c.Execution.UUID + ".env"
}

func (c *Container) labelFlags() string {
	return "--label " + Label + "=true --label " + ExecutionLabel + "=" + c.Execution.UUID
}

func (c *Container) limitFlags() string {
	flags := []string{"--pids-limit " + strconv.Itoa(pidsLimit)}
	if c.Config.CPULimit != nil && *c.Config.CPULimit != "" {
		flags = append(flags, "--cpus "+shellArg(*c.Config.CPULimit))
	}
	if c.Config.MemoryLimit != nil && *c.Config.MemoryLimit != "" {
		memory := shellArg(*c.Config.MemoryLimit)
		flags = append(flags, "--memory "+memory+" --memory-swap "+memory)
	}

	return strings.Join(flags, " ")
}

func (c *Container) sharedVolumeFlags() string {
	name := c.Name()

	return "-v " + name + "-sock:/var/run -v " + name + "-work:/home/runner/_work -v " + name + "-externals:/home/runner/externals"
}

// pullOrUseLocal pulls the newest version of a moving tag such as "latest", and
// keeps the local image when the registry cannot be reached. On a non-root
// server it reads the Docker config of the SSH user, which sudo would replace
// with /root.
func (c *Container) pullOrUseLocal(image string) string {
	image = shellArg(image)

	return c.dockerConfigPrefix() + "docker pull " + image + " || docker image inspect " + image + " > /dev/null"
}

func (c *Container) pullIfMissing(image string) string {
	image = shellArg(image)

	return "docker image inspect " + image + " > /dev/null 2>&1 || docker pull " + image
}

// dockerConfigPrefix is serverDockerConfigPrefix() of the PHP helper. It has no
// && or pipe, because with them the sudo parser would wrap the line in
// `sudo bash -c`, where $HOME is /root.
func (c *Container) dockerConfigPrefix() string {
	if c.Server == nil || !c.Server.IsNonRoot() {
		return ""
	}

	return "DOCKER_CONTEXT=default DOCKER_CONFIG=\"$(find \"$HOME/.docker/config.json\" -maxdepth 0 -exec dirname {} \\; 2>/dev/null)\" "
}

// shellArg quotes one argument the way escapeshellarg does.
func shellArg(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
