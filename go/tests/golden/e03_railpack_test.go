package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// e03PHPTestAppKey is the APP_KEY of .env.testing, which the PHP harness used to
// record the Railpack build script.
const e03PHPTestAppKey = "base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k="

// TestRailpackDeploymentMatchesThePHPTranscript is the gate of E-03: a Railpack
// deployment, including the non-root variant, sends the same commands and writes
// the same files as the PHP deployment job.
func TestRailpackDeploymentMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "railpack") {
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
				e03Application(fixture),
				e01Server(fixture),
				e01Destination(fixture),
				e01Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)
			engine.AppKey = e03PHPTestAppKey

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
		t.Fatal("no railpack application fixture found")
	}
}

func e03Application(fixture *golden.Fixture) deploy.Application {
	application := e01Application(fixture)
	application.GitRepository = fixture.Application.String("git_repository")

	return application
}
