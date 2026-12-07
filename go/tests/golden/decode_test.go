package golden_test

import (
	"reflect"
	"strings"
	"testing"

	"app/tests/golden"
)

// The decoder paths that the committed fixtures do not reach: stdin writes, scp uploads, quoted paths,
// local processes and writes into the deployment helper container.
func TestDecodeTurnsEachTransportIntoCallsAndFiles(t *testing.T) {
	ssh := "timeout 30 ssh -i /key -o ControlPath='/mux sock' -- 'ubuntu'@'10.0.0.1'"
	batch := `'sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"'`
	script := "mkdir -p /data\n" +
		"echo 'YTogMQo=' | sudo base64 -d | sudo tee '/data/it'\\''s.yml' > /dev/null\n" +
		"echo 'line one\nit'\\''s two' | tee -a /data/notes.txt"

	transcript, err := golden.Decode([]golden.RecordedProcess{
		{Command: ssh + " " + batch, Input: text(script + "\n")},
		{Command: ssh + ` 'sudo tee '\''/etc/app.conf'\'' > /dev/null'`, Input: text("key=value\n")},
		{Command: ssh + " 'docker load'", Input: text("binary")},
		{
			Command: "timeout 30 scp -o X=1 -- '/tmp/coolify-upload-abc' 'ubuntu'@'10.0.0.1':'/data/page.html'",
			Uploads: map[string]string{"/tmp/coolify-upload-abc": "<h1>hi</h1>"},
		},
		{Command: "git ls-remote https://example.com/repo.git"},
	}, map[string]string{"10.0.0.1": "golden-server"})
	if err != nil {
		t.Fatal(err)
	}

	wantCalls := []golden.Call{
		{
			Via:  "batch",
			Host: "golden-server",
			Script: "mkdir -p /data\n" +
				"echo '<file /data/it's.yml>' | sudo base64 -d | sudo tee '/data/it'\\''s.yml' > /dev/null\n" +
				"echo '<file /data/notes.txt>' | tee -a /data/notes.txt",
		},
		{Via: "stdin", Host: "golden-server", Command: "sudo tee '/etc/app.conf' > /dev/null", Input: "<file /etc/app.conf>"},
		{Via: "stdin", Host: "golden-server", Command: "docker load", Input: "binary"},
		{Via: "scp", Host: "golden-server", Upload: "/data/page.html"},
		{Via: "local", Command: "git ls-remote https://example.com/repo.git"},
	}
	if !reflect.DeepEqual(transcript.Calls, wantCalls) {
		t.Fatalf("calls:\nwant %#v\ngot  %#v", wantCalls, transcript.Calls)
	}

	wantFiles := []golden.File{
		{Path: "golden-server:/data/it's.yml", Content: "a: 1\n"},
		{Path: "golden-server:/data/notes.txt", Content: "line one\nit's two\n"},
		{Path: "golden-server:/etc/app.conf", Content: "key=value\n"},
		{Path: "golden-server:/data/page.html", Content: "<h1>hi</h1>"},
	}
	if !reflect.DeepEqual(transcript.Files, wantFiles) {
		t.Fatalf("files:\nwant %#v\ngot  %#v", wantFiles, transcript.Files)
	}
}

func TestDecodeWritesIntoTheHelperContainerAsHelperFiles(t *testing.T) {
	ssh := "timeout 30 ssh -i /key -- 'ubuntu'@'10.0.0.1'"
	batch := `'sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"'`
	script := `sudo docker exec dep1 bash -c 'rm -f /artifacts/dep1/.env && echo '\''UE9SVD04MAo='\'' | base64 -d | tee /artifacts/dep1/.env > /dev/null'`

	transcript, err := golden.Decode([]golden.RecordedProcess{
		{Command: ssh + " " + batch, Input: text(script)},
		{
			Command: ssh + ` 'sudo docker exec -i dep1 tee /artifacts/dep1/docker-compose.yaml > /dev/null'`,
			Input:   text("services: {}\n"),
		},
	}, map[string]string{"10.0.0.1": "golden-server"})
	if err != nil {
		t.Fatal(err)
	}

	wantCalls := []golden.Call{
		{
			Via:    "batch",
			Host:   "golden-server",
			Script: `sudo docker exec dep1 bash -c 'rm -f /artifacts/dep1/.env && echo '\''<file /artifacts/dep1/.env>'\'' | base64 -d | tee /artifacts/dep1/.env > /dev/null'`,
		},
		{
			Via:     "stdin",
			Host:    "golden-server",
			Command: "sudo docker exec -i dep1 tee /artifacts/dep1/docker-compose.yaml > /dev/null",
			Input:   "<file /artifacts/dep1/docker-compose.yaml>",
		},
	}
	if !reflect.DeepEqual(transcript.Calls, wantCalls) {
		t.Fatalf("calls:\nwant %#v\ngot  %#v", wantCalls, transcript.Calls)
	}

	wantFiles := []golden.File{
		{Path: "helper:/artifacts/dep1/.env", Content: "PORT=80\n"},
		{Path: "helper:/artifacts/dep1/docker-compose.yaml", Content: "services: {}\n"},
	}
	if !reflect.DeepEqual(transcript.Files, wantFiles) {
		t.Fatalf("files:\nwant %#v\ngot  %#v", wantFiles, transcript.Files)
	}
}

func TestNormalizeReplacesGeneratedValuesByFirstAppearance(t *testing.T) {
	certificate := func(body string) string {
		return "-----BEGIN CERTIFICATE-----\n" + body + "\n-----END CERTIFICATE-----"
	}
	bcrypt := "$2y$10$" + strings.Repeat("a", 53)

	normalized := golden.Normalize(golden.Transcript{
		Calls: []golden.Call{{Via: "batch", Host: "h", Script: "docker network create net-zzz && echo net-yyy"}},
		Files: []golden.File{
			{Path: "h:/data/zzz/b.crt", Content: certificate("second")},
			{Path: "h:/data/a.crt", Content: certificate("first") + "\n" + certificate("second")},
			{Path: "h:/data/auth", Content: "user:" + bcrypt},
			{Path: "h:/artifacts/build.sh", Content: "docker build --build-arg 'COOLIFY_BUILD_SECRETS_HASH=" + strings.Repeat("0f", 32) + "' ."},
		},
	}, []string{"yyy", "zzz"})

	wantCalls := []golden.Call{{Via: "batch", Host: "h", Script: "docker network create net-<cuid:1> && echo net-<cuid:2>"}}
	if !reflect.DeepEqual(normalized.Calls, wantCalls) {
		t.Fatalf("calls:\nwant %#v\ngot  %#v", wantCalls, normalized.Calls)
	}

	wantFiles := map[string]string{
		"h:/artifacts/build.sh":  "docker build --build-arg 'COOLIFY_BUILD_SECRETS_HASH=<hash>' .",
		"h:/data/<cuid:1>/b.crt": "<pem:CERTIFICATE:1>",
		"h:/data/a.crt":          "<pem:CERTIFICATE:2>\n<pem:CERTIFICATE:1>",
		"h:/data/auth":           "user:<bcrypt>",
	}
	if len(normalized.Files) != len(wantFiles) {
		t.Fatalf("files: want %d, got %d", len(wantFiles), len(normalized.Files))
	}
	for _, file := range normalized.Files {
		if file.Content != wantFiles[file.Path] {
			t.Fatalf("files[%s]: want %q, got %q", file.Path, wantFiles[file.Path], file.Content)
		}
	}
}

func text(value string) *string {
	return &value
}
