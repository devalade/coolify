package scheduledjobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// j02FakeTransport answers the commands of the run engine and records them.
type j02FakeTransport struct {
	// output is the answer of the docker ps batch.
	output string
	// execOutput is the answer of the docker exec batch.
	execOutput string
	// execErr makes the docker exec batch fail.
	execErr error
	// commands are the scripts that the engine sent, in order.
	commands []string
	// options are the options of each call.
	options []ExecOptions
}

func (f *j02FakeTransport) Run(_ context.Context, lines []string, options ExecOptions) (string, error) {
	script := strings.Join(lines, "\n")
	f.commands = append(f.commands, script)
	f.options = append(f.options, options)
	if strings.Contains(script, "docker ps") {
		return f.output, nil
	}

	return f.execOutput, f.execErr
}

func j02TestSpec(buildPack string, container string) Spec {
	return Spec{
		Server: Server{User: "root"},
		Resource: Resource{
			Kind:      ResourceApplication,
			UUID:      "goldenapp0000000000001",
			BuildPack: buildPack,
		},
		Task: Task{
			Command:   "'php' 'artisan' 'cache:clear'",
			Container: container,
			Timeout:   300 * time.Second,
		},
	}
}

// TestJ02RunUsesOneContainer proves the single-container path and the bounded
// wrapper, including the disable-multiplexing flag of the PHP job.
func TestJ02RunUsesOneContainer(t *testing.T) {
	transport := &j02FakeTransport{
		output:     `{"ID":"abc","Names":"/goldenapp-abc","State":"running","Status":"Up 2 hours","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
		execOutput: "cache cleared\n",
	}

	result, err := Run(context.Background(), transport, j02TestSpec("nixpacks", ""))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Skipped || result.Output != "cache cleared\n" {
		t.Fatalf("result = %+v", result)
	}
	if len(transport.commands) != 2 {
		t.Fatalf("ran %d commands, want 2: %v", len(transport.commands), transport.commands)
	}
	if !strings.Contains(transport.commands[0], "docker ps -a") || !strings.Contains(transport.commands[0], "coolify.applicationUuid=goldenapp0000000000001") {
		t.Fatalf("container list = %q", transport.commands[0])
	}
	exec := transport.commands[1]
	if !strings.Contains(exec, "docker exec 'goldenapp-abc' 'php' 'artisan' 'cache:clear'") {
		t.Fatalf("exec = %q", exec)
	}
	if !strings.Contains(exec, "output_file=$(mktemp)") || !strings.Contains(exec, "[... Output truncated at 5MB limit ...]") {
		t.Fatalf("the output wrapper is missing: %q", exec)
	}
	if !transport.options[1].NoSudo || !transport.options[1].DisableMultiplexing || transport.options[1].Timeout != 300*time.Second {
		t.Fatalf("exec options = %+v", transport.options[1])
	}
}

// TestJ02RunSelectsTheServingContainer proves the rolling-update path: two
// running containers of a non-compose build pack, newest ready one wins.
func TestJ02RunSelectsTheServingContainer(t *testing.T) {
	transport := &j02FakeTransport{
		output: strings.Join([]string{
			`{"ID":"old","Names":"/goldenapp-old","State":"running","Status":"Up 5 minutes","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
			`{"ID":"new","Names":"/goldenapp-new","State":"running","Status":"Up 1 second","CreatedAt":"2026-01-02 00:00:00 +0000 UTC"}`,
		}, "\n"),
	}

	if _, err := Run(context.Background(), transport, j02TestSpec("nixpacks", "")); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(transport.commands[1], "docker exec 'goldenapp-new'") {
		t.Fatalf("the newer container did not serve the task: %q", transport.commands[1])
	}
}

// TestJ02RunNeedsANameForSeveralComposeContainers proves that a compose stack
// with two running containers fails until the task names one.
func TestJ02RunNeedsANameForSeveralComposeContainers(t *testing.T) {
	transport := &j02FakeTransport{
		output: strings.Join([]string{
			`{"ID":"web","Names":"/goldenapp-web","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
			`{"ID":"db","Names":"/goldenapp-db","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
		}, "\n"),
	}

	_, err := Run(context.Background(), transport, j02TestSpec(DockerComposeBuildPack, ""))
	if err == nil || err.Error() != "ScheduledTaskJob failed: More than one container exists but no container name was provided." {
		t.Fatalf("error = %v", err)
	}
}

// TestJ02RunSkipsAStoppedResource proves that no running container is a skip,
// not a failure.
func TestJ02RunSkipsAStoppedResource(t *testing.T) {
	transport := &j02FakeTransport{
		output: `{"ID":"old","Names":"/goldenapp-old","State":"exited","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
	}

	result, err := Run(context.Background(), transport, j02TestSpec("nixpacks", ""))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !result.Skipped {
		t.Fatalf("result = %+v, want skipped", result)
	}
	if len(transport.commands) != 1 {
		t.Fatalf("ran %d commands after the skip: %v", len(transport.commands), transport.commands)
	}
}

// TestJ02RunReportsAnUnknownContainer proves the non-reportable failure.
func TestJ02RunReportsAnUnknownContainer(t *testing.T) {
	transport := &j02FakeTransport{
		output: strings.Join([]string{
			`{"ID":"web","Names":"/goldenapp-web","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
			`{"ID":"db","Names":"/goldenapp-db","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
		}, "\n"),
	}

	_, err := Run(context.Background(), transport, j02TestSpec(DockerComposeBuildPack, "goldenapp-cache"))
	var nonReportable *NonReportableError
	if !errors.As(err, &nonReportable) {
		t.Fatalf("error = %v, want a NonReportableError", err)
	}
	if len(transport.commands) != 1 {
		t.Fatalf("ran a command although no container matched: %v", transport.commands)
	}
}

// TestJ02RunRedactsTheOutput proves that a secret of the task is not stored.
func TestJ02RunRedactsTheOutput(t *testing.T) {
	transport := &j02FakeTransport{
		output:     `{"ID":"abc","Names":"/goldenapp-abc","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
		execOutput: "password=fixture-postgres-password\n",
	}
	spec := j02TestSpec("nixpacks", "")
	spec.Secrets = Secrets{Known: []string{"fixture-postgres-password"}}

	result, err := Run(context.Background(), transport, spec)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(result.Output, "fixture-postgres-password") || !strings.Contains(result.Output, Redacted) {
		t.Fatalf("output was not redacted: %q", result.Output)
	}
}

// TestJ02RunUsesSudoDockerForANonRootServer proves the command prefix of a
// non-root SSH user.
func TestJ02RunUsesSudoDockerForANonRootServer(t *testing.T) {
	transport := &j02FakeTransport{
		output: `{"ID":"abc","Names":"/goldenapp-abc","State":"running","CreatedAt":"2026-01-01 00:00:00 +0000 UTC"}`,
	}
	spec := j02TestSpec("nixpacks", "")
	spec.Server.User = "ubuntu"

	if _, err := Run(context.Background(), transport, spec); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(transport.commands[1], "sudo docker exec 'goldenapp-abc'") {
		t.Fatalf("exec = %q", transport.commands[1])
	}
}

// TestJ02RunUsesTheServiceContainers proves the service path, which reads its
// containers from the service rows instead of the server.
func TestJ02RunUsesTheServiceContainers(t *testing.T) {
	transport := &j02FakeTransport{execOutput: "done"}
	spec := Spec{
		Server: Server{User: "root"},
		Resource: Resource{
			Kind:       ResourceService,
			UUID:       "goldenservice00000001",
			Containers: []string{"web-goldenservice00000001"},
		},
		Task: Task{Command: "'true'", Timeout: time.Minute},
	}

	result, err := Run(context.Background(), transport, spec)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Output != "done" || len(transport.commands) != 1 {
		t.Fatalf("result = %+v, commands = %v", result, transport.commands)
	}
	if !strings.Contains(transport.commands[0], "docker exec 'web-goldenservice00000001' 'true'") {
		t.Fatalf("exec = %q", transport.commands[0])
	}
}
