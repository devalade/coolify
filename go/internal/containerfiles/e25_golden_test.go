package containerfiles_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/tests/golden"
)

const e25Area = "container-files"

// e25WireCall is one call of the PHP recording.
type e25WireCall struct {
	Via     string `json:"via"`
	Host    string `json:"host"`
	Script  string `json:"script"`
	Command string `json:"command"`
	Input   string `json:"input"`
	Upload  string `json:"upload"`
}

type e25WireHTTP struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Body   string `json:"body"`
}

type e25Recording struct {
	Operation string            `json:"operation"`
	Calls     []e25WireCall     `json:"calls"`
	Files     map[string]string `json:"files"`
	HTTP      []e25WireHTTP     `json:"http"`
	Error     *string           `json:"error"`
	Result    json.RawMessage   `json:"result"`
	Commands  map[string]string `json:"commands"`
}

// e25FakeRemote plays the server: it records the script the server receives,
// applies sudo for a non-root user the way the SSH runner does, and answers from
// the fixture replies.
type e25FakeRemote struct {
	host    string
	user    string
	replies []golden.ServerReply
	calls   []golden.Call
}

func (f *e25FakeRemote) RunLines(_ context.Context, lines []string, options containerfiles.RemoteOptions) (string, error) {
	if f.user != "" && f.user != "root" && !options.NoSudo {
		lines = ssh.SudoLines(lines, f.user)
	}
	script := strings.Join(lines, "\n")
	f.calls = append(f.calls, golden.Call{Via: "batch", Host: f.host, Script: script})

	return f.reply(script)
}

func (f *e25FakeRemote) RunCommand(_ context.Context, command, input string, _ containerfiles.RemoteOptions) (string, error) {
	f.calls = append(f.calls, golden.Call{Via: "stdin", Host: f.host, Command: command, Input: input})

	return f.reply(command + "\n" + input)
}

func (f *e25FakeRemote) Upload(context.Context, string, string) error { return nil }

func (f *e25FakeRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

func (f *e25FakeRemote) reply(seen string) (string, error) {
	for _, reply := range f.replies {
		if strings.Contains(seen, reply.Match) {
			if reply.ExitCode != 0 {
				return strings.TrimSpace(reply.Stdout), &ssh.CommandError{ExitCode: reply.ExitCode, Stderr: reply.Stderr}
			}

			return strings.TrimSpace(reply.Stdout), nil
		}
	}

	return "", nil
}

func e25Recordings(t *testing.T) map[string]e25Recording {
	t.Helper()

	path := filepath.Join("testdata", "e25", "recordings.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var recordings map[string]e25Recording
	if err := json.Unmarshal(raw, &recordings); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}

	return recordings
}

// TestE25ExpectedTranscriptsAreThePhpRecording proves that the committed
// expected transcripts are exactly what the PHP service sent. With
// UPDATE_GOLDEN_SNAPSHOTS=1 it writes them from the recording, never from the
// Go port.
func TestE25ExpectedTranscriptsAreThePhpRecording(t *testing.T) {
	recordings := e25Recordings(t)
	names := make([]string, 0, len(recordings))
	for name := range recordings {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		recording := recordings[name]
		document := golden.Document{Operation: recording.Operation, Error: recording.Error}
		for _, call := range recording.Calls {
			document.Calls = append(document.Calls, golden.Call{
				Via:     call.Via,
				Host:    call.Host,
				Script:  call.Script,
				Command: call.Command,
				Input:   call.Input,
				Upload:  call.Upload,
			})
		}
		paths := make([]string, 0, len(recording.Files))
		for path := range recording.Files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			document.Files = append(document.Files, golden.File{Path: path, Content: recording.Files[path]})
		}
		for _, request := range recording.HTTP {
			document.HTTP = append(document.HTTP, golden.HTTPCall{Method: request.Method, URL: request.URL, Body: request.Body})
		}

		golden.AssertMatchesExpected(t, document, e25Area, name, "")
	}
}

// TestE25Golden runs every fixture against the Go port and compares the whole
// transcript, and the result, with the PHP recording.
func TestE25Golden(t *testing.T) {
	recordings := e25Recordings(t)
	cases, err := golden.Cases(e25Area)
	if err != nil {
		t.Fatal(err)
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatal(err)
			}
			recording, ok := recordings[testCase.Name]
			if !ok {
				t.Fatalf("no PHP recording for %s", testCase.Name)
			}

			remote := &e25FakeRemote{
				host:    fixture.Server.String("name"),
				user:    fixture.Server.String("user"),
				replies: fixture.ServerReplies,
			}
			service := &containerfiles.Service{
				Container:     fixture.Raw.String("container"),
				UseHelper:     fixture.Raw.Bool("use_helper"),
				Remote:        remote,
				HelperImage:   "docker.io/coollabsio/coolify-helper",
				HelperVersion: fixture.Versions.Helper,
			}

			result, runErr := e25Run(context.Background(), service, fixture)
			if runErr != nil {
				result = nil
			}

			document := golden.Document{Operation: fixture.Operation, Calls: remote.calls}
			if runErr != nil {
				message := e25ErrorMessage(runErr)
				document.Error = &message
			}
			golden.AssertMatchesExpected(t, document, e25Area, testCase.Name, fixture.Compare)

			e25AssertResultMatchesRecording(t, testCase.Name, result, recording.Result)
		})
	}
}

func e25Run(ctx context.Context, service *containerfiles.Service, fixture *golden.Fixture) (any, error) {
	path := fixture.Raw.String("path")
	switch fixture.Operation {
	case "container.files.list":
		return service.List(ctx, path)
	case "container.files.read":
		return service.Read(ctx, path)
	case "container.files.write":
		return nil, service.Write(ctx, path, fixture.Raw.String("content"))
	case "container.files.mkdir":
		return nil, service.MakeDirectory(ctx, path)
	case "container.files.create":
		return nil, service.CreateFile(ctx, path)
	case "container.files.chmod":
		return nil, service.Chmod(ctx, path, fixture.Raw.String("mode"))
	case "container.files.rename":
		return nil, service.Rename(ctx, path, fixture.Raw.String("to"))
	case "container.files.delete":
		return nil, service.Delete(ctx, path)
	case "container.files.default-root":
		return service.DefaultRoot(ctx)
	case "container.files.download-info":
		info, err := service.DownloadInfo(ctx, path)
		if err != nil {
			return nil, err
		}

		return map[string]any{"isDir": info.IsDir, "size": info.Size}, nil
	case "container.files.upload-to-s3":
		return nil, service.UploadToS3(ctx, path, fixture.Raw.Bool("is_dir"), fixture.Raw.String("url"), e25Headers(fixture.Raw))
	default:
		return nil, errors.New("unknown operation " + fixture.Operation)
	}
}

func e25Headers(values golden.Map) [][2]string {
	headers := [][2]string{}
	for _, pair := range values.Map("headers") {
		text, _ := pair.Value.(string)
		headers = append(headers, [2]string{pair.Key, text})
	}

	return headers
}

// e25ErrorMessage renders an error as the PHP harness records it: the class
// that the user action catches, and its message.
func e25ErrorMessage(err error) string {
	var shellUnavailable *containerfiles.ShellUnavailableError
	switch {
	case errors.As(err, &shellUnavailable):
		return "ContainerShellUnavailableException: " + shellUnavailable.Error()
	case errors.Is(err, containerfiles.ErrInvalidMode):
		return "InvalidArgumentException: " + err.Error()
	default:
		return "RuntimeException: " + err.Error()
	}
}

func e25AssertResultMatchesRecording(t *testing.T, name string, result any, expected json.RawMessage) {
	t.Helper()

	if len(expected) == 0 || string(expected) == "null" {
		if result != nil {
			t.Fatalf("%s: the PHP recording has no result, the Go port returned %v", name, result)
		}

		return
	}

	actual, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("%s: encode the result: %v", name, err)
	}
	var actualValue, expectedValue any
	if err := json.Unmarshal(actual, &actualValue); err != nil {
		t.Fatalf("%s: decode the result: %v", name, err)
	}
	if err := json.Unmarshal(expected, &expectedValue); err != nil {
		t.Fatalf("%s: decode the recording: %v", name, err)
	}
	if !reflect.DeepEqual(actualValue, expectedValue) {
		t.Fatalf("%s: the result differs\nphp: %s\ngo:  %s", name, string(expected), string(actual))
	}
}
