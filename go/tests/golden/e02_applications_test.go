package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// TestDockerfileDeploymentMatchesThePHPTranscript is the gate of E-02: the
// Dockerfile build pack, including the non-root variant, sends the same commands
// and writes the same files as the PHP deployment job.
func TestDockerfileDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "dockerfile") {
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
				e02DockerfileApplication(fixture),
				e01Server(fixture),
				e01Destination(fixture),
				e01Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)

			// The healthcheck waits are not part of the transcript.
			engine.Sleep = func(context.Context, int) error { return nil }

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
		t.Fatal("no dockerfile application fixture found")
	}
}

// e02DockerfileApplication is the fixture application with the columns that the
// Dockerfile build pack reads.
func e02DockerfileApplication(fixture *golden.Fixture) deploy.Application {
	application := e01Application(fixture)
	application.GitRepository = fixture.Application.String("git_repository")
	application.DockerfileLocation = e01StringOrDefault(fixture.Application, "dockerfile_location", "/Dockerfile")
	application.DockerfileTargetBuild = fixture.Application.String("dockerfile_target_build")
	application.HealthCheckPath = fixture.Application.String("health_check_path")
	application.HealthCheckPort = fixture.Application.String("health_check_port")
	application.HealthCheckHost = e01StringOrDefault(fixture.Application, "health_check_host", "localhost")
	application.HealthCheckMethod = e01StringOrDefault(fixture.Application, "health_check_method", "GET")
	application.HealthCheckScheme = e01StringOrDefault(fixture.Application, "health_check_scheme", "http")
	application.HealthCheckType = e01StringOrDefault(fixture.Application, "health_check_type", "http")
	application.HealthCheckCommand = fixture.Application.String("health_check_command")
	application.HealthCheckResponseText = fixture.Application.String("health_check_response_text")
	application.HealthCheckTimeout = int32(e01IntOrDefault(fixture.Application, "health_check_timeout", 5))
	application.HealthCheckReturnCode = e01IntOrDefault(fixture.Application, "health_check_return_code", 200)

	return application
}
