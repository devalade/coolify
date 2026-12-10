package feature_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// The channel authorization cases of routes/channels.php: a team's channel for
// its members, and a user's own channel. Echo sends the same POST to
// /broadcasting/auth for every private subscription, with the browser's socket
// ID and the channel name.

const (
	f12Key    = "coolify"
	f12Secret = "f12-secret"
)

func TestATeamMemberIsAuthorizedForTheTeamChannel(t *testing.T) {
	client := f12Client(t)

	grant := f12Authorize(t, client.ActingAs(&models.User{ID: 1}), "private-team.1")

	f12AssertGrant(t, grant, "123.456", "private-team.1")
}

func TestAMemberOfAnotherTeamIsRefusedTheTeamChannel(t *testing.T) {
	client := f12Client(t)

	// Team 2 exists, but user 1 is not a member of it.
	client.ActingAs(&models.User{ID: 1}).
		Post("/broadcasting/auth", f12Form("private-team.2")).
		AssertForbidden()
}

func TestAUserIsAuthorizedForTheirOwnChannel(t *testing.T) {
	client := f12Client(t)

	grant := f12Authorize(t, client.ActingAs(&models.User{ID: 1}), "private-user.1")

	f12AssertGrant(t, grant, "123.456", "private-user.1")
}

func TestAUserIsRefusedAnotherUsersChannel(t *testing.T) {
	client := f12Client(t)

	client.ActingAs(&models.User{ID: 1}).
		Post("/broadcasting/auth", f12Form("private-user.2")).
		AssertForbidden()
}

func TestAGuestIsRefusedEveryPrivateChannel(t *testing.T) {
	client := f12Client(t)

	client.Post("/broadcasting/auth", f12Form("private-team.1")).AssertForbidden()
	client.Post("/broadcasting/auth", f12Form("private-user.1")).AssertForbidden()
}

func TestAChannelOutsideChannelsIsRefused(t *testing.T) {
	client := f12Client(t)

	// The scaffold's example channel is gone: only the two registered patterns
	// authorize a subscription.
	client.ActingAs(&models.User{ID: 1}).
		Post("/broadcasting/auth", f12Form("private-example-channel")).
		AssertForbidden()
}

func TestATeamChannelWithANonNumericIDIsRefused(t *testing.T) {
	client := f12Client(t)

	client.ActingAs(&models.User{ID: 1}).
		Post("/broadcasting/auth", f12Form("private-team.abc")).
		AssertForbidden()
}

// f12Authorize subscribes to channel and returns the decoded grant.
func f12Authorize(t *testing.T, client *laraveltest.Client, channel string) map[string]any {
	t.Helper()

	return f12AuthorizeFor(t, client, channel, "123.456")
}

// f12AuthorizeFor subscribes socket to channel and returns the decoded grant.
func f12AuthorizeFor(t *testing.T, client *laraveltest.Client, channel, socket string) map[string]any {
	t.Helper()

	form := url.Values{"socket_id": {socket}, "channel_name": {channel}}
	res := client.Post("/broadcasting/auth", form).AssertOK()

	var grant map[string]any
	if err := json.Unmarshal([]byte(res.Body), &grant); err != nil {
		t.Fatalf("decode the grant %q: %v", res.Body, err)
	}

	return grant
}

// f12AssertGrant checks the grant the application signs, as the Reverb server
// verifies it: the app key, then the HMAC of the socket and channel.
func f12AssertGrant(t *testing.T, grant map[string]any, socket, channel string) {
	t.Helper()

	if got := grant["auth"]; got != f12Signature(socket, channel) {
		t.Errorf("the grant is %v, but Reverb expects %q", got, f12Signature(socket, channel))
	}
	if data, ok := grant["channel_data"]; ok {
		t.Errorf("a private channel's grant carries channel data %v", data)
	}
}

func f12Signature(socket, channel string) string {
	mac := hmac.New(sha256.New, []byte(f12Secret))
	mac.Write([]byte(socket + ":" + channel))

	return f12Key + ":" + hex.EncodeToString(mac.Sum(nil))
}

func f12Form(channel string) url.Values {
	return url.Values{"socket_id": {"123.456"}, "channel_name": {channel}}
}

// f12Client returns a client of the application on the F-12 database, seeded
// with two users and two teams: user 1 is a member of team 1 only.
func f12Client(t *testing.T) *laraveltest.Client {
	t.Helper()

	return f12ClientOn(t, f12Database(t), "")
}

// f12ClientOn returns a client on dsn, publishing to the Reverb server at
// reverbAddr when it is not empty.
func f12ClientOn(t *testing.T, dsn, reverbAddr string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "reverb",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"REDIS_URL":            "",
		"REVERB_APP_ID":        "coolify",
		"REVERB_APP_KEY":       f12Key,
		"REVERB_APP_SECRET":    f12Secret,
		"REVERB_HOST":          "127.0.0.1",
		"REVERB_PORT":          "6001",
		"REVERB_SCHEME":        "http",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	if reverbAddr != "" {
		_, port, err := net.SplitHostPort(reverbAddr)
		if err != nil {
			t.Fatalf("split the Reverb address %s: %v", reverbAddr, err)
		}
		env["REVERB_PORT"] = port
	}

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
	f12Seed(t, client.Context())

	return client
}

// f12Database creates the F-12 database from the PHP schema, with the user and
// team tables the channel callbacks read.
func f12Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the broadcasting tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_f12")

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
	for _, table := range []string{"users", "teams", "team_user", "instance_settings"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := f12CreateTable(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func f12CreateTable(dump, table string) (string, error) {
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

func f12Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	rows := []struct {
		table  string
		values db.Values
	}{
		{"users", db.Values{"id": 1, "name": "Taylor", "email": "taylor@example.com"}},
		{"users", db.Values{"id": 2, "name": "Jordan", "email": "jordan@example.com"}},
		{"teams", db.Values{"id": 1, "name": "Root Team"}},
		{"teams", db.Values{"id": 2, "name": "Another Team"}},
		{"team_user", db.Values{"id": 1, "team_id": 1, "user_id": 1, "role": "owner"}},
		{"team_user", db.Values{"id": 2, "team_id": 2, "user_id": 2, "role": "owner"}},
	}
	for _, row := range rows {
		if err := db.Table(row.table).Insert(ctx, row.values); err != nil {
			t.Fatalf("insert into %s: %v", row.table, err)
		}
	}
}
