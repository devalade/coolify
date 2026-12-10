package feature_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/handlers/s3ui"
	"app/models"
)

// u23FakeConnection replaces the connection test with a recorder. It restores
// the real test when the test ends.
func u23FakeConnection(t *testing.T, failure error) *[]models.S3Storage {
	t.Helper()

	var tested []models.S3Storage
	previous := s3ui.U23ConnectionTest
	s3ui.U23ConnectionTest = func(_ context.Context, storage *models.S3Storage) error {
		tested = append(tested, *storage)

		return failure
	}
	t.Cleanup(func() { s3ui.U23ConnectionTest = previous })

	return &tested
}

func u23SeedStorage(t *testing.T, app u23Fixture, teamID int64, uuid, name string) int64 {
	t.Helper()

	storage := models.S3Storage{
		UUID: uuid, Name: name, TeamID: teamID, Region: "us-east-1", IsUsable: true,
		Key: crypt.NewEncrypted("AKIAEXAMPLEKEY"), Secret: crypt.NewEncrypted("top-secret-value"),
	}
	endpoint, bucket := "https://s3.example.com", "backups"
	storage.Endpoint, storage.Bucket = &endpoint, &bucket
	if err := model.Create(app.client.Context(), &storage); err != nil {
		t.Fatalf("seed storage %s: %v", name, err)
	}

	return storage.ID
}

func u23StorageForm() map[string]any {
	return map[string]any{
		"type": "s3", "name": "Offsite", "description": "", "scheme": "https", "host": "s3.example.com",
		"port": "", "path": "", "endpointChanged": true, "bucket": "backups", "region": "us-east-1",
		"key": "AKIANEWKEY", "secret": "new-secret", "usePathStyleEndpoint": true, "skipTlsVerification": false,
		"sftpAuth": "password", "privateKeyUuid": "",
	}
}

func TestU23StorageCreateTestsBeforeSaving(t *testing.T) {
	app := u23App(t)
	tested := u23FakeConnection(t, nil)
	owner := app.client.ActingAs(app.owner)

	response := owner.WithoutRedirects().PostJSON("/storages", u23StorageForm())
	if len(*tested) != 1 {
		t.Fatalf("connection tests = %d, want 1", len(*tested))
	}
	storage, err := model.Query[models.S3Storage]().WhereEq("name", "Offsite").First(app.client.Context())
	if err != nil {
		t.Fatalf("the storage was not saved: %v", err)
	}
	response.AssertRedirect("/storages/" + storage.UUID)
	if storage.TeamID != 0 || !storage.IsUsable || storage.Secret.Value != "new-secret" {
		t.Fatalf("storage = %+v, want a usable team 0 storage with the secret kept", storage)
	}

	raw, err := db.Table("s3_storages").WhereEq("id", storage.ID).Value[string](app.client.Context(), "secret")
	if err != nil {
		t.Fatalf("read the stored secret: %v", err)
	}
	if strings.Contains(raw, "new-secret") {
		t.Fatal("the secret is stored in clear")
	}
}

func TestU23StorageCreateFailsWhenConnectionFails(t *testing.T) {
	app := u23App(t)
	u23FakeConnection(t, errors.New("access denied"))

	app.client.ActingAs(app.owner).From("/storages").PostJSON("/storages", u23StorageForm()).AssertRedirectBack()
	count, err := model.Query[models.S3Storage]().Count(app.client.Context())
	if err != nil {
		t.Fatalf("count the storages: %v", err)
	}
	if count != 0 {
		t.Fatalf("storages = %d, want none after a failed connection test", count)
	}
}

func TestU23StorageMemberCannotCreateOrSeeCredentials(t *testing.T) {
	app := u23App(t)
	tested := u23FakeConnection(t, nil)
	id := u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")
	member := app.client.ActingAs(app.member)

	member.WithoutRedirects().PostJSON("/storages", u23StorageForm()).AssertForbidden()
	if len(*tested) != 0 {
		t.Fatal("a member's create ran a connection test")
	}
	_ = id

	page := member.Get("/storages/u23-storage-0001").AssertOK().AssertInertia("Storage/Show")
	page.AssertProp("storage.key", "")
	page.AssertProp("storage.credentialsHidden", true)
	page.AssertProp("storage.hasSavedSecret", false)
	member.PatchJSON("/storages/u23-storage-0001", u23StorageForm()).AssertForbidden()
	member.Delete("/storages/u23-storage-0001").AssertForbidden()
}

func TestU23StorageShowNeverSendsTheSecret(t *testing.T) {
	app := u23App(t)
	u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")

	response := app.client.ActingAs(app.owner).Get("/storages/u23-storage-0001").AssertOK().AssertInertia("Storage/Show")
	response.AssertProp("storage.key", "AKIAEXAMPLEKEY")
	response.AssertProp("storage.hasSavedSecret", true)
	if strings.Contains(response.Body, "top-secret-value") {
		t.Fatal("the page carries the secret")
	}
}

func TestU23StorageUpdateKeepsSecretAndRollsBackOnFailure(t *testing.T) {
	app := u23App(t)
	id := u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")
	tested := u23FakeConnection(t, nil)
	owner := app.client.ActingAs(app.owner)

	form := u23StorageForm()
	form["name"], form["secret"], form["key"] = "Renamed", "", "AKIAEXAMPLEKEY"
	owner.From("/storages/u23-storage-0001").PatchJSON("/storages/u23-storage-0001", form).AssertRedirectBack()
	saved, err := model.Find[models.S3Storage](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload the storage: %v", err)
	}
	if saved.Name != "Renamed" || saved.Secret.Value != "top-secret-value" || len(*tested) != 1 {
		t.Fatalf("storage = %+v tests = %d, want renamed with the old secret and one test", saved, len(*tested))
	}
	for _, column := range []string{"secret", "key"} {
		raw, err := db.Table("s3_storages").WhereEq("id", id).Value[string](app.client.Context(), column)
		if err != nil {
			t.Fatalf("read the stored %s: %v", column, err)
		}
		if strings.Contains(raw, "top-secret-value") || strings.Contains(raw, "AKIAEXAMPLEKEY") {
			t.Fatalf("the %s is stored in clear after an update", column)
		}
	}

	u23FakeConnection(t, errors.New("bad credentials"))
	form["name"] = "Should not stick"
	owner.From("/storages/u23-storage-0001").PatchJSON("/storages/u23-storage-0001", form).AssertRedirectBack()
	saved, err = model.Find[models.S3Storage](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload the storage: %v", err)
	}
	if saved.Name != "Renamed" {
		t.Fatalf("name = %q, want the failed update rolled back", saved.Name)
	}
}

func TestU23StorageTestConnectionSavesUsable(t *testing.T) {
	app := u23App(t)
	id := u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")
	u23FakeConnection(t, errors.New("timeout"))
	owner := app.client.ActingAs(app.owner)

	owner.From("/storages/u23-storage-0001").PostJSON("/storages/u23-storage-0001/test", u23StorageForm()).AssertRedirectBack()
	saved, err := model.Find[models.S3Storage](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload the storage: %v", err)
	}
	if saved.IsUsable {
		t.Fatal("a failed test left the storage usable")
	}
	if saved.Name != "Team storage" {
		t.Fatalf("name = %q, a connection test must not save the form", saved.Name)
	}
}

func TestU23StorageOtherTeamGetsNothing(t *testing.T) {
	app := u23App(t)
	u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")
	tested := u23FakeConnection(t, nil)
	other := app.client.ActingAs(app.other)

	other.Get("/storages/u23-storage-0001").AssertNotFound()
	other.Get("/storages/u23-storage-0001/resources").AssertNotFound()
	other.Get("/storages/u23-storage-0001/danger").AssertNotFound()
	other.PatchJSON("/storages/u23-storage-0001", u23StorageForm()).AssertNotFound()
	other.PostJSON("/storages/u23-storage-0001/test", u23StorageForm()).AssertNotFound()
	other.Post("/storages/u23-storage-0001/reset-host-key", nil).AssertNotFound()
	other.Delete("/storages/u23-storage-0001").AssertNotFound()
	if len(*tested) != 0 {
		t.Fatal("another team's request ran a connection test")
	}

	list := other.Get("/storages").AssertOK().AssertInertia("Storage/Index")
	if strings.Contains(list.Body, "Team storage") {
		t.Fatal("the list shows another team's storage")
	}
	count, err := model.Query[models.S3Storage]().Count(app.client.Context())
	if err != nil || count != 1 {
		t.Fatalf("storages = %d (%v), want the one of team 0 untouched", count, err)
	}
}

func TestU23StorageDeleteAsOwner(t *testing.T) {
	app := u23App(t)
	id := u23SeedStorage(t, app, 0, "u23-storage-0001", "Team storage")

	app.client.ActingAs(app.owner).WithoutRedirects().Delete("/storages/u23-storage-0001").AssertRedirect("/storages")
	if _, err := model.Find[models.S3Storage](app.client.Context(), id); err == nil {
		t.Fatal("the storage is still there")
	}
}

func u23SeedSchedule(t *testing.T, app u23Fixture, storageID int64) {
	t.Helper()

	ctx := app.client.Context()
	if err := db.Table("scheduled_database_backups").Insert(ctx, db.Values{
		"id": 1, "uuid": "u23-schedule-0001", "frequency": "0 0 * * *", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 0, "team_id": 0, "save_s3": true, "s3_storage_id": storageID,
	}); err != nil {
		t.Fatalf("seed the schedule: %v", err)
	}
	if err := db.Table("scheduled_database_backup_s3_storage").Insert(ctx, db.Values{
		"scheduled_database_backup_id": 1, "s3_storage_id": storageID,
	}); err != nil {
		t.Fatalf("seed the schedule destination: %v", err)
	}
}

func TestU23StorageResourcesMoveAndDisable(t *testing.T) {
	app := u23App(t)
	first := u23SeedStorage(t, app, 0, "u23-storage-0001", "First")
	second := u23SeedStorage(t, app, 0, "u23-storage-0002", "Second")
	foreign := u23SeedStorage(t, app, 1, "u23-storage-0003", "Foreign")
	u23SeedSchedule(t, app, first)
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/storages/u23-storage-0001/resources").AssertOK().AssertInertia("Storage/Show")
	page.AssertProp("resources.databases.0.uuid", "u23-schedule-0001")
	page.AssertProp("resources.databases.0.databaseName", "Coolify instance database")

	// A storage of another team is not a valid target.
	owner.From("/storages/u23-storage-0001/resources").
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/move", map[string]any{"storageUuid": "u23-storage-0003"}).
		AssertRedirectBack()
	moved, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u23-schedule-0001").First(app.client.Context())
	if err != nil || moved.S3StorageID == nil || *moved.S3StorageID != first {
		t.Fatalf("schedule = %+v (%v), want it still on the first storage after a foreign target", moved, err)
	}
	_ = foreign

	owner.From("/storages/u23-storage-0001/resources").
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/move", map[string]any{"storageUuid": "u23-storage-0002"}).
		AssertRedirectBack()
	moved, err = model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u23-schedule-0001").First(app.client.Context())
	if err != nil || moved.S3StorageID == nil || *moved.S3StorageID != second || !moved.SaveS3 {
		t.Fatalf("schedule = %+v (%v), want it on the second storage", moved, err)
	}

	owner.From("/storages/u23-storage-0002/resources").
		PostJSON("/storages/u23-storage-0002/schedules/database/u23-schedule-0001/disable", map[string]any{}).
		AssertRedirectBack()
	disabled, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u23-schedule-0001").First(app.client.Context())
	if err != nil || disabled.SaveS3 || disabled.S3StorageID != nil {
		t.Fatalf("schedule = %+v (%v), want S3 off with no storage", disabled, err)
	}
}

func TestU23StorageResourcesOtherTeamAndMember(t *testing.T) {
	app := u23App(t)
	first := u23SeedStorage(t, app, 0, "u23-storage-0001", "First")
	u23SeedStorage(t, app, 0, "u23-storage-0002", "Second")
	u23SeedSchedule(t, app, first)

	move := map[string]any{"storageUuid": "u23-storage-0002"}
	app.client.ActingAs(app.other).
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/move", move).AssertNotFound()
	app.client.ActingAs(app.other).
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/disable", map[string]any{}).AssertNotFound()
	app.client.ActingAs(app.member).
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/move", move).AssertForbidden()
	app.client.ActingAs(app.member).
		PostJSON("/storages/u23-storage-0001/schedules/database/u23-schedule-0001/disable", map[string]any{}).AssertForbidden()

	schedule, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u23-schedule-0001").First(app.client.Context())
	if err != nil || schedule.S3StorageID == nil || *schedule.S3StorageID != first || !schedule.SaveS3 {
		t.Fatalf("schedule = %+v (%v), want it untouched", schedule, err)
	}
}
