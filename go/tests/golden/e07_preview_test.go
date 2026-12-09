package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// TestPreviewDeploymentMatchesThePHPTranscript is the gate of E-07: a preview
// deployment of a pull request, including the non-root variant, sends the same
// commands and writes the same files as the PHP deployment job.
func TestPreviewDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "preview") {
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
			application := e01Application(fixture)
			application.GitRepository = fixture.Application.String("git_repository")
			application.DockerfileLocation = fixture.Application.String("dockerfile_location")
			application.PreviewURLTemplate = e01StringOrDefault(fixture.Application, "preview_url_template", "{{pr_id}}.{{domain}}")
			engine := deploy.NewEngine(
				application,
				e01Server(fixture),
				e01Destination(fixture),
				e07Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)
			engine.Preview = &deploy.Preview{
				PullRequestID: int32(fixture.Deployment.Int("pull_request_id")),
				FQDN:          fixture.Preview.String("fqdn"),
				URLTemplate:   application.PreviewURLTemplate,
			}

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
		t.Fatal("no preview application fixture found")
	}
}

func e07Deployment(fixture *golden.Fixture) deploy.Deployment {
	deployment := e01Deployment(fixture)
	deployment.PullRequestID = int32(fixture.Deployment.Int("pull_request_id"))
	deployment.GitType = fixture.Deployment.String("git_type")

	return deployment
}
