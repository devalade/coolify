package feature_test

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/commands"
	"app/handlers/databases"
	"app/internal/avatar"
	"app/internal/containerfiles"
	dbimport "app/internal/database"
	"app/models"
)

// U-27 review fixes: the cleanup tick, the owner of an upload, the staged file
// of an import, and the re-encoding of project icons.

func (f u27Fixture) age(t *testing.T, path string, age time.Duration) {
	t.Helper()

	modified := time.Now().Add(-age)
	if err := filepath.WalkDir(path, func(entry string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		return os.Chtimes(entry, modified, modified)
	}); err != nil {
		t.Fatalf("age %s: %v", path, err)
	}
}

func TestU27TheHourlyCleanupClearsAbandonedUploads(t *testing.T) {
	f := u27App(t)
	app := filepath.Join(f.storage, "app")

	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(app, "chunks", "old-upload", "0.part"))
	write(filepath.Join(app, "chunks", "fresh-upload", "0.part"))
	write(filepath.Join(app, "upload", "u27-old-db", "restore"))
	write(filepath.Join(app, "upload", "u27-fresh-db", "restore"))
	f.age(t, filepath.Join(app, "chunks", "old-upload"), 2*time.Hour)
	f.age(t, filepath.Join(app, "upload", "u27-old-db"), 48*time.Hour)
	// A staged file that is two hours old is kept: PHP deletes them after a day.
	write(filepath.Join(app, "upload", "u27-hours-db", "restore"))
	f.age(t, filepath.Join(app, "upload", "u27-hours-db"), 2*time.Hour)

	if err := commands.U27ClearUploads(f.client.Context()); err != nil {
		t.Fatalf("run the cleanup: %v", err)
	}

	for path, want := range map[string]bool{
		"chunks/old-upload":   false,
		"chunks/fresh-upload": true,
		"upload/u27-old-db":   false,
		"upload/u27-fresh-db": true,
		"upload/u27-hours-db": true,
	} {
		_, err := os.Stat(filepath.Join(app, path))
		if (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", path, err == nil, want)
		}
	}
}

func TestU27AnotherUserCannotJoinOrCompleteAnUpload(t *testing.T) {
	f := u27App(t)
	if _, err := db.Exec(f.client.Context(), "update team_user set role = 'admin' where user_id = ? and team_id = 0", f.alex.ID); err != nil {
		t.Fatalf("make the second user an admin: %v", err)
	}
	const id = "3f9c1d2e-0000-4000-8000-0000000000aa"

	u27Chunk(f.as(f.jane), u27Upload, "dump.sql", id, 0, 2, []byte("jane-0\n")).AssertOK()
	// The same upload id and name from another user is a separate upload: it
	// neither finishes the upload of the first user nor adds its chunk to it.
	u27Chunk(f.as(f.alex), u27Upload, "dump.sql", id, 1, 2, []byte("alex-1\n")).
		AssertOK().AssertJSON(map[string]any{"status": true, "done": 50})
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("the second user completed the upload of the first")
	}

	u27Chunk(f.as(f.jane), u27Upload, "dump.sql", id, 1, 2, []byte("jane-1\n")).AssertOK().
		AssertJSON(map[string]any{"mime_type": "text-plain"})
	staged, err := os.ReadFile(f.staged("u06-postgres-0001"))
	if err != nil || string(staged) != "jane-0\njane-1\n" {
		t.Fatalf("staged file = %q, %v", staged, err)
	}
}

func TestU27AnUploadSurvivesAChangeOfTheSessionID(t *testing.T) {
	f := u27App(t)
	const id = "3f9c1d2e-0000-4000-8000-0000000000bb"

	u27Chunk(f.as(f.jane), u27Upload, "dump.sql", id, 0, 2, []byte("one\n")).AssertOK()
	// A new session cookie is what a regenerated session id looks like to the server.
	f.client.WithSession(map[string]any{"regenerated": true})
	u27Chunk(f.as(f.jane), u27Upload, "dump.sql", id, 1, 2, []byte("two\n")).AssertOK().
		AssertJSON(map[string]any{"mime_type": "text-plain"})

	staged, err := os.ReadFile(f.staged("u06-postgres-0001"))
	if err != nil || string(staged) != "one\ntwo\n" {
		t.Fatalf("staged file = %q, %v", staged, err)
	}
}

func TestU27TheInstanceDatabaseIsNotAnUploadTarget(t *testing.T) {
	f := u27App(t)
	ctx := f.client.Context()

	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id": 0, "uuid": "u27-instance-db", "name": "Instance", "environment_id": 1, "destination_id": 1,
		"destination_type": `App\Models\StandaloneDocker`, "status": "running:healthy", "image": "postgres:18-alpine",
		"postgres_user": "x", "postgres_password": crypt.NewEncrypted("x"), "postgres_db": "x",
	}); err != nil {
		t.Fatalf("seed the instance database: %v", err)
	}

	u27Chunk(f.as(f.jane), "/upload/backup/u27-instance-db", "dump.sql", "", 0, 1, []byte("select 1;\n")).AssertNotFound()
	if _, err := os.Stat(f.staged("u27-instance-db")); err == nil {
		t.Fatal("a file was staged for the instance database")
	}
}

// u27FakeRemote stands in for the SSH transport of the database server.
type u27FakeRemote struct {
	mu       sync.Mutex
	upload   func(ctx context.Context, localPath string) error
	uploaded []string
	lines    []string
}

func (r *u27FakeRemote) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, lines...)

	return "", nil
}

func (r *u27FakeRemote) RunCommand(context.Context, string, string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *u27FakeRemote) Upload(ctx context.Context, localPath, _ string) error {
	r.mu.Lock()
	r.uploaded = append(r.uploaded, localPath)
	r.mu.Unlock()
	if r.upload != nil {
		return r.upload(ctx, localPath)
	}

	return nil
}

func (r *u27FakeRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

const u27ImportPath = "/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/import"

// importStaged stages a file for the PostgreSQL database and posts the
// restore form for it, with the fake transport in place.
func (f u27Fixture) importStaged(t *testing.T, remote *u27FakeRemote, contents string, cancel bool) {
	t.Helper()

	restore := databases.U27UseRemote(func(context.Context, *models.Server) (containerfiles.Remote, error) { return remote, nil })
	t.Cleanup(restore)
	staged := f.staged("u06-postgres-0001")
	if err := os.MkdirAll(filepath.Dir(staged), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	client := f.client.ActingAs(f.jane).WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects()
	if cancel {
		client = client.WithContext(func(ctx context.Context) context.Context {
			child, stop := context.WithCancel(ctx)
			t.Cleanup(stop)
			remote.upload = func(context.Context, string) error {
				stop()

				return child.Err()
			}

			return child
		})
	}
	client.Post(u27ImportPath, url.Values{"source": {"upload"}, "password": {u06Password}})
}

func (f u27Fixture) assertImportLockFree(t *testing.T) {
	t.Helper()

	lock := cache.Lock(dbimport.DatabaseImportLockKey("u06-postgres-0001"), time.Minute)
	acquired, err := lock.Acquire(f.client.Context())
	if err != nil || !acquired {
		t.Fatalf("the import lock is still held: acquired = %v, err = %v", acquired, err)
	}
	_, _ = lock.Release(f.client.Context())
}

func TestU27ASuccessfulStagedImportRestoresAndDeletesTheFile(t *testing.T) {
	f := u27App(t)
	remote := &u27FakeRemote{}

	f.importStaged(t, remote, "select 1;\n", false)

	if len(remote.uploaded) != 1 || remote.uploaded[0] != f.staged("u06-postgres-0001") {
		t.Fatalf("uploaded = %v, want the staged file", remote.uploaded)
	}
	if !strings.Contains(strings.Join(remote.lines, "\n"), "base64 -d") {
		t.Fatalf("no restore script ran: %v", remote.lines)
	}
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("the staged file was kept after the restore")
	}
	f.assertImportLockFree(t)
}

func TestU27ACancelledImportKeepsTheStagedFileAndFreesTheLock(t *testing.T) {
	f := u27App(t)
	remote := &u27FakeRemote{}

	f.importStaged(t, remote, "select 1;\n", true)

	if len(remote.uploaded) != 1 {
		t.Fatalf("the copy did not start: %v", remote.uploaded)
	}
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err != nil {
		t.Fatalf("the staged file was deleted by a cancelled import: %v", err)
	}
	f.assertImportLockFree(t)
}

func TestU27ARefusalBeforeTheCopyKeepsTheStagedFile(t *testing.T) {
	f := u27App(t)
	remote := &u27FakeRemote{}
	if _, err := db.Exec(f.client.Context(), "update server_settings set is_usable = false where server_id = 1"); err != nil {
		t.Fatalf("make the server unusable: %v", err)
	}

	f.importStaged(t, remote, "select 1;\n", false)

	if len(remote.uploaded) != 0 {
		t.Fatalf("the engine copied the file although it refused: %v", remote.uploaded)
	}
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err != nil {
		t.Fatalf("the staged file was deleted by a refusal before the copy: %v", err)
	}
	f.assertImportLockFree(t)
}

func TestU27ABackupThatRunsCommandsIsDeleted(t *testing.T) {
	f := u27App(t)
	remote := &u27FakeRemote{}

	f.importStaged(t, remote, "COPY t FROM PROGRAM 'id';\n", false)

	if len(remote.uploaded) != 0 {
		t.Fatalf("the file was copied: %v", remote.uploaded)
	}
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("an unsafe backup stayed staged")
	}
}

func TestU27AProjectIconIsAlwaysReencoded(t *testing.T) {
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	// A COM segment right after the SOI marker and bytes after the EOI marker.
	crafted := append([]byte{}, plain.Bytes()[:2]...)
	crafted = append(crafted, 0xFF, 0xFE, 0x00, 0x0A)
	crafted = append(crafted, []byte("SECRET!!")...)
	crafted = append(crafted, plain.Bytes()[2:]...)
	crafted = append(crafted, []byte("<?php trailing ?>")...)

	kept, err := avatar.Compress(crafted)
	if err != nil || !bytes.Equal(kept, crafted) {
		t.Fatalf("the avatar behaviour changed: err = %v", err)
	}
	icon, err := avatar.U27CompressIcon(crafted)
	if err != nil {
		t.Fatalf("compress the icon: %v", err)
	}
	if bytes.Contains(icon, []byte("SECRET!!")) || bytes.Contains(icon, []byte("trailing")) || bytes.Equal(icon, crafted) {
		t.Fatal("the icon kept the extra bytes")
	}
	if _, err := jpeg.Decode(bytes.NewReader(icon)); err != nil {
		t.Fatalf("the icon is not a JPEG: %v", err)
	}
}
