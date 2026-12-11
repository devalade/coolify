package feature_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/internal/avatar"
	"app/internal/uploadlimit"
	"app/models"
	"app/tests/dbname"
)

// U-27b: icon and avatar uploads go through the LimitLivewireUploads budget.

func u27bRefused(err error) int {
	var refusal *uploadlimit.Error
	if errors.As(err, &refusal) {
		return refusal.Status
	}

	return 0
}

func (f u27Fixture) u27bHoldBudget(t *testing.T, userID int64, leave int64) func(bool) {
	t.Helper()

	hold, err := uploadlimit.ReserveTemporary(f.client.Context(), userID, uploadlimit.TemporaryUserBytesPerHour-leave, filepath.Join(f.storage, "app", "livewire-tmp"), time.Minute)
	if err != nil {
		t.Fatalf("hold the budget: %v", err)
	}

	return hold
}

func TestU27bAnIconUploadSpendsTheHourlyBudgetOfTheUser(t *testing.T) {
	f := u27App(t)
	client := f.client.ActingAs(f.jane)
	picture := u27Picture(t, 64, 64)
	iconStored := func() bool {
		project, err := model.Query[models.Project]().WhereEq("uuid", "u06-project-0001").First(f.client.Context())
		if err != nil {
			t.Fatal(err)
		}

		return project.IconPath != nil
	}

	// The user has less than the picture left in this hour: refused, nothing stored.
	hold := f.u27bHoldBudget(t, f.jane.ID, 10)
	if response := u27Icon(client, "icon.png", picture); response.Status != http.StatusFound {
		t.Fatalf("status = %d: %s", response.Status, response.Body)
	}
	if iconStored() {
		t.Fatal("an icon was stored over the hourly budget")
	}
	if _, err := os.Stat(filepath.Join(f.storage, "app", "images")); err == nil {
		t.Fatal("a refused icon created files")
	}

	// The hold ends as a failure and returns its bytes: the same upload passes.
	hold(false)
	u27Icon(client, "icon.png", picture)
	if !iconStored() {
		t.Fatal("the icon was not stored after the budget came back")
	}

	// A stored icon keeps its bytes in the budget of the hour.
	if _, err := uploadlimit.ReserveTemporary(f.client.Context(), f.jane.ID, uploadlimit.TemporaryUserBytesPerHour, filepath.Join(f.storage, "app", "livewire-tmp"), time.Minute); u27bRefused(err) != http.StatusTooManyRequests {
		t.Fatalf("a stored icon did not spend its bytes: %v", err)
	}
}

func TestU27bARefusedIconGivesItsBytesBack(t *testing.T) {
	f := u27App(t)
	client := f.client.ActingAs(f.jane)

	// The picture passes the form rules and is refused when it is decoded, so
	// the upload fails after the reservation.
	u27Icon(client, "icon.png", u27Picture(t, 6001, 1))

	release, err := uploadlimit.ReserveTemporary(f.client.Context(), f.jane.ID, uploadlimit.TemporaryUserBytesPerHour, filepath.Join(f.storage, "app", "livewire-tmp"), time.Minute)
	if err != nil {
		t.Fatalf("a refused icon kept its bytes in the budget: %v", err)
	}
	release(false)
}

func TestU27bAnAvatarUploadSpendsTheHourlyBudgetOfTheUser(t *testing.T) {
	f := u27App(t)
	client := f.client.ActingAs(f.jane).WithHeader("Accept", "text/html, application/xhtml+xml").WithoutRedirects()
	picture := u27Picture(t, 64, 64)
	upload := func() *webtest.Response {
		return client.Upload("/profile/avatar", nil, webtest.File{Field: "avatar", Name: "me.png", Content: picture})
	}
	avatarStored := func() bool {
		user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(f.client.Context())
		if err != nil {
			t.Fatal(err)
		}

		return user.AvatarPath != nil
	}

	hold := f.u27bHoldBudget(t, f.jane.ID, 10)
	upload()
	if avatarStored() {
		t.Fatal("an avatar was stored over the hourly budget")
	}

	hold(false)
	upload()
	if !avatarStored() {
		t.Fatal("the avatar was not stored after the budget came back")
	}
	if _, err := uploadlimit.ReserveTemporary(f.client.Context(), f.jane.ID, uploadlimit.TemporaryUserBytesPerHour, filepath.Join(f.storage, "app", "livewire-tmp"), time.Minute); u27bRefused(err) != http.StatusTooManyRequests {
		t.Fatalf("a stored avatar did not spend its bytes: %v", err)
	}
}

// A list of project icons reads the instance settings and the S3 storages once,
// however many icons sit on S3.
func TestU27bProjectIconURLsReadTheStoragesOnce(t *testing.T) {
	f := u27App(t)
	setup := f.client.Context()
	for _, statement := range []string{
		"update instance_settings set image_cdn_url = 'https://cdn.example.com/' where id = 0",
		"insert into s3_storages (id, uuid, name, key, secret, team_id, is_usable) values (1, 's3-one', 'one', 'k', 's', 0, true), (2, 's3-two', 'two', 'k', 's', 0, true), (3, 's3-off', 'off', 'k', 's', 0, false)",
	} {
		if _, err := db.Exec(setup, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	var queries atomic.Int64
	base, err := url.Parse(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	base.Path = "/" + dbname.Name("coolify_u27")
	counting, err := db.Open(db.Config{URL: base.String(), Listener: func(context.Context, db.ExecutedQuery) { queries.Add(1) }}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the counting connection: %v", err)
	}
	defer counting.Close()

	updated := time.Unix(1_700_000_000, 0)
	icon := func(uuid, storage string, s3 *int64) models.Project {
		path := "project-icons/" + uuid + "/icon.jpg"

		return models.Project{UUID: uuid, IconPath: &path, IconStorageType: &storage, IconS3StorageID: s3, UpdatedAt: &updated}
	}
	id := func(value int64) *int64 { return &value }
	none := models.Project{UUID: "plain", UpdatedAt: &updated}
	projects := []models.Project{
		icon("one-a", "s3", id(1)), icon("one-b", "s3", id(1)), icon("two", "s3", id(2)),
		icon("off", "s3", id(3)), icon("disk", "local", nil), none,
	}

	urls := avatar.U27ProjectIconURLs(counting.Context(context.Background()), projects)

	want := map[string]string{
		"one-a": "https://cdn.example.com/project-icons/one-a/icon.jpg?v=1700000000",
		"one-b": "https://cdn.example.com/project-icons/one-b/icon.jpg?v=1700000000",
		"two":   "https://cdn.example.com/project-icons/two/icon.jpg?v=1700000000",
		"off":   "/project/off/icon?v=1700000000",
		"disk":  "/project/disk/icon?v=1700000000",
	}
	if len(urls) != len(want) {
		t.Fatalf("urls = %v, want %v", urls, want)
	}
	for uuid, address := range want {
		if urls[uuid] != address {
			t.Errorf("%s: %q, want %q", uuid, urls[uuid], address)
		}
	}
	if got := queries.Load(); got != 2 {
		t.Fatalf("the icons of five projects ran %d queries, want 2", got)
	}
}

// A project that a server transfer imported gets its icon on the disk of the
// instance settings, like an uploaded icon.
func TestU27bAnImportedProjectIconUsesTheIconStorage(t *testing.T) {
	f := u27App(t)
	ctx := f.client.Context()

	path, storageType, err := avatar.U27StoreImportedProjectIcon(ctx, "u06-project-0001", []byte("jpeg-bytes"))
	if err != nil {
		t.Fatalf("store the icon: %v", err)
	}
	if path != "project-icons/u06-project-0001/icon.jpg" || storageType != "local" {
		t.Fatalf("path = %q, storage type = %q", path, storageType)
	}
	stored, err := os.ReadFile(filepath.Join(f.storage, "app", "images", filepath.FromSlash(path)))
	if err != nil || string(stored) != "jpeg-bytes" {
		t.Fatalf("stored icon = %q, %v", stored, err)
	}
	project, err := model.Query[models.Project]().WhereEq("uuid", "u06-project-0001").First(ctx)
	if err != nil || project.IconPath == nil || *project.IconPath != path {
		t.Fatalf("the project row does not point at the icon: %+v, %v", project.IconPath, err)
	}

	if _, _, err := avatar.U27StoreImportedProjectIcon(ctx, "../../etc", []byte("jpeg-bytes")); !errors.Is(err, avatar.U27ErrInvalidProjectUUID) {
		t.Fatalf("a path UUID was accepted: %v", err)
	}
	if _, _, err := avatar.U27StoreImportedProjectIcon(ctx, "no-such-project", []byte("jpeg-bytes")); err == nil {
		t.Fatal("an icon was stored for a project that does not exist")
	}
}
