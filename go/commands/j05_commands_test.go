package commands_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/internal/phpcrypt"
	"app/models"
	"app/tests/dbname"
)

const (
	j05AppKey     = "base64:" + "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="
	j05Previous   = "base64:" + "CQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQk="
	j05BcryptCost = "4"
)

var (
	j05Once   sync.Once
	j05Err    error
	j05DBName = dbname.Name("coolify_j05")
)

// j05Client returns the test application on a fresh copy of the Coolify
// schema. The schema is loaded once per test binary and the tables are
// truncated for every test.
func j05Client(t *testing.T, extra ...map[string]string) *laraveltest.Client {
	t.Helper()

	dsn := j05Database(t)

	env := map[string]string{
		"APP_KEY":              j05AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        j05BcryptCost,
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SELF_HOSTED":          "true",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	for _, layer := range extra {
		for key, value := range layer {
			env[key] = value
		}
	}

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
}

func j05Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the command tests")
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	adminURL := *parsed
	adminURL.Path = "/postgres"

	targetURL := *parsed
	targetURL.Path = "/" + j05DBName
	dsn := targetURL.String()

	j05Once.Do(func() {
		j05Err = j05LoadSchema(t, adminURL.String(), dsn)
	})
	if j05Err != nil {
		t.Fatalf("prepare the %s database: %v", j05DBName, j05Err)
	}

	j05Truncate(t, dsn)

	return dsn
}

func j05LoadSchema(t *testing.T, adminDSN, dsn string) error {
	t.Helper()

	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j05DBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j05DBName); err != nil {
			return fmt.Errorf("create %s: %w", j05DBName, err)
		}
	}

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		return fmt.Errorf("read the PHP schema: %w", err)
	}

	var script strings.Builder
	for _, line := range strings.Split(string(dump), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "\\") {
			continue
		}
		script.WriteString(line)
		script.WriteString("\n")
	}

	target, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open %s: %w", j05DBName, err)
	}
	defer target.Close()

	targetCtx := target.Context(context.Background())
	if _, err := db.Unprepared(targetCtx, "drop schema if exists public cascade; create schema public"); err != nil {
		return fmt.Errorf("reset the public schema: %w", err)
	}
	if _, err := db.Unprepared(targetCtx, script.String()); err != nil {
		return fmt.Errorf("load the Coolify schema: %w", err)
	}

	return nil
}

func j05Truncate(t *testing.T, dsn string) {
	t.Helper()

	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	defer conn.Close()

	ctx := conn.Context(context.Background())
	tables, err := db.Select[string](ctx,
		"select format('%I.%I', schemaname, tablename) from pg_tables where schemaname = 'public'")
	if err != nil {
		t.Fatalf("list the test tables: %v", err)
	}
	if len(tables) == 0 {
		return
	}

	if _, err := db.Unprepared(ctx, "truncate "+strings.Join(tables, ", ")+" restart identity cascade"); err != nil {
		t.Fatalf("truncate the test tables: %v", err)
	}
}

func j05Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
}

func j05Count(t *testing.T, ctx context.Context, table string, where string, args ...any) int {
	t.Helper()

	query := "select count(*) from " + table
	if where != "" {
		query += " where " + where
	}

	count, err := db.SelectOne[int](ctx, query, args...)
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return count
}

func j05Value[T any](t *testing.T, ctx context.Context, query string, args ...any) T {
	t.Helper()

	value, err := db.SelectOne[T](ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return value
}

func j05Encrypter(t *testing.T, key string, previous ...string) *phpcrypt.Encrypter {
	t.Helper()

	encrypter, err := phpcrypt.New(key, previous, "aes-256-cbc")
	if err != nil {
		t.Fatalf("new encrypter: %v", err)
	}

	return encrypter
}

func j05Encrypt(t *testing.T, encrypter *phpcrypt.Encrypter, plaintext string) string {
	t.Helper()

	payload, err := encrypter.EncryptString(plaintext)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	return payload
}

func j05Base64Key(fill byte) string {
	return "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32))
}

func TestRootChangeEmail(t *testing.T) {
	client := j05Client(t)
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{"id": 0, "name": "Root", "email": "root@example.com"})
	j05Insert(t, ctx, "users", db.Values{"id": 1, "name": "Other", "email": "taken@example.com"})

	client.Command("root:change-email", laraveltest.Answer("Give me a new email for root user", "New@Example.com")).
		AssertSuccessful().
		AssertErrorOutputContains("Root user's email updated successfully.")

	if got := j05Value[string](t, ctx, "select email from users where id = 0"); got != "new@example.com" {
		t.Fatalf("root email = %q, want the lowercased new address", got)
	}

	client.Command("root:change-email", laraveltest.Answer("Give me a new email for root user", "taken@example.com")).
		AssertFailed().
		AssertErrorOutputContains("The email has already been taken.")

	client.Command("root:change-email", laraveltest.Answer("Give me a new email for root user", "not-an-email")).
		AssertFailed()

	if got := j05Value[string](t, ctx, "select email from users where id = 0"); got != "new@example.com" {
		t.Fatalf("root email changed to %q after a rejected input", got)
	}

	if _, err := db.Table("users").WhereEq("id", int64(0)).Delete(ctx); err != nil {
		t.Fatalf("delete the root user: %v", err)
	}

	client.Command("root:change-email").
		AssertFailed().
		AssertErrorOutputContains("Root user not found")
}

func TestRootResetPassword(t *testing.T) {
	client := j05Client(t)
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{"id": 0, "name": "Root", "email": "root@example.com", "password": "old"})
	j05Insert(t, ctx, "sessions", db.Values{"id": "session-1", "user_id": 0, "payload": "{}", "last_activity": 0})

	client.Command("root:reset-password",
		laraveltest.Answer("Give me a new password for root user: ", "new-password"),
		laraveltest.Answer("Again", "new-password"),
	).AssertSuccessful().AssertErrorOutputContains("Root password updated successfully.")

	stored := j05Value[string](t, ctx, "select password from users where id = 0")
	if !hash.Check("new-password", stored) {
		t.Fatalf("the stored password does not verify: %q", stored)
	}
	if count := j05Count(t, ctx, "sessions", "user_id = 0"); count != 0 {
		t.Fatalf("sessions = %d after a password reset, want 0", count)
	}

	client.Command("root:reset-password",
		laraveltest.Answer("Give me a new password for root user: ", "one"),
		laraveltest.Answer("Again", "two"),
	).AssertFailed().AssertErrorOutputContains("Passwords do not match.")

	if got := j05Value[string](t, ctx, "select password from users where id = 0"); got != stored {
		t.Fatal("the password changed after a mismatch")
	}
}

func TestUserAllowSsoLink(t *testing.T) {
	client := j05Client(t)
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{
		"id": 5, "name": "Invited", "email": "invited@example.com", "password": "hash",
		"remember_token": "old", "force_password_reset": true,
		"two_factor_secret": "secret", "two_factor_recovery_codes": "codes",
		"created_by_invitation": true,
	})
	j05Insert(t, ctx, "passkeys", db.Values{"id": 1, "user_id": 5, "name": "key", "credential_id": "c", "credential": "{}"})
	j05Insert(t, ctx, "sessions", db.Values{"id": "session-5", "user_id": 5, "payload": "{}", "last_activity": 0})
	j05Insert(t, ctx, "personal_access_tokens", db.Values{
		"id": 1, "tokenable_type": models.UserMorphName, "tokenable_id": 5,
		"name": "deploy", "token": "abc", "team_id": "9",
	})

	client.Command("user:allow-sso-link invited@example.com --force").
		AssertSuccessful().
		AssertErrorOutputContains("The next SSO sign-in of invited@example.com links this account.")

	var row struct {
		Password              *string `db:"password"`
		TwoFactorSecret       *string `db:"two_factor_secret"`
		TwoFactorRecoveryCode *string `db:"two_factor_recovery_codes"`
		CreatedByInvitation   bool    `db:"created_by_invitation"`
		ForcePasswordReset    bool    `db:"force_password_reset"`
		RememberToken         *string `db:"remember_token"`
	}
	err := db.Table("users").
		Select("password", "two_factor_secret", "two_factor_recovery_codes", "created_by_invitation", "force_password_reset", "remember_token").
		WhereEq("id", 5).
		FirstInto(ctx, &row)
	if err != nil {
		t.Fatalf("read the cleared user: %v", err)
	}
	if row.Password != nil || row.TwoFactorSecret != nil || row.TwoFactorRecoveryCode != nil {
		t.Fatalf("credentials remain: password=%v secret=%v codes=%v", row.Password, row.TwoFactorSecret, row.TwoFactorRecoveryCode)
	}
	if row.CreatedByInvitation || row.ForcePasswordReset {
		t.Fatal("the invitation and force-reset flags were not cleared")
	}
	if row.RememberToken == nil || len(*row.RememberToken) != 60 {
		t.Fatalf("remember token = %v, want 60 random characters", row.RememberToken)
	}
	for table, condition := range map[string]string{
		"passkeys":               "user_id = 5",
		"sessions":               "user_id = 5",
		"personal_access_tokens": "tokenable_id = 5",
	} {
		if count := j05Count(t, ctx, table, condition); count != 0 {
			t.Fatalf("%s rows = %d, want 0", table, count)
		}
	}
	if count := j05Count(t, ctx, "audit_events", "event = 'system.api_token.revoked'"); count != 1 {
		t.Fatalf("token revoke events = %d, want 1", count)
	}
	if count := j05Count(t, ctx, "audit_events", "event = 'cli.user.sso_link_allowed'"); count != 1 {
		t.Fatalf("sso link events = %d, want 1", count)
	}

	j05Insert(t, ctx, "users", db.Values{"id": 6, "name": "Member", "email": "member@example.com", "created_by_invitation": false})

	client.Command("user:allow-sso-link member@example.com --force").
		AssertFailed().
		AssertErrorOutputContains("An invitation did not create this account, or SSO can link it already.")

	client.Command("user:allow-sso-link nobody@example.com --force").
		AssertFailed().
		AssertErrorOutputContains("No account has this email address.")
}

func TestRekeyOauthIdentities(t *testing.T) {
	client := j05Client(t)
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{"id": 1, "name": "One", "email": "one@example.com"})
	for i, id := range []int64{1, 2, 3} {
		j05Insert(t, ctx, "oauth_identities", db.Values{
			"id": id, "user_id": 1, "provider": "gitlab", "issuer": "https://old.example.com", "provider_user_id": fmt.Sprint(i + 1),
		})
	}
	j05Insert(t, ctx, "oauth_identities", db.Values{
		"id": 10, "user_id": 1, "provider": "gitlab", "issuer": "https://new.example.com", "provider_user_id": "99",
	})

	client.Command("oauth:rekey gitlab --from=https://old.example.com --to=https://new.example.com --force").
		AssertSuccessful().
		AssertErrorOutputContains("Moved 3 gitlab identities to https://new.example.com.")

	if count := j05Count(t, ctx, "oauth_identities", "issuer = 'https://old.example.com'"); count != 0 {
		t.Fatalf("%d identities still use the old issuer", count)
	}

	client.Command("oauth:rekey gitlab --from=https://new.example.com --to=https://new.example.com --force").
		AssertSuccessful().
		AssertErrorOutputContains("The previous and new instance keys are the same.")

	j05Insert(t, ctx, "oauth_settings", db.Values{"id": 1, "provider": "gitlab", "base_url": "https://gitlab.example.com"})

	client.Command("oauth:rekey gitlab --from=https://new.example.com --force").
		AssertSuccessful().
		AssertErrorOutputContains("Moved 4 gitlab identities to https://gitlab.example.com.")

	if count := j05Count(t, ctx, "oauth_identities", "issuer = 'https://new.example.com'"); count != 0 {
		t.Fatalf("%d identities still use the renamed issuer", count)
	}

	client.Command("oauth:rekey gitlab --from=https://missing.example.com --force").
		AssertSuccessful().
		AssertErrorOutputContains("No gitlab identities use https://missing.example.com.")

	client.Command("oauth:rekey gitlab --force").
		AssertFailed().
		AssertErrorOutputContains("Could not determine the instance key")
}

func TestReencryptWithAppKey(t *testing.T) {
	oldEncrypter := j05Encrypter(t, j05Base64Key(9))

	client := j05Client(t, map[string]string{"APP_PREVIOUS_KEYS": j05Previous})
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{
		"id": 7, "name": "Secretive", "email": "secretive@example.com",
		"two_factor_secret": j05Encrypt(t, oldEncrypter, "two-factor"),
	})
	j05Insert(t, ctx, "oauth_settings", db.Values{
		"id": 9, "provider": "github", "client_secret": j05Encrypt(t, oldEncrypter, "client-secret"),
	})
	j05Insert(t, ctx, "servers", db.Values{
		"id": 11, "uuid": "server-uuid", "name": "Server", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	})
	j05Insert(t, ctx, "server_settings", db.Values{
		"id": 3, "server_id": 11, "sentinel_token": j05Encrypt(t, oldEncrypter, `{"server_uuid":"server-uuid"}`),
	})
	j05Insert(t, ctx, "gitlab_apps", db.Values{
		"id": 4, "uuid": "gitlab-uuid", "name": "Gitlab", "team_id": 0, "api_url": "https://gitlab.com", "html_url": "https://gitlab.com",
		"webhook_token": j05Encrypt(t, oldEncrypter, "webhook"),
	})
	j05Insert(t, ctx, "environment_variables", db.Values{
		"id": 5, "key": "SECRET", "uuid": "env-uuid", "value": j05Encrypt(t, oldEncrypter, "value"),
	})

	client.Command("app-key:reencrypt --dry-run").
		AssertSuccessful().
		AssertErrorOutputContains("use an old key. Nothing was changed.")

	currentOnly := j05Encrypter(t, j05AppKey)
	if _, err := currentOnly.DecryptString(j05Value[string](t, ctx, "select two_factor_secret from users where id = 7")); err == nil {
		t.Fatal("the dry run re-encrypted a value")
	}

	client.Command("app-key:reencrypt --force").
		AssertSuccessful().
		AssertErrorOutputContains("Re-encrypted 5 values.")

	for _, query := range []string{
		"select two_factor_secret from users where id = 7",
		"select client_secret from oauth_settings where id = 9",
		"select sentinel_token from server_settings where id = 3",
		"select webhook_token from gitlab_apps where id = 4",
		"select value from environment_variables where id = 5",
	} {
		payload := j05Value[string](t, ctx, query)
		if _, err := currentOnly.DecryptString(payload); err != nil {
			t.Fatalf("%s still needs a previous key: %v", query, err)
		}
	}

	client.Command("app-key:reencrypt --dry-run").
		AssertSuccessful().
		AssertErrorOutputContains("0 values and 0 Sentinel tokens use an old key.")

	unrelated := j05Encrypter(t, j05Base64Key(5))
	j05Insert(t, ctx, "users", db.Values{
		"id": 8, "name": "Broken", "email": "broken@example.com",
		"two_factor_secret": j05Encrypt(t, unrelated, "lost"),
	})

	client.Command("app-key:reencrypt --force").
		AssertFailed().
		AssertErrorOutputContains("1 values cannot be decrypted with APP_KEY or APP_PREVIOUS_KEYS.")
}

func TestAdminDeleteUser(t *testing.T) {
	client := j05Client(t)
	ctx := client.Context()

	j05Insert(t, ctx, "users", db.Values{"id": 5, "name": "Victim", "email": "victim@example.com", "password": "hash"})
	j05Insert(t, ctx, "users", db.Values{"id": 6, "name": "Admin", "email": "admin@example.com"})
	j05Insert(t, ctx, "teams", db.Values{"id": 10, "name": "Solo"})
	j05Insert(t, ctx, "teams", db.Values{"id": 11, "name": "Shared"})
	j05Insert(t, ctx, "team_user", db.Values{"team_id": 10, "user_id": 5, "role": "owner"})
	j05Insert(t, ctx, "team_user", db.Values{"team_id": 11, "user_id": 5, "role": "owner"})
	j05Insert(t, ctx, "team_user", db.Values{"team_id": 11, "user_id": 6, "role": "admin"})

	j05Insert(t, ctx, "servers", db.Values{
		"id": 50, "uuid": "server-50", "name": "Server 50", "ip": "10.0.0.1", "team_id": 10, "private_key_id": 0,
	})
	j05Insert(t, ctx, "standalone_dockers", db.Values{
		"id": 60, "name": "Docker", "uuid": "docker-60", "network": "coolify", "server_id": 50,
	})
	j05Insert(t, ctx, "projects", db.Values{"id": 100, "uuid": "project-100", "name": "Project", "team_id": 10})
	j05Insert(t, ctx, "environments", db.Values{"id": 200, "name": "production", "project_id": 100, "uuid": "environment-200"})

	j05Insert(t, ctx, "applications", db.Values{
		"id": 300, "uuid": "application-300", "name": "App", "git_repository": "https://example.com/repo.git",
		"git_branch": "main", "build_pack": "nixpacks", "environment_id": 200,
		"destination_type": `App\Models\StandaloneDocker`, "destination_id": 60,
	})
	j05Insert(t, ctx, "services", db.Values{
		"id": 400, "uuid": "service-400", "name": "Service", "environment_id": 200,
		"docker_compose_raw": "services: {}", "server_id": 50,
		"destination_type": `App\Models\StandaloneDocker`, "destination_id": 60,
	})
	j05Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 500, "uuid": "database-500", "name": "Database", "postgres_password": "secret",
		"environment_id": 200, "destination_type": `App\Models\StandaloneDocker`, "destination_id": 60,
	})

	answers := func() []laraveltest.CommandOption {
		return []laraveltest.CommandOption{
			laraveltest.Answer("Do you want to continue with the deletion process?", "yes"),
			laraveltest.Answer("Are you sure you want to delete all these resources?", "yes"),
			laraveltest.Answer("Are you sure you want to delete all these servers?", "yes"),
			laraveltest.Answer("Are you sure you want to proceed with these team changes?", "yes"),
			laraveltest.Answer("Confirmation", "DELETE victim@example.com"),
		}
	}

	client.Command("admin:delete-user victim@example.com --skip-stripe",
		laraveltest.Answer("Do you want to continue with the deletion process?", "yes"),
		laraveltest.Answer("Are you sure you want to delete all these resources?", "yes"),
		laraveltest.Answer("Phase 2 completed. Continue to Phase 3 (Delete Servers)?", "no"),
	).AssertSuccessful()

	if count := j05Value[int](t, ctx, "select count(*) from applications where id = 300"); count != 1 {
		t.Fatal("a cancelled run deleted a resource instead of rolling back")
	}

	client.Command("admin:delete-user victim@example.com --dry-run --auto-confirm --skip-stripe", answers()...).
		AssertSuccessful().
		AssertErrorOutputContains("DRY RUN completed successfully")

	for _, query := range []string{
		"select count(*) from users where id = 5",
		"select count(*) from applications where id = 300",
		"select count(*) from servers where id = 50",
	} {
		if count := j05Value[int](t, ctx, query); count != 1 {
			t.Fatalf("%s = %d after a dry run, want 1", query, count)
		}
	}

	client.Command("admin:delete-user victim@example.com --auto-confirm --skip-stripe", answers()...).
		AssertSuccessful().
		AssertErrorOutputContains("User deletion completed successfully!")

	for _, query := range []string{
		"select count(*) from users where id = 5",
		"select count(*) from applications where id = 300",
		"select count(*) from services where id = 400",
		"select count(*) from standalone_postgresqls where id = 500",
		"select count(*) from servers where id = 50",
		"select count(*) from teams where id = 10",
	} {
		if count := j05Value[int](t, ctx, query); count != 0 {
			t.Fatalf("%s = %d after the deletion, want 0", query, count)
		}
	}

	if role := j05Value[string](t, ctx, "select role from team_user where team_id = 11 and user_id = 6"); role != "owner" {
		t.Fatalf("the replacement owns team 11 with role %q, want owner", role)
	}
	if count := j05Count(t, ctx, "team_user", "team_id = 11 and user_id = 5"); count != 0 {
		t.Fatal("the deleted user still belongs to team 11")
	}

	client.Command("admin:delete-user nobody@example.com").
		AssertFailed().
		AssertErrorOutputContains("User with email 'nobody@example.com' not found.")
}
