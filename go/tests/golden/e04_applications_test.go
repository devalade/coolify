package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// TestStaticDeploymentMatchesThePHPTranscript is the gate of E-04: the static
// build pack, including the non-root and CPU-limit variants, copies the
// repository into the nginx image with the same commands and files as the PHP
// deployment job.
func TestStaticDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "static") {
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
				e04StaticApplication(fixture),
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
		t.Fatal("no static application fixture found")
	}
}

// e04StaticApplication is the fixture application with the columns that the
// static build pack reads. Like the application row, it always has a web server
// image, which the column default supplies.
func e04StaticApplication(fixture *golden.Fixture) deploy.Application {
	application := e01Application(fixture)
	application.GitRepository = fixture.Application.String("git_repository")
	application.StaticImage = e01StringOrDefault(fixture.Application, "static_image", "nginx:alpine")
	application.CustomNginxConfiguration = fixture.Application.String("custom_nginx_configuration")

	return application
}
