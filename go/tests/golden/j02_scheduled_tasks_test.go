package golden_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"app/internal/scheduledjobs"
	"app/internal/ssh"
	"app/tests/golden"
)

const j02BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// j02Recorder records every batch of a task run and answers the scripted
// replies of the fixture.
type j02Recorder struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *j02Recorder) Run(_ context.Context, lines []string, options scheduledjobs.ExecOptions) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	scriptLines := lines
	if r.nonRoot && !options.NoSudo {
		scriptLines = ssh.SudoLines(lines, r.user)
	}
	script := strings.Join(scriptLines, "\n")
	command := "ssh -- '" + r.user + "'@'" + r.ip + "' '" + j02BatchShell + "'"
	r.processes = append(r.processes, golden.RecordedProcess{Command: command, Input: &script})

	return j02Reply(r.replies, command+"\n"+script)
}

func j02Reply(replies []golden.ServerReply, haystack string) (string, error) {
	for _, reply := range replies {
		if !strings.Contains(haystack, reply.Match) {
			continue
		}
		if reply.ExitCode != 0 {
			message := strings.TrimSpace(reply.Stderr)
			if message == "" {
				message = strings.TrimSpace(reply.Stdout)
			}
			if message == "" {
				message = fmt.Sprintf("command failed with exit code %d", reply.ExitCode)
			}

			return reply.Stdout, errors.New(message)
		}

		return reply.Stdout, nil
	}

	return "", nil
}

// TestScheduledTaskGoldenTranscripts runs every fixture of
// tests/Fixtures/golden/scheduled-tasks through the run engine and compares the
// calls with the transcript of the PHP job.
func TestScheduledTaskGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("scheduled-tasks")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no scheduled-task fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			spec, expect := j02SpecFromFixture(t, fixture)
			recorder := &j02Recorder{
				user:    fixture.Server.String("user"),
				ip:      fixture.Server.String("ip"),
				nonRoot: fixture.Server.String("user") != "root",
				replies: fixture.ServerReplies,
			}
			if recorder.user == "" {
				recorder.user = "root"
			}

			result, runErr := scheduledjobs.Run(context.Background(), recorder, spec)

			transcript, err := golden.Decode(recorder.processes, map[string]string{fixture.Server.String("ip"): fixture.Server.String("name")})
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
			if message := j02ErrorText(runErr); message != nil {
				document.Error = message
			}
			golden.AssertMatchesExpected(t, document, "scheduled-tasks", testCase.Name, fixture.Compare)

			j02AssertExpectations(t, expect, result, runErr)
		})
	}
}

// j02ErrorText formats an engine error the way the PHP recorder writes it.
func j02ErrorText(err error) *string {
	if err == nil {
		return nil
	}
	var nonReportable *scheduledjobs.NonReportableError
	var message string
	switch {
	case errors.As(err, &nonReportable):
		message = "NonReportableException: " + err.Error()
	case errors.Is(err, scheduledjobs.ErrMultipleContainers):
		message = "Exception: " + err.Error()
	default:
		message = "RuntimeException: " + err.Error()
	}

	return &message
}

// j02SpecFromFixture builds the run input from the fixture sections.
func j02SpecFromFixture(t *testing.T, fixture *golden.Fixture) (scheduledjobs.Spec, golden.Map) {
	t.Helper()

	resource := fixture.Raw.Map("resource")
	task := fixture.Raw.Map("task")
	timeout := task.Int("timeout")
	if timeout <= 0 {
		timeout = 300
	}
	useShell := true
	if value, ok := task.Get("use_shell"); ok {
		useShell, _ = value.(bool)
	}

	command := "'" + strings.ReplaceAll(task.String("command"), "'", `'\''`) + "'"
	if useShell {
		command = "sh -c " + command
	}

	containers := []string{}
	for _, item := range resource.List("applications") {
		row, _ := item.(golden.Map)
		if strings.Contains(row.String("status"), "running") {
			containers = append(containers, row.String("name")+"-"+resource.String("uuid"))
		}
	}
	for _, item := range resource.List("databases") {
		row, _ := item.(golden.Map)
		if strings.Contains(row.String("status"), "running") {
			containers = append(containers, row.String("name")+"-"+resource.String("uuid"))
		}
	}

	return scheduledjobs.Spec{
		Server: scheduledjobs.Server{User: fixture.Server.String("user")},
		Resource: scheduledjobs.Resource{
			Kind:       resource.String("type"),
			UUID:       resource.String("uuid"),
			BuildPack:  resource.String("build_pack"),
			Containers: containers,
		},
		Task: scheduledjobs.Task{
			Command:   command,
			Container: task.String("container"),
			Timeout:   time.Duration(timeout) * time.Second,
		},
	}, fixture.Raw.Map("expect")
}

// j02AssertExpectations checks the outcome that the fixture records next to the
// transcript: the run status and the output or error that the user sees.
func j02AssertExpectations(t *testing.T, expect golden.Map, result scheduledjobs.Result, runErr error) {
	t.Helper()

	switch expect.String("status") {
	case "success":
		if runErr != nil || result.Skipped {
			t.Fatalf("expected a successful run, got skipped=%t error=%v", result.Skipped, runErr)
		}
		if want := expect.String("message"); want != "" && result.Output != want {
			t.Fatalf("output = %q, want %q", result.Output, want)
		}
	case "skipped":
		if runErr != nil || !result.Skipped {
			t.Fatalf("expected a skipped run, got skipped=%t error=%v", result.Skipped, runErr)
		}
	case "failed":
		if runErr == nil {
			t.Fatal("expected a failed run, got none")
		}
		if want := expect.String("message"); want != "" && runErr.Error() != want {
			t.Fatalf("error = %q, want %q", runErr.Error(), want)
		}
	}
}
