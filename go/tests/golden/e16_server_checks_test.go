package golden_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/models"
	"app/tests/golden"
)

// The remote command that the SSH helper runs for a batch. The PHP helper
// sends the same command, so Decode sees the same call.
const e16BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// TestServerCheckGoldenTranscripts runs every fixture of
// tests/Fixtures/golden/server-checks through the ported checks and compares
// the calls with the transcript that the PHP jobs produced.
func TestServerCheckGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("server-checks")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no server-check fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			errorText, processes := e16RunFixture(t, fixture)

			transcript, err := golden.Decode(processes, map[string]string{fixture.Server.String("ip"): fixture.Server.String("name")})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				Error:     errorText,
			}
			golden.AssertMatchesExpected(t, document, "server-checks", testCase.Name, fixture.Compare)
		})
	}
}

// e16RunFixture runs the operation of a fixture with a recorded remote
// transport and returns the message the user would see and the recorded calls.
func e16RunFixture(t *testing.T, fixture *golden.Fixture) (*string, []golden.RecordedProcess) {
	t.Helper()

	exec := &e16Recorder{
		host:    e16HostFromFixture(fixture),
		replies: fixture.ServerReplies,
	}
	ctx := context.Background()
	settings := fixture.Server.Map("settings")
	ip := fixture.Server.String("ip")
	functional := serverchecks.Functional(
		e16BoolSetting(settings, "is_reachable", true),
		e16BoolSetting(settings, "is_usable", true),
		settings.Bool("force_disabled"),
		models.IsPlaceholderIP(&ip),
	)
	// The jobs return before any remote work on a server that is not
	// functional; the connection check owns reachability and runs anyway.
	if fixture.Operation != "server.connection-check" && !functional {
		return nil, exec.processes
	}

	switch fixture.Operation {
	case "server.connection-check":
		_, err := serverchecks.CheckConnection(ctx, exec, serverchecks.ConnectionOptions{
			ForceDisabled:               settings.Bool("force_disabled"),
			HasPlaceholderIP:            models.IsPlaceholderIP(&ip),
			WasReachable:                e16BoolSetting(settings, "is_reachable", true),
			WasUsable:                   e16BoolSetting(settings, "is_usable", true),
			UnreachableCount:            int32(fixture.Server.Int("unreachable_count")),
			UnreachableNotificationSent: fixture.Server.Bool("unreachable_notification_sent"),
			HostKeyMode:                 serverchecks.HostKeyWarn,
		})
		if err != nil {
			t.Fatalf("connection check: %v", err)
		}
	case "server.storage-check":
		if _, err := serverchecks.ReadStorage(ctx, exec, int32(settings.Int("server_disk_usage_notification_threshold"))); err != nil {
			t.Fatalf("storage check: %v", err)
		}
	case "server.patch-check":
		if _, err := serverchecks.CheckPatches(ctx, exec, serverchecks.PatchOptions{CheckConnection: true}); err != nil {
			t.Fatalf("patch check: %v", err)
		}
	case "server.check":
		if _, err := serverchecks.CheckContainers(ctx, exec, serverchecks.CheckOptions{
			ServerUUID:                fixture.Server.String("uuid"),
			IsSwarm:                   settings.Bool("is_swarm_manager") || settings.Bool("is_swarm_worker"),
			IsSwarmWorker:             settings.Bool("is_swarm_worker"),
			IsBuildServer:             settings.Bool("is_build_server"),
			CanDeploy:                 !settings.Bool("is_build_server"),
			SentinelEnabled:           settings.Bool("is_sentinel_enabled"),
			FluentBitLogDrainEnabled:  settings.Bool("is_logdrain_newrelic_enabled") || settings.Bool("is_logdrain_axiom_enabled") || settings.Bool("is_logdrain_custom_enabled"),
			ProxyType:                 fixture.Server.String("proxy"),
			ProxyTransitionInProgress: false,
		}); err != nil {
			t.Fatalf("server check: %v", err)
		}
	default:
		t.Fatalf("unknown operation %q", fixture.Operation)
	}

	return nil, exec.processes
}

func e16BoolSetting(settings golden.Map, key string, fallback bool) bool {
	if _, ok := settings.Get(key); !ok {
		return fallback
	}

	return settings.Bool(key)
}

type e16Host struct {
	User string
	IP   string
	Port int
}

func e16HostFromFixture(fixture *golden.Fixture) e16Host {
	host := e16Host{
		User: fixture.Server.String("user"),
		IP:   fixture.Server.String("ip"),
		Port: fixture.Server.Int("port"),
	}
	if host.User == "" {
		host.User = "root"
	}
	if host.Port == 0 {
		host.Port = 22
	}

	return host
}

// e16Recorder applies the sudo prefix of a non-root server, records the ssh
// call, and answers from server_replies.
type e16Recorder struct {
	host      e16Host
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *e16Recorder) Execute(_ context.Context, commands []string, options serverchecks.ExecOptions) (string, error) {
	lines := commands
	if r.host.User != "root" && !options.NoSudo {
		lines = ssh.SudoLines(commands, r.host.User)
	}

	script := strings.Join(lines, "\n")
	input := script + "\n"
	command := "ssh -- '" + r.host.User + "'@'" + r.host.IP + "' '" + e16BatchShell + "'"
	r.processes = append(r.processes, golden.RecordedProcess{Command: command, Input: &input})

	for _, reply := range r.replies {
		if !strings.Contains(command+"\n"+input, reply.Match) {
			continue
		}
		if reply.ExitCode != 0 {
			if strings.TrimSpace(reply.Stderr) == "" {
				return reply.Stdout, fmt.Errorf("SSH command failed with exit code: %d", reply.ExitCode)
			}

			return reply.Stdout, errors.New(reply.Stderr)
		}

		return reply.Stdout, nil
	}

	return "", nil
}
