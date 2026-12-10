package feature_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/handlers/profile"
	"app/internal/avatar"
	"app/internal/twofactor"
	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// U-19: the profile page and the avatar images. The tests drive the real
// handlers over the PHP schema, including the root user at id 0.

const u19Password = "Password1!"

var u19Tables = []string{
	"users", "teams", "team_user", "team_invitations", "instance_settings",
	"personal_access_tokens", "sessions", "audit_events", "subscriptions",
	"oauth_identities", "passkeys", "user_changelog_reads", "password_reset_tokens",
	"private_keys", "integration_tokens", "dns_provider_zones", "managed_dns_records",
	"secret_manager_links", "servers", "server_settings", "projects", "environments",
	"applications", "services", "standalone_postgresqls", "standalone_mysqls",
	"standalone_mariadbs", "standalone_mongodbs", "standalone_redis", "standalone_keydbs",
	"standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites",
	"github_apps", "gitlab_apps", "gitea_apps", "s3_storages", "tags",
	"shared_environment_variables", "image_scan_policies", "image_scan_ignores",
}

type u19Fixture struct {
	client   *laraveltest.Client
	root     *models.User
	jane     *models.User
	outsider *models.User
	storage  string
}

func u19App(t *testing.T) u19Fixture {
	t.Helper()

	storage := t.TempDir()
	// The Vite manifest is read from the public directory of the base path.
	if err := os.Symlink(u19Public(t), filepath.Join(storage, "public")); err != nil {
		t.Fatalf("link the public directory: %v", err)
	}
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_BASE_PATH":     storage,
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u19Database(t),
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
	u19Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u19Fixture{
		client:   client,
		root:     load("root@example.com"),
		jane:     load("jane@example.com"),
		outsider: load("pat@example.org"),
		storage:  storage,
	}
}

func u19Public(t *testing.T) string {
	t.Helper()

	public, err := filepath.Abs("../../public")
	if err != nil {
		t.Fatalf("locate the public directory: %v", err)
	}

	return public
}

// as acts as the user, loaded again from the database for every request, as the
// framework does for a session.
func (f u19Fixture) as(t *testing.T, id int64) u19Client {
	t.Helper()

	return u19Client{t: t, base: f.client, id: id}
}

// u19Client sends the requests of an Inertia visit from the profile page: a JSON
// body, and an Accept header that prefers HTML, so a handler answers with a
// redirect and not with JSON.
type u19Client struct {
	t           *testing.T
	base        *laraveltest.Client
	id          int64
	noRedirects bool
}

func (c u19Client) client() *laraveltest.Client {
	c.t.Helper()

	user, err := model.Find[models.User](c.base.Context(), c.id)
	if err != nil {
		c.t.Fatalf("load user %d: %v", c.id, err)
	}
	client := c.base.ActingAs(&user).WithHeader("Accept", "text/html, application/xhtml+xml")
	if c.noRedirects {
		client = client.WithoutRedirects()
	}

	return client.From("/profile")
}

func (c u19Client) Get(path string) *webtest.Response { return c.client().Get(path) }

func (c u19Client) WithoutRedirects() u19Client {
	c.noRedirects = true

	return c
}

func (c u19Client) Send(t *testing.T, method, path string, body ...any) *webtest.Response {
	t.Helper()

	var encoded []byte
	if len(body) > 0 {
		var err error
		if encoded, err = json.Marshal(body[0]); err != nil {
			t.Fatalf("encode the body of %s %s: %v", method, path, err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")

	return c.client().Do(request)
}

func (c u19Client) Upload(path, name string, content []byte) *webtest.Response {
	return c.client().Upload(path, nil, webtest.File{Field: "avatar", Name: name, Content: content})
}

func u19Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the profile tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u19")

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
	for _, table := range u19Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, table != "sessions" && table != "password_reset_tokens"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u19Seed writes the root team and its members, plus an outsider who shares no
// team with anyone.
func u19Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashed, err := bcrypt.GenerateFromPassword([]byte(u19Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true},
		{"id": 10, "name": "Pat Team", "personal_team": true},
	} {
		team["created_at"], team["updated_at"] = now, now
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}
	for _, user := range []db.Values{
		{"id": 0, "name": "Root User", "email": "root@example.com", "current_team_id": 0},
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "current_team_id": 0},
		{"id": 4, "name": "Pat Outsider", "email": "pat@example.org", "current_team_id": 10},
	} {
		user["password"] = string(hashed)
		user["email_verified_at"], user["created_at"], user["updated_at"] = now, now, now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 0, "role": "owner"},
		{"team_id": 0, "user_id": 1, "role": "member"},
		{"team_id": 10, "user_id": 4, "role": "owner"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}
	for _, sequence := range []string{"users", "teams", "team_user"} {
		if _, err := db.Exec(ctx, "alter sequence "+sequence+"_id_seq restart with 100"); err != nil {
			t.Fatalf("move the %s sequence: %v", sequence, err)
		}
	}
}

func u19PNG(t *testing.T, width, height int) []byte {
	t.Helper()

	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			picture.Set(x, y, color.RGBA{R: uint8(x % 256), G: 80, B: uint8(y % 256), A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatalf("encode the test picture: %v", err)
	}

	return out.Bytes()
}

// u19Prop reads one prop of an Inertia page.
func u19Prop[T any](t *testing.T, res *webtest.Response, path string) T {
	t.Helper()

	var got T
	res.AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where(path, func(value T) bool {
			got = value

			return true
		})
	})

	return got
}

func u19Strings(t *testing.T, res *webtest.Response, path string) []string {
	t.Helper()

	var out []string
	for _, item := range u19Prop[[]any](t, res, path) {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("%s holds %v, want strings", path, item)
		}
		out = append(out, text)
	}

	return out
}

func TestU19RootUserEditsTheProfile(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	root := app.as(t, 0)

	page := root.Get("/profile").AssertOK().AssertInertia("Profile/Show")
	page.AssertProp("profile.name", "Root User")
	page.AssertProp("profile.id", 0)
	page.AssertProp("sso.enabled", false)
	page.AssertProp("twoFactor.enabled", false)
	page.AssertProp("passkeys.enabled", true)
	page.AssertProp("danger.blockers.0", "The root user cannot be deleted.")
	root.Get("/profile/appearance").AssertOK().AssertInertia("Profile/Appearance")

	root.Send(t, "PATCH", "/profile", map[string]any{"name": "Root Admin"}).AssertRedirectBack()
	stored, err := model.Find[models.User](ctx, 0)
	if err != nil {
		t.Fatalf("reload the root user: %v", err)
	}
	if stored.Name != "Root Admin" {
		t.Fatalf("root user name = %q, want the saved name", stored.Name)
	}
	count, err := model.Query[models.AuditEvent]().WhereEq("event", "ui.user.profile_updated").Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("profile_updated audit events = %d, %v; want 1", count, err)
	}

	root.Send(t, "PATCH", "/profile", map[string]any{"name": ""}).AssertInvalid("name")

	// The root user cannot delete the account, even with the right password.
	response := root.Send(t, "DELETE", "/profile", map[string]any{"password": u19Password})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "root user") {
		t.Fatalf("toast = %q, want the root user refusal", message)
	}
	if _, err := model.Find[models.User](ctx, 0); err != nil {
		t.Fatalf("the root user is gone: %v", err)
	}
}

func TestU19AvatarUploadServeAndRemove(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	root := app.as(t, 0)

	root.Get("/profile/avatar").AssertNotFound()

	upload := func(client u19Client, name string, content []byte) *webtest.Response {
		return client.Upload("/profile/avatar", name, content)
	}

	// A wide PNG is cropped to a 256 pixel JPEG and stored where PHP stores it.
	upload(root, "../../evil.png", u19PNG(t, 600, 400)).AssertRedirectBack()
	stored, err := model.Find[models.User](ctx, 0)
	if err != nil {
		t.Fatalf("reload the root user: %v", err)
	}
	if stored.AvatarPath == nil || *stored.AvatarPath != "avatars/0/avatar.jpg" ||
		stored.AvatarStorageType == nil || *stored.AvatarStorageType != "local" || stored.AvatarS3StorageID != nil {
		t.Fatalf("avatar columns = %v %v %v, want avatars/0/avatar.jpg on local", stored.AvatarPath, stored.AvatarStorageType, stored.AvatarS3StorageID)
	}
	file := filepath.Join(app.storage, "storage", "app", "images", "avatars", "0", "avatar.jpg")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read the stored picture: %v", err)
	}
	decoded, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || decoded.Bounds().Dx() != 256 || decoded.Bounds().Dy() != 256 {
		t.Fatalf("stored picture = %v %s %v, want a 256 by 256 JPEG", decoded.Bounds(), format, err)
	}
	if _, err := os.Stat(filepath.Join(app.storage, "evil.png")); err == nil {
		t.Fatal("the client file name reached the disk")
	}

	page := root.Get("/profile").AssertInertia("Profile/Show")
	if url := u19Prop[string](t, page, "profile.avatarUrl"); !strings.HasPrefix(url, "/profile/avatar?v=") {
		t.Fatalf("avatarUrl = %q, want the profile avatar route", url)
	}
	// Another member loads the picture through the team member route.
	if url := avatar.UserURL(ctx, &stored, 1); !strings.HasPrefix(url, "/team/members/0/avatar?v=") {
		t.Fatalf("member avatar URL = %q, want the team member route", url)
	}

	served := root.Get("/profile/avatar").AssertOK()
	served.AssertHeader("Content-Type", "image/jpeg")
	served.AssertHeader("Cache-Control", "private, max-age=31536000, immutable")
	if served.Body != string(raw) {
		t.Fatal("the served picture is not the stored one")
	}

	// A member of the same team sees it by the member route; an outsider does not.
	app.as(t, 1).Get("/team/members/0/avatar").AssertOK().AssertHeader("Content-Type", "image/jpeg")
	app.as(t, 4).Get("/team/members/0/avatar").AssertNotFound()
	root.Get("/team/members/0/avatar").AssertOK()

	// Team pictures go through the team route, for members only.
	team, err := model.Find[models.Team](ctx, 0)
	if err != nil {
		t.Fatalf("load the root team: %v", err)
	}
	if err := avatar.Store(ctx, avatar.ForTeam(&team), raw); err != nil {
		t.Fatalf("store the team picture: %v", err)
	}
	app.as(t, 1).Get("/team/0/avatar").AssertOK().AssertHeader("Content-Type", "image/jpeg")
	app.as(t, 4).Get("/team/0/avatar").AssertNotFound()
	app.as(t, 1).Get("/team/10/avatar").AssertNotFound()

	// The type check reads the bytes: text under a PNG name, SVG, and a picture
	// beyond 6000 pixels are refused and leave the stored picture alone.
	upload(root, "avatar.png", []byte("not a picture")).AssertInvalid("avatar")
	upload(root, "avatar.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`)).AssertInvalid("avatar")
	upload(root, "wide.png", u19PNG(t, 6001, 4)).AssertInvalid("avatar")
	if after, _ := os.ReadFile(file); !bytes.Equal(after, raw) {
		t.Fatal("a refused upload changed the stored picture")
	}

	root.Send(t, "DELETE", "/profile/avatar").AssertRedirectBack()
	cleared, _ := model.Find[models.User](ctx, 0)
	if cleared.AvatarPath != nil || cleared.AvatarStorageType != nil {
		t.Fatalf("avatar columns after removal = %v %v, want null", cleared.AvatarPath, cleared.AvatarStorageType)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("the picture file stayed after removal")
	}
	root.Get("/profile/avatar").AssertNotFound()
}

func TestU19TwoFactorSetupConfirmAndDisable(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	root := app.as(t, 0)

	root.Send(t, "POST", "/profile/two-factor", map[string]any{"password": "wrong"}).AssertInvalid("password")
	root.Send(t, "POST", "/profile/two-factor", map[string]any{}).AssertInvalid("password")

	root.Send(t, "POST", "/profile/two-factor", map[string]any{"password": u19Password}).AssertRedirectBack()
	stored, _ := model.Find[models.User](ctx, 0)
	if stored.TwoFactorSecret == nil || stored.TwoFactorConfirmedAt != nil {
		t.Fatal("the secret should exist and wait for a code")
	}

	pending := root.Get("/profile").AssertProp("twoFactor.pending", true).AssertProp("twoFactor.enabled", false)
	if !strings.Contains(u19Prop[string](t, pending, "twoFactor.qrCodeSvg"), "<svg") {
		t.Fatal("the pending setup has no QR code")
	}
	secret := u19Prop[string](t, pending, "twoFactor.setupKey")
	if secret == "" {
		t.Fatal("the pending setup has no manual key")
	}

	root.Send(t, "POST", "/profile/two-factor/confirm", map[string]any{"code": "000000"}).AssertInvalid("code")
	code, err := twofactor.Code(secret, time.Now())
	if err != nil {
		t.Fatalf("compute the code: %v", err)
	}
	// The browser follows the redirect to the profile, and that page shows the
	// recovery codes once.
	root.WithoutRedirects().Send(t, "POST", "/profile/two-factor/confirm", map[string]any{"code": code}).AssertRedirectBack()
	confirmed := root.Get("/profile")
	stored, _ = model.Find[models.User](ctx, 0)
	if stored.TwoFactorConfirmedAt == nil {
		t.Fatal("a valid code should confirm the secret")
	}

	confirmed.AssertProp("twoFactor.enabled", true)
	codes := u19Strings(t, confirmed, "twoFactor.recoveryCodes")
	if len(codes) != 8 {
		t.Fatalf("recovery codes shown = %d, want 8", len(codes))
	}
	root.Get("/profile").AssertProp("twoFactor.recoveryCodes", []any{})

	// The password was confirmed a moment ago, so the next actions need none.
	root.Get("/profile").AssertProp("confirm.twoFactorPassword", false)
	root.WithoutRedirects().Send(t, "POST", "/profile/two-factor/recovery-codes", map[string]any{}).AssertRedirectBack()
	regenerated := root.Get("/profile")
	fresh := u19Strings(t, regenerated, "twoFactor.recoveryCodes")
	if len(fresh) != 8 || fresh[0] == codes[0] {
		t.Fatalf("regenerated codes = %v, want a new list of 8", fresh)
	}

	root.Send(t, "DELETE", "/profile/two-factor", map[string]any{}).AssertRedirectBack()
	stored, _ = model.Find[models.User](ctx, 0)
	if stored.TwoFactorSecret != nil || stored.TwoFactorConfirmedAt != nil || stored.TwoFactorRecoveryCodes != nil {
		t.Fatal("disabling should clear the secret, the confirmation, and the recovery codes")
	}
}

func TestU19EmailChangeNeedsTheCodeFromTheNewAddress(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	root := app.as(t, 0)

	var sent []string
	previous := profile.U19SendTransactionalEmail
	profile.U19SendTransactionalEmail = func(_ context.Context, to string, message notifications.EmailMessage) error {
		sent = append(sent, to+"\n"+message.HTML+message.Text)

		return nil
	}
	t.Cleanup(func() { profile.U19SendTransactionalEmail = previous })

	// Without an email provider a self-hosted instance cannot send the code.
	response := root.Send(t, "POST", "/profile/email", map[string]any{"newEmail": "new@example.com"})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "not configured") {
		t.Fatalf("toast = %q, want the not-configured refusal", message)
	}
	if _, err := db.Table("instance_settings").WhereEq("id", 0).Update(ctx, db.Values{"smtp_enabled": true}); err != nil {
		t.Fatalf("turn on email: %v", err)
	}

	root.Send(t, "POST", "/profile/email", map[string]any{"newEmail": "jane@example.com"}).AssertInvalid("newEmail")
	root.Send(t, "POST", "/profile/email", map[string]any{"newEmail": "New.Root@Example.com"}).AssertRedirectBack()

	stored, _ := model.Find[models.User](ctx, 0)
	if stored.PendingEmail == nil || *stored.PendingEmail != "new.root@example.com" || stored.EmailChangeCode == nil || len(*stored.EmailChangeCode) != 6 {
		t.Fatalf("pending change = %v %v, want a lowercase address and a six digit code", stored.PendingEmail, stored.EmailChangeCode)
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "new.root@example.com\n") || !strings.Contains(sent[0], *stored.EmailChangeCode) {
		t.Fatalf("sent = %q, want one message with the code to the new address", sent)
	}
	root.Get("/profile").AssertProp("email.verifying", true).AssertProp("email.pendingEmail", "new.root@example.com")

	wrong := "000000"
	if wrong == *stored.EmailChangeCode {
		wrong = "111111"
	}
	response = root.Send(t, "POST", "/profile/email/verify", map[string]any{"code": wrong})
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "Invalid or expired") {
		t.Fatalf("toast = %q, want the invalid code message", message)
	}
	if after, _ := model.Find[models.User](ctx, 0); after.Email != "root@example.com" {
		t.Fatal("a wrong code changed the address")
	}

	root.Send(t, "POST", "/profile/email/verify", map[string]any{"code": *stored.EmailChangeCode}).AssertRedirectBack()
	changed, _ := model.Find[models.User](ctx, 0)
	if changed.Email != "new.root@example.com" || changed.PendingEmail != nil || changed.EmailChangeCode != nil {
		t.Fatalf("after verify = %q %v %v, want the new address and no pending change", changed.Email, changed.PendingEmail, changed.EmailChangeCode)
	}

	// An expired request is gone, and a cancelled one is cleared.
	app.as(t, 1).Send(t, "POST", "/profile/email", map[string]any{"newEmail": "jane.new@example.com"}).AssertRedirectBack()
	if _, err := db.Table("users").WhereEq("id", 1).Update(ctx, db.Values{"email_change_code_expires_at": time.Now().Add(-time.Minute)}); err != nil {
		t.Fatalf("expire the code: %v", err)
	}
	app.as(t, 1).Get("/profile").AssertProp("email.verifying", false)
	app.as(t, 1).Send(t, "DELETE", "/profile/email").AssertRedirectBack()
	if cleared, _ := model.Find[models.User](ctx, 1); cleared.PendingEmail != nil {
		t.Fatal("cancelling should clear the pending address")
	}

	// An account that signs in with SSO cannot change its address.
	if err := db.Table("oauth_identities").Insert(ctx, db.Values{
		"user_id": 4, "provider": "azure_ad", "issuer": "https://login.example.com", "provider_user_id": "abc",
		"created_at": time.Now(), "updated_at": time.Now(),
	}); err != nil {
		t.Fatalf("seed the identity: %v", err)
	}
	outsider := app.as(t, 4)
	outsider.Get("/profile").AssertProp("sso.enabled", true).AssertProp("sso.providerLabel", "Azure Ad")
	response = outsider.Send(t, "POST", "/profile/email", map[string]any{"newEmail": "pat.new@example.org"})
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "SSO") {
		t.Fatalf("toast = %q, want the SSO refusal", message)
	}
	if len(sent) != 2 {
		t.Fatalf("messages sent = %d, want 2 (root and jane)", len(sent))
	}
}

func TestU19PasskeysRenameAndDeleteBelongToTheOwner(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	jane := app.as(t, 1)
	now := time.Now().UTC()

	jane.Send(t, "PATCH", "/profile/passkeys/1", map[string]any{"name": "Laptop"}).AssertNotFound()

	if _, err := db.Table("instance_settings").WhereEq("id", 0).Update(ctx, db.Values{"is_passkey_enabled": true}); err != nil {
		t.Fatalf("turn on passkeys: %v", err)
	}
	for _, passkey := range []db.Values{
		{"id": 1, "user_id": 1, "name": "Jane laptop", "credential_id": "cred-1"},
		{"id": 2, "user_id": 4, "name": "Pat phone", "credential_id": "cred-2"},
	} {
		passkey["credential"], passkey["created_at"], passkey["updated_at"] = "{}", now, now
		if err := db.Table("passkeys").Insert(ctx, passkey); err != nil {
			t.Fatalf("seed the passkey: %v", err)
		}
	}

	page := jane.Get("/profile").AssertInertia("Profile/Show")
	page.AssertProp("passkeys.enabled", true)
	page.AssertProp("passkeys.items.0.name", "Jane laptop")
	page.AssertPropMissing("passkeys.items.1")

	jane.Send(t, "PATCH", "/profile/passkeys/2", map[string]any{"name": "Hijacked"}).AssertNotFound()
	jane.Send(t, "DELETE", "/profile/passkeys/2", map[string]any{"password": u19Password}).AssertNotFound()
	jane.Send(t, "PATCH", "/profile/passkeys/1", map[string]any{"name": "  "}).AssertInvalid("name")
	jane.Send(t, "PATCH", "/profile/passkeys/1", map[string]any{"name": " Work laptop "}).AssertRedirectBack()
	if renamed, _ := model.Find[models.Passkey](ctx, 1); renamed.Name != "Work laptop" {
		t.Fatalf("passkey name = %q, want the trimmed new name", renamed.Name)
	}

	jane.Send(t, "DELETE", "/profile/passkeys/1", map[string]any{"password": "wrong"}).AssertInvalid("password")
	if _, err := model.Find[models.Passkey](ctx, 1); err != nil {
		t.Fatal("a wrong password deleted the passkey")
	}
	jane.Send(t, "DELETE", "/profile/passkeys/1", map[string]any{"password": u19Password}).AssertRedirectBack()
	if _, err := model.Find[models.Passkey](ctx, 1); err == nil {
		t.Fatal("the passkey should be deleted")
	}
	if _, err := model.Find[models.Passkey](ctx, 2); err != nil {
		t.Fatal("another user's passkey was deleted")
	}
}

func TestU19DeleteAccountChecksBlockersAndThePassword(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	now := time.Now().UTC()

	// Jane is a plain member of the root team: nothing blocks her.
	// Dana owns a team with Alex as its only other member (a plain member), so
	// nobody can take over; Pat is alone in an empty team.
	hashed, _ := bcrypt.GenerateFromPassword([]byte(u19Password), 4)
	for _, user := range []db.Values{
		{"id": 20, "name": "Dana Owner", "email": "dana@example.com", "current_team_id": 20},
		{"id": 21, "name": "Alex Member", "email": "alex@example.com", "current_team_id": 20},
	} {
		user["password"], user["email_verified_at"], user["created_at"], user["updated_at"] = string(hashed), now, now, now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	if err := db.Table("teams").Insert(ctx, db.Values{"id": 20, "name": "Dana Team", "personal_team": false, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the team: %v", err)
	}
	for _, membership := range []db.Values{
		{"team_id": 20, "user_id": 20, "role": "owner"},
		{"team_id": 20, "user_id": 21, "role": "member"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}
	danaClient := app.as(t, 20)
	danaClient.Get("/profile").AssertProp("danger.blockers.0", `Make another member of the team "Dana Team" an admin or owner.`)
	response := danaClient.Send(t, "DELETE", "/profile", map[string]any{"password": u19Password})
	response.AssertRedirectBack()
	if _, err := model.Find[models.User](ctx, 20); err != nil {
		t.Fatal("a blocked account was deleted")
	}

	// Pat is alone in an empty team and can leave. A wrong password stops it.
	if err := db.Table("oauth_identities").Insert(ctx, db.Values{
		"user_id": 4, "provider": "oidc", "issuer": "https://login.example.com", "provider_user_id": "p4", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the identity: %v", err)
	}
	if _, err := db.Table("oauth_identities").WhereEq("user_id", 4).Delete(ctx); err != nil {
		t.Fatalf("clear the identity: %v", err)
	}
	pat := app.as(t, 4)
	pat.Get("/profile").AssertProp("danger.actions.0", "Your account will be permanently deleted from Coolify.")
	pat.Send(t, "DELETE", "/profile", map[string]any{"password": "wrong"}).AssertInvalid("password")
	if _, err := model.Find[models.User](ctx, 4); err != nil {
		t.Fatal("a wrong password deleted the account")
	}

	pat.WithoutRedirects().Send(t, "DELETE", "/profile", map[string]any{"password": u19Password}).AssertRedirect("/login")
	if _, err := model.Find[models.User](ctx, 4); err == nil {
		t.Fatal("the account should be deleted")
	}
	if _, err := model.Find[models.Team](ctx, 10); err == nil {
		t.Fatal("the empty team of the deleted account should be deleted")
	}
	app.client.AssertDatabaseMissing("team_user", db.Values{"team_id": 10})
}

func TestU19AvatarOnTheInstanceS3Storage(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	root := app.as(t, 0)

	// A bucket that keeps objects in memory and records what reaches it.
	objects := map[string][]byte{}
	var calls []string
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
		case http.MethodGet:
			body, found := objects[r.URL.Path]
			if !found {
				http.NotFound(w, r)

				return
			}
			_, _ = w.Write(body)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(bucket.Close)

	endpoint, bucketName := bucket.URL, "avatars"
	storage := models.S3Storage{
		ID: 7, UUID: "u19-storage-0001", Name: "Pictures", TeamID: 0, IsUsable: true, Type: models.BackupStorageS3,
		Bucket: &bucketName, Endpoint: &endpoint, Region: "us-east-1", UsePathStyleEndpoint: true,
		Key: crypt.NewEncrypted("key"), Secret: crypt.NewEncrypted("secret"),
	}
	if err := model.Create(ctx, &storage); err != nil {
		t.Fatalf("seed the S3 storage: %v", err)
	}

	// A first picture on the local disk moves to S3 when the instance switches,
	// and its file goes.
	if _, err := db.Table("instance_settings").WhereEq("id", 0).Update(ctx, db.Values{"avatar_storage_type": "local", "avatar_s3_storage_id": storage.ID}); err != nil {
		t.Fatalf("point avatars at the local disk: %v", err)
	}
	root.Upload("/profile/avatar", "a.png", u19PNG(t, 300, 300)).AssertRedirectBack()
	local := filepath.Join(app.storage, "storage", "app", "images", "avatars", "0", "avatar.jpg")
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("the local picture is missing: %v", err)
	}
	if _, err := db.Table("instance_settings").WhereEq("id", 0).Update(ctx, db.Values{"avatar_storage_type": "s3"}); err != nil {
		t.Fatal(err)
	}

	root.Upload("/profile/avatar", "b.png", u19PNG(t, 400, 200)).AssertRedirectBack()
	stored, _ := model.Find[models.User](ctx, 0)
	if stored.AvatarStorageType == nil || *stored.AvatarStorageType != "s3" || stored.AvatarS3StorageID == nil || *stored.AvatarS3StorageID != storage.ID {
		t.Fatalf("avatar columns = %v %v, want S3 storage %d", stored.AvatarStorageType, stored.AvatarS3StorageID, storage.ID)
	}
	if len(objects["/avatars/avatars/0/avatar.jpg"]) == 0 {
		t.Fatalf("the bucket holds %v, want avatars/0/avatar.jpg", calls)
	}
	if _, err := os.Stat(local); err == nil {
		t.Fatal("the picture file stayed on the local disk after it moved to S3")
	}

	served := root.Get("/profile/avatar").AssertOK()
	served.AssertHeader("Content-Type", "image/jpeg")
	if served.Body != string(objects["/avatars/avatars/0/avatar.jpg"]) {
		t.Fatal("the served picture is not the object of the bucket")
	}

	// A storage that is no longer usable makes the picture unavailable, not an error.
	if _, err := db.Table("s3_storages").WhereEq("id", storage.ID).Update(ctx, db.Values{"is_usable": false}); err != nil {
		t.Fatal(err)
	}
	root.Get("/profile/avatar").AssertNotFound()
	if _, err := db.Table("s3_storages").WhereEq("id", storage.ID).Update(ctx, db.Values{"is_usable": true}); err != nil {
		t.Fatal(err)
	}

	root.Send(t, "DELETE", "/profile/avatar").AssertRedirectBack()
	if len(objects) != 0 {
		t.Fatalf("the bucket still holds %d objects after removal", len(objects))
	}
}

// DeleteUserTeams: when the only owner deletes the account, the team's admin
// becomes its owner, so the team never ends up without one.
func TestU19DeletingTheOnlyOwnerHandsTheTeamToItsAdmin(t *testing.T) {
	app := u19App(t)
	ctx := app.client.Context()
	now := time.Now().UTC()

	hashed, _ := bcrypt.GenerateFromPassword([]byte(u19Password), 4)
	for _, user := range []db.Values{
		{"id": 20, "name": "Dana Owner", "email": "dana@example.com", "current_team_id": 20},
		{"id": 21, "name": "Alex Admin", "email": "alex@example.com", "current_team_id": 20},
	} {
		user["password"], user["email_verified_at"], user["created_at"], user["updated_at"] = string(hashed), now, now, now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	if err := db.Table("teams").Insert(ctx, db.Values{"id": 20, "name": "Dana Team", "personal_team": false, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the team: %v", err)
	}
	for _, membership := range []db.Values{
		{"team_id": 20, "user_id": 20, "role": "owner"},
		{"team_id": 20, "user_id": 21, "role": "admin"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	app.as(t, 20).WithoutRedirects().Send(t, "DELETE", "/profile", map[string]any{"password": u19Password}).AssertRedirect("/login")

	if _, err := model.Find[models.User](ctx, 20); err == nil {
		t.Fatal("the account should be deleted")
	}
	role, err := db.Table("team_user").WhereEq("team_id", 20).WhereEq("user_id", 21).Value[string](ctx, "role")
	if err != nil || role != "owner" {
		t.Fatalf("Alex's role in Dana Team = %q, %v; want owner", role, err)
	}
}
