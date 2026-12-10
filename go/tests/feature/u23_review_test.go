package feature_test

import (
	"context"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/filedownload"
	"app/internal/remotefs"
	"app/models"
)

func u23StorageEndpointForm(host string, changed bool) map[string]any {
	form := u23StorageForm()
	form["host"], form["endpointChanged"] = host, changed

	return form
}

func TestU23StorageEndpointRefusesInternalAddresses(t *testing.T) {
	app := u23App(t)
	tested := u23FakeConnection(t, nil)
	id := u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")
	owner := app.client.ActingAs(app.owner)

	for _, host := range []string{"db.private.example.com", "metadata.example.com", "169.254.169.254", "127.0.0.1", "localhost"} {
		owner.PostJSON("/storages", u23StorageEndpointForm(host, true)).AssertUnprocessable()
		owner.PatchJSON("/storages/u23-storage-0001", u23StorageEndpointForm(host, true)).AssertUnprocessable()
		owner.PostJSON("/storages/u23-storage-0001/test", u23StorageEndpointForm(host, true)).AssertUnprocessable()
	}
	if len(*tested) != 0 {
		t.Fatalf("connection tests = %d, want none for an internal endpoint", len(*tested))
	}
	if count, _ := model.Query[models.S3Storage]().Count(app.client.Context()); count != 1 {
		t.Fatalf("storages = %d, want the refused creates to save nothing", count)
	}
	saved, err := model.Find[models.S3Storage](app.client.Context(), id)
	if err != nil || *saved.Endpoint != "https://s3.example.com" {
		t.Fatalf("storage = %+v (%v), want the refused update to change nothing", saved, err)
	}

	response := owner.PostJSON("/storages", u23StorageEndpointForm("metadata.example.com", true))
	if !strings.Contains(response.Body, "link-local") {
		t.Fatalf("body = %s, want the link-local message", response.Body)
	}

	owner.WithoutRedirects().PostJSON("/storages", u23StorageEndpointForm("s3.example.net", true)).AssertRedirect("/storages/" + u23LastStorageUUID(t, app))
	if len(*tested) != 1 {
		t.Fatalf("connection tests = %d, want one for the public endpoint", len(*tested))
	}
}

func u23LastStorageUUID(t *testing.T, app u23Fixture) string {
	t.Helper()

	storage, err := model.Query[models.S3Storage]().OrderByDesc("id").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the last storage: %v", err)
	}

	return storage.UUID
}

func TestU23StorageMinioKeepsItsInternalHost(t *testing.T) {
	app := u23App(t)
	tested := u23FakeConnection(t, nil)
	endpoint, bucket := "http://coolify-minio:9000", "backups"
	for _, uuid := range []string{"minio", "not-minio"} {
		storage := models.S3Storage{
			UUID: uuid, Name: "Storage " + uuid, TeamID: 0, Region: "us-east-1", IsUsable: true, Endpoint: &endpoint, Bucket: &bucket,
			Key: crypt.NewEncrypted("AKIAEXAMPLEKEY"), Secret: crypt.NewEncrypted("top-secret-value"),
		}
		if err := model.Create(app.client.Context(), &storage); err != nil {
			t.Fatalf("seed %s: %v", uuid, err)
		}
	}
	owner := app.client.ActingAs(app.owner)
	form := u23StorageForm()
	form["scheme"], form["host"], form["port"], form["endpointChanged"], form["secret"] = "http", "coolify-minio", "9000", false, ""
	form["key"] = "AKIAEXAMPLEKEY"

	owner.From("/storages/minio").PatchJSON("/storages/minio", form).AssertRedirectBack()
	if len(*tested) != 1 {
		t.Fatalf("connection tests = %d, want the minio storage tested", len(*tested))
	}
	owner.PatchJSON("/storages/not-minio", form).AssertUnprocessable()
	form["host"], form["endpointChanged"] = "db.private.example.com", true
	owner.PatchJSON("/storages/minio", form).AssertUnprocessable()
}

func TestU23StorageCreateKeepsSkipTLSVerification(t *testing.T) {
	app := u23App(t)
	u23FakeConnection(t, nil)
	form := u23StorageForm()
	form["skipTlsVerification"] = true

	app.client.ActingAs(app.owner).WithoutRedirects().PostJSON("/storages", form)
	storage, err := model.Query[models.S3Storage]().WhereEq("name", "Offsite").First(app.client.Context())
	if err != nil {
		t.Fatalf("the storage was not saved: %v", err)
	}
	if !storage.SkipTLSVerification {
		t.Fatal("the create dropped the skip TLS verification setting")
	}
}

// u23FakeSFTP replaces the ssh client of the connection test. presented is
// the host key that the next connection shows; options records each call.
type u23FakeSFTP struct {
	presented *string
	options   *[]remotefs.SFTPOptions
}

func (f u23FakeSFTP) List(context.Context, string, bool) ([]remotefs.Entry, error) { return nil, nil }
func (f u23FakeSFTP) PresentedHostKey() string                                     { return *f.presented }
func (f u23FakeSFTP) Close() error                                                 { return nil }

func u23FakeSFTPServer(t *testing.T, key string) (*string, *[]remotefs.SFTPOptions) {
	t.Helper()

	presented, options := key, []remotefs.SFTPOptions{}
	previous := filedownload.U23NewSFTP
	filedownload.U23NewSFTP = func(o remotefs.SFTPOptions) filedownload.U23SFTP {
		options = append(options, o)

		return u23FakeSFTP{presented: &presented, options: &options}
	}
	t.Cleanup(func() { filedownload.U23NewSFTP = previous })

	return &presented, &options
}

func u23SFTPForm(host string) map[string]any {
	return map[string]any{
		"type": "sftp", "name": "Hetzner box", "description": "", "scheme": "https", "host": host, "port": "22", "path": "backups",
		"endpointChanged": true, "key": "backup-user", "secret": "box-password", "sftpAuth": "password", "privateKeyUuid": "",
	}
}

func u23StoredHostKey(t *testing.T, app u23Fixture, uuid string) string {
	t.Helper()

	value, err := db.Table("s3_storages").WhereEq("uuid", uuid).Value[*string](app.client.Context(), "sftp_host_key")
	if err != nil {
		t.Fatalf("read the host key: %v", err)
	}
	if value == nil {
		return ""
	}

	return *value
}

func TestU23SFTPHostKeyIsPinnedOnceAndNeverReplaced(t *testing.T) {
	app := u23App(t)
	presented, options := u23FakeSFTPServer(t, "ssh-ed25519 AAAAfirstkey")
	owner := app.client.ActingAs(app.owner)

	owner.WithoutRedirects().PostJSON("/storages", u23SFTPForm("box.example.net"))
	uuid := u23LastStorageUUID(t, app)
	if got := u23StoredHostKey(t, app, uuid); got != "ssh-ed25519 AAAAfirstkey" {
		t.Fatalf("host key after create = %q, want the presented key saved", got)
	}
	if got := (*options)[0].Address; got != "93.184.216.34" {
		t.Fatalf("SFTP address = %q, want the checked address", got)
	}

	// A second validation that meets another key keeps the saved key.
	*presented = "ssh-ed25519 AAAAsecondkey"
	form := u23SFTPForm("box.example.net")
	form["endpointChanged"], form["secret"] = false, ""
	owner.From("/storages/"+uuid).PostJSON("/storages/"+uuid+"/test", form).AssertRedirectBack()
	if got := u23StoredHostKey(t, app, uuid); got != "ssh-ed25519 AAAAfirstkey" {
		t.Fatalf("host key after a second test = %q, want the first key kept", got)
	}
	last := (*options)[len(*options)-1]
	if last.PinnedHostKey != "ssh-ed25519 AAAAfirstkey" {
		t.Fatalf("pinned host key = %q, want the saved key given to the client", last.PinnedHostKey)
	}

	// Testing another host never saves the key of that host.
	other := u23SFTPForm("other.example.net")
	other["secret"] = ""
	owner.From("/storages/"+uuid).PostJSON("/storages/"+uuid+"/test", other).AssertRedirectBack()
	if got := u23StoredHostKey(t, app, uuid); got != "ssh-ed25519 AAAAfirstkey" {
		t.Fatalf("host key after testing another host = %q, want the saved key kept", got)
	}

	// After a reset, the next validation saves the key the server shows now.
	owner.From("/storages/"+uuid).PostJSON("/storages/"+uuid+"/reset-host-key", map[string]any{}).AssertRedirectBack()
	if got := u23StoredHostKey(t, app, uuid); got != "" {
		t.Fatalf("host key after the reset = %q, want none", got)
	}
	owner.From("/storages/"+uuid).PostJSON("/storages/"+uuid+"/test", form).AssertRedirectBack()
	if got := u23StoredHostKey(t, app, uuid); got != "ssh-ed25519 AAAAsecondkey" {
		t.Fatalf("host key after the reset and a test = %q, want the new key", got)
	}
}

func TestU23SFTPHostKeyRaceKeepsTheSavedKey(t *testing.T) {
	app := u23App(t)
	u23FakeSFTPServer(t, "ssh-ed25519 AAAAracekey")
	endpoint := "sftp://box.example.net:22/backups"
	storage := models.S3Storage{
		Type: models.BackupStorageSftp, Name: "Box", Endpoint: &endpoint, Region: "us-east-1", IsUsable: true,
		Key: crypt.NewEncrypted("backup-user"), Secret: crypt.NewEncrypted("box-password"),
	}
	if err := model.Create(app.client.Context(), &storage); err != nil {
		t.Fatalf("seed the storage: %v", err)
	}
	// An admin saves a key while this test ran with the old row, which had none.
	if _, err := db.Table("s3_storages").WhereEq("id", storage.ID).Update(app.client.Context(), db.Values{"sftp_host_key": "ssh-ed25519 AAAAsavedkey"}); err != nil {
		t.Fatalf("save a host key: %v", err)
	}

	err := filedownload.U23TestConnection(app.client.Context(), &storage, true)
	if err == nil || !strings.Contains(err.Error(), "changed during the connection test") {
		t.Fatalf("err = %v, want the test to report the settings change", err)
	}
	if got := u23StoredHostKey(t, app, storage.UUID); got != "ssh-ed25519 AAAAsavedkey" {
		t.Fatalf("host key = %q, want the saved key kept", got)
	}

	// A background test refuses a storage that has no key yet.
	if _, err := db.Table("s3_storages").WhereEq("id", storage.ID).Update(app.client.Context(), db.Values{"sftp_host_key": nil}); err != nil {
		t.Fatalf("clear the host key: %v", err)
	}
	storage.SftpHostKey = nil
	if err := filedownload.U23TestConnection(app.client.Context(), &storage, false); err == nil || err.Error() != models.SftpHostKeyMissingMessage {
		t.Fatalf("err = %v, want the missing host key message", err)
	}
	if got := u23StoredHostKey(t, app, storage.UUID); got != "" {
		t.Fatalf("host key = %q, a background test must not save one", got)
	}
}

func TestU23DestinationsSkipBuildServers(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	commands := u23FakeServerOps(t, nil)
	// Server 1 becomes a dedicated build server; a second one deploys.
	if _, err := db.Table("server_settings").WhereEq("server_id", 1).Update(app.client.Context(), db.Values{"server_role": "build", "is_build_server": true}); err != nil {
		t.Fatalf("make server 1 a build server: %v", err)
	}
	if err := db.Table("servers").Insert(app.client.Context(), db.Values{
		"id": 3, "uuid": "u23-server-3", "name": "deploy-server", "ip": "10.0.0.3", "team_id": 0, "private_key_id": 1,
	}); err != nil {
		t.Fatalf("seed the deployment server: %v", err)
	}
	if err := db.Table("server_settings").Insert(app.client.Context(), db.Values{"id": 3, "server_id": 3, "is_reachable": true, "is_usable": true, "server_role": "both"}); err != nil {
		t.Fatalf("seed the settings: %v", err)
	}
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/destinations").AssertOK().AssertInertia("Destination/Index")
	if strings.Contains(page.Body, "u23-server-1") || !strings.Contains(page.Body, "u23-server-3") {
		t.Fatalf("the server options must list the deployment server and not the build server: %s", page.Body)
	}
	owner.PostJSON("/destinations", u23DestinationForm("u23-server-1", "build-net", "build-net")).AssertNotFound()
	if n, _ := model.Query[models.StandaloneDocker]().Count(app.client.Context()); n != 0 || len(*commands) != 0 {
		t.Fatalf("destinations = %d, commands = %v, want a build server to get none", n, *commands)
	}
	owner.WithoutRedirects().PostJSON("/destinations", u23DestinationForm("u23-server-3", "deploy-net", "deploy-net"))
	if n, _ := model.Query[models.StandaloneDocker]().Count(app.client.Context()); n != 1 {
		t.Fatalf("destinations = %d, want one on the deployment server", n)
	}
}

func TestU23SharedLockedEditKeepsMultilineAndLiteral(t *testing.T) {
	app := u23App(t)
	id := u23SeedVariable(t, app, "team", 0, 0, "API_SECRET", "locked-secret-value", true)
	form := u23VariableForm("API_SECRET", "")
	form["isMultiline"], form["isLiteral"] = true, true

	app.client.ActingAs(app.owner).From("/shared-variables/team").PatchJSON("/shared-variables/team/variables/"+u23ID(id), form).AssertRedirectBack()
	variable, err := model.Find[models.SharedEnvironmentVariable](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !variable.IsMultiline || !variable.IsLiteral || !variable.IsShownOnce || variable.Value.Value != "locked-secret-value" {
		t.Fatalf("variable = %+v, want multiline and literal saved with the lock and value kept", variable)
	}
}
