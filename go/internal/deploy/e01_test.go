package deploy

import (
	"context"
	"strings"
	"testing"
	"time"
)

type e01FakeTransport struct {
	commands []string
	inputs   []string
	replies  map[string]string
	err      error
}

func (t *e01FakeTransport) Run(_ context.Context, lines []string) (string, error) {
	command := strings.Join(lines, "\n")
	t.commands = append(t.commands, command)
	if t.err != nil {
		return "", t.err
	}
	for match, stdout := range t.replies {
		if strings.Contains(command, match) {
			return stdout, nil
		}
	}

	return "", nil
}

func (t *e01FakeTransport) RunCommand(_ context.Context, command string) (string, error) {
	return t.Run(context.Background(), []string{command})
}

func (t *e01FakeTransport) WriteFile(_ context.Context, path, content string) error {
	t.commands = append(t.commands, "tee "+path+" > /dev/null")
	t.inputs = append(t.inputs, content)

	return t.err
}

func (t *e01FakeTransport) WriteHelperFile(_ context.Context, container, path, content string) error {
	t.commands = append(t.commands, "docker exec -i "+container+" tee "+path+" > /dev/null")
	t.inputs = append(t.inputs, content)

	return t.err
}

func e01TestEngine(status Status, transport Transport) (*Engine, *MemoryQueue) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	queue := NewMemoryQueue(status)
	application := Application{
		UUID:                    "goldenimage0000000000001",
		Name:                    "golden-image",
		BuildPack:               "dockerimage",
		DockerRegistryImageName: "nginx",
		DockerRegistryImageTag:  "alpine",
		PortsExposes:            "80",
		Environment:             Environment{Name: "production", ProjectName: "Golden Project"},
		Settings:                DefaultApplicationSettings(),
	}
	server := Server{
		UUID:       "goldenserver000000000001",
		Name:       "golden-server",
		IP:         "10.0.0.1",
		User:       "root",
		Functional: true,
		Proxy:      "TRAEFIK",
	}
	deployment := Deployment{UUID: "goldendeploy000000000001", Commit: "HEAD", UpdatedAt: now}

	return NewEngine(application, server, Destination{Network: "coolify"}, deployment,
		Versions{Coolify: "4.0.0-golden", Helper: "1.0.0-golden"}, now, queue, transport, Hooks{}), queue
}

func TestCancelledDeploymentStopsBeforeItStartsTheHelper(t *testing.T) {
	transport := &e01FakeTransport{}
	engine, queue := e01TestEngine(StatusCancelled, transport)

	if err := engine.Run(context.Background()); err != nil {
		t.Fatalf("a cancelled deployment returns no error: %v", err)
	}
	if len(transport.commands) != 0 {
		t.Fatalf("a cancelled deployment sends no command, got %v", transport.commands)
	}
	if queue.Status() != StatusCancelled {
		t.Fatalf("status is %q, want cancelled", queue.Status())
	}
	if queue.LastVisibleOutput() != "Deployment was cancelled before starting." {
		t.Fatalf("last log line is %q", queue.LastVisibleOutput())
	}
}

func TestUnsupportedBuildPackFailsTheDeployment(t *testing.T) {
	transport := &e01FakeTransport{}
	engine, queue := e01TestEngine(StatusQueued, transport)
	engine.App.BuildPack = "dockercompose"

	err := engine.Run(context.Background())
	if err == nil {
		t.Fatal("an unsupported build pack returns an error")
	}
	if queue.Status() != StatusFailed {
		t.Fatalf("status is %q, want failed", queue.Status())
	}
	if !strings.Contains(err.Error(), "dockercompose") {
		t.Fatalf("error names the build pack: %v", err)
	}
}

func TestDockerImageDeploymentFinishes(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"docker version --format": "27.0.1",
		"docker buildx version":   "available",
		"echo $HOME":              "/root",
	}}
	engine, queue := e01TestEngine(StatusQueued, transport)

	if err := engine.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if queue.Status() != StatusFinished {
		t.Fatalf("status is %q, want finished", queue.Status())
	}
	if queue.FinishedAt == nil {
		t.Fatal("a finished deployment has an end time")
	}
	compose, ok := transport.lastInput()
	if !ok || !strings.Contains(compose, "nginx:alpine") {
		t.Fatalf("the Compose file was not written: %q", compose)
	}
}

func (t *e01FakeTransport) lastInput() (string, bool) {
	if len(t.inputs) == 0 {
		return "", false
	}

	return t.inputs[len(t.inputs)-1], true
}

func TestCancelSupersededStopsTheHelperAndQueuesTheNextDeployment(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{"docker ps -a --filter name=goldendeploy000000000001": "goldendeploy000000000001\n"}}
	queue := NewMemoryQueue(StatusInProgress)
	next := false

	err := CancelSuperseded(context.Background(), transport, queue,
		[]Server{{Name: "golden-server"}},
		CancelledDeployment{UUID: "goldendeploy000000000001"},
		func(context.Context) error { next = true; return nil },
	)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if !next {
		t.Fatal("the next queued deployment is started")
	}
	if !containsCommand(transport.commands, "docker rm -f goldendeploy000000000001") {
		t.Fatalf("the helper container is removed, got %v", transport.commands)
	}
	if queue.LastVisibleOutput() != "Deployment container stopped." {
		t.Fatalf("last log line is %q", queue.LastVisibleOutput())
	}
}

func containsCommand(commands []string, wanted string) bool {
	for _, command := range commands {
		if command == wanted {
			return true
		}
	}

	return false
}

func TestNewKnownHostsLinesKeepsOnlyNewHosts(t *testing.T) {
	output := strings.Join([]string{
		e01GitPinnedHostKeys[0],
		"example.com ssh-ed25519 AAAA",
		"example.com ssh-ed25519 AAAA",
		"other.example ssh-rsa BBBB",
		"",
	}, "\n")

	added := e01NewKnownHostsLines(output, []string{"other.example ssh-rsa BBBB"})
	if len(added) != 1 || added[0] != "example.com ssh-ed25519 AAAA" {
		t.Fatalf("added %v, want only the new host key line", added)
	}
}

func TestCloneRepositoryImportsAndRecordsTheCommitMessage(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"cat /root/.ssh/coolify_git_goldendeploy000000000001.known_hosts": "example.com ssh-ed25519 AAAA\n",
		"git log -1": "fix: the deployment imports the repository",
	}}
	engine, _ := e01TestEngine(StatusQueued, transport)
	var saved []string
	message := ""
	engine.Hooks.SaveCommitMessage = func(_ context.Context, value string) error {
		message = value

		return nil
	}

	err := engine.CloneRepository(context.Background(), func(context.Context, string, string) ([]string, error) {
		return []string{"git init", "git fetch --tags origin"}, nil
	}, func(lines []string) error {
		saved = lines

		return nil
	})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if !containsCommand(transport.commands, "git fetch --tags origin") {
		t.Fatalf("the import commands ran, got %v", transport.commands)
	}
	if len(saved) != 1 || saved[0] != "example.com ssh-ed25519 AAAA" {
		t.Fatalf("saved host keys %v", saved)
	}
	if message != "fix: the deployment imports the repository" {
		t.Fatalf("commit message %q", message)
	}
}
