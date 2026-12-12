package feature_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/handlers/databases"
	"app/internal/containerfiles"
	"app/internal/filedownload"
	"app/internal/remotefs"
	"app/internal/secretmanagers"
	"app/jobs"
	"app/models"
)

// These tests are the U-07b gate on the Go side: the restore from a backup
// storage, and the SFTP, FTPS and WebDAV copies of a backup on download and on
// delete. The storage servers are fakes: an httptest S3 endpoint and an
// in-memory filesystem in place of the file protocols.

const (
	u07bBase   = "/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups"
	u07bFile   = "/data/coolify/backups/databases/team-0/app-u06-postgres-0001/dump.sql"
	u07bDumpOf = "-- restore me\n"
)

// u07bRemote records what the restore sends to the database server.
type u07bRemote struct {
	mu     sync.Mutex
	lines  []string
	inputs []string
}

func (r *u07bRemote) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, strings.Join(lines, "\n"))

	return "", nil
}

func (r *u07bRemote) RunCommand(_ context.Context, command, input string, _ containerfiles.RemoteOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, command)
	r.inputs = append(r.inputs, input)

	return "", nil
}

func (r *u07bRemote) Upload(context.Context, string, string) error { return nil }

func (r *u07bRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

func u07bFakeRemote(t *testing.T) *u07bRemote {
	t.Helper()

	remote := &u07bRemote{}
	previous := databases.U07RemoteFor
	databases.U07RemoteFor = func(context.Context, *models.Server) (containerfiles.Remote, error) { return remote, nil }
	t.Cleanup(func() { databases.U07RemoteFor = previous })

	return remote
}

// u07bPolicy makes the test hosts resolve to one address under a policy.
func u07bPolicy(t *testing.T, policy secretmanagers.URLPolicy, address string) {
	t.Helper()

	previousResolver, previousPolicy := filedownload.U23Resolver, filedownload.U23Policy
	filedownload.U23Resolver = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(address)}, nil
	}
	filedownload.U23Policy = func(context.Context) secretmanagers.URLPolicy { return policy }
	t.Cleanup(func() { filedownload.U23Resolver, filedownload.U23Policy = previousResolver, previousPolicy })
}

type u07bS3 struct {
	mu       sync.Mutex
	requests []string
}

func (s *u07bS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, request.Method+" "+request.URL.Path)
	s.mu.Unlock()
	if !strings.HasSuffix(request.URL.Path, "/dump.sql") {
		http.NotFound(writer, request)

		return
	}
	writer.Header().Set("Content-Length", strconv.Itoa(len(u07bDumpOf)))
	writer.WriteHeader(http.StatusOK)
}

func u07bAddS3Storage(t *testing.T, client *laraveltest.Client, server *httptest.Server, host string) models.S3Storage {
	t.Helper()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + host + ":" + port
	storage := models.S3Storage{
		ID: 2, UUID: "u07b-s3-0001", Name: "Fake S3", TeamID: 0, IsUsable: true,
		Bucket: u07PtrString("u07b-bucket"), Endpoint: &endpoint, Region: "us-east-1", UsePathStyleEndpoint: true,
	}
	if err := model.Create(client.Context(), &storage); err != nil {
		t.Fatalf("seed the S3 storage: %v", err)
	}

	return storage
}

func TestU07bTheImportRestoresFromAStorage(t *testing.T) {
	client, user := u07Client(t)
	remote := u07bFakeRemote(t)
	s3 := &u07bS3{}
	server := httptest.NewServer(s3)
	t.Cleanup(server.Close)
	u07bPolicy(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"s3.example.test"}}, "127.0.0.1")
	u07bAddS3Storage(t, client, server, "s3.example.test")

	check := client.ActingAs(user).Post(u07bBase+"/import/check", url.Values{
		"s3_storage_uuid": {"u07b-s3-0001"}, "path": {u07bFile},
	})
	check.AssertOK()
	if !strings.Contains(check.Body, `"size":`+strconv.Itoa(len(u07bDumpOf))) {
		t.Fatalf("check body = %s, want the size of the object", check.Body)
	}

	response := client.ActingAs(user).WithoutRedirects().Post(u07bBase+"/import", url.Values{
		"source": {"s3"}, "s3_storage_uuid": {"u07b-s3-0001"}, "path": {u07bFile}, "password": {u06Password},
	})
	if response.Status != 302 || response.Header.Get("Location") != u07bBase {
		t.Fatalf("status = %d, location = %q: %s", response.Status, response.Header.Get("Location"), response.Body)
	}
	if len(s3.requests) < 2 || !strings.HasPrefix(s3.requests[0], "HEAD /u07b-bucket/") {
		t.Fatalf("the storage got %v, want HEAD requests for the object", s3.requests)
	}
	all := strings.Join(remote.lines, "\n")
	for _, want := range []string{"mc cp", "s3temp/u07b-bucket/" + strings.TrimLeft(u07bFile, "/"), "/tmp/restore"} {
		if !strings.Contains(all, want) {
			t.Fatalf("the server did not get %q:\n%s", want, all)
		}
	}
	if len(remote.inputs) == 0 || !strings.Contains(remote.inputs[0], "\n") {
		t.Fatalf("the credentials did not go over stdin: %q", remote.inputs)
	}
}

func TestU07bTheImportRefusesAStorageAtADisallowedAddress(t *testing.T) {
	client, user := u07Client(t)
	remote := u07bFakeRemote(t)
	s3 := &u07bS3{}
	server := httptest.NewServer(s3)
	t.Cleanup(server.Close)
	u07bPolicy(t, secretmanagers.URLPolicy{}, "10.0.0.5")
	u07bAddS3Storage(t, client, server, "internal.example.test")

	client.ActingAs(user).
		From(u07bBase).
		Post(u07bBase+"/import", url.Values{
			"source": {"s3"}, "s3_storage_uuid": {"u07b-s3-0001"}, "path": {u07bFile}, "password": {u06Password},
		}).
		AssertRedirectBackWithErrors("import")
	client.ActingAs(user).Post(u07bBase+"/import/check", url.Values{
		"s3_storage_uuid": {"u07b-s3-0001"}, "path": {u07bFile},
	}).AssertUnprocessable()
	if len(s3.requests) != 0 || len(remote.lines) != 0 {
		t.Fatalf("the refused storage got %v, the server got %v", s3.requests, remote.lines)
	}
}

func TestU07bTheImportRefusesAStorageOfAnotherTeam(t *testing.T) {
	client, user := u07Client(t)
	u07bFakeRemote(t)
	server := httptest.NewServer(&u07bS3{})
	t.Cleanup(server.Close)
	u07bPolicy(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"s3.example.test"}}, "127.0.0.1")
	storage := u07bAddS3Storage(t, client, server, "s3.example.test")
	if err := model.Update(client.Context(), &storage, db.Values{"team_id": 1}); err != nil {
		t.Fatalf("move the storage: %v", err)
	}

	client.ActingAs(user).
		From(u07bBase).
		Post(u07bBase+"/import", url.Values{
			"source": {"s3"}, "s3_storage_uuid": {"u07b-s3-0001"}, "path": {u07bFile}, "password": {u06Password},
		}).
		AssertRedirectBackWithErrors("import")
}

// u07bFilesystem is an SFTP storage in memory.
type u07bFilesystem struct {
	remotefs.Filesystem
	mu        sync.Mutex
	files     map[string]string
	deleted   []string
	failDelet bool
}

func (f *u07bFilesystem) Stat(_ context.Context, name string) (*remotefs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	content, ok := f.files[name]
	if !ok {
		return nil, nil
	}
	size := int64(len(content))

	return &remotefs.Entry{Path: name, Type: remotefs.EntryFile, Size: &size}, nil
}

func (f *u07bFilesystem) Size(ctx context.Context, name string) (int64, error) {
	entry, err := f.Stat(ctx, name)
	if err != nil || entry == nil {
		return 0, errors.New("no such file")
	}

	return *entry.Size, nil
}

func (f *u07bFilesystem) Download(_ context.Context, name string, dst io.Writer, _ int64) error {
	f.mu.Lock()
	content, ok := f.files[name]
	f.mu.Unlock()
	if !ok {
		return errors.New("no such file")
	}
	_, err := io.WriteString(dst, content)

	return err
}

func (f *u07bFilesystem) Delete(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDelet {
		return errors.New("permission denied")
	}
	f.deleted = append(f.deleted, name)
	delete(f.files, name)

	return nil
}

// u07bSFTPCopy turns the seeded storage into an SFTP storage that holds the
// backup of the seeded execution, and the execution into one without a local
// file.
func u07bSFTPCopy(t *testing.T, client *laraveltest.Client) *u07bFilesystem {
	t.Helper()

	ctx := client.Context()
	storage, err := model.Find[models.S3Storage](ctx, 1)
	if err != nil {
		t.Fatalf("load the storage: %v", err)
	}
	endpoint := "sftp://sftp.example.test:22/backups"
	if err := model.Update(ctx, &storage, db.Values{"type": "sftp", "endpoint": endpoint}); err != nil {
		t.Fatalf("make the storage SFTP: %v", err)
	}
	execution, err := model.Find[models.ScheduledDatabaseBackupExecution](ctx, 1)
	if err != nil {
		t.Fatalf("load the execution: %v", err)
	}
	if err := model.Update(ctx, &execution, db.Values{"filename": u07bFile, "local_storage_deleted": true}); err != nil {
		t.Fatalf("set the file name: %v", err)
	}
	filesystem := &u07bFilesystem{files: map[string]string{strings.TrimLeft(u07bFile, "/"): u07bDumpOf}}
	previous := filedownload.U07bOpenFilesystem
	filedownload.U07bOpenFilesystem = func(context.Context, *models.S3Storage) (remotefs.Filesystem, func(), error) {
		return filesystem, func() {}, nil
	}
	t.Cleanup(func() { filedownload.U07bOpenFilesystem = previous })

	return filesystem
}

func TestU07bADownloadStreamsAnSFTPCopy(t *testing.T) {
	client, user := u07Client(t)
	u07bSFTPCopy(t, client)

	response := client.ActingAs(user).Get("/download/backup/1").AssertOK()
	if response.Body != u07bDumpOf {
		t.Fatalf("body = %q, want the stored file", response.Body)
	}
	if length := response.Header.Get("Content-Length"); length != strconv.Itoa(len(u07bDumpOf)) {
		t.Fatalf("Content-Length = %q", length)
	}
	if disposition := response.Header.Get("Content-Disposition"); !strings.Contains(disposition, `filename="dump.sql"`) {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
}

func TestU07bADownloadWithoutTheCopyIs404(t *testing.T) {
	client, user := u07Client(t)
	filesystem := u07bSFTPCopy(t, client)
	filesystem.files = map[string]string{}

	client.ActingAs(user).Get("/download/backup/1").AssertNotFound()
}

func TestU07bDeletingAScheduleRemovesTheRemoteCopies(t *testing.T) {
	client, user := u07Client(t)
	filesystem := u07bSFTPCopy(t, client)

	response := client.ActingAs(user).WithoutRedirects().Post(u07bBase+"/delete", url.Values{
		"backup": {"u07-schedule-0001"}, "delete_associated_backups_s3": {"1"}, "password": {u06Password},
	})
	if response.Status != 302 {
		t.Fatalf("status = %d: %s", response.Status, response.Body)
	}
	if len(filesystem.deleted) != 1 || filesystem.deleted[0] != strings.TrimLeft(u07bFile, "/") {
		t.Fatalf("deleted = %v, want the backup file", filesystem.deleted)
	}
	if _, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u07-schedule-0001").First(client.Context()); err == nil {
		t.Fatal("the schedule still exists")
	}
}

func TestU07bAFailedRemoteDeleteKeepsTheSchedule(t *testing.T) {
	client, user := u07Client(t)
	filesystem := u07bSFTPCopy(t, client)
	filesystem.failDelet = true

	response := client.ActingAs(user).WithoutRedirects().Post(u07bBase+"/delete", url.Values{
		"backup": {"u07-schedule-0001"}, "delete_associated_backups_s3": {"1"}, "password": {u06Password},
	})
	if response.Status != 302 {
		t.Fatalf("status = %d: %s", response.Status, response.Body)
	}
	if _, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u07-schedule-0001").First(client.Context()); err != nil {
		t.Fatalf("the schedule was deleted although its copy stays: %v", err)
	}
}

func TestU07bDeletingAScheduleWithoutTheOptionKeepsTheRemoteCopies(t *testing.T) {
	client, user := u07Client(t)
	filesystem := u07bSFTPCopy(t, client)

	client.ActingAs(user).WithoutRedirects().Post(u07bBase+"/delete", url.Values{
		"backup": {"u07-schedule-0001"}, "password": {u06Password},
	})
	if len(filesystem.deleted) != 0 {
		t.Fatalf("deleted = %v, want none", filesystem.deleted)
	}
}

// The REST import job lists the files of a SQLite database, as the form does;
// without them every SQLite restore is refused.
func TestU07bTheImportJobListsTheFilesOfASQLiteDatabase(t *testing.T) {
	client, _ := u07Client(t)

	resource, err := jobs.X04cDatabaseImport{ResourceKind: "database", ResourceUUID: "u06-sqlite-0001"}.Resolve(client.Context())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(resource.SQLiteFiles) != 1 || resource.SQLiteFiles[0] != "app.sqlite" {
		t.Fatalf("SQLite files = %v, want [app.sqlite]", resource.SQLiteFiles)
	}
}
