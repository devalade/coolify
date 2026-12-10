package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestM16MorphNamesMatchPHP is the naming gate for M-16. The PHP app registers
// no morph map, so a type column holds a model's class name. This proves the Go
// map and the MorphName methods report exactly what PHP stores.
func TestM16MorphNamesMatchPHP(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	command := exec.Command(php, "testdata/m16/morph_names.php", autoload)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("read the PHP morph names: %v: %s", err, stderr.String())
	}

	var phpMorphs map[string]struct {
		Morph string `json:"morph"`
		Table string `json:"table"`
	}
	if err := json.Unmarshal(output, &phpMorphs); err != nil {
		t.Fatalf("decode the PHP morph names: %v", err)
	}

	goMorphs := models.M16MorphTables()
	for morph, table := range goMorphs {
		stored, ok := phpMorphs[morph]
		if !ok {
			t.Errorf("the Go map has %s, which PHP does not store", morph)
			continue
		}
		if stored.Table != table {
			t.Errorf("%s stores in %s, Go says %s", morph, stored.Table, table)
		}
	}
	for morph := range phpMorphs {
		if _, ok := goMorphs[morph]; !ok {
			t.Errorf("PHP stores %s, the Go map does not know it", morph)
		}
	}

	m16AssertMorphsAreRegistered(t, goMorphs)
	m16AssertMorphNames(t)
}

// m16AssertMorphsAreRegistered proves that every morph name resolves to a
// registered model whose MorphName matches the map.
func m16AssertMorphsAreRegistered(t *testing.T, tables map[string]string) {
	t.Helper()

	morphNames := make(map[string]string, len(tables))
	for _, entry := range models.M16Morphs() {
		named, ok := reflect.New(reflect.TypeOf(entry)).Interface().(interface{ MorphName() string })
		if !ok {
			t.Errorf("%T has no MorphName method", entry)
			continue
		}
		morphNames[named.MorphName()] = reflect.TypeOf(entry).Name()
	}

	for morph, table := range tables {
		name, ok := morphNames[morph]
		if !ok {
			t.Errorf("%s is not registered in M16Morphs", morph)
			continue
		}
		if name == "" {
			t.Errorf("%s resolves to a type without a name for table %s", morph, table)
		}
	}
	if len(morphNames) != len(tables) {
		t.Errorf("M16Morphs registers %d morph names, the map holds %d", len(morphNames), len(tables))
	}
}

// m16AssertMorphNames checks each method directly, so a changed return value
// fails here even while the map stays right.
func m16AssertMorphNames(t *testing.T) {
	t.Helper()

	cases := map[string]string{
		"application":         (&models.Application{}).MorphName(),
		"application preview": (&models.ApplicationPreview{}).MorphName(),
		"service":             (&models.Service{}).MorphName(),
		"service application": (&models.ServiceApplication{}).MorphName(),
		"service database":    (&models.ServiceDatabase{}).MorphName(),
		"postgresql":          (&models.StandalonePostgresql{}).MorphName(),
		"mysql":               (&models.StandaloneMysql{}).MorphName(),
		"mariadb":             (&models.StandaloneMariadb{}).MorphName(),
		"mongodb":             (&models.StandaloneMongodb{}).MorphName(),
		"redis":               (&models.StandaloneRedis{}).MorphName(),
		"keydb":               (&models.StandaloneKeydb{}).MorphName(),
		"dragonfly":           (&models.StandaloneDragonfly{}).MorphName(),
		"clickhouse":          (&models.StandaloneClickhouse{}).MorphName(),
		"sqlite":              (&models.StandaloneSqlite{}).MorphName(),
		"file volume":         (&models.LocalFileVolume{}).MorphName(),
		"persistent volume":   (&models.LocalPersistentVolume{}).MorphName(),
		"server":              (&models.Server{}).MorphName(),
		"team":                (&models.Team{}).MorphName(),
		"user":                (&models.User{}).MorphName(),
		"standalone docker":   (&models.StandaloneDocker{}).MorphName(),
		"swarm docker":        (&models.SwarmDocker{}).MorphName(),
		"github app":          (&models.GithubApp{}).MorphName(),
		"gitlab app":          (&models.GitlabApp{}).MorphName(),
		"gitea app":           (&models.GiteaApp{}).MorphName(),
	}
	for label, morph := range cases {
		if !strings.HasPrefix(morph, `App\Models\`) {
			t.Errorf("%s reports %q, which is not a PHP class name", label, morph)
		}
		if _, ok := models.M16MorphTable(morph); !ok {
			t.Errorf("%s reports %q, which the morph map does not hold", label, morph)
		}
	}
}

// TestM16ResourceMorphRoundTripWithPHP is the gate for M-16. It inserts an
// application and an environment variable the way PHP writes them, resolves
// the row through the Resource interface in Go, writes a row through Go, and
// asks PHP to resolve that one back to the application.
func TestM16ResourceMorphRoundTripWithPHP(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the model round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	dsn, database := m16PrepareDatabase(t, baseURL)
	seed := m16RunPHP(t, php, autoload, "seed", map[string]any{"database": database})

	var seeded struct {
		Morph                 string `json:"morph"`
		ApplicationID         int64  `json:"application_id"`
		EnvironmentVariableID int64  `json:"environment_variable_id"`
	}
	if err := json.Unmarshal(seed, &seeded); err != nil {
		t.Fatalf("decode the seeded rows: %v", err)
	}
	if seeded.Morph != models.ApplicationMorphName {
		t.Fatalf("PHP stores %q, Go expects %q", seeded.Morph, models.ApplicationMorphName)
	}

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              `base64:q83vMjZ0FQ0h9Jb0h0G0k0m0n0o0p0q0r0s0t0u0v0w=`,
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

	variable, err := model.Find[models.EnvironmentVariable](ctx, seeded.EnvironmentVariableID)
	if err != nil {
		t.Fatalf("read the PHP environment variable: %v", err)
	}
	if variable.ResourceableType == nil || *variable.ResourceableType != models.ApplicationMorphName {
		t.Fatalf("the PHP row stores resourceable_type %v", variable.ResourceableType)
	}
	if variable.ResourceableID == nil || *variable.ResourceableID != seeded.ApplicationID {
		t.Fatalf("the PHP row stores resourceable_id %v", variable.ResourceableID)
	}

	resource, err := model.FindMorph[models.Resource](ctx, *variable.ResourceableType, *variable.ResourceableID)
	if err != nil {
		t.Fatalf("resolve the PHP row through the Resource interface: %v", err)
	}
	application, ok := resource.(*models.Application)
	if !ok {
		t.Fatalf("the morph resolved to %T, not an application", resource)
	}
	if application.Type() != "application" || application.MorphName() != models.ApplicationMorphName {
		t.Errorf("the application reports type %q and morph %q", application.Type(), application.MorphName())
	}
	if application.ResourceKey() != seeded.ApplicationID || application.ResourceUUID() != "applicationpublicid0101" {
		t.Errorf("the application reports key %d and uuid %q", application.ResourceKey(), application.ResourceUUID())
	}
	if application.ResourceName() != "Storefront" || application.ResourceStatus() != "running:healthy" {
		t.Errorf("the application reports name %q and status %q", application.ResourceName(), application.ResourceStatus())
	}
	if application.ResourceEnvironmentID() != 31 {
		t.Errorf("the application reports environment %d", application.ResourceEnvironmentID())
	}

	morph := models.ApplicationMorphName
	created := models.EnvironmentVariable{
		Key:              "M16_CREATED",
		ResourceableType: &morph,
		ResourceableID:   &seeded.ApplicationID,
	}
	if err := model.Create(ctx, &created); err != nil {
		t.Fatalf("create an environment variable through Go: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Go did not assign the new row an id")
	}

	verified := m16RunPHP(t, php, autoload, "verify", map[string]any{
		"database":                database,
		"environment_variable_id": created.ID,
	})
	var readBack struct {
		Morph    string `json:"morph"`
		Resolved string `json:"resolved"`
	}
	if err := json.Unmarshal(verified, &readBack); err != nil {
		t.Fatalf("decode the PHP verification: %v", err)
	}
	if readBack.Morph != models.ApplicationMorphName || readBack.Resolved != models.ApplicationMorphName {
		t.Fatalf("PHP read %q and resolved %q", readBack.Morph, readBack.Resolved)
	}
}

// m16Tables are the tables the round trip creates, parents first. The server
// and network tables serve the counts that an application's global scope adds.
var m16Tables = []string{
	"teams",
	"projects",
	"environments",
	"applications",
	"environment_variables",
	"servers",
	"standalone_dockers",
	"additional_destinations",
}

type m16Database struct {
	Host     string `json:"host"`
	Port     string `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func m16PrepareDatabase(t *testing.T, baseURL string) (string, m16Database) {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m16")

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
	for i := len(m16Tables) - 1; i >= 0; i-- {
		table := m16Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := createM03TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}

		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 2000)"); err != nil {
			t.Fatalf("start %s above the seeded rows: %v", sequence, err)
		}
	}

	password, _ := base.User.Password()
	return targetURL.String(), m16Database{
		Host:     base.Hostname(),
		Port:     base.Port(),
		Database: name,
		Username: base.User.Username(),
		Password: password,
	}
}

func m16RunPHP(t *testing.T, php, autoload, mode string, input map[string]any) []byte {
	t.Helper()

	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode the %s input: %v", mode, err)
	}

	command := exec.Command(php, "testdata/m16/morph_roundtrip.php", autoload, mode)
	command.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("run the PHP %s step: %v: %s", mode, err, stderr.String())
	}

	return output
}
