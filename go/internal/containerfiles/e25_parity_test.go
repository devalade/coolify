package containerfiles_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"app/internal/containerfiles"
	"app/tests/golden"
)

// e25CommandParity is the command section of the PHP recording.
type e25CommandParity struct {
	Commands map[string]*string         `json:"commands"`
	Parsers  map[string]json.RawMessage `json:"parsers"`
}

func e25LoadCommandParity(t *testing.T) e25CommandParity {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", "e25", "recordings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recordings map[string]e25CommandParity
	if err := json.Unmarshal(raw, &recordings); err != nil {
		t.Fatal(err)
	}
	recording, ok := recordings["list"]
	if !ok {
		t.Fatal("the list fixture is missing from the recording")
	}

	return recording
}

// TestE25DownloadCommandsMatchPhp holds the two download commands of the file
// browser to the PHP output.
func TestE25DownloadCommandsMatchPhp(t *testing.T) {
	recording := e25LoadCommandParity(t)
	service := &containerfiles.Service{Container: "app-abc", Remote: &e25FakeRemote{}}

	cases := []struct {
		name string
		path string
		dir  bool
	}{
		{"download_dir", "/var/www/html", true},
		{"download_file", "/var/www/html/index.php", false},
	}
	for _, testCase := range cases {
		command, err := service.BuildDownloadCommand(context.Background(), testCase.path, testCase.dir)
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		expected, ok := recording.Commands[testCase.name]
		if !ok || expected == nil {
			t.Fatalf("%s: missing from the PHP recording", testCase.name)
		}
		if command != *expected {
			t.Fatalf("%s:\nphp: %s\ngo:  %s", testCase.name, *expected, command)
		}
	}
}

// TestE25HelperDownloadReachesTheTargetRoot checks the helper variant of the
// download command, which the recording leaves out because it needs the process
// status of the container.
func TestE25HelperDownloadReachesTheTargetRoot(t *testing.T) {
	remote := &e25FakeRemote{replies: []golden.ServerReply{{Match: "/status", Stdout: "Uid:\t33\t33\t33\t33\nGid:\t33\t33\t33\t33\nGroups:\t33 82\nCapPrm:\t0000000000000001\n"}}}
	service := &containerfiles.Service{
		Container:     "app-abc",
		UseHelper:     true,
		Remote:        remote,
		HelperImage:   "docker.io/coollabsio/coolify-helper",
		HelperVersion: "1.0.0-golden",
	}

	command, err := service.BuildDownloadCommand(context.Background(), "/var/www/html", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		"docker run --rm --pid container:'app-abc' --user '33:33' --group-add '82'",
		"--cap-add CHOWN",
		"--entrypoint '' 'docker.io/coollabsio/coolify-helper:1.0.0-golden'",
		"tar czf - -C '\\''/proc/1/root/var/www/html'\\'' .",
	} {
		if !strings.Contains(command, fragment) {
			t.Fatalf("command %q does not contain %q", command, fragment)
		}
	}
}

// TestE25ParserResultsMatchPhp holds the legacy listing formats and the process
// status parser to the PHP output.
func TestE25ParserResultsMatchPhp(t *testing.T) {
	recording := e25LoadCommandParity(t)

	legacyFive := rawEntries(t, recording.Parsers["legacy_five_fields"])
	if got := containerfiles.ParseListing("dir\t4096\t1735785000\t755\tassets\nfile\t12\t1735785001\t644\tindex.php\n"); !reflect.DeepEqual(entryValues(got), legacyFive) {
		t.Fatalf("five field listing = %v, want %v", entryValues(got), legacyFive)
	}

	legacyFour := rawEntries(t, recording.Parsers["legacy_four_fields"])
	got := containerfiles.ParseListing("directory\t4096\t1735785000\tassets\nregular file\t12\t1735785001\tindex.php\n")
	if !reflect.DeepEqual(entryValues(got), legacyFour) {
		t.Fatalf("four field listing = %v, want %v", entryValues(got), legacyFour)
	}

	odd := rawEntries(t, recording.Parsers["odd_rows"])
	got = containerfiles.ParseListing("\n.\t4096\t1\t755\t.\n..\t4096\t1\t755\t..\none field\ntwo\tfields\n./nested/file.txt\t5\t7\t600\troot\troot\t./ignored-dir\n")
	if !reflect.DeepEqual(entryValues(got), odd) {
		t.Fatalf("odd rows = %v, want %v", entryValues(got), odd)
	}

	identity, err := containerfiles.ParseProcessStatus("Name:\tphp\nUid:\t33\t33\t33\t33\nGid:\t33\t33\t33\t33\nGroups:\t33 82 0\nCapPrm:\t00000000a80425fb\n")
	if err != nil {
		t.Fatal(err)
	}
	var expectedIdentity struct {
		User         string   `json:"user"`
		Groups       []string `json:"groups"`
		Capabilities []string `json:"capabilities"`
	}
	if err := json.Unmarshal(recording.Parsers["process_status"], &expectedIdentity); err != nil {
		t.Fatal(err)
	}
	if identity.User != expectedIdentity.User ||
		!reflect.DeepEqual(identity.Groups, expectedIdentity.Groups) ||
		!reflect.DeepEqual(identity.Capabilities, expectedIdentity.Capabilities) {
		t.Fatalf("identity = %+v, want %+v", identity, expectedIdentity)
	}

	if _, err := containerfiles.ParseProcessStatus("Name:\tphp\nUid:\tx\n"); err == nil || err.Error() != "Could not read the user of the container process." {
		t.Fatalf("invalid status error = %v", err)
	}
}

func rawEntries(t *testing.T, raw json.RawMessage) []any {
	t.Helper()

	var entries []any
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}

	return entries
}

func entryValues(entries []containerfiles.Entry) []any {
	values := make([]any, 0, len(entries))
	for _, entry := range entries {
		encoded, _ := json.Marshal(entry)
		var decoded any
		_ = json.Unmarshal(encoded, &decoded)
		values = append(values, decoded)
	}

	return values
}

// TestE25WriteAndUploadSequences covers the paths that the fixtures cannot
// record: a write too large for one argument, and a write through the helper
// staging directory.
func TestE25WriteAndUploadSequences(t *testing.T) {
	remote := &e25FakeRemote{replies: []golden.ServerReply{{Match: "mktemp -d /tmp/coolify-upload-", Stdout: "/tmp/coolify-upload-abcdefghij"}}}
	service := &containerfiles.Service{Container: "app-abc", Remote: remote}

	content := strings.Repeat("a", containerfiles.MaxInlineWriteSize+1)
	if err := service.Write(context.Background(), "/var/www/html/big.txt", content); err != nil {
		t.Fatal(err)
	}

	scripts := e25Scripts(remote.calls)
	if len(scripts) != 3 {
		t.Fatalf("write of a large file ran %d calls, want 3: %v", len(scripts), scripts)
	}
	if scripts[0] != "mktemp -d /tmp/coolify-upload-XXXXXXXXXX" {
		t.Fatalf("first call = %q", scripts[0])
	}
	if !strings.Contains(scripts[1], "docker cp '/tmp/coolify-upload-abcdefghij/upload' 'app-abc:/var/www/html/big.txt'") {
		t.Fatalf("docker cp call = %q", scripts[1])
	}
	if scripts[2] != "rm -rf '/tmp/coolify-upload-abcdefghij'" {
		t.Fatalf("cleanup call = %q", scripts[2])
	}
}

// e25StreamRemote records the command of a streaming download.
type e25StreamRemote struct{ lines []string }

func (r *e25StreamRemote) RunLines(context.Context, []string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *e25StreamRemote) RunCommand(context.Context, string, string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *e25StreamRemote) Upload(context.Context, string, string) error { return nil }

func (r *e25StreamRemote) Stream(_ context.Context, lines []string, write func([]byte) error, _ containerfiles.RemoteOptions) error {
	r.lines = lines

	return write([]byte("archive"))
}

func TestE25StreamDownloadPipesTheArchive(t *testing.T) {
	remote := &e25StreamRemote{}
	service := &containerfiles.Service{Container: "app-abc", Remote: remote}

	var chunks []byte
	if err := service.StreamDownload(context.Background(), "/var/www/html", true, func(chunk []byte) error {
		chunks = append(chunks, chunk...)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(remote.lines) != 1 || remote.lines[0] != "docker exec 'app-abc' tar czf - -C '/var/www/html' ." {
		t.Fatalf("command = %v", remote.lines)
	}
	if string(chunks) != "archive" {
		t.Fatalf("streamed = %q", chunks)
	}
}

func e25Scripts(calls []golden.Call) []string {
	scripts := make([]string, 0, len(calls))
	for _, call := range calls {
		scripts = append(scripts, call.Script)
	}

	return scripts
}

// TestE25RejectsShellMetacharacters keeps the path validation of the PHP
// helper in the port.
func TestE25RejectsShellMetacharacters(t *testing.T) {
	service := &containerfiles.Service{Container: "app-abc", Remote: &e25FakeRemote{}}

	for _, path := range []string{"/var/www/a;rm -rf /", "/var/www/$(id)", "/var/www/`id`", "/var/www/a|b", "/var/www/a>b", "/var/www/a\nb"} {
		if _, err := service.BuildListCommand(context.Background(), path); err == nil || !strings.Contains(err.Error(), "Shell metacharacters are not allowed") {
			t.Fatalf("%q: error = %v", path, err)
		}
	}

	if _, err := service.BuildChmodCommand(context.Background(), "/var/www/a", "99x"); !errors.Is(err, containerfiles.ErrInvalidMode) {
		t.Fatalf("mode error = %v", err)
	}
}
