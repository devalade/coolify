package phpsession_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/cookie"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/bootstrap"
	"app/models"
	"app/routes"
	"app/tests/dbname"
)

// TestSessionStoreKeepsASessionAcrossPHPAndGo is the gate for U0-00. PHP writes
// a session with the framework's own session classes; Go reads it, signs the
// visitor in, and saves it again; PHP reads the row Go wrote.
func TestSessionStoreKeepsASessionAcrossPHPAndGo(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the session gate")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := u000Autoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	const password = "u000-fixture-password-hash"
	appKey := "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x2a}, 32))
	dsn := u000Database(t, baseURL)
	u000CreateUser(t, dsn, 42, password)

	options := bootstrap.Options()
	options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
		routes.Web(route, cfg)
		route.Get("/__u000/whoami", func(r *web.Request) *web.Response {
			user := models.CurrentUser(r)
			if user == nil {
				return web.Text("guest")
			}

			return web.Text(strconv.FormatInt(user.ID, 10))
		})
		route.Get("/__u000/state", func(r *web.Request) *web.Response {
			return web.Text("notice=" + fmt.Sprint(r.Session().Get("notice")))
		})
	}
	client := laraveltest.New(t, options, laraveltest.Env(map[string]string{
		"APP_KEY":              appKey,
		"APP_NAME":             "Coolify",
		"DATABASE_URL":         dsn,
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "database",
		"SESSION_ENCRYPT":      "true",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"QUEUE_CONNECTION":     "sync",
		"WORKFLOW_STORE":       "memory",
	}))

	cookieName := config.From(client.Context()).Session.Cookie
	if cookieName != "coolify_session" {
		t.Fatalf("the session cookie is %q, but the PHP application names it coolify_session for APP_NAME=Coolify", cookieName)
	}
	phpLogin := u000PHP(t, php, autoload, "write", map[string]any{
		"dsn":         dsn,
		"app_key":     appKey,
		"id":          u000PHPID,
		"cookie_name": cookieName,
		"password":    password,
		"attributes": map[string]any{
			"_token":  u000Token,
			"status":  "written by php",
			"number":  7,
			"steps":   []any{"one", "two"},
			"nested":  map[string]any{"a": 1, "b": []any{true, nil, "x"}},
			"unicode": "caf\u00e9 \u2603",
			"quoted":  `he said "hi"` + "\n",
		},
		"flash": map[string]any{"notice": "from php"},
	})

	// A PHP login reaches a Go page: the cookie decrypts, the session decodes,
	// the flash PHP set is visible, and the password fingerprint gets signed so
	// the Go guard keeps the user.
	client.SetCookie(cookieName, u000Text(phpLogin, "cookie"))
	client.Get("/__u000/state").AssertSee("notice=from php")
	client.Get("/").AssertProp("status", "written by php")

	// Go saved the session; PHP reads the row the Go store wrote.
	page := client.Get("/__u000/whoami").AssertSee("42")
	sent := page.Cookie(cookieName)
	if sent == nil {
		t.Fatalf("Go sent no %s cookie", cookieName)
	}
	if sent.Value != u000PHPID {
		t.Fatalf("Go sent the session %q, want %q", sent.Value, u000PHPID)
	}
	stored := u000PHP(t, php, autoload, "read", map[string]any{
		"dsn":         dsn,
		"app_key":     appKey,
		"id":          u000PHPID,
		"cookie_name": cookieName,
		"cookie":      u000CookieValue(t, client.Context(), cookieName, u000PHPID),
	})
	attributes := u000Attributes(t, stored)
	u000Equal(t, attributes["login"], "42")
	u000Equal(t, attributes["status"], "written by php")
	u000Equal(t, attributes["_token"], u000Token)
	u000Equal(t, attributes["number"], "7")
	u000Equal(t, attributes["unicode"], "caf\u00e9 \u2603")
	u000Equal(t, attributes["quoted"], "he said \"hi\"\n")
	u000Equal(t, attributes["nested"], map[string]any{
		"a": "1",
		"b": []any{true, nil, "x"},
	})
	if previous, _ := attributes["previous"].(string); !strings.HasSuffix(previous, "/__u000/whoami") {
		t.Fatalf("the previous URL is %v, want the request Go remembered", attributes["previous"])
	}
	u000Equal(t, stored["cookie"], u000PHPID)
	u000Equal(t, stored["user_id"], "42")
	// PHP reads last_activity as Unix seconds, not the Go store's timestamp.
	activity, ok := stored["last_activity"].(json.Number)
	if !ok {
		t.Fatalf("last_activity is %v, want Unix seconds", stored["last_activity"])
	}
	seconds, err := activity.Int64()
	if err != nil || time.Since(time.Unix(seconds, 0)) > time.Minute {
		t.Fatalf("last_activity is %v, want Unix seconds from this minute", activity)
	}

	// Go starts a session of its own with a user ID it has no fingerprint for
	// yet; the store signs one so the request stays signed in, and PHP reads
	// the same login.
	goSession := client.WithSession(map[string]any{
		"status":       "written by go",
		"_auth.web.id": "42",
	}).Get("/__u000/whoami").AssertSee("42")

	goID := goSession.Cookie(cookieName).Value
	goStored := u000PHP(t, php, autoload, "read", map[string]any{
		"dsn":         dsn,
		"app_key":     appKey,
		"id":          goID,
		"cookie_name": cookieName,
		"cookie":      u000CookieValue(t, client.Context(), cookieName, goID),
	})
	u000Equal(t, goStored["cookie"], goID)
	goAttributes := u000Attributes(t, goStored)
	u000Equal(t, goAttributes["login"], "42")
	u000Equal(t, goAttributes["status"], "written by go")
	u000Equal(t, goStored["user_id"], "42")
}

const (
	u000PHPID = "u000SessionIdAbcdefghijklmnopqrstuvwxyz0"
	u000Token = "u000TokenAbcdefghijklmnopqrstuvwxyz01234"
)

func u000Autoload() string {
	if path := os.Getenv("COOLIFY_PHP_AUTOLOAD"); path != "" {
		return path
	}
	const fallback = "/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php"
	if _, err := os.Stat(fallback); err == nil {
		return fallback
	}

	return ""
}

// u000Database creates the task's own database with the PHP schema of the two
// tables the gate touches.
func u000Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u000")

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
	for _, table := range []string{"users", "sessions"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := u000CreateTable(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}
	// The dump adds the key in a separate statement, and the store's upsert
	// needs it.
	if _, err := db.Exec(ctx, "alter table sessions add constraint sessions_pkey primary key (id)"); err != nil {
		t.Fatalf("add the sessions key: %v", err)
	}

	return targetURL.String()
}

func u000CreateTable(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func u000CreateUser(t *testing.T, dsn string, id int64, password string) {
	t.Helper()

	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		t.Fatalf("open %s: %v", dsn, err)
	}
	defer conn.Close()

	ctx := conn.Context(context.Background())
	if _, err := db.Exec(ctx,
		"insert into users (id, name, email, password) values (?, ?, ?, ?)",
		id, "Jane Cooper", "jane@example.com", password); err != nil {
		t.Fatalf("insert the user: %v", err)
	}
}

// u000PHP runs the fixture script and returns its JSON, with numbers kept as
// text so an integer does not pass as a float.
func u000PHP(t *testing.T, php, autoload, mode string, arguments map[string]any) map[string]any {
	t.Helper()

	encoded, err := json.Marshal(arguments)
	if err != nil {
		t.Fatalf("encode the PHP arguments: %v", err)
	}
	output, err := exec.Command(php, "testdata/session_gate.php", autoload, mode, string(encoded)).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("run the PHP %s: %v: %s", mode, err, exit.Stderr)
		}
		t.Fatalf("run the PHP %s: %v", mode, err)
	}

	return u000Numbers(t, output)
}

// u000CookieValue encrypts a session ID the way the Go EncryptCookies
// middleware sends it, for the PHP script to decrypt.
func u000CookieValue(t *testing.T, ctx context.Context, name, id string) string {
	t.Helper()

	encrypter, err := crypt.From(ctx)
	if err != nil {
		t.Fatalf("the application encrypter: %v", err)
	}

	return cookie.Encrypt(encrypter, name, id)
}

// u000Numbers decodes JSON with numbers as their text.
func u000Numbers(t *testing.T, payload []byte) map[string]any {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	var decoded map[string]any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode %s: %v", payload, err)
	}

	return decoded
}

// u000Attributes returns the session attributes from a PHP response, with the
// guard key, the previous URL, and the flash lists under readable names.
func u000Attributes(t *testing.T, response map[string]any) map[string]any {
	t.Helper()

	value, ok := response["attributes"].(map[string]any)
	if !ok {
		t.Fatalf("the response has no attributes: %v", response)
	}

	attributes := map[string]any{}
	for key, item := range value {
		attributes[key] = item
	}
	if login, ok := value["login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"]; ok {
		attributes["login"] = login
	}
	if previous, ok := value["_previous"].(map[string]any); ok {
		attributes["previous"] = previous["url"]
	}
	if flash, ok := value["_flash"].(map[string]any); ok {
		attributes["flash.old"] = flash["old"]
		attributes["flash.new"] = flash["new"]
	}

	return attributes
}

func u000Text(response map[string]any, name string) string {
	value, _ := response[name].(string)

	return value
}

func u000Equal(t *testing.T, got, want any) {
	t.Helper()

	if !u000Same(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func u000Same(got, want any) bool {
	switch want := want.(type) {
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok || len(object) != len(want) {
			return false
		}
		for key, value := range want {
			if !u000Same(object[key], value) {
				return false
			}
		}

		return true
	case []any:
		list, ok := got.([]any)
		if !ok || len(list) != len(want) {
			return false
		}
		for i, value := range want {
			if !u000Same(list[i], value) {
				return false
			}
		}

		return true
	case string:
		return fmt.Sprint(got) == want
	default:
		return got == want
	}
}
