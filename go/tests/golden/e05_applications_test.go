package golden_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// e05TemporaryPath is the checkout of the Compose file read, which is named
// after a random id. The PHP normalizer writes the same placeholder.
var e05TemporaryPath = regexp.MustCompile(`/tmp/[A-Za-z0-9]{24}`)

// TestComposeDeploymentMatchesThePHPTranscript is the gate of E-05: the Docker
// Compose build pack reads the Compose file from the repository, builds and
// pulls its images, and starts the project with the same commands and files as
// the PHP deployment job.
func TestComposeDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "compose") {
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
				e05ComposeApplication(fixture),
				e01Server(fixture),
				e01Destination(fixture),
				e01Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)
			// No step of a Compose deployment waits on a timer.
			engine.Sleep = func(context.Context, int) error { return nil }

			deployErr := engine.Run(context.Background())

			transcript, err := golden.Decode(transport.processes, map[string]string{transport.ip: fixture.Server.String("name")})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = e05NormalizeTemporaryPaths(transcript)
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
		t.Fatal("no compose application fixture found")
	}
}

func e05NormalizeTemporaryPaths(transcript golden.Transcript) golden.Transcript {
	text := func(value string) string {
		return e05TemporaryPath.ReplaceAllString(value, "/tmp/<tmp>")
	}
	for index := range transcript.Calls {
		call := &transcript.Calls[index]
		call.Via = text(call.Via)
		call.Host = text(call.Host)
		call.Script = text(call.Script)
		call.Command = text(call.Command)
		call.Input = text(call.Input)
		call.Upload = text(call.Upload)
	}
	for index := range transcript.Files {
		file := &transcript.Files[index]
		file.Path = text(file.Path)
		file.Content = text(file.Content)
	}

	return transcript
}

// e05ComposeApplication is the fixture application with the columns that the
// Docker Compose build pack reads.
func e05ComposeApplication(fixture *golden.Fixture) deploy.Application {
	application := e01Application(fixture)
	application.BuildPack = "dockercompose"
	application.GitRepository = fixture.Application.String("git_repository")
	application.GitBranch = fixture.Application.String("git_branch")
	application.DockerComposeLocation = e01StringOrDefault(fixture.Application, "docker_compose_location", "/docker-compose.yaml")
	application.DockerComposeRaw = fixture.Application.String("docker_compose_raw")
	application.StaticImage = e01StringOrDefault(fixture.Application, "static_image", "nginx:alpine")
	application.DockerComposeCustomStartCommand = fixture.Application.String("docker_compose_custom_start_command")
	application.DockerComposeCustomBuildCommand = fixture.Application.String("docker_compose_custom_build_command")
	application.ComposeParsingVersion = e01IntOrDefault(fixture.Application, "compose_parsing_version", 5)
	application.Environment = deploy.Environment{
		Name:        e01StringOrDefault(fixture.Project, "environment", "production"),
		ProjectName: fixture.Project.String("name"),
	}

	return application
}
