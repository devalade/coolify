package imagescan_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/imagescan"
	"app/models"
)

const e21cRunID = "e21crun0000000000000001"

var e21cTables = []string{
	"activity_log", "shared_environment_variables", "environment_variables", "application_settings",
	"applications", "environments", "project_settings", "projects", "standalone_dockers",
	"image_scans", "image_sboms", "server_host_scans", "server_settings", "servers",
	"private_keys", "image_scan_policies", "image_scan_ignores", "image_scan_notification_states",
	"application_deployment_queues", "teams",
}

// TestE21CReplaysThePhpScanJobs is the gate for E-21c. The PHP jobs recorded
// their remote commands and stored values in testdata/e21c/fixture.json through
// record.php; the Go port must produce the same commands and the same values.
func TestE21CReplaysThePhpScanJobs(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the image scan job gate")
	}
	fixture := e21cLoadFixture(t)
	dsn := e21bPrepareNamedDatabase(t, baseURL, "coolify_e21c_go")

	client := e21cTestClient(t, dsn)
	ctx := client.Context()

	t.Run("prepare image scanner", func(t *testing.T) {
		e21cTruncate(t, dsn)
		server := e21cSeedServer(t, ctx, dsn)
		remote := e21bRemoteWith([]e21bReply{
			{"coolify-scan-exit pull-syft", e21bMarker("pull-syft", 0, nil) + "\n" + e21bMarker("pull-grype", 0, nil) + "\n" + e21bMarker("pull-regctl", 0, nil) + "\n" + e21bMarker("pull-init", 0, nil) + "\n" + e21bMarker("db-volume", 0, nil)},
			{"coolify-scan-exit db-update", e21bMarker("db-update", 0, nil)},
			{"coolify-scan-exit db-status", e21bMarker("db-status", 0, nil) + "\n" + e21bPayload(`{"valid":true,"built":"2026-12-08T00:00:00Z"}`)},
			{"coolify-scan-exit scanner-images", e21bMarker("scanner-images", 0, nil)},
			{"coolify-scan-exit disk-db", e21bMarker("disk-db", 0, e21bInt(512)) + "\n" + e21bMarker("disk-sboms", 0, e21bInt(128))},
		})
		delay, err := imagescan.E21cPrepareImageScanner(ctx, e21cDeps(remote), server, 1, imagescan.E21cScanMaxAttempts)
		if err != nil {
			t.Fatalf("PrepareImageScanner: %v", err)
		}
		if delay != nil {
			t.Fatalf("PrepareImageScanner retried after %s, want no retry", *delay)
		}
		e21cAssertCommands(t, "prepare-image-scanner", fixture["prepare-image-scanner"], remote.calls)
		state, failed := imagescan.E21cScannerState(ctx, server)
		if state != fixture["prepare-image-scanner"]["state"] {
			t.Fatalf("scanner state = %q, want %v", state, fixture["prepare-image-scanner"]["state"])
		}
		if failed != "" {
			t.Fatalf("scanner failed step = %q, want none", failed)
		}
		built, _, _ := cacheGet(t, ctx, imagescan.ScannerBuiltAtKey(server))
		if built != fixture["prepare-image-scanner"]["built_at"] {
			t.Fatalf("built at = %v, want %v", built, fixture["prepare-image-scanner"]["built_at"])
		}
		if disk := imagescan.E21cScannerDiskUsedBytes(ctx, server); disk == nil || *disk != 640 {
			t.Fatalf("disk used = %v, want 640", disk)
		}
	})

	t.Run("scan resource images", func(t *testing.T) {
		e21cTruncate(t, dsn)
		server := e21cSeedServer(t, ctx, dsn)
		application := e21cSeedApplication(t, ctx, dsn, server)
		remote := e21bRemoteWith([]e21bReply{
			{"df -P", "1000000000000 1000000000000"},
			{"coolify-scan-exit db-status", e21bMarker("db-status", 0, e21bInt(41)) + "\n" + e21bPayload(`{"valid":true,"built":"2026-12-08T00:00:00Z"}`)},
			{"coolify-scan-exit inspect", e21bMarker("inspect", 0, nil) + "\n" + e21bPayload(e21cImageID()+"|nginx@sha256:"+strings.Repeat("b", 64)+"|linux/amd64|12345")},
			{"coolify-scan-exit save", e21bMarker("save", 0, nil) + "\n" + e21bMarker("sbom", 0, nil)},
			{"coolify-scan-exit packages", e21bMarker("packages", 0, e21bInt(len(e21cSyftRow()))) + "\n" + e21bPayload(e21cSyftRow())},
			{"coolify-scan-exit grype", e21bMarker("grype", 0, e21bInt(len(strings.Join(e21cGrypeRows(), "\n")))) + "\n" + e21bPayload(strings.Join(e21cGrypeRows(), "\n"))},
		})
		pull := true
		delay, err := imagescan.E21cScanResourceImages(ctx, e21cDeps(remote), application, nil, []string{"nginx:1.27"}, false, nil, pull, 1, imagescan.E21cScanMaxAttempts, "e21cjob0000000000000001")
		if err != nil {
			t.Fatalf("ScanResourceImages: %v", err)
		}
		if delay != nil {
			t.Fatalf("ScanResourceImages retried after %s, want no retry", *delay)
		}
		e21cAssertCommands(t, "scan-resource-images", fixture["scan-resource-images"], remote.calls)
		row, err := model.Query[models.ImageScan]().WhereEq("resource_type", `App\Models\Application`).WhereEq("resource_id", application.ID).First(ctx)
		if err != nil {
			t.Fatalf("read the scan: %v", err)
		}
		want := fixture["scan-resource-images"]["scan"].(map[string]any)
		if row.ImageID != want["image_id"] || row.ImageRef != want["image_ref"] || string(row.Status) != want["status"] {
			t.Fatalf("scan = (%s, %s, %s), want (%v, %v, %v)", row.ImageID, row.ImageRef, row.Status, want["image_id"], want["image_ref"], want["status"])
		}
		if row.Summary == nil || row.Summary.V["ignored"] != float64(0) {
			t.Fatalf("summary = %v, want ignored 0", row.Summary)
		}
		if row.Findings == nil || len(row.Findings.V) != 2 {
			t.Fatalf("findings = %d, want 2", len(row.Findings.V))
		}
	})

	t.Run("refresh image scan summaries", func(t *testing.T) {
		e21cTruncate(t, dsn)
		server := e21cSeedServer(t, ctx, dsn)
		application := e21cSeedApplication(t, ctx, dsn, server)
		findings := []map[string]any{{
			"id": "CVE-2024-1", "aliases": []any{"GHSA-aaaa"}, "severity": "high", "package": "openssl",
			"version": "3.0.1", "type": "deb", "fixState": "fixed", "fixedIn": "3.0.2", "kev": true, "epss": 0.02,
		}}
		scan := models.ImageScan{
			UUID: "e21cscn000000000000001", ServerID: server.ID, ImageID: e21cImageID(),
			ResourceType: `App\Models\Application`, ResourceID: application.ID, ImageRef: "nginx:1.27",
			Status: models.ImageScanCompleted, Findings: e21cFindings(findings),
			Summary: e21cSummary(), ScannedAt: e21cNowPointer(),
		}
		if err := model.Create(ctx, &scan); err != nil {
			t.Fatalf("seed the scan: %v", err)
		}
		scans, err := imagescan.E21cCurrentForTeam(ctx, 1)
		if err != nil {
			t.Fatalf("CurrentForTeam: %v", err)
		}
		if err := imagescan.E21cRefreshSummaries(ctx, scans); err != nil {
			t.Fatalf("RefreshSummaries: %v", err)
		}
		row, err := model.Find[models.ImageScan](ctx, scan.ID)
		if err != nil {
			t.Fatalf("read the scan: %v", err)
		}
		if row.Summary == nil {
			t.Fatal("summary is nil")
		}
		security, ok := row.Summary.V["security"].(map[string]any)
		if !ok {
			t.Fatalf("no security status: %v", row.Summary.V)
		}
		if security["status"] != "check_needed" || security["check_reason"] != "versions_unchecked" {
			t.Fatalf("status = (%v, %v), want (check_needed, versions_unchecked)", security["status"], security["check_reason"])
		}
		facts, _ := security["facts"].(map[string]any)
		counts, _ := facts["counts"].(map[string]any)
		if counts["signal_unfixed"] != float64(1) || counts["kev_unfixed"] != float64(1) {
			t.Fatalf("counts = %v, want one exploited unfixed problem", counts)
		}
	})
}

func e21cTestClient(t *testing.T, dsn string) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("\x07", 32))),
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
}

func e21cLoadFixture(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/e21c/fixture.json")
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	var fixture map[string]map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode the fixture: %v", err)
	}

	return fixture
}

func e21cTruncate(t *testing.T, dsn string) {
	t.Helper()
	e21bExec(t, dsn, "truncate table "+strings.Join(e21cTables, ", ")+" restart identity cascade")
	e21bExec(t, dsn, "insert into instance_settings (id) values (0) on conflict (id) do nothing")
}

func e21cSeedServer(t *testing.T, ctx context.Context, dsn string) *models.Server {
	t.Helper()
	e21bExec(t, dsn, "insert into teams (id, name, personal_team) values (1, 'Golden Team', false)")
	pem := e21bPrivateKey(t)
	key := &models.PrivateKey{UUID: "e21ckey000000000000001", Name: "golden", TeamID: 1, PrivateKey: &crypt.Encrypted[string]{Value: pem}}
	if err := model.Create(ctx, key); err != nil {
		t.Fatalf("create the private key: %v", err)
	}
	server := &models.Server{UUID: "e21csrv000000000000001", Name: "scan-host", IP: "10.0.0.9", Port: 22, User: "root", TeamID: 1, PrivateKeyID: key.ID}
	if err := model.Create(ctx, server); err != nil {
		t.Fatalf("create the server: %v", err)
	}
	setting := models.ServerSetting{ServerID: server.ID, IsReachable: true, IsUsable: true, IsImageScanEnabled: true, ImageScanMemoryMb: 1024, ImageScanSyftTimeout: 600, ImageScanGrypeTimeout: 600}
	if err := model.Create(ctx, &setting); err != nil {
		t.Fatalf("create the server settings: %v", err)
	}
	server.Settings = &setting
	destination := models.StandaloneDocker{UUID: "e21cnet000000000000001", Name: "golden-net", Network: "coolify", ServerID: server.ID}
	if err := model.Create(ctx, &destination); err != nil {
		t.Fatalf("create the destination: %v", err)
	}

	return server
}

func e21cSeedApplication(t *testing.T, ctx context.Context, dsn string, server *models.Server) *models.Application {
	t.Helper()
	project := models.Project{UUID: "e21cprj000000000000001", Name: "Golden", TeamID: 1}
	if err := model.Create(ctx, &project); err != nil {
		t.Fatalf("create the project: %v", err)
	}
	environment := models.Environment{UUID: "e21cenv000000000000001", Name: "production", ProjectID: project.ID}
	if err := model.Create(ctx, &environment); err != nil {
		t.Fatalf("create the environment: %v", err)
	}
	destination, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		t.Fatalf("read the destination: %v", err)
	}
	destinationType := `App\Models\StandaloneDocker`
	imageName := "nginx"
	imageTag := "1.27"
	ports := "80"
	application := models.Application{
		UUID: "e21capp000000000000001", Name: "golden-app", EnvironmentID: environment.ID,
		DestinationID: &destination.ID, DestinationType: &destinationType, BuildPack: models.BuildPackDockerImage,
		GitRepository: "https://github.com/example/golden.git", GitBranch: "main",
		DockerRegistryImageName: &imageName, DockerRegistryImageTag: &imageTag, PortsExposes: &ports,
	}
	if err := model.Create(ctx, &application); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	setting := models.ApplicationSetting{ApplicationID: application.ID, IsImageScanEnabled: true}
	if err := model.Create(ctx, &setting); err != nil {
		t.Fatalf("create the application settings: %v", err)
	}
	application.Settings = &setting

	return &application
}

func e21cDeps(remote imagescan.ScanRemote) imagescan.Deps {
	return imagescan.Deps{
		Remote: remote,
		Now:    func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) },
		NewID:  func(int) string { return e21cRunID },
	}
}

func e21cAssertCommands(t *testing.T, name string, recorded map[string]any, got []string) {
	t.Helper()
	raw, _ := recorded["commands"].([]any)
	want := make([]string, 0, len(raw))
	for _, item := range raw {
		if command, ok := item.(string); ok {
			want = append(want, command)
		}
	}
	if len(want) != len(got) {
		t.Fatalf("%s: %d commands, want %d\nwant: %v\ngot: %v", name, len(got), len(want), want, got)
	}
	for index := range want {
		if want[index] != got[index] {
			t.Fatalf("%s: command %d differs\nwant:\n%s\ngot:\n%s", name, index, want[index], got[index])
		}
	}
}

func e21cImageID() string { return "sha256:" + strings.Repeat("a", 64) }

func e21cSyftRow() string {
	return `{"id":"pkg-1","name":"openssl","version":"3.0.1","type":"deb","licenses":["Apache-2.0"],"purl":"pkg:deb/openssl@3.0.1"}`
}

func e21cGrypeRows() []string {
	return []string{
		`{"eol":null}`,
		`{"id":"CVE-2024-1","sev":"high","pkg":"openssl","ver":"3.0.1","type":"deb","fix":"fixed","fixv":["3.0.2"],"kev":true,"epss":0.01,"risk":6.5,"cvss":[],"rcvss":[],"ns":"debian:distro","mt":"exact-indirect-match","desc":"A problem in openssl."}`,
		`{"eol":null}`,
		`{"id":"CVE-2024-2","sev":"low","pkg":"zlib","ver":"1.3","type":"deb","fix":"wont-fix","kev":false,"cvss":[],"rcvss":[],"ns":"debian:distro","mt":"exact-indirect-match"}`,
	}
}

func e21cFindings(rows []map[string]any) *db.JSON[[]map[string]any] {
	value := db.NewJSON(rows)

	return &value
}

func e21cSummary() *db.JSON[map[string]any] {
	value := db.NewJSON(map[string]any{"ignored": 0, "eol_distro": nil, "truncated": false})

	return &value
}

// e21cNowPointer is a scan time one hour ago. RefreshSummaries judges staleness
// against the real clock (two days), so a fixed date would turn stale.
func e21cNowPointer() *time.Time {
	scanned := time.Now().UTC().Add(-time.Hour)

	return &scanned
}

func cacheGet(t *testing.T, ctx context.Context, key string) (any, bool, error) {
	t.Helper()

	return cache.Get[any](ctx, key)
}
