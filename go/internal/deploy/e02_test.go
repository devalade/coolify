package deploy

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

// e02TestEngine is the docker image engine with the columns that the Dockerfile
// build pack reads.
func e02TestEngine(transport Transport) *Engine {
	engine, _ := e01TestEngine(StatusQueued, transport)
	engine.App.BuildPack = "dockerfile"
	engine.App.GitRepository = "https://github.com/example/repo"
	engine.App.GitBranch = "main"
	engine.App.PortsExposes = "3000"
	engine.App.DockerfileLocation = "/Dockerfile"
	engine.App.ComposeParsingVersion = 5
	engine.App.FQDN = "https://dockerfile.example.com"
	engine.App.HealthCheckEnabled = true
	engine.App.HealthCheckPath = "/health"

	return engine
}

func TestE02HealthcheckCommandUsesTheHTTPDefaults(t *testing.T) {
	engine := e02TestEngine(&e01FakeTransport{})

	command := engine.e02HealthcheckCommand()
	want := "curl -s -X 'GET' -f 'http://localhost:3000/health' > /dev/null || wget -q -O- 'http://localhost:3000/health' > /dev/null || exit 1"
	if command != want {
		t.Fatalf("command is %q, want %q", command, want)
	}

	block := engine.e02Healthcheck()
	if block == nil || len(block) != 5 {
		t.Fatalf("healthcheck block is %v", block)
	}
	if block[1].Key != "interval" || block[1].Value != "5s" {
		t.Fatalf("interval entry is %v", block[1])
	}
}

func TestE02HealthcheckCommandKeepsAnExpectedErrorCode(t *testing.T) {
	engine := e02TestEngine(&e01FakeTransport{})
	engine.App.HealthCheckReturnCode = 401

	command := engine.e02HealthcheckCommand()
	if !strings.Contains(command, "grep -qxE '[23][0-9][0-9]|401'") {
		t.Fatalf("command does not accept 401: %q", command)
	}
	if !strings.Contains(command, "HTTP/[0-9.]+ (2[0-9][0-9]|401)") {
		t.Fatalf("wget check does not accept 401: %q", command)
	}
}

func TestE02NoHealthcheckWithoutAPort(t *testing.T) {
	engine := e02TestEngine(&e01FakeTransport{})
	engine.App.PortsExposes = ""

	if block := engine.e02Healthcheck(); block != nil {
		t.Fatalf("healthcheck block is %v, want none", block)
	}
}

func TestE02BuildArgsCarryTheKeysAndTheSecretsHash(t *testing.T) {
	engine := e02TestEngine(&e01FakeTransport{})
	engine.e02SetCoolifyVariables()

	args := engine.e02BuildArgs()
	want := []string{
		"--build-arg 'COOLIFY_URL'",
		"--build-arg 'COOLIFY_FQDN'",
		"--build-arg 'COOLIFY_BRANCH'",
		"--build-arg 'COOLIFY_RESOURCE_UUID'",
	}
	if len(args) != len(want)+1 {
		t.Fatalf("build args are %v", args)
	}
	for index, value := range want {
		if args[index] != value {
			t.Fatalf("build arg %d is %q, want %q", index, args[index], value)
		}
	}
	hash := strings.TrimSuffix(strings.TrimPrefix(args[len(args)-1], "--build-arg 'COOLIFY_BUILD_SECRETS_HASH="), "'")
	if len(hash) != 64 {
		t.Fatalf("secrets hash is %q, want 64 hex characters", hash)
	}
	if again := engine.e02BuildArgs(); again[len(again)-1] != args[len(args)-1] {
		t.Fatalf("the secrets hash is not deterministic: %q then %q", args[len(args)-1], again[len(again)-1])
	}

	engine.App.GitBranch = "other"
	engine.e02SetCoolifyVariables()
	if changed := engine.e02BuildArgs(); changed[len(changed)-1] == args[len(args)-1] {
		t.Fatal("a changed build value keeps the same secrets hash")
	}
}

func TestE02DockerfileArgsGoAfterEveryFrom(t *testing.T) {
	engine := e02TestEngine(&e01FakeTransport{})
	engine.e02SetCoolifyVariables()
	dockerfile := strings.Join([]string{
		"# syntax=docker/dockerfile:1",
		"FROM node:22 AS build",
		"RUN cat <<EOF",
		"from app import x",
		"EOF",
		"FROM node:22-alpine",
		"WORKDIR /app",
	}, "\n")

	lines := e02SplitDockerfile(dockerfile)
	fromLines := e02FromInstructionLines(lines)
	if len(fromLines) != 2 || fromLines[0] != 1 || fromLines[1] != 5 {
		t.Fatalf("FROM lines are %v, want [1 5]", fromLines)
	}

	args := engine.e02DockerfileArgs()
	for position := len(fromLines) - 1; position >= 0; position-- {
		for index := len(args) - 1; index >= 0; index-- {
			lines = e02InsertLine(lines, fromLines[position]+1, args[index])
		}
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "FROM node:22 AS build\nARG COOLIFY_URL=") {
		t.Fatalf("the first FROM has no ARG: %s", joined)
	}
	if !strings.Contains(joined, "FROM node:22-alpine\nARG COOLIFY_URL=") {
		t.Fatalf("the second FROM has no ARG: %s", joined)
	}
	if !strings.Contains(joined, "from app import x") {
		t.Fatalf("the heredoc body was changed: %s", joined)
	}
}

func TestE02BranchHeadSHAReadsTheResultLine(t *testing.T) {
	output := "warning: redirecting to https://github.com/example/repo.git/\n" +
		"0123456789abcdef0123456789abcdef01234567\trefs/heads/main\n"
	if sha := e02BranchHeadSHA(output); sha != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("sha is %q", sha)
	}
	if sha := e02BranchHeadSHA("0123456789abcdef0123456789abcdef01234567 refs/heads/main\n"); sha != "" {
		t.Fatalf("a line without a tab before the sha gave %q", sha)
	}
}

func TestE02DockerfileDeploymentWritesTheBuildScript(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"docker version --format": "27.0.1",
		"docker buildx version":   "available",
		"echo $HOME":              "/root",
		"git ls-remote":           "0123456789abcdef0123456789abcdef01234567\trefs/heads/main\n",
		"cat /artifacts/goldendeploy000000000001/Dockerfile": "FROM node:22-alpine\nCMD [\"node\", \"server.js\"]",
	}}
	engine := e02TestEngine(transport)
	engine.Sleep = func(context.Context, int) error { return nil }

	if err := engine.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if engine.Deployment.Commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("commit is %q, want the head of the branch", engine.Deployment.Commit)
	}

	script := ""
	for _, command := range transport.commands {
		if !strings.Contains(command, "tee /artifacts/build.sh") {
			continue
		}
		unescaped := strings.ReplaceAll(command, `'\''`, `'`)
		start := strings.Index(unescaped, "echo '")
		end := strings.Index(unescaped, "' | base64")
		if start < 0 || end < 0 {
			t.Fatalf("the build script write has no base64 payload: %q", command)
		}
		decoded, err := base64.StdEncoding.DecodeString(unescaped[start+len("echo '") : end])
		if err != nil {
			t.Fatalf("decode the build script: %v", err)
		}
		script = string(decoded)
	}
	if !strings.Contains(script, "DOCKER_BUILDKIT=1 docker build") {
		t.Fatalf("the build script is %q", script)
	}
	if !strings.Contains(script, "source /artifacts/build-time.env") {
		t.Fatalf("the build script does not source the build-time environment: %q", script)
	}
	if !strings.Contains(script, "-t "+engine.productionImageName) {
		t.Fatalf("the build script does not tag the image with the commit: %q", script)
	}
}

func TestE02BuildTimeValuesKeepDollarsThatStartNoVariable(t *testing.T) {
	if got := e02EscapeBashEnvValue("a'b"); got != `'a'\''b'` {
		t.Fatalf("single-quoted value is %q", got)
	}
	if got := e02EscapeBashDoubleQuoted("$HOME and $1 and $&"); got != `"$HOME and $1 and \$&"` {
		t.Fatalf("double-quoted value is %q", got)
	}
}
