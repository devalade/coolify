package feature_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/handlers/databases"
	"app/handlers/uploads"
	"app/internal/containerfiles"
	"app/internal/reicons"
	"app/internal/uploadlimit"
	"app/models"
	"app/tests/dbname"
)

// U-27: the chunked backup upload, the project icons and the icon sprite. The
// tests drive the real handlers over the PHP schema, with the storage of the
// application in a temporary directory.

type u27Fixture struct {
	client  *laraveltest.Client
	storage string
	jane    *models.User
	alex    *models.User
}

func u27App(t *testing.T) u27Fixture {
	t.Helper()

	base := t.TempDir()
	public, err := filepath.Abs("../../public")
	if err != nil {
		t.Fatalf("locate the public directory: %v", err)
	}
	if err := os.Symlink(public, filepath.Join(base, "public")); err != nil {
		t.Fatalf("link the public directory: %v", err)
	}
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_BASE_PATH":     base,
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u27Database(t),
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))
	u06Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u27Fixture{client: client, storage: filepath.Join(base, "storage"), jane: load("jane@example.com"), alex: load("alex@example.com")}
}

// u27Database creates the U-27 database from the PHP schema and clears it.
func u27Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the upload tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_u27")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()
	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()
	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for _, table := range append(append([]string{}, u06Tables...), "applications", "services", "service_databases", "s3_storages") {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if err := u03AddPrimaryKey(t, ctx, table); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

const (
	u27Upload      = "/upload/backup/u06-postgres-0001"
	u27OtherUpload = "/upload/backup/u06-other-postgres-0001"
)

func (f u27Fixture) as(user *models.User) *laraveltest.Client {
	return f.client.ActingAs(user).WithHeader("Accept", "application/json")
}

func u27Chunk(client *laraveltest.Client, path, name, id string, index, total int, data []byte) *webtest.Response {
	fields := url.Values{}
	if id != "" {
		fields.Set("dzuuid", id)
		fields.Set("dzchunkindex", strconv.Itoa(index))
		fields.Set("dztotalchunkcount", strconv.Itoa(total))
		fields.Set("dztotalfilesize", "100")
	}

	return client.Upload(path, fields, webtest.File{Field: "file", Name: name, Content: data})
}

func (f u27Fixture) staged(uuid string) string {
	return filepath.Join(f.storage, "app", "upload", uuid, "restore")
}

func (f u27Fixture) chunkEntries(t *testing.T) int {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(f.storage, "app", "chunks"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	return len(entries)
}

func TestU27AWholeFileIsStaged(t *testing.T) {
	f := u27App(t)

	response := u27Chunk(f.as(f.jane), u27Upload, "dump.sql", "", 0, 1, []byte("select 1;\n"))
	response.AssertOK().AssertJSON(map[string]any{"mime_type": "text-plain"})

	staged, err := os.ReadFile(f.staged("u06-postgres-0001"))
	if err != nil || string(staged) != "select 1;\n" {
		t.Fatalf("staged file = %q, %v", staged, err)
	}
	if f.chunkEntries(t) != 0 {
		t.Fatal("the chunk directory is not empty")
	}
}

func TestU27ChunksAreMergedInOrder(t *testing.T) {
	f := u27App(t)
	client := f.as(f.jane)

	u27Chunk(client, u27Upload, "dump.sql", "3f9c1d2e-0000-4000-8000-000000000001", 1, 3, []byte("bbb\n")).
		AssertOK().AssertJSON(map[string]any{"status": true, "done": 33})
	u27Chunk(client, u27Upload, "dump.sql", "3f9c1d2e-0000-4000-8000-000000000001", 0, 3, []byte("aaa\n")).
		AssertOK().AssertJSON(map[string]any{"status": true, "done": 66})
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("the file was staged before the last chunk")
	}
	u27Chunk(client, u27Upload, "dump.sql", "3f9c1d2e-0000-4000-8000-000000000001", 2, 3, []byte("ccc\n")).
		AssertOK().AssertJSON(map[string]any{"mime_type": "text-plain"})

	staged, err := os.ReadFile(f.staged("u06-postgres-0001"))
	if err != nil || string(staged) != "aaa\nbbb\nccc\n" {
		t.Fatalf("staged file = %q, %v", staged, err)
	}
	if f.chunkEntries(t) != 0 {
		t.Fatal("the chunks were not removed")
	}
}

func TestU27OnlyAdminsOfTheTeamUploadToItsResources(t *testing.T) {
	f := u27App(t)
	data := []byte("select 1;\n")

	// A database of another team does not exist for this user.
	u27Chunk(f.as(f.jane), u27OtherUpload, "dump.sql", "", 0, 1, data).AssertNotFound()
	u27Chunk(f.as(f.jane), "/upload/backup/no-such-database", "dump.sql", "", 0, 1, data).AssertNotFound()
	// A member of the team may not write.
	u27Chunk(f.as(f.alex), u27Upload, "dump.sql", "", 0, 1, data).AssertForbidden()
	// A guest is sent away.
	guest := f.client.WithHeader("Accept", "application/json")
	if response := u27Chunk(guest, u27Upload, "dump.sql", "", 0, 1, data); response.Status != http.StatusUnauthorized && response.Status != http.StatusFound {
		t.Fatalf("guest status = %d, want 401 or a redirect", response.Status)
	}

	for _, uuid := range []string{"u06-postgres-0001", "u06-other-postgres-0001"} {
		if _, err := os.Stat(f.staged(uuid)); err == nil {
			t.Fatalf("a refused upload staged a file for %s", uuid)
		}
	}
	if f.chunkEntries(t) != 0 {
		t.Fatal("a refused upload left chunks")
	}
}

func TestU27ADatabaseIdentifierCannotLeaveTheUploadDirectory(t *testing.T) {
	f := u27App(t)

	for _, identifier := range []string{"..", "%2e%2e%2f%2e%2e%2fetc", "u06-postgres-0001%2f..%2f..", "u06-postgres-0001/../x"} {
		response := u27Chunk(f.as(f.jane), "/upload/backup/"+identifier, "dump.sql", "", 0, 1, []byte("select 1;\n"))
		if response.Status != http.StatusNotFound {
			t.Fatalf("identifier %q: status = %d, want 404", identifier, response.Status)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(f.storage, "app"))
	if len(entries) != 0 {
		t.Fatalf("the storage holds %d entries after refused uploads", len(entries))
	}
}

func TestU27FileTypesAndContentAreChecked(t *testing.T) {
	f := u27App(t)
	client := f.as(f.jane)

	for _, name := range []string{"shell.php", "dump.sh", "dump.txt", "x.php.sql.exe", ".sql", "a.html.sql"} {
		u27Chunk(client, u27Upload, name, "", 0, 1, []byte("select 1;\n")).AssertUnprocessable()
	}
	// The name says gzip, the bytes are text.
	u27Chunk(client, u27Upload, "dump.sql.gz", "", 0, 1, []byte("select 1;\n")).
		AssertUnprocessable().AssertJSON(map[string]any{"error": "Uploaded file failed validation."})
	// A merged file that fails the check is not staged and leaves no chunks.
	id := "3f9c1d2e-0000-4000-8000-000000000002"
	u27Chunk(client, u27Upload, "dump.sql.gz", id, 0, 2, []byte("select")).AssertOK()
	u27Chunk(client, u27Upload, "dump.sql.gz", id, 1, 2, []byte(" 1;")).AssertUnprocessable()

	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("a refused file was staged")
	}
	if f.chunkEntries(t) != 0 {
		t.Fatal("a refused upload left chunks")
	}
}

func TestU27ChunkNumbersAreChecked(t *testing.T) {
	f := u27App(t)
	client := f.as(f.jane)

	for name, fields := range map[string]url.Values{
		"path in the id":     {"dzuuid": {"../../x"}, "dzchunkindex": {"0"}, "dztotalchunkcount": {"2"}},
		"long id":            {"dzuuid": {strings.Repeat("a", 65)}, "dzchunkindex": {"0"}, "dztotalchunkcount": {"2"}},
		"index not a number": {"dzuuid": {"abc"}, "dzchunkindex": {"x"}, "dztotalchunkcount": {"2"}},
		"negative index":     {"dzuuid": {"abc"}, "dzchunkindex": {"-1"}, "dztotalchunkcount": {"2"}},
		"index past total":   {"dzuuid": {"abc"}, "dzchunkindex": {"2"}, "dztotalchunkcount": {"2"}},
		"zero total":         {"dzuuid": {"abc"}, "dzchunkindex": {"0"}, "dztotalchunkcount": {"0"}},
		"huge total":         {"dzuuid": {"abc"}, "dzchunkindex": {"0"}, "dztotalchunkcount": {"999999"}},
		"declared too large": {"dzuuid": {"abc"}, "dzchunkindex": {"0"}, "dztotalchunkcount": {"2"}, "dztotalfilesize": {"10737418241"}},
	} {
		response := client.Upload(u27Upload, fields, webtest.File{Field: "file", Name: "dump.sql", Content: []byte("a")})
		if response.Status != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422: %s", name, response.Status, response.Body)
		}
	}
	if f.chunkEntries(t) != 0 {
		t.Fatal("a refused chunk left a directory")
	}
}

func TestU27ChunkAndTotalSizeLimits(t *testing.T) {
	f := u27App(t)
	client := f.as(f.jane)
	limits := uploads.U27Limits
	t.Cleanup(func() { uploads.U27Limits = limits })
	uploads.U27Limits.MaxChunkBytes = 8
	uploads.U27Limits.MaxTotalBytes = 12

	id := "3f9c1d2e-0000-4000-8000-000000000003"
	u27Chunk(client, u27Upload, "dump.sql", id, 0, 4, []byte("123456789")).AssertStatus(http.StatusRequestEntityTooLarge)
	u27Chunk(client, u27Upload, "dump.sql", id, 0, 4, []byte("12345678")).AssertOK()
	u27Chunk(client, u27Upload, "dump.sql", id, 1, 4, []byte("1234")).AssertOK()
	u27Chunk(client, u27Upload, "dump.sql", id, 2, 4, []byte("1")).AssertUnprocessable()
}

func TestU27TheHourlyByteQuotaAndTheFreeSpaceLimit(t *testing.T) {
	f := u27App(t)
	client := f.as(f.jane)

	key := "database-import-upload-bytes:" + strconv.FormatInt(f.jane.ID, 10)
	if err := cache.Put(f.client.Context(), key, uploadlimit.BackupBytesPerHour-3, 3600e9); err != nil {
		t.Fatal(err)
	}
	u27Chunk(client, u27Upload, "dump.sql", "", 0, 1, []byte("12345")).AssertStatus(http.StatusTooManyRequests)
	if value, _, _ := cache.Get[int64](f.client.Context(), key); value != uploadlimit.BackupBytesPerHour-3 {
		t.Fatalf("the refused bytes stayed counted: %d", value)
	}
	if _, err := os.Stat(f.staged("u06-postgres-0001")); err == nil {
		t.Fatal("a refused upload was staged")
	}
	u27Chunk(client, u27Upload, "dump.sql", "", 0, 1, []byte("12")).AssertOK()

	free := uploadlimit.FreeBytes
	t.Cleanup(func() { uploadlimit.FreeBytes = free })
	uploadlimit.FreeBytes = func(string) (int64, bool) { return uploadlimit.MinFreeBytes + 3, true }
	u27Chunk(client, u27Upload, "dump.sql", "", 0, 1, []byte("1234")).AssertStatus(http.StatusInsufficientStorage)
}

func TestU27TheSpriteNeedsNoSessionAndIsCachedForAYear(t *testing.T) {
	f := u27App(t)

	response := f.client.Get("/reicons.svg")
	response.AssertOK()
	if response.Body != reicons.Sprite() {
		t.Fatal("the sprite differs from the embedded document")
	}
	if got := response.Header.Get("Content-Type"); got != "image/svg+xml" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if cookies := response.Header.Values("Set-Cookie"); len(cookies) != 0 {
		t.Fatalf("the sprite sets cookies: %v", cookies)
	}
}

func u27Picture(t *testing.T, width, height int) []byte {
	t.Helper()

	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			picture.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

// u27PNGWithText puts a tEXt chunk after the header chunk of a PNG.
func u27PNGWithText(t *testing.T, data []byte, keyword, text string) []byte {
	t.Helper()

	body := append(append([]byte(keyword), 0), text...)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	chunk = append(chunk, "tEXt"...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))

	// 8 bytes of signature and the 25 bytes of the IHDR chunk come first.
	return append(append(append([]byte{}, data[:33]...), chunk...), data[33:]...)
}

func u27Icon(client *laraveltest.Client, name string, data []byte) *webtest.Response {
	return client.WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects().
		Upload("/project/u06-project-0001/icon", nil, webtest.File{Field: "icon", Name: name, Content: data})
}

func TestU27AProjectIconIsReencodedStoredAndServed(t *testing.T) {
	f := u27App(t)
	client := f.client.ActingAs(f.jane)

	// A PNG with a text chunk that carries metadata.
	original := u27PNGWithText(t, u27Picture(t, 400, 300), "Comment", "secret-meta")
	response := u27Icon(client, "icon.png", original)
	if response.Status != http.StatusFound {
		t.Fatalf("status = %d: %s", response.Status, response.Body)
	}

	project, err := model.Query[models.Project]().WhereEq("uuid", "u06-project-0001").First(f.client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if project.IconPath == nil || *project.IconPath != "project-icons/u06-project-0001/icon.jpg" ||
		project.IconStorageType == nil || *project.IconStorageType != "local" || project.IconS3StorageID != nil {
		t.Fatalf("icon columns = %v %v %v", project.IconPath, project.IconStorageType, project.IconS3StorageID)
	}
	stored, err := os.ReadFile(filepath.Join(f.storage, "app", "images", "project-icons", "u06-project-0001", "icon.jpg"))
	if err != nil {
		t.Fatalf("the icon was not stored: %v", err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(stored))
	if err != nil || decoded.Bounds().Dx() != 256 || decoded.Bounds().Dy() != 256 {
		t.Fatalf("stored icon: %v, %v", decoded, err)
	}
	if bytes.Contains(stored, []byte("secret-meta")) {
		t.Fatal("the metadata of the upload reached the stored icon")
	}

	served := client.Get("/project/u06-project-0001/icon")
	served.AssertOK()
	if served.Header.Get("Content-Type") != "image/jpeg" ||
		served.Header.Get("Cache-Control") != "private, max-age=31536000, immutable" ||
		served.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", served.Header)
	}
	if served.Body != string(stored) {
		t.Fatal("the served icon differs from the stored one")
	}

	address := "/project/u06-project-0001/icon?v=" + strconv.FormatInt(project.UpdatedAt.Unix(), 10)
	client.Get("/projects").AssertOK().AssertInertia("Project/Index").AssertProp("projects.0.iconUrl", address)
	client.Get("/project/u06-project-0001/edit").AssertOK().AssertInertia("Project/Edit").AssertProp("iconUrl", address)

	removed := client.WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects().Delete("/project/u06-project-0001/icon")
	if removed.Status != http.StatusFound {
		t.Fatalf("remove status = %d: %s", removed.Status, removed.Body)
	}
	project, _ = model.Query[models.Project]().WhereEq("uuid", "u06-project-0001").First(f.client.Context())
	if project.IconPath != nil || project.IconStorageType != nil {
		t.Fatalf("icon columns after removal = %v %v", project.IconPath, project.IconStorageType)
	}
	if _, err := os.Stat(filepath.Join(f.storage, "app", "images", "project-icons", "u06-project-0001", "icon.jpg")); err == nil {
		t.Fatal("the icon file was not removed")
	}
	client.Get("/project/u06-project-0001/icon").AssertNotFound()
}

func TestU27IconAccessFollowsTheTeamAndThePolicy(t *testing.T) {
	f := u27App(t)
	jane := f.client.ActingAs(f.jane)

	if response := u27Icon(jane, "icon.png", u27Picture(t, 32, 32)); response.Status != http.StatusFound {
		t.Fatalf("upload status = %d: %s", response.Status, response.Body)
	}

	// A project of another team is not found, to read or to write. Jane owns
	// that team too, so only a user of team 0 alone shows the isolation.
	alexOnly := f.client.ActingAs(f.alex)
	alexOnly.Get("/project/u06-other-project-0001/icon").AssertNotFound()
	other := alexOnly.WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects()
	other.Upload("/project/u06-other-project-0001/icon", nil, webtest.File{Field: "icon", Name: "icon.png", Content: u27Picture(t, 32, 32)}).AssertNotFound()
	other.Delete("/project/u06-other-project-0001/icon").AssertNotFound()

	// A member of the team reads the icon but may not change it.
	alex := f.client.ActingAs(f.alex)
	alex.Get("/project/u06-project-0001/icon").AssertOK()
	u27Icon(alex, "icon.png", u27Picture(t, 32, 32)).AssertForbidden()
	alex.WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects().Delete("/project/u06-project-0001/icon").AssertForbidden()

	// A guest cannot read it.
	if response := f.client.WithoutRedirects().Get("/project/u06-project-0001/icon"); response.Status == http.StatusOK {
		t.Fatal("a guest read the icon")
	}
}

func TestU27IconUploadsAreCheckedByTheirBytes(t *testing.T) {
	f := u27App(t)
	client := f.client.ActingAs(f.jane)

	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	wide := u27Picture(t, 6001, 1)
	for name, upload := range map[string]struct {
		file string
		data []byte
	}{
		"svg":              {"icon.png", svg},
		"svg by extension": {"icon.svg", svg},
		"html as png":      {"icon.png", []byte("<html><script>alert(1)</script></html>")},
		"php as jpg":       {"icon.jpg", []byte("<?php echo 1;")},
		"too wide":         {"icon.png", wide},
		"empty":            {"icon.png", nil},
	} {
		response := u27Icon(client, upload.file, upload.data)
		if response.Status != http.StatusUnprocessableEntity && response.Status != http.StatusFound {
			t.Fatalf("%s: status = %d: %s", name, response.Status, response.Body)
		}
		project, err := model.Query[models.Project]().WhereEq("uuid", "u06-project-0001").First(f.client.Context())
		if err != nil {
			t.Fatal(err)
		}
		if project.IconPath != nil {
			t.Fatalf("%s: an icon was stored", name)
		}
	}
	if _, err := os.Stat(filepath.Join(f.storage, "app", "images")); err == nil {
		t.Fatal("a refused icon created files")
	}
}

func TestU27ImportOfAnUploadWithoutAStagedFileIsRefused(t *testing.T) {
	f := u27App(t)
	remote := &u27FakeRemote{}
	restore := databases.U27UseRemote(func(context.Context, *models.Server) (containerfiles.Remote, error) { return remote, nil })
	t.Cleanup(restore)

	response := f.client.ActingAs(f.jane).WithHeader("Accept", "application/json").
		Post(u27ImportPath, url.Values{"source": {"upload"}, "password": {u06Password}})

	response.AssertStatus(http.StatusUnprocessableEntity).
		AssertJSON(map[string]any{"errors": map[string]any{"import": []any{"The completed upload was not found."}}})
	if len(remote.uploaded) != 0 || len(remote.lines) != 0 {
		t.Fatalf("the server was contacted without a staged file: uploaded %v, lines %v", remote.uploaded, remote.lines)
	}
	f.assertImportLockFree(t)
}

func TestU27TemporaryUploadsShareABudget(t *testing.T) {
	f := u27App(t)
	ctx := f.client.Context()
	directory := t.TempDir()
	window := 5 * time.Minute

	status := func(err error) int {
		var refusal *uploadlimit.Error
		if errors.As(err, &refusal) {
			return refusal.Status
		}

		return 0
	}

	release, err := uploadlimit.ReserveTemporary(ctx, 7, uploadlimit.TemporaryUserBytesPerHour-10, directory, window)
	if err != nil {
		t.Fatalf("first reservation: %v", err)
	}
	if _, err := uploadlimit.ReserveTemporary(ctx, 7, 11, directory, window); status(err) != http.StatusTooManyRequests {
		t.Fatalf("over the hourly budget: err = %v, want 429", err)
	}
	// A failed upload gives its bytes back to the budget.
	release(false)
	release, err = uploadlimit.ReserveTemporary(ctx, 7, 11, directory, window)
	if err != nil {
		t.Fatalf("after a failed upload: %v", err)
	}
	release(true)
	if _, err := uploadlimit.ReserveTemporary(ctx, 7, uploadlimit.TemporaryUserBytesPerHour, directory, window); status(err) != http.StatusTooManyRequests {
		t.Fatalf("a successful upload keeps its bytes: err = %v, want 429", err)
	}

	// All uploads together may not fill the directory.
	if err := os.WriteFile(filepath.Join(directory, "existing"), make([]byte, 64), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := uploadlimit.ReserveTemporary(ctx, 8, uploadlimit.TemporaryUserBytesPerHour, directory, window); err != nil {
		t.Fatalf("second user: %v", err)
	}
	if _, err := uploadlimit.ReserveTemporary(ctx, 10, uploadlimit.TemporaryUserBytesPerHour-100, directory, window); err != nil {
		t.Fatalf("third user: %v", err)
	}
	if _, err := uploadlimit.ReserveTemporary(ctx, 11, 100, directory, window); status(err) != http.StatusInsufficientStorage {
		t.Fatalf("over the directory budget: err = %v, want 507", err)
	}

	free := uploadlimit.FreeBytes
	t.Cleanup(func() { uploadlimit.FreeBytes = free })
	uploadlimit.FreeBytes = func(string) (int64, bool) { return uploadlimit.MinFreeBytes + 5, true }
	if _, err := uploadlimit.ReserveTemporary(ctx, 9, 6, directory, window); status(err) != http.StatusInsufficientStorage {
		t.Fatalf("under the free space floor: err = %v, want 507", err)
	}
}
