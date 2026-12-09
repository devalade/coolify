package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/deploy"
	"app/tests/golden"
)

// e06Server reads the server settings that the rolling update and the proxy
// label cases of E-06 exercise.
func e06Server(fixture *golden.Fixture) deploy.Server {
	server := e01Server(fixture)
	settings := fixture.Server.Map("settings")
	server.Settings.GenerateExactLabels = settings.Bool("generate_exact_labels")

	return server
}

// TestRollingUpdateAndProxyLabelsMatchThePHPTranscript is the gate of E-06: a
// redeploy of an application without host ports keeps the old container until
// the new one serves traffic, and the Compose labels follow the proxy of the
// server (Traefik or Caddy, exact labels or the combined default).
func TestRollingUpdateAndProxyLabelsMatchThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("applications")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "rolling-update") && !strings.HasPrefix(testCase.Name, "proxy-labels") {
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
				e06Server(fixture),
				e01Destination(fixture),
				e01Deployment(fixture),
				deploy.Versions{Coolify: fixture.Versions.Coolify, Helper: fixture.Versions.Helper},
				fixture.Now,
				queue,
				transport,
				deploy.Hooks{},
			)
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
		t.Fatal("no rolling update or proxy labels application fixture found")
	}
}
