package golden_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"app/internal/serverops"
	"app/internal/ssh"
	"app/tests/golden"
)

// The remote command that the SSH helper runs for a batch. The PHP helper
// sends the same command, so Decode sees the same call.
const e15BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// TestServerGoldenTranscripts runs every fixture of tests/Fixtures/golden/servers
// through the ported actions and compares the calls with the transcript that
// the PHP actions produced.
func TestServerGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("servers")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no server fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			errorText, processes := e15RunServerFixture(t, fixture)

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
			golden.AssertMatchesExpected(t, document, "servers", testCase.Name, fixture.Compare)
		})
	}
}

// e15RunServerFixture runs the operation of a fixture with a recorded remote
// transport and returns the message the user sees and the recorded calls.
func e15RunServerFixture(t *testing.T, fixture *golden.Fixture) (*string, []golden.RecordedProcess) {
	t.Helper()

	exec := &e15Recorder{
		host:    e15HostFromFixture(fixture),
		replies: fixture.ServerReplies,
	}
	ctx := context.Background()

	switch fixture.Operation {
	case "server.validate":
		if err := serverops.ValidateServer(ctx, exec, exec.host.User); err != nil {
			message := serverops.PlainMessage(err.Error())

			return &message, exec.processes
		}

		return nil, exec.processes
	case "server.install":
		outcome, err := serverops.Install(ctx, exec, serverops.InstallServer{
			User:           exec.host.User,
			Attempts:       fixture.Server.Int("validation_attempts"),
			MaxAttempts:    serverops.MaximumAttempts,
			CanBeValidated: true,
		})
		if err != nil {
			message := serverops.PlainMessage(serverops.UnexpectedMessage(err))

			return &message, exec.processes
		}
		if outcome.Message == "" {
			return nil, exec.processes
		}
		message := serverops.PlainMessage(outcome.Message)

		return &message, exec.processes
	default:
		t.Fatalf("unknown operation %q", fixture.Operation)

		return nil, nil
	}
}

type e15Host struct {
	User string
	IP   string
	Port int
}

func e15HostFromFixture(fixture *golden.Fixture) e15Host {
	host := e15Host{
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

// e15Recorder is the Executor of a golden run: it applies the sudo prefix of a
// non-root server, records the ssh call, and answers from server_replies.
type e15Recorder struct {
	host      e15Host
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *e15Recorder) Execute(_ context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	lines := commands
	if r.host.User != "root" && !options.NoSudo {
		lines = ssh.SudoLines(commands, r.host.User)
	}

	script := strings.Join(lines, "\n")
	input := script + "\n"
	command := "ssh -- '" + r.host.User + "'@'" + r.host.IP + "' '" + e15BatchShell + "'"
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
