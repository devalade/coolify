package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/internal/ssh"
	"app/tests/golden"
)

// e01BatchShell is the remote shell that the SSH runner starts for a batch.
const e01BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e01Transport records every call of a deployment, answers the scripted
// replies of the fixture, and applies the sudo prefixes of a non-root server
// exactly as the SSH runner and the job do.
type e01Transport struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e01Transport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")

	return t.recordBatch(script)
}

func (t *e01Transport) RunCommand(_ context.Context, command string) (string, error) {
	line := command
	if t.nonRoot {
		line = deploy.SudoLineForCommand(line, t.user)
	}

	return t.recordBatch(line)
}

func (t *e01Transport) recordBatch(script string) (string, error) {
	command := t.sshCommand(e01BatchShell)
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	for _, reply := range t.replies {
		if strings.Contains(command+"\n"+script, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

func (t *e01Transport) WriteFile(_ context.Context, path, content string) error {
	command := "tee " + path + " > /dev/null"
	if t.nonRoot {
		command = "sudo " + command
	}
	t.processes = append(t.processes, golden.RecordedProcess{Command: t.sshCommand(command), Input: &content})

	return nil
}

func (t *e01Transport) WriteHelperFile(_ context.Context, container, path, content string) error {
	command := "docker exec -i " + container + " tee " + path + " > /dev/null"
	if t.nonRoot {
		command = "sudo " + command
	}
	t.processes = append(t.processes, golden.RecordedProcess{Command: t.sshCommand(command), Input: &content})

	return nil
}

func (t *e01Transport) sshCommand(remote string) string {
	quoted := "'" + strings.ReplaceAll(remote, "'", `'\''`) + "'"

	return "ssh -i '/tmp/e01-key' -- '" + t.user + "'@'" + t.ip + "' " + quoted
}

// TestDockerImageDeploymentMatchesThePHPTranscript is the gate of E-01: the
// docker image deployment, including the non-root variant, sends the same
// commands and writes the same files as the PHP deployment job.
func TestDockerImageDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "dockerimage") {
			continue
		}
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			ran++

			transport := &e01Transport{
				user:    fixture.Server.String("user"),
				ip:      fixture.Server.String("ip"),
				replies: fixture.ServerReplies,
			}
			if transport.user == "" {
				transport.user = "root"
			}
			transport.nonRoot = transport.user != "root"

			queue := deploy.NewMemoryQueue(deploy.StatusQueued)
			engine := deploy.NewEngine(
				e01Application(fixture),
				e01Server(fixture),
				e01Destination(fixture),
				e01Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)

			deployErr := engine.Run(context.Background())

			transcript, err := golden.Decode(transport.processes, map[string]string{transport.ip: fixture.Server.String("name")})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				HTTP:      []golden.HTTPCall{},
			}
			if deployErr != nil {
				failure := string(queue.Status()) + ": " + strings.TrimSpace(queue.LastVisibleOutput())
				document.Error = &failure
			}

			golden.AssertMatchesExpected(t, document, "applications", testCase.Name, fixture.Compare)
		})
	}
	if ran == 0 {
		t.Fatal("no dockerimage application fixture found")
	}
}

func e01Server(fixture *golden.Fixture) deploy.Server {
	server := deploy.Server{
		UUID:       fixture.Server.String("uuid"),
		Name:       fixture.Server.String("name"),
		IP:         fixture.Server.String("ip"),
		User:       fixture.Server.String("user"),
		Functional: true,
		Proxy:      fixture.Server.String("proxy"),
	}
	if server.User == "" {
		server.User = "root"
	}
	if server.Proxy == "" {
		server.Proxy = "TRAEFIK"
	}
	server.Settings.TraefikCertificateResolver = "letsencrypt"

	return server
}

func e01Destination(fixture *golden.Fixture) deploy.Destination {
	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}

	return deploy.Destination{Network: network}
}

func e01Application(fixture *golden.Fixture) deploy.Application {
	applicationFixture := fixture.Application
	projectFixture := fixture.Project

	application := deploy.Application{
		UUID:                    applicationFixture.String("uuid"),
		Name:                    applicationFixture.String("name"),
		FQDN:                    applicationFixture.String("domains"),
		BuildPack:               applicationFixture.String("build_pack"),
		DockerRegistryImageName: applicationFixture.String("docker_registry_image_name"),
		DockerRegistryImageTag:  applicationFixture.String("docker_registry_image_tag"),
		PortsExposes:            applicationFixture.String("ports_exposes"),
		PortsMappings:           applicationFixture.String("ports_mappings"),
		BaseDirectory:           e01StringOrDefault(applicationFixture, "base_directory", "/"),
		DockerComposeLocation:   e01StringOrDefault(applicationFixture, "docker_compose_location", "/docker-compose.yaml"),
		LimitsMemory:            e01StringOrDefault(applicationFixture, "limits_memory", "0"),
		LimitsMemorySwap:        e01StringOrDefault(applicationFixture, "limits_memory_swap", "0"),
		LimitsMemoryReservation: e01StringOrDefault(applicationFixture, "limits_memory_reservation", "0"),
		LimitsCpus:              e01StringOrDefault(applicationFixture, "limits_cpus", "0"),
		Redirect:                e01StringOrDefault(applicationFixture, "redirect", "both"),
		ComposeParsingVersion:   e01IntOrDefault(applicationFixture, "compose_parsing_version", 5),
		GitBranch:               applicationFixture.String("git_branch"),
		Settings:                deploy.DefaultApplicationSettings(),
	}
	application.LimitsMemorySwappiness = int32(e01IntOrDefault(applicationFixture, "limits_memory_swappiness", 60))
	application.LimitsCpuShares = int32(e01IntOrDefault(applicationFixture, "limits_cpu_shares", 1024))
	application.HealthCheckEnabled = applicationFixture.Bool("health_check_enabled")
	application.HealthCheckStartPeriod = int32(e01IntOrDefault(applicationFixture, "health_check_start_period", 5))
	application.HealthCheckInterval = int32(e01IntOrDefault(applicationFixture, "health_check_interval", 5))
	application.HealthCheckRetries = int32(e01IntOrDefault(applicationFixture, "health_check_retries", 10))
	application.Environment = deploy.Environment{
		Name:        e01StringOrDefault(projectFixture, "environment", "production"),
		ProjectName: projectFixture.String("name"),
	}

	return application
}

func e01Deployment(fixture *golden.Fixture) deploy.Deployment {
	return deploy.Deployment{
		UUID:                   fixture.Deployment.String("uuid"),
		ApplicationUUID:        fixture.Application.String("uuid"),
		Commit:                 e01StringOrDefault(fixture.Deployment, "commit", "HEAD"),
		DockerRegistryImageTag: fixture.Deployment.String("docker_registry_image_tag"),
		UpdatedAt:              fixture.Now,
	}
}

func e01StringOrDefault(fixture golden.Map, key, fallback string) string {
	if value := fixture.String(key); value != "" {
		return value
	}

	return fallback
}

func e01IntOrDefault(fixture golden.Map, key string, fallback int) int {
	value := fixture.Int(key)
	if value == 0 {
		return fallback
	}

	return value
}
