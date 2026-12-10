package jobs

// J-04 gate: the update and template jobs. The pure decision tables run
// without a database; the job tests use the shared Postgres with the PHP
// schema, in a database of their own (coolify_j04).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/database"
	"app/internal/versions"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

func TestJ04NewVersionAvailable(t *testing.T) {
	cases := []struct {
		name    string
		channel string
		latest  string
		current string
		want    bool
	}{
		{"newer", "stable", "4.6.1", "4.6.0", true},
		{"same", "stable", "4.6.0", "4.6.0", false},
		{"older", "stable", "4.5.9", "4.6.0", false},
		{"custom channel", "custom", "5.0.0", "4.6.0", false},
		{"beta ordering", "preview", "4.6.0-beta.2", "4.6.0-beta.1", true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := j04NewVersionAvailable(test.channel, test.latest, test.current); got != test.want {
				t.Fatalf("j04NewVersionAvailable(%q, %q, %q) = %v, want %v", test.channel, test.latest, test.current, got, test.want)
			}
		})
	}
}

func TestJ04ReleasesToChangelog(t *testing.T) {
	releases := []j04Release{
		{TagName: "v4.6.1", PublishedAt: "2024-05-02T10:00:00Z"},
		{TagName: "v4.6.0", Name: "Big release", Body: "Notes", PublishedAt: "2024-04-30T08:00:00Z"},
		{TagName: "v4.5.0", Draft: true, PublishedAt: "2024-04-01T08:00:00Z"},
	}

	entries, err := j04ReleasesToChangelog(releases)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2 (the draft is skipped)", len(entries))
	}
	if entries[0].Title != "v4.6.1" || entries[0].Content != "No release notes available." {
		t.Fatalf("fallbacks = %+v", entries[0])
	}
	if entries[0].PublishedAt != "2024-05-02T10:00:00.000000Z" {
		t.Fatalf("published_at = %q", entries[0].PublishedAt)
	}

	many := make([]j04Release, 12)
	for index := range many {
		many[index] = j04Release{TagName: "tag", PublishedAt: "2024-01-01T00:00:00Z"}
	}
	limited, err := j04ReleasesToChangelog(many)
	if err != nil {
		t.Fatalf("transform many: %v", err)
	}
	if len(limited) != 10 {
		t.Fatalf("limited = %d, want 10", len(limited))
	}

	if _, err := j04ReleasesToChangelog([]j04Release{{TagName: "bad", PublishedAt: "not a date"}}); err == nil {
		t.Fatal("a release without a readable date must fail")
	}
}

func TestJ04WriteChangelog(t *testing.T) {
	directory := t.TempDir()
	now := time.Date(2024, 5, 3, 12, 0, 0, 0, time.UTC)
	entries := []j04ChangelogEntry{
		{TagName: "old", Title: "old", Content: "<p>old</p>", PublishedAt: "2024-04-01T08:00:00.000000Z"},
		{TagName: "new", Title: "new", Content: "<p>new</p>", PublishedAt: "2024-04-09T08:00:00.000000Z"},
	}

	if err := j04WriteChangelog(directory, entries, now); err != nil {
		t.Fatalf("write: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(directory, "changelogs", "2024-04.json"))
	if err != nil {
		t.Fatalf("read the month: %v", err)
	}
	if strings.Contains(string(content), `\u003c`) || strings.Contains(string(content), `\u0026`) {
		t.Fatalf("the file escaped HTML: %s", content)
	}

	var month j04ChangelogMonth
	if err := json.Unmarshal(content, &month); err != nil {
		t.Fatalf("decode the month: %v", err)
	}
	if len(month.Entries) != 2 || month.Entries[0].TagName != "new" || month.Entries[1].TagName != "old" {
		t.Fatalf("entries = %+v", month.Entries)
	}
	if month.LastUpdated != "2024-05-03T12:00:00.000000Z" {
		t.Fatalf("last_updated = %q", month.LastUpdated)
	}
}

func TestJ04PullChangelogWritesMonths(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name":"v4.6.1","name":"","body":"","published_at":"2024-05-02T10:00:00Z","draft":false},
			{"tag_name":"v4.6.0","name":"Six","body":"Notes","published_at":"2024-04-30T08:00:00Z","draft":false}
		]`))
	}))
	defer server.Close()

	directory := t.TempDir()
	job := PullChangelog{URL: server.URL, BasePath: directory, Now: func() time.Time { return time.Unix(0, 0).UTC() }}
	if err := job.Handle(context.Background()); err != nil {
		t.Fatalf("pull: %v", err)
	}

	for _, month := range []string{"2024-05", "2024-04"} {
		if _, err := os.Stat(filepath.Join(directory, "changelogs", month+".json")); err != nil {
			t.Fatalf("month %s: %v", month, err)
		}
	}

	months, err := versions.AvailableMonths(directory)
	if err != nil || len(months) != 2 || months[0] != "2024-05" {
		t.Fatalf("months = %v, %v", months, err)
	}
}

func TestJ04ServiceTemplatesCDNURL(t *testing.T) {
	official := "https://cdn.example.com/coolify/service-templates-latest.json"
	cases := []struct {
		name    string
		dev     bool
		version string
		want    string
	}{
		{"dev", true, "4.6.0", ""},
		{"stable", false, "4.6.0", official},
		{"preview", false, "4.6.0-beta.2", "https://cdn.example.com/coolify/preview/service-templates-latest.json"},
		{"nightly", false, "4.6.0-nightly.1", ""},
		{"nightly with date", false, "4.6.0-alpha.1.20240101.1", "https://cdn.example.com/coolify/nightly/service-templates-latest.json"},
		{"rc dated", false, "4.6.0-rc.1.20240101.1", "https://cdn.example.com/coolify/nightly/service-templates-latest.json"},
		{"unknown", false, "main", ""},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := j04ServiceTemplatesCDNURL(test.dev, test.version, official); got != test.want {
				t.Fatalf("url = %q, want %q", got, test.want)
			}
		})
	}
}

func TestJ04ValidServiceTemplatesBundle(t *testing.T) {
	cases := map[string]bool{
		`{"plausible":{"port":"8000"}}`: true,
		`[]`:                            false,
		`{}`:                            false,
		`<html>error</html>`:            false,
	}
	for body, want := range cases {
		if got := j04ValidServiceTemplatesBundle([]byte(body)); got != want {
			t.Fatalf("valid(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestJ04PullTemplatesStoresBundle(t *testing.T) {
	bundle := `{"plausible":{"name":"Plausible","port":"8000"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(bundle))
	}))
	defer server.Close()

	_, ctx := j04Client(t)
	directory := t.TempDir()
	cacheKey := "j04:templates"
	job := PullTemplatesFromCDN{URL: server.URL, Path: filepath.Join(directory, "bundle.json"), CacheKey: cacheKey}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("pull: %v", err)
	}

	written, err := os.ReadFile(filepath.Join(directory, "bundle.json"))
	if err != nil || string(written) != bundle {
		t.Fatalf("bundle = %q, %v", written, err)
	}

	cached, found, err := cache.Get[map[string]any](ctx, cacheKey+":"+server.URL)
	if err != nil || !found {
		t.Fatalf("cache entry = %+v, %v, %v", cached, found, err)
	}
	if cached["json"] != bundle {
		t.Fatalf("cached json = %v", cached["json"])
	}

	// A 200 error page must keep the stored bundle.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>nope</html>`))
	}))
	defer bad.Close()
	job.URL = bad.URL
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("pull invalid: %v", err)
	}
	written, _ = os.ReadFile(filepath.Join(directory, "bundle.json"))
	if string(written) != bundle {
		t.Fatal("an invalid bundle replaced the stored one")
	}

}

func TestJ04PullContainers(t *testing.T) {
	data := map[string]any{
		"containers": []any{
			map[string]any{
				"name":          "app-1",
				"state":         "running",
				"health_status": "healthy",
				"labels":        map[string]any{"coolify.managed": "true", "coolify.applicationUuid": "uuid-a"},
				"restart_count": float64(2),
			},
			map[string]any{"name": "stopped", "state": "exited"},
			map[string]any{"name": "unknown", "labels": `{"coolify.managed":"true"}`},
		},
		"snapshot": map[string]any{"complete": false},
	}

	containers, err := j04ParsePushContainers(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(containers) != 3 {
		t.Fatalf("containers = %d", len(containers))
	}
	if got := j04PushContainerStatus(containers[0]); got != "running:healthy" {
		t.Fatalf("status = %q", got)
	}
	if got := j04PushContainerStatus(containers[1]); got != "exited" {
		t.Fatalf("exited status = %q", got)
	}
	if got := j04PushContainerStatus(containers[2]); got != "exited" {
		t.Fatalf("default status = %q", got)
	}
	if containers[0].RestartCount == nil || *containers[0].RestartCount != 2 {
		t.Fatalf("restart count = %v", containers[0].RestartCount)
	}
	if containers[2].Labels["coolify.managed"] != "true" {
		t.Fatalf("string labels = %v", containers[2].Labels)
	}
	if j04PushCompleteSnapshot(data) {
		t.Fatal("snapshot.complete false must be incomplete")
	}
	if !j04PushCompleteSnapshot(map[string]any{}) {
		t.Fatal("a missing snapshot is complete")
	}
}

func TestJ04LabelsAndOwnerResolution(t *testing.T) {
	if got := j04OwnerUUID(map[string]string{"coolify.applicationUuid": "abc"}, "application"); got != "abc" {
		t.Fatalf("uuid label = %q", got)
	}
	if got := j04OwnerUUID(map[string]string{"coolify.applicationId": "5", "com.docker.compose.project": "legacy"}, "application"); got != "legacy" {
		t.Fatalf("legacy project = %q", got)
	}
	if got := j04OwnerUUID(map[string]string{"coolify.applicationId": "5"}, "application"); got != "" {
		t.Fatalf("legacy without project = %q", got)
	}
	if !j04ContainerOfType(map[string]string{"coolify.databaseId": "9"}, "database") {
		t.Fatal("the numeric id label identifies the type")
	}
	if !j04DashSeparatedPart("myapp-abc123-104512123456", "abc123") {
		t.Fatal("the uuid is a dash-separated part")
	}
	if j04DashSeparatedPart("myapp-xabc123", "abc123") {
		t.Fatal("a partial match is not an owner")
	}

	applications := map[string]*models.Application{"app-uuid": {ID: 7, UUID: "app-uuid"}}
	owner := j04ResolveApplicationID(map[string]string{"coolify.applicationUuid": "app-uuid"}, applications, nil)
	if owner == nil || *owner != 7 {
		t.Fatalf("owner = %v", owner)
	}
	legacy := j04ResolveApplicationID(map[string]string{
		"coolify.applicationId": "5",
		"coolify.name":          "web-app-uuid-1234",
	}, applications, nil)
	if legacy == nil || *legacy != 7 {
		t.Fatalf("legacy owner = %v", legacy)
	}
	if owner := j04ResolveApplicationID(map[string]string{"coolify.name": "web-app-uuid-1234"}, applications, nil); owner != nil {
		t.Fatalf("a name without the id label resolved to %v", owner)
	}
	foreign := j04ResolveApplicationID(map[string]string{"coolify.applicationUuid": "other"}, applications, map[string]int64{"other": 42})
	if foreign == nil || *foreign != 42 {
		t.Fatalf("foreign owner = %v", foreign)
	}
}

func TestJ04ResolveServiceSub(t *testing.T) {
	service := &models.Service{
		ID: 3,
		Applications: []models.ServiceApplication{
			{ID: 11, UUID: "app-1", Name: "web"},
			{ID: 12, UUID: "app-2", Name: "worker"},
		},
		Databases: []models.ServiceDatabase{
			{ID: 21, UUID: "db-1", Name: "postgres"},
		},
	}

	kind, part := j04ResolveServiceSub(service, map[string]string{"coolify.service.subType": "application", "coolify.service.subUuid": "app-2"})
	if kind != "application" || part == nil || part.id != 12 {
		t.Fatalf("uuid part = %q, %+v", kind, part)
	}

	kind, part = j04ResolveServiceSub(service, map[string]string{"coolify.service.subType": "database", "com.docker.compose.service": "postgres"})
	if kind != "database" || part == nil || part.id != 21 {
		t.Fatalf("compose part = %q, %+v", kind, part)
	}

	// A converted part keeps its compose name after the type changed.
	kind, part = j04ResolveServiceSub(service, map[string]string{"coolify.service.subType": "database", "com.docker.compose.service": "web"})
	if kind != "application" || part == nil || part.id != 11 {
		t.Fatalf("converted part = %q, %+v", kind, part)
	}

	kind, part = j04ResolveServiceSub(service, map[string]string{"coolify.service.subType": "application", "coolify.service.subId": "12"})
	if kind != "application" || part == nil || part.id != 12 {
		t.Fatalf("legacy part = %q, %+v", kind, part)
	}
}

func TestJ04CheckForUpdatesStoresAvailability(t *testing.T) {
	_, ctx := j04Client(t)
	j04SeedInstanceSettings(t, ctx, "stable", false)

	job := CheckForUpdates{
		CurrentVersion: "4.6.0",
		Refresh: func(context.Context, int) (*versions.Snapshot, error) {
			return &versions.Snapshot{Coolify: versions.Versioned{Version: "4.6.1"}}, nil
		},
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || !settings.NewVersionAvailable {
		t.Fatalf("new_version_available = %v, %v", settings, err)
	}

	// The custom channel never reports an update, and a development instance
	// never asks the CDN.
	if _, err := db.Exec(ctx, "update instance_settings set update_channel = 'custom' where id = 0"); err != nil {
		t.Fatalf("set the channel: %v", err)
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("check custom: %v", err)
	}
	settings, _ = models.InstanceSettingsFor(ctx)
	if settings.NewVersionAvailable {
		t.Fatal("the custom channel reported a new version")
	}

	dev := CheckForUpdates{IsDev: true, Refresh: func(context.Context, int) (*versions.Snapshot, error) {
		t.Fatal("a development instance asked the CDN")

		return nil, nil
	}}
	if err := dev.Handle(ctx); err != nil {
		t.Fatalf("check dev: %v", err)
	}
}

func TestJ04UpdateCoolifySkipsWithoutNewVersion(t *testing.T) {
	_, ctx := j04Client(t)
	j04SeedInstanceSettings(t, ctx, "stable", false)

	checks := 0
	job := UpdateCoolify{Check: func(context.Context) error {
		checks++

		return nil
	}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("update: %v", err)
	}
	if checks != 1 {
		t.Fatalf("checks = %d, want 1", checks)
	}
}

func TestJ04CheckHelperImageStoresNewerVersion(t *testing.T) {
	_, ctx := j04Client(t)
	j04SeedInstanceSettings(t, ctx, "stable", false)

	directory := t.TempDir()
	versionsPath := filepath.Join(directory, "versions.json")
	if err := os.WriteFile(versionsPath, []byte(`{
		"stable": {"coolify": {"version": "4.6.1"}, "helper": {"version": "1.0.25"}},
		"preview": {}, "nightly": {}
	}`), 0o644); err != nil {
		t.Fatalf("write versions: %v", err)
	}
	upstreamPath := filepath.Join(directory, "upstream.json")
	if err := os.WriteFile(upstreamPath, []byte(`{"helper": {"v1": {"version": "1.0.10"}}}`), 0o644); err != nil {
		t.Fatalf("write upstream: %v", err)
	}
	if _, err := db.Exec(ctx, "update instance_settings set helper_version = '1.0.10' where id = 0"); err != nil {
		t.Fatalf("set the helper version: %v", err)
	}

	job := CheckHelperImage{VersionsPath: versionsPath, UpstreamPath: upstreamPath, CurrentVersion: "4.6.0"}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("helper image: %v", err)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings.HelperVersion != "1.0.25" {
		t.Fatalf("helper_version = %q, %v", settings.HelperVersion, err)
	}
}

func TestJ04RegenerateSslCertReplacesTheExpiringCertificate(t *testing.T) {
	_, ctx := j04Database(t)
	now := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)

	server := j04SeedServer(t, ctx, 1, "10.0.0.5")
	ca, err := database.GenerateCACertificate("Coolify CA Certificate", now)
	if err != nil {
		t.Fatalf("generate the CA: %v", err)
	}
	j04SeedCertificate(t, ctx, j04CertificateSeed{
		ServerID:         server,
		CommonName:       "Coolify CA Certificate",
		Certificate:      ca.CertificatePEM,
		Key:              ca.PrivateKeyPEM,
		IsCa:             true,
		ValidUntil:       now.AddDate(1, 0, 0),
		ResourceType:     nil,
		ResourceID:       nil,
		ConfigurationDir: nil,
		MountPath:        nil,
	})

	expiring, err := database.GenerateServerCertificate("db-uuid", "10.0.0.5", ca.CertificatePEM, ca.PrivateKeyPEM, now)
	if err != nil {
		t.Fatalf("generate the expiring certificate: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into standalone_postgresqls (id, uuid, name, postgres_password, status, destination_type, destination_id, environment_id) values (9, 'db-uuid', 'db', ?, 'running', ?, 1, 1)", "", models.StandaloneDockerMorphName); err != nil {
		t.Fatalf("insert the database: %v", err)
	}
	resourceType := models.StandalonePostgresqlMorphName
	resourceID := int64(9)
	configurationDir := "/data/coolify/databases/db-uuid"
	mountPath := "/var/lib/postgresql/certs"
	oldID := j04SeedCertificate(t, ctx, j04CertificateSeed{
		ServerID:         server,
		CommonName:       "db-uuid",
		Certificate:      expiring.CertificatePEM,
		Key:              expiring.PrivateKeyPEM,
		IsCa:             false,
		ValidUntil:       now.AddDate(0, 0, 3),
		ResourceType:     &resourceType,
		ResourceID:       &resourceID,
		ConfigurationDir: &configurationDir,
		MountPath:        &mountPath,
	})

	job := RegenerateSslCert{Now: func() time.Time { return now }}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("regenerate: %v", err)
	}

	if _, err := model.Find[models.SslCertificate](ctx, oldID); err == nil {
		t.Fatal("the expiring certificate row still exists")
	}

	renewed, err := model.Query[models.SslCertificate]().WhereEq("is_ca_certificate", false).First(ctx)
	if err != nil {
		t.Fatalf("read the renewed certificate: %v", err)
	}
	if renewed.CommonName != "db-uuid" || renewed.ResourceID == nil || *renewed.ResourceID != 9 {
		t.Fatalf("renewed = %+v", renewed)
	}
	if !renewed.ValidUntil.After(now.AddDate(0, 0, 300)) {
		t.Fatalf("valid_until = %s", renewed.ValidUntil)
	}

	files, err := model.Query[models.LocalFileVolume]().WhereEq("resource_id", 9).OrderBy("id").Get(ctx)
	if err != nil {
		t.Fatalf("read the file storages: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %d, want the certificate and the key", len(files))
	}
	if files[0].FsPath != configurationDir+"/ssl/server.crt" || files[0].Chmod == nil || *files[0].Chmod != "644" {
		t.Fatalf("certificate file = %+v", files[0])
	}
	if files[1].FsPath != configurationDir+"/ssl/server.key" || files[1].Chmod == nil || *files[1].Chmod != "600" {
		t.Fatalf("key file = %+v", files[1])
	}
}

func TestJ04PushServerUpdateReconcilesContainers(t *testing.T) {
	_, ctx := j04Database(t)
	now := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)

	serverID := j04SeedServer(t, ctx, 1, "10.0.0.5")
	destination := int64(1)
	if _, err := db.Exec(ctx, "insert into standalone_dockers (id, uuid, name, network, server_id) values (1, 'destination-uuid', 'coolify', 'coolify', 1)"); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}

	j04SeedApplication(t, ctx, 1, "app-uuid", destination, "running:healthy")
	j04SeedApplication(t, ctx, 2, "gone-uuid", destination, "running:healthy")
	if _, err := db.Exec(ctx, "insert into application_previews (id, uuid, application_id, pull_request_id, pull_request_html_url, status) values (1, 'preview-uuid', 1, 7, 'https://example.com/pr/7', 'running:healthy')"); err != nil {
		t.Fatalf("insert the preview: %v", err)
	}

	if _, err := db.Exec(ctx, `insert into services (id, uuid, name, environment_id, server_id, docker_compose_raw) values (1, 'service-uuid', 'stack', 1, 1, 'services: {}')`); err != nil {
		t.Fatalf("insert the service: %v", err)
	}
	if _, err := db.Exec(ctx, `insert into service_applications (id, uuid, name, service_id, status) values (1, 'service-app-uuid', 'web', 1, 'exited')`); err != nil {
		t.Fatalf("insert the service application: %v", err)
	}
	if _, err := db.Exec(ctx, `insert into service_databases (id, uuid, name, service_id, status) values (1, 'service-db-uuid', 'db', 1, 'running:healthy')`); err != nil {
		t.Fatalf("insert the service database: %v", err)
	}

	if _, err := db.Exec(ctx, `insert into standalone_postgresqls (id, uuid, name, postgres_password, status, destination_type, destination_id) values (1, 'database-uuid', 'db', ?, 'exited', ?, 1)`, "", models.StandaloneDockerMorphName); err != nil {
		t.Fatalf("insert the database: %v", err)
	}

	data := map[string]any{
		"containers": []any{
			j04AppContainer("app-uuid", "0", "web", "running", "healthy", 0),
			j04AppContainer("app-uuid", "7", "web", "running", "healthy", 0),
			map[string]any{
				"name":   "service-stack-web",
				"state":  "running",
				"labels": map[string]any{"coolify.managed": "true", "coolify.serviceUuid": "service-uuid", "coolify.service.subType": "application", "coolify.service.subUuid": "service-app-uuid", "com.docker.compose.service": "web"},
			},
			map[string]any{
				"name":   "database-uuid",
				"state":  "running",
				"labels": map[string]any{"coolify.managed": "true", "com.docker.compose.service": "database-uuid"},
			},
		},
		"snapshot": map[string]any{"complete": true},
	}

	job := PushServerUpdate{Server: models.Server{ID: serverID}, Data: data, Now: func() time.Time { return now }}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("push: %v", err)
	}

	application, err := model.Find[models.Application](ctx, 1)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	if application.Status != "running:healthy" || application.ContainerPresent == nil || !*application.ContainerPresent {
		t.Fatalf("application = %+v", application)
	}

	gone, err := model.Find[models.Application](ctx, 2)
	if err != nil || gone.Status != "exited" || (gone.ContainerPresent != nil && *gone.ContainerPresent) {
		t.Fatalf("missing application = %+v, %v", gone, err)
	}

	preview, err := model.Find[models.ApplicationPreview](ctx, 1)
	if err != nil || preview.Status != "running:healthy" {
		t.Fatalf("preview = %+v, %v", preview, err)
	}

	serviceApplication, err := model.Find[models.ServiceApplication](ctx, 1)
	if err != nil || serviceApplication.Status != "running:unknown" {
		t.Fatalf("service application = %+v, %v", serviceApplication, err)
	}

	serviceDatabase, err := model.Find[models.ServiceDatabase](ctx, 1)
	if err != nil || serviceDatabase.Status != "exited" {
		t.Fatalf("service database = %+v, %v", serviceDatabase, err)
	}

	databaseStatus, err := db.SelectOne[string](ctx, "select status from standalone_postgresqls where id = 1")
	if err != nil || databaseStatus != "running:unknown" {
		t.Fatalf("database status = %q, %v", databaseStatus, err)
	}
}

func TestJ04PushServerUpdateDetectsRestartLimit(t *testing.T) {
	_, ctx := j04Database(t)

	serverID := j04SeedServer(t, ctx, 1, "10.0.0.5")
	if _, err := db.Exec(ctx, "insert into standalone_dockers (id, uuid, name, network, server_id) values (1, 'destination-uuid', 'coolify', 'coolify', 1)"); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}
	j04SeedApplication(t, ctx, 1, "app-uuid", 1, "running:healthy")
	if _, err := db.Exec(ctx, "update applications set max_restart_count = 3 where id = 1"); err != nil {
		t.Fatalf("set the restart maximum: %v", err)
	}

	stopped := 0
	job := PushServerUpdate{
		Server: models.Server{ID: serverID},
		Data: map[string]any{
			"containers": []any{j04AppContainer("app-uuid", "0", "web", "running", "healthy", 3)},
			"snapshot":   map[string]any{"complete": true},
		},
		Actions: &J04PushActions{StopApplication: func(context.Context, int64) error {
			stopped++

			return nil
		}},
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("push: %v", err)
	}

	application, err := model.Find[models.Application](ctx, 1)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	if !application.RestartLimitReached || application.RestartCount != 3 {
		t.Fatalf("application = %+v, want the limit reached with 3 restarts", application)
	}
	if stopped != 1 {
		t.Fatalf("stop calls = %d, want 1", stopped)
	}

	// A push whose container has exited does not stop it again.
	job.Data["containers"] = []any{j04AppContainer("app-uuid", "0", "web", "exited", "", 3)}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("second push: %v", err)
	}
	if stopped != 1 {
		t.Fatalf("stop calls after the exited push = %d, want 1", stopped)
	}
}

func j04AppContainer(uuid, pullRequestID, service, state, health string, restarts int) map[string]any {
	return map[string]any{
		"name":          uuid + "-" + pullRequestID,
		"state":         state,
		"health_status": health,
		"labels": map[string]any{
			"coolify.managed":            "true",
			"coolify.applicationUuid":    uuid,
			"coolify.pullRequestId":      pullRequestID,
			"com.docker.compose.service": service,
		},
		"restart_count": float64(restarts),
	}
}

// j04Client builds an application context with the memory cache and the sync
// queue, for the jobs that need a framework subsystem.
func j04Client(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	return j04Database(t)
}

// j04Tables are created from the PHP schema, parents first.
var j04Tables = []string{
	"teams", "users", "team_user", "instance_settings", "private_keys", "servers", "server_settings",
	"standalone_dockers", "swarm_dockers", "projects", "environments", "applications", "application_previews",
	"additional_destinations", "services", "service_applications", "service_databases",
	"standalone_postgresqls", "standalone_redis", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites",
	"notification_throttles", "ssl_certificates", "local_file_volumes",
}

// j04Database resets the J-04 database and returns a context on it.
func j04Database(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	dsn := j04DatabaseURL(t)
	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client, client.Context()
}

// j04DatabaseURL creates and resets coolify_j04.
func j04DatabaseURL(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the J-04 job tests")
	}
	name := dbname.Name("coolify_j04")

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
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

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for _, table := range j04Tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range j04Tables {
		ddl, err := e17bCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create the %s sequence: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func j04SeedInstanceSettings(t *testing.T, ctx context.Context, channel string, available bool) {
	t.Helper()

	if _, err := db.Exec(ctx, "delete from instance_settings"); err != nil {
		t.Fatalf("clear the instance settings: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id, update_channel, new_version_available, helper_version) values (0, ?, ?, '1.0.0')", channel, available); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
}

func j04SeedServer(t *testing.T, ctx context.Context, id int64, ip string) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'J04 Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into projects (id, uuid, name, team_id) values (1, 'project-uuid', 'Project', 1)"); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into environments (id, uuid, name, project_id) values (1, 'environment-uuid', 'production', 1)"); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id, update_channel) values (0, 'stable')"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	if _, err := db.Exec(ctx, `insert into servers (id, uuid, name, ip, "user", team_id, private_key_id, proxy) values (?, ?, 'server', ?, 'root', 1, 1, '{"type":"NONE"}'::jsonb)`, id, "server-uuid-"+ip, ip); err != nil {
		t.Fatalf("insert the server: %v", err)
	}
	if _, err := db.Exec(ctx, `insert into server_settings (server_id, is_reachable, is_usable, server_disk_usage_notification_threshold) values (?, true, true, 80)`, id); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}

	return id
}

func j04SeedApplication(t *testing.T, ctx context.Context, id int64, uuid string, destination int64, status string) {
	t.Helper()

	if _, err := db.Exec(ctx, `insert into applications (id, uuid, name, status, git_repository, git_branch, build_pack, destination_type, destination_id, environment_id, docker_compose_raw)
		values (?, ?, 'app', ?, 'https://example.com/repo.git', 'main', 'nixpacks', ?, ?, 1, 'services: {}')`, id, uuid, status, models.StandaloneDockerMorphName, destination); err != nil {
		t.Fatalf("insert the application %d: %v", id, err)
	}
}

type j04CertificateSeed struct {
	ServerID         int64
	CommonName       string
	Certificate      string
	Key              string
	IsCa             bool
	ValidUntil       time.Time
	ResourceType     *string
	ResourceID       *int64
	ConfigurationDir *string
	MountPath        *string
}

func j04SeedCertificate(t *testing.T, ctx context.Context, seed j04CertificateSeed) int64 {
	t.Helper()

	certificate, err := crypt.EncryptString(ctx, seed.Certificate)
	if err != nil {
		t.Fatalf("encrypt the certificate: %v", err)
	}
	key, err := crypt.EncryptString(ctx, seed.Key)
	if err != nil {
		t.Fatalf("encrypt the key: %v", err)
	}

	id, err := db.SelectOne[int64](ctx, `insert into ssl_certificates
		(ssl_certificate, ssl_private_key, configuration_dir, mount_path, resource_type, resource_id, server_id, common_name, valid_until, is_ca_certificate)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
		certificate, key, seed.ConfigurationDir, seed.MountPath, seed.ResourceType, seed.ResourceID, seed.ServerID, seed.CommonName, seed.ValidUntil, seed.IsCa)
	if err != nil {
		t.Fatalf("insert the certificate: %v", err)
	}

	return id
}
