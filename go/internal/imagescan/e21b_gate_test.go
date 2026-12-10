package imagescan_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/imagescan"
	"app/models"
	"app/tests/dbname"
)

// e21bRunID is the run ID the PHP recording was normalized to.
const e21bRunID = "e21brun0000000000000001"

var e21bTables = []string{
	"activity_log", "shared_environment_variables", "environment_variables", "application_settings",
	"applications", "environments", "project_settings", "projects", "standalone_dockers",
	"image_scans", "image_sboms", "server_host_scans", "server_settings", "servers",
	"private_keys", "image_scan_policies", "image_scan_ignores", "application_deployment_queues", "teams",
}

// TestE21BReplaysThePhpScanActions is the gate for E-21b. The PHP actions
// recorded their remote commands and the rows they stored in
// testdata/e21b/fixture.json through record.php; the Go port must produce the
// same commands and the same rows.
func TestE21BReplaysThePhpScanActions(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the image scan gate")
	}
	fixture := e21bLoadFixture(t)
	dsn := e21bPrepareDatabase(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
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
	ctx := client.Context()

	t.Run("scan host packages", func(t *testing.T) {
		e21bTruncate(t, dsn)
		server := e21bSeedServer(t, ctx, dsn, true)
		remote := e21bRemoteWith(e21bHostReplies())
		deps := e21bDeps(remote)

		ok, err := imagescan.ScanHostPackages(ctx, deps, server)
		if err != nil {
			t.Fatalf("ScanHostPackages: %v", err)
		}
		if want, _ := fixture.ScanHostPackages["result"].(bool); ok != want {
			t.Fatalf("result = %v, want %v", ok, want)
		}
		e21bAssertCommands(t, "scan-host-packages", fixture.ScanHostPackages, remote.calls)

		row, err := model.Query[models.ServerHostScan]().WhereEq("server_id", server.ID).First(ctx)
		if err != nil {
			t.Fatalf("read the host scan: %v", err)
		}
		got := e21bHostScanMap(row)
		want, _ := fixture.ScanHostPackages["host_scan"].(map[string]any)
		e21bAssertJSON(t, "host scan", e21bDrop(want, "grype_db_built_at", "scanned_at"), got)
	})

	t.Run("scan image", func(t *testing.T) {
		e21bTruncate(t, dsn)
		server := e21bSeedServer(t, ctx, dsn, true)
		application, setting := e21bSeedApplication(t, ctx, server)
		owner, err := imagescan.NewScanOwner(application)
		if err != nil {
			t.Fatalf("build the owner: %v", err)
		}
		application.Settings = setting
		owner.ScanSettingEnabled = true

		remote := e21bRemoteWith(e21bImageReplies(fixture))
		scan, err := imagescan.ScanImage(ctx, e21bDeps(remote), imagescan.ScanImageRequest{
			Server:              server,
			Owner:               owner,
			ImageRef:            "nginx:1.27",
			QueueCandidateCheck: false,
		})
		if err != nil {
			t.Fatalf("ScanImage: %v", err)
		}
		e21bAssertCommands(t, "scan-image", fixture.ScanImage, remote.calls)

		row, err := model.Query[models.ImageScan]().
			WhereEq("resource_type", applicationMorph()).
			WhereEq("resource_id", application.ID).
			First(ctx)
		if err != nil {
			t.Fatalf("read the scan: %v", err)
		}
		got := e21bScanMap(row)
		want, _ := fixture.ScanImage["scan"].(map[string]any)
		e21bAssertJSON(t, "scan row", e21bDrop(want, "grype_db_built_at", "scanned_at"), got)

		sbom, err := model.Query[models.ImageSbom]().
			WhereEq("server_id", server.ID).
			WhereEq("image_id", scan.ImageID).
			First(ctx)
		if err != nil {
			t.Fatalf("read the SBOM: %v", err)
		}
		sbomMap := map[string]any{
			"server_id":          sbom.ServerID,
			"image_id":           sbom.ImageID,
			"platform":           sbom.Platform,
			"packages":           sbom.Packages.V,
			"packages_truncated": sbom.PackagesTruncated,
		}
		sbomWant, _ := fixture.ScanImage["sbom"].(map[string]any)
		e21bAssertJSON(t, "SBOM", sbomWant, sbomMap)
	})

	t.Run("refresh candidates", func(t *testing.T) {
		e21bTruncate(t, dsn)
		server := e21bSeedServer(t, ctx, dsn, true)
		application, _ := e21bSeedApplication(t, ctx, server)
		scan := e21bSeedCompletedScan(t, ctx, fixture, server, application)

		remote := e21bRemoteWith(e21bCandidateReplies(fixture))
		if err := imagescan.RefreshCandidates(ctx, e21bDeps(remote), scan.ID, 0, false); err != nil {
			t.Fatalf("RefreshCandidates: %v", err)
		}
		e21bAssertCommands(t, "refresh-candidates", fixture.RefreshCandidates, remote.calls)

		row, err := model.Find[models.ImageScan](ctx, scan.ID)
		if err != nil {
			t.Fatalf("read the checked scan: %v", err)
		}
		gotCandidates := e21bNormalizeTimes(row.Candidates.V)
		wantCandidates, _ := fixture.RefreshCandidates["candidates"].(map[string]any)
		e21bAssertJSON(t, "candidates", e21bNormalizeTimes(wantCandidates), gotCandidates)

		gotSummary := map[string]any{}
		if row.Summary != nil {
			for _, key := range []string{"ignored", "eol_distro", "truncated"} {
				gotSummary[key] = row.Summary.V[key]
			}
		}
		wantSummary, _ := fixture.RefreshCandidates["summary"].(map[string]any)
		e21bAssertJSON(t, "summary", wantSummary, gotSummary)
	})

	t.Run("set server scanning", func(t *testing.T) {
		e21bTruncate(t, dsn)
		server := e21bSeedServer(t, ctx, dsn, false)
		queued := 0
		deps := e21bDeps(nil)
		deps.DispatchPrepareScanner = func(context.Context, *models.Server) error {
			queued++

			return nil
		}

		if err := imagescan.SetServerImageScanning(ctx, deps, server, true); err != nil {
			t.Fatalf("enable scanning: %v", err)
		}
		if queued != 1 {
			t.Fatalf("queued %d scanner preparations, want 1", queued)
		}
		enabled, _ := fixture.SetScanningEnabled["enabled"].(bool)
		state, _ := fixture.SetScanningEnabled["state"].(string)
		if got := e21bSetting(t, ctx, server.ID).IsImageScanEnabled; got != enabled {
			t.Fatalf("enabled = %v, want %v", got, enabled)
		}
		e21bAssertCacheState(t, ctx, imagescan.ScannerStateKey(server), state)

		if err := imagescan.SetServerImageScanning(ctx, deps, server, false); err != nil {
			t.Fatalf("disable scanning: %v", err)
		}
		if e21bSetting(t, ctx, server.ID).IsImageScanEnabled {
			t.Fatal("scanning is still enabled")
		}
		e21bAssertCacheState(t, ctx, imagescan.ScannerStateKey(server), "")
	})
}

func applicationMorph() string { return `App\Models\Application` }

type e21bFixture struct {
	ScanHostPackages    map[string]any
	ScanImage           map[string]any
	RefreshCandidates   map[string]any
	SetScanningEnabled  map[string]any
	SetScanningDisabled map[string]any
	ImageID             string
	RepoDigest          string
	NextDigest          string
}

func e21bLoadFixture(t *testing.T) e21bFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/e21b/fixture.json")
	if err != nil {
		t.Fatalf("read the recorded fixture: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode the recorded fixture: %v", err)
	}
	fixture := e21bFixture{
		ScanHostPackages:    e21bMap(raw["scan-host-packages"]),
		ScanImage:           e21bMap(raw["scan-image"]),
		RefreshCandidates:   e21bMap(raw["refresh-candidates"]),
		SetScanningEnabled:  e21bMap(raw["set-scanning-enabled"]),
		SetScanningDisabled: e21bMap(raw["set-scanning-disabled"]),
		ImageID:             e21bString(raw["image_id"]),
		RepoDigest:          e21bString(raw["repo_digest"]),
		NextDigest:          e21bString(raw["next_digest"]),
	}

	return fixture
}

func e21bMap(value any) map[string]any {
	result, _ := value.(map[string]any)

	return result
}

func e21bString(value any) string {
	result, _ := value.(string)

	return result
}

// e21bPrepareDatabase creates the task database with the PHP schema of the
// tables that the scan actions touch.
func e21bPrepareDatabase(t *testing.T, baseURL string) string {
	return e21bPrepareNamedDatabase(t, baseURL, "coolify_e21b")
}

func e21bPrepareNamedDatabase(t *testing.T, baseURL, name string) string {
	t.Helper()
	name = dbname.Name(name)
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
	adminCtx := admin.Context(t.Context())
	if _, err := db.Exec(adminCtx, "drop database if exists "+name+" with (force)"); err != nil {
		t.Fatalf("drop %s: %v", name, err)
	}
	if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}

	targetURL := *base
	targetURL.Path = "/" + name
	dsn := targetURL.String()

	psql, err := exec.LookPath("psql")
	if err != nil {
		t.Skip("psql is not on PATH: the gate needs the PHP schema")
	}
	schema, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	command := exec.Command(psql, "-q", "-v", "ON_ERROR_STOP=1", dsn)
	command.Stdin = strings.NewReader(string(schema))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("load the PHP schema: %v\n%s", err, output)
	}

	return dsn
}

func e21bTableSQL(t *testing.T, dump, table string) string {
	t.Helper()
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		t.Fatalf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	plain := strings.Index(rest, "\n);")
	withOptions := -1
	if index := strings.Index(rest, "\n)\nWITH "); index >= 0 {
		if closing := strings.Index(rest[index:], ");"); closing >= 0 {
			withOptions = index + closing + len(");")
		}
	}
	switch {
	case plain < 0 && withOptions < 0:
		t.Fatalf("the CREATE TABLE for %s has no end", table)

		return ""
	case withOptions < 0 || (plain >= 0 && plain+len("\n);") < withOptions):
		return rest[:plain+len("\n);")]
	default:
		return rest[:withOptions]
	}
}

func e21bExec(t *testing.T, dsn, statement string) {
	t.Helper()
	target, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	defer target.Close()
	if _, err := db.Exec(target.Context(t.Context()), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func e21bTruncate(t *testing.T, dsn string) {
	t.Helper()
	e21bExec(t, dsn, "truncate table "+strings.Join(e21bTables, ", ")+" restart identity cascade")
	e21bExec(t, dsn, "insert into instance_settings (id) values (0) on conflict (id) do nothing")
}

func e21bSeedServer(t *testing.T, ctx context.Context, dsn string, scanEnabled bool) *models.Server {
	t.Helper()
	e21bExec(t, dsn, "insert into teams (id, name, personal_team) values (1, 'Golden Team', false)")

	pem := e21bPrivateKey(t)
	key := &models.PrivateKey{UUID: "e21bkey000000000000001", Name: "golden", TeamID: 1, PrivateKey: &crypt.Encrypted[string]{Value: pem}}
	if err := model.Create(ctx, key); err != nil {
		t.Fatalf("create the private key: %v", err)
	}
	server := &models.Server{
		UUID: "e21bsrv000000000000001", Name: "scan-host", IP: "10.0.0.9", Port: 22,
		User: "root", TeamID: 1, PrivateKeyID: key.ID,
	}
	if err := model.Create(ctx, server); err != nil {
		t.Fatalf("create the server: %v", err)
	}
	setting := models.ServerSetting{
		ServerID:              server.ID,
		IsReachable:           true,
		IsUsable:              true,
		IsImageScanEnabled:    scanEnabled,
		ImageScanMemoryMb:     1024,
		ImageScanSyftTimeout:  600,
		ImageScanGrypeTimeout: 600,
	}
	if err := model.Create(ctx, &setting); err != nil {
		t.Fatalf("create the server settings: %v", err)
	}
	server.Settings = &setting

	return server
}

func e21bPrivateKey(t *testing.T) string {
	t.Helper()
	const pem = `-----BEGIN PRIVATE KEY-----
MC4CAQAwBQYDK2VwBCIEIE0i8ehaxvBtYSNRt6q8TqQ6AJreD/ON9EzGqHWtz1FN
-----END PRIVATE KEY-----`

	return pem
}

func e21bSeedApplication(t *testing.T, ctx context.Context, server *models.Server) (*models.Application, *models.ApplicationSetting) {
	t.Helper()
	project := &models.Project{UUID: "e21bprj000000000000001", Name: "Golden", TeamID: 1}
	if err := model.Create(ctx, project); err != nil {
		t.Fatalf("create the project: %v", err)
	}
	environment := &models.Environment{UUID: "e21benv000000000000001", Name: "production", ProjectID: project.ID}
	if err := model.Create(ctx, environment); err != nil {
		t.Fatalf("create the environment: %v", err)
	}
	destination := &models.StandaloneDocker{UUID: "e21bdst000000000000001", Name: "coolify", Network: "coolify", ServerID: server.ID}
	if err := model.Create(ctx, destination); err != nil {
		t.Fatalf("create the destination: %v", err)
	}
	destinationType := `App\Models\StandaloneDocker`
	imageName := "nginx"
	tag := "1.27"
	application := &models.Application{
		UUID:                    "e21bapp000000000000001",
		Name:                    "golden-app",
		EnvironmentID:           environment.ID,
		DestinationID:           &destination.ID,
		DestinationType:         &destinationType,
		BuildPack:               models.BuildPackDockerImage,
		DockerRegistryImageName: &imageName,
		DockerRegistryImageTag:  &tag,
	}
	if err := model.Create(ctx, application); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	buildsByTeam := false
	setting := &models.ApplicationSetting{
		ApplicationID:      application.ID,
		IsImageScanEnabled: true,
		ImageBuildsByTeam:  &buildsByTeam,
	}
	if err := model.Create(ctx, setting); err != nil {
		t.Fatalf("create the application settings: %v", err)
	}

	return application, setting
}

func e21bSeedCompletedScan(t *testing.T, ctx context.Context, fixture e21bFixture, server *models.Server, application *models.Application) *models.ImageScan {
	t.Helper()
	sbom := &models.ImageSbom{
		ServerID:   server.ID,
		ImageID:    fixture.ImageID,
		Platform:   "linux/amd64",
		Packages:   db.NewJSON([]map[string]any{}),
		LastUsedAt: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
	}
	if err := model.Create(ctx, sbom); err != nil {
		t.Fatalf("create the SBOM: %v", err)
	}
	summary := map[string]any{"ignored": 0, "eol_distro": nil, "truncated": false}
	scan := &models.ImageScan{
		ServerID:     server.ID,
		ImageSbomID:  &sbom.ID,
		ImageID:      fixture.ImageID,
		RepoDigest:   &fixture.RepoDigest,
		ResourceType: applicationMorph(),
		ResourceID:   application.ID,
		ImageRef:     "nginx:1.27",
		Status:       models.ImageScanCompleted,
		Summary:      mapJSON(summary),
		Findings:     findingsJSON(fixture),
	}
	if err := model.Create(ctx, scan); err != nil {
		t.Fatalf("create the scan: %v", err)
	}

	return scan
}

func mapJSON(value map[string]any) *db.JSON[map[string]any] {
	encoded := db.NewJSON(value)

	return &encoded
}

func findingsJSON(fixture e21bFixture) *db.JSON[[]map[string]any] {
	scan, _ := fixture.ScanImage["scan"].(map[string]any)
	findings, _ := scan["findings"].([]any)
	rows := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		if row, ok := finding.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	encoded := db.NewJSON(rows)

	return &encoded
}

// e21bDeps builds the action dependencies with the fixed clock of the fixture.
func e21bDeps(remote imagescan.ScanRemote) imagescan.Deps {
	return imagescan.Deps{
		Remote: remote,
		Now:    func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) },
		NewID:  func(int) string { return e21bRunID },
	}
}

// e21bReplayRemote answers the recorded PHP replies and records every batch.
type e21bReplayRemote struct {
	replies []e21bReply
	calls   []string
}

type e21bReply struct {
	match  string
	output string
}

func e21bRemoteWith(replies []e21bReply) *e21bReplayRemote {
	return &e21bReplayRemote{replies: replies}
}

func (r *e21bReplayRemote) Run(_ context.Context, _ *models.Server, commands []string, _ time.Duration) (string, error) {
	script := strings.Join(commands, "\n") + "\n"
	r.calls = append(r.calls, script)
	for _, reply := range r.replies {
		if strings.Contains(script, reply.match) {
			return reply.output, nil
		}
	}

	return "", nil
}

func e21bMarker(step string, code int, size *int) string {
	value := "coolify-scan-exit " + step + " " + e21bItoa(code)
	if size != nil {
		value += " " + e21bItoa(*size)
	}

	return value
}

func e21bItoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}

	return digits
}

func e21bPayload(body string) string { return "coolify-scan-payload\n" + body }

func e21bHostReplies() []e21bReply {
	return []e21bReply{
		{"df -P -B1", "1000000000000 1000000000000"},
		{"coolify-scan-exit packages-size", e21bMarker("packages-size", 0, e21bInt(2048))},
		{"coolify-scan-exit copy", e21bMarker("copy", 0, nil) + "\n" + e21bMarker("sbom", 0, nil)},
		{"coolify-scan-exit grype", e21bMarker("grype", 0, e21bInt(303)) + "\n" + e21bPayload(e21bGrypeRows())},
		{"uname -r", "6.8.0-45-generic"},
		{"coolify-scan-exit db-status", e21bMarker("db-status", 0, e21bInt(41)) + "\n" + e21bPayload(`{"valid":true,"built":"2026-12-08T00:00:00Z"}`)},
	}
}

func e21bImageReplies(fixture e21bFixture) []e21bReply {
	return []e21bReply{
		{"df -P", "1000000000000 1000000000000"},
		{"coolify-scan-exit db-status", e21bMarker("db-status", 0, e21bInt(41)) + "\n" + e21bPayload(`{"valid":true,"built":"2026-12-08T00:00:00Z"}`)},
		{"coolify-scan-exit inspect", e21bMarker("inspect", 0, nil) + "\n" + e21bPayload(fixture.ImageID+"|nginx@"+fixture.RepoDigest+"|linux/amd64|12345")},
		{"coolify-scan-exit save", e21bMarker("save", 0, nil) + "\n" + e21bMarker("sbom", 0, nil)},
		{"coolify-scan-exit packages", e21bMarker("packages", 0, e21bInt(len(e21bSyftRow()))) + "\n" + e21bPayload(e21bSyftRow())},
		{"coolify-scan-exit grype", e21bMarker("grype", 0, e21bInt(len(e21bGrypeRows()))) + "\n" + e21bPayload(e21bGrypeRows())},
	}
}

func e21bCandidateReplies(fixture e21bFixture) []e21bReply {
	return []e21bReply{
		{"df -P", "1000000000000 1000000000000"},
		{"coolify-scan-exit tags", e21bMarker("tags", 0, e21bInt(12)) + "\n" + e21bPayload("1.26\n1.27\n1.28")},
		{"1.28", e21bMarker("digest", 0, e21bInt(len(fixture.NextDigest))) + "\n" + e21bPayload(fixture.NextDigest)},
		{"coolify-scan-exit digest", e21bMarker("digest", 0, e21bInt(len(fixture.RepoDigest))) + "\n" + e21bPayload(fixture.RepoDigest)},
		{"coolify-scan-exit inspect", e21bMarker("inspect", 0, nil) + "\n" + e21bPayload(fixture.ImageID+"|nginx@"+fixture.RepoDigest+"|linux/amd64|12345")},
		{"coolify-scan-exit sbom", e21bMarker("sbom", 0, nil)},
		{"coolify-scan-exit packages", e21bMarker("packages", 0, e21bInt(len(e21bSyftRow()))) + "\n" + e21bPayload(e21bSyftRow())},
		{"coolify-scan-exit grype", e21bMarker("grype", 0, e21bInt(0)) + "\n" + e21bPayload("")},
	}
}

func e21bInt(value int) *int { return &value }

func e21bSyftRow() string {
	return `{"id":"pkg-1","name":"openssl","version":"3.0.1","type":"deb","licenses":["Apache-2.0"],"purl":"pkg:deb/openssl@3.0.1"}`
}

func e21bGrypeRows() string {
	return strings.Join([]string{
		`{"eol":null}`,
		`{"id":"CVE-2024-1","sev":"high","pkg":"openssl","ver":"3.0.1","type":"deb","fix":"fixed","fixv":["3.0.2"],"kev":true,"epss":0.01,"risk":6.5,"cvss":[],"rcvss":[],"ns":"debian:distro","mt":"exact-indirect-match","desc":"A problem in openssl."}`,
		`{"eol":null}`,
		`{"id":"CVE-2024-2","sev":"low","pkg":"zlib","ver":"1.3","type":"deb","fix":"wont-fix","kev":false,"cvss":[],"rcvss":[],"ns":"debian:distro","mt":"exact-indirect-match"}`,
	}, "\n")
}

func e21bAssertCommands(t *testing.T, name string, recorded map[string]any, got []string) {
	t.Helper()
	raw, _ := recorded["commands"].([]any)
	want := make([]string, 0, len(raw))
	for _, item := range raw {
		if command, ok := item.(string); ok {
			want = append(want, command)
		}
	}
	if len(want) != len(got) {
		t.Fatalf("%s: %d commands, want %d", name, len(got), len(want))
	}
	for index := range want {
		if want[index] != got[index] {
			t.Fatalf("%s: command %d differs\nwant:\n%s\ngot:\n%s", name, index, want[index], got[index])
		}
	}
}

func e21bHostScanMap(row models.ServerHostScan) map[string]any {
	return map[string]any{
		"error_code":         e21bErrorCode(row.ErrorCode),
		"error_context":      e21bJSONValue(row.ErrorContext),
		"summary":            e21bJSONValue(row.Summary),
		"findings":           e21bJSONValue(row.Findings),
		"findings_truncated": row.FindingsTruncated,
	}
}

func e21bScanMap(row models.ImageScan) map[string]any {
	summary := map[string]any{}
	if row.Summary != nil {
		for _, key := range []string{"ignored", "eol_distro", "truncated"} {
			summary[key] = row.Summary.V[key]
		}
	}

	return map[string]any{
		"image_id":     row.ImageID,
		"image_ref":    row.ImageRef,
		"repo_digest":  e21bStringPointer(row.RepoDigest),
		"status":       string(row.Status),
		"error_code":   e21bErrorCode(row.ErrorCode),
		"builds_image": row.BuildsImage,
		"is_baseline":  row.IsBaseline,
		"summary":      summary,
		"findings":     e21bJSONValue(row.Findings),
	}
}

func e21bErrorCode(code *models.ImageScanErrorCode) any {
	if code == nil {
		return nil
	}

	return string(*code)
}

func e21bStringPointer(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func e21bJSONValue[T any](value *db.JSON[T]) any {
	if value == nil {
		return nil
	}

	return value.V
}

// e21bDrop normalizes volatile values out of a recorded row.
func e21bDrop(values map[string]any, keys ...string) any {
	result := map[string]any{}
	for key, value := range values {
		result[key] = value
	}
	for _, key := range keys {
		delete(result, key)
	}

	return result
}

// e21bNormalizeTimes removes the timestamps of a stored result.
func e21bNormalizeTimes(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := map[string]any{}
		for key, item := range typed {
			switch key {
			case "checked_at", "scanned_at":
				continue
			}
			result[key] = e21bNormalizeTimes(item)
		}

		return result
	case []any:
		items := make([]any, 0, len(typed))
		for _, item := range typed {
			items = append(items, e21bNormalizeTimes(item))
		}

		return items
	default:
		return value
	}
}

func e21bAssertJSON(t *testing.T, name string, want, got any) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: encode actual: %v", name, err)
	}
	var actual any
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatalf("%s: decode actual: %v", name, err)
	}
	normalized := e21bNormalize(want)
	if !reflect.DeepEqual(normalized, actual) {
		wantText, _ := json.MarshalIndent(normalized, "", "  ")
		gotText, _ := json.MarshalIndent(actual, "", "  ")
		t.Fatalf("%s mismatch\nwant: %s\ngot:  %s", name, wantText, gotText)
	}
}

func e21bNormalize(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return value
	}

	return decoded
}

func e21bSetting(t *testing.T, ctx context.Context, serverID int64) models.ServerSetting {
	t.Helper()
	setting, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("read the server settings: %v", err)
	}

	return setting
}

func e21bAssertCacheState(t *testing.T, ctx context.Context, key, want string) {
	t.Helper()
	got, ok, err := cache.Get[string](ctx, key)
	if err != nil {
		t.Fatalf("read cache %s: %v", key, err)
	}
	if want == "" && ok {
		t.Fatalf("cache %s = %q, want it cleared", key, got)
	}
	if want != "" && (!ok || got != want) {
		t.Fatalf("cache %s = %q (present %v), want %q", key, got, ok, want)
	}
}

// TestE21BUpdateResourceImageAppliesABetterCandidate covers the configuration
// half of UpdateResourceImage, whose deploy and restart engines belong to
// E-01 and E-08: the tag changes before the deploy, a newer build of the same
// tag only pins its digest, and a ref that is not a better candidate is
// refused.
func TestE21BUpdateResourceImageAppliesABetterCandidate(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the update gate")
	}
	dsn := e21bPrepareNamedDatabase(t, baseURL, "coolify_e21b_update")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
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
	ctx := client.Context()
	e21bTruncate(t, dsn)
	server := e21bSeedServer(t, ctx, dsn, true)
	application, _ := e21bSeedApplication(t, ctx, server)
	e21bSeedCandidateScan(t, ctx, server, application, []map[string]any{
		{"ref": "nginx:1.28", "kind": "line", "better": true, "digest": "sha256:" + strings.Repeat("c", 64)},
		{"ref": "nginx:1.27", "kind": "same_tag", "better": true, "digest": "sha256:" + strings.Repeat("d", 64)},
	})

	deployedTag := ""
	deps := imagescan.ImageUpdateDeps{
		Deploy: func(_ context.Context, app *models.Application) (string, string, error) {
			if app.DockerRegistryImageTag != nil {
				deployedTag = *app.DockerRegistryImageTag
			}

			return "queued", "", nil
		},
	}

	if err := imagescan.UpdateResourceImage(ctx, deps, application, "nginx:1.28", nil); err != nil {
		t.Fatalf("update to 1.28: %v", err)
	}
	if deployedTag != "1.28" {
		t.Fatalf("deployed tag = %q, want 1.28", deployedTag)
	}
	saved, err := model.Find[models.Application](ctx, application.ID)
	if err != nil {
		t.Fatalf("reload the application: %v", err)
	}
	if saved.DockerRegistryImageTag == nil || *saved.DockerRegistryImageTag != "1.28" {
		t.Fatalf("stored tag = %v, want 1.28", saved.DockerRegistryImageTag)
	}

	err = imagescan.UpdateResourceImage(ctx, deps, &saved, "nginx:1.29", nil)
	var refused *imagescan.ImageUpdateRefused
	if !errors.As(err, &refused) {
		t.Fatalf("update to an unknown version: %v, want ImageUpdateRefused", err)
	}

	// A newer build of the same tag pins its digest and keeps the tag.
	saved.DockerRegistryImageTag = stringPointer("1.27")
	if err := model.Save(ctx, &saved); err != nil {
		t.Fatalf("restore the tag: %v", err)
	}
	if err := imagescan.UpdateResourceImage(ctx, deps, &saved, "nginx:1.27", nil); err != nil {
		t.Fatalf("pin the same tag: %v", err)
	}
	if saved.DockerRegistryImageTag == nil || *saved.DockerRegistryImageTag != "1.27" {
		t.Fatalf("pinned tag = %v, want 1.27", saved.DockerRegistryImageTag)
	}
}

func e21bSeedCandidateScan(t *testing.T, ctx context.Context, server *models.Server, application *models.Application, entries []map[string]any) {
	t.Helper()
	candidates := map[string]any{
		"status":     "ok",
		"checked_at": "2026-12-08T00:00:00Z",
		"entries":    entries,
	}
	encoded := db.NewJSON[any](candidates)
	summary := map[string]any{"ignored": 0, "eol_distro": nil, "truncated": false}
	digest := "sha256:" + strings.Repeat("b", 64)
	scan := &models.ImageScan{
		ServerID:     server.ID,
		ImageID:      "sha256:" + strings.Repeat("a", 64),
		RepoDigest:   &digest,
		ResourceType: applicationMorph(),
		ResourceID:   application.ID,
		ImageRef:     "nginx:1.27",
		Status:       models.ImageScanCompleted,
		Summary:      mapJSON(summary),
		Candidates:   &encoded,
	}
	if err := model.Create(ctx, scan); err != nil {
		t.Fatalf("create the candidate scan: %v", err)
	}
}

func stringPointer(value string) *string { return &value }
