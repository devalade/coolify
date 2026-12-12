package feature_test

import (
	"context"
	"encoding/base64"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/handlers/runtimeui"
	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/models"
)

// These tests are the U-10b gate: the file browser of an application, a
// database and a service. The server answers through a fake transport that
// records every command, so each test names the exact command that a click
// sends, and a refused request shows that no command ran.

const u10bContainer = u11Application + "-1001"

// u10bRemote is a container file system that answers the commands of the file
// browser and records them. Without a shell in the container, a listing only
// works through the helper container.
type u10bRemote struct {
	mutex    sync.Mutex
	commands []string
	uploads  []string
	noShell  bool
	files    map[string]string
	stream   string
}

const u10bListing = "directory\t4096\t1700000300\t755\troot\troot\t./logs\n" +
	"regular file\t12\t1700000200\t644\troot\troot\t./.env\n" +
	"regular file\t2048\t1700000100\t644\tapp\tapp\t./App.php\n" +
	"symbolic link\t9\t1700000050\t777\troot\troot\t./current\n" +
	"directory\t4096\t1700000000\t700\tapp\tapp\t./assets\n"

const u10bProcessStatus = "Uid:\t1000\t1000\t1000\t1000\nGid:\t1000\t1000\t1000\t1000\nGroups:\t1000 20\nCapPrm:\t0000000000000000\n"

func (r *u10bRemote) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	script := strings.Join(lines, "\n")
	r.mutex.Lock()
	r.commands = append(r.commands, script)
	r.mutex.Unlock()
	switch {
	case strings.Contains(script, "/proc/$(docker inspect"):
		return u10bProcessStatus, nil
	case strings.Contains(script, "WorkingDir"):
		return "/app\n", nil
	case strings.HasPrefix(script, "mktemp"):
		return "/tmp/coolify-upload-AbCdEfGhIj\n", nil
	case r.noShell && strings.Contains(script, "docker exec "):
		return "", &ssh.CommandError{ExitCode: 127, Stderr: "exec: \"sh\": executable file not found in $PATH"}
	case strings.Contains(script, "find . ! -name . -prune"):
		return u10bListing, nil
	case strings.Contains(script, "echo OK; base64 --"):
		for path, content := range r.files {
			if strings.Contains(script, "'"+path+"'") {
				return "OK\n" + base64.StdEncoding.EncodeToString([]byte(content)), nil
			}
		}

		return "BINARY\n", nil
	case strings.Contains(script, "du -sk"):
		if strings.Contains(script, "'/app/logs'") {
			return "dir 8\n", nil
		}
		if strings.Contains(script, "'/app/huge.bin'") {
			return "file 2147483648\n", nil
		}

		return "file 12\n", nil
	}

	return "", nil
}

func (r *u10bRemote) RunCommand(context.Context, string, string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *u10bRemote) Upload(_ context.Context, local, remote string) error {
	content, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	r.mutex.Lock()
	r.uploads = append(r.uploads, remote+"="+string(content))
	r.mutex.Unlock()

	return nil
}

func (r *u10bRemote) Stream(_ context.Context, lines []string, write func([]byte) error, _ containerfiles.RemoteOptions) error {
	r.mutex.Lock()
	r.commands = append(r.commands, strings.Join(lines, "\n"))
	r.mutex.Unlock()

	return write([]byte(r.stream))
}

func (r *u10bRemote) ran() []string {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return append([]string(nil), r.commands...)
}

func u10bUseRemote(t *testing.T) *u10bRemote {
	t.Helper()
	remote := &u10bRemote{files: map[string]string{"/app/.env": "APP_ENV=prod\n"}, stream: "file-bytes"}
	previous := runtimeui.U10bRemoteFor
	runtimeui.U10bRemoteFor = func(context.Context, *models.Server) (containerfiles.Remote, error) { return remote, nil }
	t.Cleanup(func() { runtimeui.U10bRemoteFor = previous })

	return remote
}

func u10bQuote(value string) string { return containerfiles.ShellArgument(value) }

// u10bExec is the command of docker exec for an inner shell script.
func u10bExec(container, inner string) string {
	return "docker exec " + u10bQuote(container) + " sh -c " + u10bQuote(inner)
}

func u10bFilesURL(kind, uuid, endpoint string) string {
	return u11Base(kind, uuid) + "/files/" + endpoint
}

func u10bBody(extra map[string]any, folder ...string) map[string]any {
	body := map[string]any{"container": u10bContainer, "path": "/app", "helper": false}
	if len(folder) > 0 {
		body["path"] = folder[0]
	}
	for key, value := range extra {
		body[key] = value
	}

	return body
}

func TestU10bTheFileBrowserListsTheRunningContainerInTheResourceFrame(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	app := u11Base("application", u11Application)

	client.ActingAs(user).Get(app+"/files").AssertOK().
		AssertInertia("Project/Application/Files").
		AssertProp("screen.application.uuid", u11Application).
		AssertProp("files.base", app)
	client.ActingAs(user).Get(u11Base("database", u11Database) + "/files").AssertOK().AssertInertia("Project/Database/Files")
	client.ActingAs(user).Get(u11Base("service", u11Service)+"/files").AssertOK().
		AssertInertia("Service/Files").
		AssertProp("files.base", u11Base("service", u11Service))

	// The container of a pull request preview is not listed, as in PHP.
	state := client.ActingAs(user).GetJSON(app+"/files/state").AssertOK().
		AssertJSONPath("containerRunning", true).
		AssertJSONPath("containers.0", u10bContainer).
		AssertJSONPath("container", u10bContainer).
		AssertJSONPath("path", "/app").
		AssertJSONPath("helper", false).
		AssertJSONPath("entries.0.name", "assets").
		AssertJSONPath("entries.1.name", "logs").
		AssertJSONPath("entries.2.name", ".env").
		AssertJSONPath("entries.3.name", "App.php").
		AssertJSONPath("entries.4.name", "current").
		AssertJSONPath("entries.4.type", "symlink").
		AssertJSONPath("entries.2.perms", "644").
		AssertJSONPath("entries.2.owner", "root")
	if strings.Contains(state.Body, "pr-7") {
		t.Fatalf("a pull request container is listed: %s", state.Body)
	}
	commands := remote.ran()
	if len(commands) != 2 || !strings.Contains(commands[0], "docker inspect --format '{{.Config.WorkingDir}}' '"+u10bContainer+"'") {
		t.Fatalf("the default folder was not the working directory: %v", commands)
	}
	wantList := u10bExec(u10bContainer, "command -v find >/dev/null && command -v stat >/dev/null || exit 127; cd '/app' 2>/dev/null || exit 0; find . ! -name . -prune -exec stat -c \"%F\t%s\t%Y\t%a\t%U\t%G\t%n\" -- {} + 2>/dev/null; exit 0")
	if commands[1] != "timeout -k 5s 30s "+wantList {
		t.Fatalf("list command =\n%s\nwant\n%s", commands[1], "timeout -k 5s 30s "+wantList)
	}

	client.ActingAs(user).GetJSON(app+"/files/state?container="+u10bContainer+"&path=/app&open=logs").AssertOK().
		AssertJSONPath("path", "/app/logs")
	client.ActingAs(user).GetJSON(app+"/files/state?container="+u10bContainer+"&path=/").AssertOK().
		AssertJSONPath("path", "/")

	db := client.ActingAs(user).GetJSON(u11Base("database", u11Database) + "/files/state").AssertOK()
	db.AssertJSONPath("containers.0", u11Database)
	svc := client.ActingAs(user).GetJSON(u11Base("service", u11Service) + "/files/state").AssertOK()
	svc.AssertJSONPath("containers.0", "web-"+u11Service)
}

func TestU10bAContainerWithoutAShellIsListedThroughTheHelper(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	remote.noShell = true
	app := u11Base("application", u11Application)

	client.ActingAs(user).GetJSON(app+"/files/state?container="+u10bContainer+"&path=/app").AssertOK().
		AssertJSONPath("helper", true).
		AssertJSONPath("shellUnavailable", false).
		AssertJSONPath("entries.0.name", "assets")
	joined := strings.Join(remote.ran(), "\n")
	for _, want := range []string{
		"docker run --rm --pid container:'" + u10bContainer + "' --user '1000:1000' --group-add '20' --cap-drop ALL",
		"--network none --ipc none --read-only --log-driver none --pids-limit 64 --label coolify.file-browser=true --entrypoint ''",
		"[ -x /proc/1/root/ ] || exit 126; ",
		"cd '\\''/proc/1/root/app'\\''",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the helper command lacks %q:\n%s", want, joined)
		}
	}

	// The helper resolves an absolute symlink in its own file system.
	for _, endpoint := range []string{"read", "download"} {
		before := len(remote.ran())
		client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, endpoint), u10bBody(map[string]any{"helper": true, "name": "current"})).
			AssertStatus(422).
			AssertJSONPath("error", "Symlinks cannot be opened in a container without a shell. Open the target path instead.")
		if endpoint == "download" && len(remote.ran()) < before {
			t.Fatal("unexpected")
		}
	}
	client.ActingAs(user).GetJSON(app + "/files/state?container=" + u10bContainer + "&path=/app&helper=1&open=current").AssertStatus(422)
	// A symlink in a container with a shell is opened as usual.
	remote.noShell = false
	client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "download"), u10bBody(map[string]any{"name": "current"})).AssertOK()
}

func TestU10bEveryActionSendsTheExactCommandOfPHP(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	post := func(endpoint string, extra map[string]any) *webtest.Response {
		return client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, endpoint), u10bBody(extra))
	}
	last := func() string {
		commands := remote.ran()

		return commands[len(commands)-1]
	}

	cases := []struct {
		endpoint string
		body     map[string]any
		message  string
		command  string
	}{
		{"mkdir", map[string]any{"name": "cache"}, "Folder created.", u10bExec(u10bContainer, "mkdir -p -- '/app/cache'")},
		{"create", map[string]any{"name": "new.txt"}, "File created.", u10bExec(u10bContainer, "[ -e '/app/new.txt' ] || : > '/app/new.txt'")},
		{"chmod", map[string]any{"name": ".env", "mode": "0600"}, "Permissions updated.", u10bExec(u10bContainer, "chmod 0600 -- '/app/.env'")},
		{"rename", map[string]any{"name": ".env", "newName": ".env.bak"}, "Renamed.", u10bExec(u10bContainer, "mv -- '/app/.env' '/app/.env.bak'")},
		{"delete", map[string]any{"name": "logs"}, "Deleted.", u10bExec(u10bContainer, "rm -rf -- '/app/logs'")},
		{"save", map[string]any{"name": ".env", "contentBase64": base64.StdEncoding.EncodeToString([]byte("A=1\n"))}, "Saved.", u10bExec(u10bContainer, "echo "+base64.StdEncoding.EncodeToString([]byte("A=1\n"))+" | base64 -d > '/app/.env'")},
	}
	for _, testCase := range cases {
		response := post(testCase.endpoint, testCase.body)
		if response.Status != 200 || !strings.Contains(response.Body, `"message":"`+testCase.message+`"`) {
			t.Fatalf("%s: status %d body %s", testCase.endpoint, response.Status, response.Body)
		}
		if got := last(); got != testCase.command {
			t.Fatalf("%s sent\n%s\nwant\n%s", testCase.endpoint, got, testCase.command)
		}
	}

	read := client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "read"), u10bBody(map[string]any{"name": ".env"})).AssertOK().
		AssertJSONPath("content", "APP_ENV=prod\n").
		AssertJSONPath("path", "/app/.env").
		AssertJSONPath("language", "ini")
	_ = read
	wantRead := "timeout -k 5s 30s " + u10bExec(u10bContainer, "[ -f '/app/.env' ] && [ -r '/app/.env' ] || exit 1; sz=$(stat -Lc %s -- '/app/.env') || exit 1; "+
		`if [ "$sz" -gt 5242880 ]; then echo TOOBIG; exit 0; fi; `+
		"if [ -s '/app/.env' ] && ! grep -qI '' -- '/app/.env'; then echo BINARY; exit 0; fi; echo OK; base64 -- '/app/.env' || exit 1")
	if last() != wantRead {
		t.Fatalf("read command:\n%s\nwant\n%s", last(), wantRead)
	}
	// A binary file is refused with the message of PHP.
	client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "read"), u10bBody(map[string]any{"name": "logo.png"})).
		AssertStatus(422).
		AssertJSONPath("error", "Can't edit this file - it's binary or larger than 5 MB. Download it instead.")
	// A content larger than the editor can open is not saved.
	client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "save"), u10bBody(map[string]any{"name": "big", "contentBase64": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", containerfiles.MaxContentSize+1)))})).
		AssertStatus(422)

	// Content above 64 KiB goes through the staging upload, not one argument.
	large := strings.Repeat("x", containerfiles.MaxInlineWriteSize+1)
	if status := post("save", map[string]any{"name": "large.txt", "contentBase64": base64.StdEncoding.EncodeToString([]byte(large))}).Status; status != 200 {
		t.Fatalf("large save: %d", status)
	}
	if len(remote.uploads) != 1 || remote.uploads[0] != "/tmp/coolify-upload-AbCdEfGhIj/upload="+large {
		t.Fatalf("the large content was not staged: %d uploads", len(remote.uploads))
	}
	if !strings.HasPrefix(last(), "rm -rf '/tmp/coolify-upload-AbCdEfGhIj'") {
		t.Fatalf("the staging directory was not removed: %s", last())
	}

	// A mode that is not octal never reaches the container.
	before := len(remote.ran())
	for _, mode := range []string{"u+x", "999", "12", "07777", "644; id"} {
		if status := post("chmod", map[string]any{"name": ".env", "mode": mode}).Status; status != 422 {
			t.Fatalf("mode %q: status %d", mode, status)
		}
	}
	if len(remote.ran()) != before {
		t.Fatalf("a bad mode ran a command: %v", remote.ran()[before:])
	}
}

func TestU10bAPathCannotEscapeTheFolderOrReachTheShell(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)

	names := []string{"", ".", "..", "../etc/passwd", "a/b", "/etc/passwd", "..\\x", "a\\b", "evil\x00.txt", "a;b", "$(id)", "`id`", "a|b", "a&b", "a>b", "a<b", "a\nb", "${HOME}"}
	for _, endpoint := range []string{"mkdir", "create", "chmod", "rename", "delete", "read", "save", "download"} {
		for _, name := range names {
			body := u10bBody(map[string]any{"name": name, "mode": "644", "newName": "ok.txt", "contentBase64": "eA=="})
			client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, endpoint), body).AssertStatus(422)
		}
	}
	for _, newName := range []string{"", "..", "../x", "/x", "a;b"} {
		body := u10bBody(map[string]any{"name": "ok.txt", "newName": newName})
		client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "rename"), body).AssertStatus(422)
	}
	for _, folder := range []string{"", "app", "../etc", "/app/../etc", "/..", "/app/..", "/app;id", "/app$(id)", "/a`id`", "/a|b", "/a\x00b"} {
		body := u10bBody(map[string]any{"path": folder, "name": "x.txt"})
		client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "delete"), body).AssertStatus(422)
		client.ActingAs(user).GetJSON(u11Base("application", u11Application) + "/files/state?container=" + u10bContainer + "&path=" + urlEscape(folder) + "&open=").AssertStatus(map[bool]int{true: 200, false: 422}[folder == ""])
	}
	client.ActingAs(user).GetJSON(u11Base("application", u11Application) + "/files/state?container=" + u10bContainer + "&path=/app&open=..").AssertStatus(422)
	client.ActingAs(user).GetJSON(u11Base("application", u11Application) + "/files/state?container=" + u10bContainer + "&path=/app&open=a/b").AssertStatus(422)

	for _, command := range remote.ran() {
		if strings.Contains(command, "rm -rf") || strings.Contains(command, "mv --") || strings.Contains(command, "chmod") || strings.Contains(command, "mkdir") {
			t.Fatalf("a refused request ran a command: %s", command)
		}
	}
}

func urlEscape(value string) string {
	return strings.NewReplacer("%", "%25", " ", "%20", "&", "%26", "+", "%2B", "\x00", "%00", "\n", "%0A", "`", "%60", "|", "%7C", ";", "%3B", "$", "%24").Replace(value)
}

func TestU10bOnlyTheRunningContainersOfTheResourceAreReachable(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)

	for _, container := range []string{"coolify-proxy", u11Application + "-pr-7-2002", "a b; id", "", u11Database} {
		client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "delete"), u10bBody(map[string]any{"container": container, "name": "x"})).
			AssertStatus(409).
			AssertJSONPath("error", "Container is not running.")
		client.ActingAs(user).GetJSON(u11Base("application", u11Application) + "/files/state?container=" + urlEscape(container) + "&path=/app").
			AssertStatus(map[bool]int{true: 200, false: 409}[container == ""])
	}
	for _, command := range remote.ran() {
		if strings.Contains(command, "rm -rf") {
			t.Fatalf("a foreign container was changed: %s", command)
		}
	}

	// A resource that is stopped has no container to open.
	if _, err := db.Table("applications").WhereEq("uuid", u11Application).Update(client.Context(), db.Values{"status": "exited:unhealthy"}); err != nil {
		t.Fatalf("stop the application: %v", err)
	}
	client.ActingAs(user).GetJSON(u11Base("application", u11Application)+"/files/state").AssertOK().
		AssertJSONPath("containerRunning", false)
	client.ActingAs(user).PostJSON(u10bFilesURL("application", u11Application, "mkdir"), u10bBody(map[string]any{"name": "x"})).AssertStatus(409)
}

func TestU10bOnlyAdminsOfTheTeamOfTheResourceUseTheFileBrowser(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	member, err := model.Query[models.User]().WhereEq("email", "member@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	now := time.Now().UTC()
	u11Insert(t, client.Context(), "teams", db.Values{"id": 5, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now})
	u11Insert(t, client.Context(), "users", db.Values{
		"id": 9, "name": "Olive Other", "email": "olive@example.com", "password": "x",
		"current_team_id": 5, "email_verified_at": now, "created_at": now, "updated_at": now,
	})
	u11Insert(t, client.Context(), "team_user", db.Values{"team_id": 5, "user_id": 9, "role": "owner", "created_at": now, "updated_at": now})
	stranger, err := model.Query[models.User]().WhereEq("email", "olive@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the stranger: %v", err)
	}

	for _, kind := range [][2]string{{"application", u11Application}, {"database", u11Database}, {"service", u11Service}} {
		base := u11Base(kind[0], kind[1])
		// A member of the team does not pass the terminal gate.
		client.ActingAs(&member).Get(base + "/files").AssertForbidden()
		client.ActingAs(&member).GetJSON(base + "/files/state").AssertForbidden()
		for _, endpoint := range []string{"mkdir", "create", "chmod", "rename", "delete", "read", "save", "download"} {
			client.ActingAs(&member).PostJSON(base+"/files/"+endpoint, u10bBody(map[string]any{"name": "x"})).AssertForbidden()
		}
		client.ActingAs(&member).Upload(base+"/files/upload", url.Values{"container": {u10bContainer}, "path": {"/app"}},
			webtest.File{Field: "file", Name: "a.txt", Content: []byte("a")}).AssertForbidden()
		client.ActingAs(&member).Get(base + "/files/download/anything").AssertForbidden()
		client.ActingAs(&member).GetJSON(base + "/files/download-status/anything").AssertForbidden()

		// An owner of another team does not see the resource at all.
		client.ActingAs(&stranger).Get(base + "/files").AssertNotFound()
		client.ActingAs(&stranger).GetJSON(base + "/files/state").AssertNotFound()
		for _, endpoint := range []string{"mkdir", "create", "chmod", "rename", "delete", "read", "save", "download"} {
			client.ActingAs(&stranger).PostJSON(base+"/files/"+endpoint, u10bBody(map[string]any{"name": "x"})).AssertNotFound()
		}
		client.ActingAs(&stranger).Upload(base+"/files/upload", url.Values{"container": {u10bContainer}, "path": {"/app"}},
			webtest.File{Field: "file", Name: "a.txt", Content: []byte("a")}).AssertNotFound()
	}
	client.ActingAs(user).Get(u11Base("application", "missing") + "/files").AssertNotFound()
	for _, command := range remote.ran() {
		if strings.Contains(command, "rm -rf") || strings.Contains(command, "mkdir") {
			t.Fatalf("a refused user changed the container: %s", command)
		}
	}
}

func TestU10bAnUploadGoesThroughTheStagingDirectoryAndTheBudget(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	target := u10bFilesURL("application", u11Application, "upload")
	fields := url.Values{"container": {u10bContainer}, "path": {"/app"}}

	client.ActingAs(user).Upload(target, fields, webtest.File{Field: "file", Name: "config.yml", Content: []byte("a: 1\n")}).
		AssertOK().AssertJSONPath("message", "Uploaded.")
	if len(remote.uploads) != 1 || remote.uploads[0] != "/tmp/coolify-upload-AbCdEfGhIj/upload=a: 1\n" {
		t.Fatalf("uploads = %q", remote.uploads)
	}
	commands := remote.ran()
	if commands[0] != "mktemp -d /tmp/coolify-upload-XXXXXXXXXX" ||
		commands[1] != "docker cp '/tmp/coolify-upload-AbCdEfGhIj/upload' '"+u10bContainer+":/app/config.yml'" ||
		commands[2] != "rm -rf '/tmp/coolify-upload-AbCdEfGhIj'" {
		t.Fatalf("upload commands = %q", commands)
	}

	// The name of the file never leaves the folder.
	for _, name := range []string{"..", "...", "a;b.txt", "$(id).txt"} {
		client.ActingAs(user).Upload(target, fields, webtest.File{Field: "file", Name: name, Content: []byte("x")}).AssertStatus(422)
	}
	client.ActingAs(user).Upload(target, url.Values{"container": {u10bContainer}, "path": {"/app/../etc"}}, webtest.File{Field: "file", Name: "x.txt", Content: []byte("x")}).AssertStatus(422)
	client.ActingAs(user).Upload(target, url.Values{"container": {"coolify-proxy"}, "path": {"/app"}}, webtest.File{Field: "file", Name: "x.txt", Content: []byte("x")}).AssertStatus(409)
	if len(remote.uploads) != 1 {
		t.Fatalf("a refused upload reached the server: %q", remote.uploads)
	}

	// The upload counts against the hourly budget of the user (LimitLivewireUploads).
	ctx := client.Context()
	if err := cache.Put(ctx, "livewire-uploads:user:1", int64(1024*1024*1024), time.Hour); err != nil {
		t.Fatalf("fill the budget: %v", err)
	}
	client.ActingAs(user).Upload(target, fields, webtest.File{Field: "file", Name: "late.txt", Content: []byte("x")}).
		AssertStatus(429).
		AssertJSONPath("error", "Upload limit reached. Try again later.")
	if len(remote.uploads) != 1 {
		t.Fatalf("an upload over the budget reached the server: %q", remote.uploads)
	}
}

func TestU10bADownloadIsALinkForOneUserThatWorksOnce(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	remote := u10bUseRemote(t)
	app := u11Base("application", u11Application)

	file := client.ActingAs(user).PostJSON(app+"/files/download", u10bBody(map[string]any{"name": ".env"})).AssertOK().
		AssertJSONPath("status", "ready")
	token := jsonString(t, file.Body, "token")
	stream := client.ActingAs(user).Get(app+"/files/download/"+token).AssertOK().
		AssertHeader("Content-Disposition", `attachment; filename=".env"`).
		AssertHeader("X-Accel-Buffering", "no")
	if stream.Body != "file-bytes" {
		t.Fatalf("the file was %q", stream.Body)
	}
	if got := remote.ran()[len(remote.ran())-1]; got != "docker exec '"+u10bContainer+"' cat -- '/app/.env'" {
		t.Fatalf("download command: %s", got)
	}
	client.ActingAs(user).Get(app + "/files/download/" + token).AssertNotFound()

	// A folder is a .tar.gz.
	folder := client.ActingAs(user).PostJSON(app+"/files/download", u10bBody(map[string]any{"name": "logs"})).AssertOK()
	client.ActingAs(user).Get(app+"/files/download/"+jsonString(t, folder.Body, "token")).AssertOK().
		AssertHeader("Content-Disposition", `attachment; filename="logs.tar.gz"`)
	if got := remote.ran()[len(remote.ran())-1]; got != "docker exec '"+u10bContainer+"' tar czf - -C '/app/logs' ." {
		t.Fatalf("folder download command: %s", got)
	}

	// Another user, another resource and a made-up token get nothing.
	other := client.ActingAs(user).PostJSON(app+"/files/download", u10bBody(map[string]any{"name": ".env"}))
	otherToken := jsonString(t, other.Body, "token")
	member, err := model.Query[models.User]().WhereEq("email", "member@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).Get(app + "/files/download/" + otherToken).AssertForbidden()
	client.ActingAs(user).Get(u11Base("database", u11Database) + "/files/download/" + otherToken).AssertNotFound()
	client.ActingAs(user).Get(app + "/files/download/" + otherToken).AssertNotFound()
	client.ActingAs(user).Get(app + "/files/download/not-a-token").AssertNotFound()

	// A file above the limit is refused with the size of the limit.
	client.ActingAs(user).PostJSON(app+"/files/download", u10bBody(map[string]any{"name": "huge.bin"})).
		AssertStatus(422).
		AssertJSONPath("error", "This file is larger than 1 GB and cannot be downloaded here. Use the terminal or a volume backup instead.")
}

func jsonString(t *testing.T, body, key string) string {
	t.Helper()
	marker := `"` + key + `":"`
	start := strings.Index(body, marker)
	if start < 0 {
		t.Fatalf("no %s in %s", key, body)
	}
	rest := body[start+len(marker):]

	return rest[:strings.Index(rest, `"`)]
}

func TestU10bTheGuessedLanguageFollowsTheNameOfTheFile(t *testing.T) {
	for name, want := range map[string]string{
		"app.py": "python", "Dockerfile": "dockerfile", ".env": "ini", ".env.local": "ini", "config.YML": "yaml",
		".bashrc": "shell", "README.md": "markdown", "data.bin": "", "noextension": "",
	} {
		if got := runtimeui.U10bGuessLanguage(name); got != want {
			t.Errorf("language of %s = %q, want %q", name, got, want)
		}
	}
}

func urlValues(pairs ...string) url.Values {
	values := url.Values{}
	for index := 0; index+1 < len(pairs); index += 2 {
		values.Set(pairs[index], pairs[index+1])
	}

	return values
}

func uploadFile(name, content string) webtest.File {
	return webtest.File{Field: "file", Name: name, Content: []byte(content)}
}
