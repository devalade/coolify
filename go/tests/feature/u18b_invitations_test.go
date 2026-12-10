package feature_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// U-18b: a user accepts a team invitation from /invitations/{uuid}, or an
// invited address signs in and joins through the magic link of /auth/link. The
// tests drive the real handlers over the PHP schema, including the root user
// and the root team at id 0.

const u18bPassword = "Password1!"

var u18bTables = []string{
	"users",
	"teams",
	"team_user",
	"team_invitations",
	"instance_settings",
	"personal_access_tokens",
	"audit_events",
	"subscriptions",
	"oauth_identities",
	"oauth_settings",
	"servers",
	"projects",
	"environments",
	"applications",
	"services",
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
}

type u18bFixture struct {
	client *laraveltest.Client
	root   *models.User
	owner  *models.User
	pat    *models.User
}

func u18bApp(t *testing.T) u18bFixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u18bDatabase(t),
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
	u18bSeed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u18bFixture{client: client, root: load("root@example.com"), owner: load("jane@example.com"), pat: load("pat@example.com")}
}

func u18bDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the invitation tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u18b")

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
	for _, table := range u18bTables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u18bSeed creates the root team and user at id 0, the owner of the root team,
// and Pat Lee, who belongs only to a team of their own.
func u18bSeed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u18bPassword), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true},
		{"id": 5, "name": "Pat Personal", "personal_team": true},
		{"id": 7, "name": "Beta Team", "personal_team": false},
	} {
		team["created_at"], team["updated_at"] = now, now
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}
	for _, user := range []db.Values{
		{"id": 0, "name": "Root User", "email": "root@example.com", "current_team_id": 0},
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "current_team_id": 0},
		{"id": 4, "name": "Pat Lee", "email": "pat@example.com", "current_team_id": 5},
	} {
		user["password"] = hashed
		user["email_verified_at"], user["created_at"], user["updated_at"] = now, now, now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 0, "role": "owner"},
		{"team_id": 0, "user_id": 1, "role": "owner"},
		{"team_id": 5, "user_id": 4, "role": "owner"},
		{"team_id": 7, "user_id": 1, "role": "owner"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	// The rows above carry explicit ids, so move the sequences past them.
	for _, sequence := range []string{"users", "teams", "team_user"} {
		if _, err := db.Exec(ctx, "alter sequence "+sequence+"_id_seq restart with 100"); err != nil {
			t.Fatalf("move the %s sequence: %v", sequence, err)
		}
	}
}

// u18bInvite stores a pending invitation of email to the team.
func u18bInvite(t *testing.T, ctx context.Context, teamID int64, email, role string, access any) models.TeamInvitation {
	t.Helper()

	invitation := models.TeamInvitation{
		TeamID: teamID,
		Email:  email,
		Role:   role,
		Via:    "link",
	}
	invitation.Link = crypt.Encrypted[string]{Value: "https://coolify.example.com/invitations/placeholder"}
	if access != nil {
		stored := db.NewJSON[any](access)
		invitation.Access = &stored
	}
	if err := model.Create(ctx, &invitation); err != nil {
		t.Fatalf("create the invitation of %s: %v", email, err)
	}

	return invitation
}

func u18bAge(t *testing.T, ctx context.Context, invitationID int64, age time.Duration) {
	t.Helper()

	if _, err := db.Table("team_invitations").WhereEq("id", invitationID).Update(ctx, db.Values{"created_at": time.Now().UTC().Add(-age)}); err != nil {
		t.Fatalf("age invitation %d: %v", invitationID, err)
	}
}

func u18bInvitationCount(t *testing.T, ctx context.Context) int {
	t.Helper()

	count, err := db.Table("team_invitations").Count(ctx)
	if err != nil {
		t.Fatalf("count the invitations: %v", err)
	}

	return count
}

func u18bMembers(t *testing.T, ctx context.Context, userID, teamID int64) int {
	t.Helper()

	count, err := db.Table("team_user").WhereEq("user_id", userID).WhereEq("team_id", teamID).Count(ctx)
	if err != nil {
		t.Fatalf("count the memberships of user %d: %v", userID, err)
	}

	return count
}

func u18bAssertAudit(t *testing.T, ctx context.Context, event string) {
	t.Helper()

	exists, err := db.Table("audit_events").WhereEq("event", event).Exists(ctx)
	if err != nil || !exists {
		t.Fatalf("audit event %s recorded = %v, %v", event, exists, err)
	}
}

func TestU18BAcceptIntoTheRootTeam(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	grants := []map[string]any{{"scope": "team", "uuid": nil, "levels": []string{"read"}}}
	invitation := u18bInvite(t, ctx, 0, "pat@example.com", "member", grants)
	pat := app.client.ActingAs(app.pat)

	pat.Get("/invitations/"+invitation.UUID).
		AssertOK().
		AssertInertia("Invitation/Accept").
		AssertProp("teamName", "Root Team").
		AssertProp("role", "Member").
		AssertProp("alreadyMember", false).
		AssertProp("formAction", "/invitations/"+invitation.UUID)

	pat.Post("/invitations/"+invitation.UUID, url.Values{}).AssertRedirectToRoute("team.index")

	role, err := db.Table("team_user").WhereEq("user_id", app.pat.ID).WhereEq("team_id", 0).Value[string](ctx, "role")
	if err != nil || role != "member" {
		t.Fatalf("role in the root team = %q, %v; want member", role, err)
	}
	access, err := db.Table("team_user").WhereEq("user_id", app.pat.ID).WhereEq("team_id", 0).Value[string](ctx, "access")
	if err != nil || !strings.Contains(access, `"read"`) {
		t.Fatalf("stored access = %q, %v; want the invited grants", access, err)
	}
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations left, want the used one deleted", count)
	}
	user, _ := model.Find[models.User](ctx, app.pat.ID)
	if user.CurrentTeamID == nil || *user.CurrentTeamID != 0 {
		t.Fatalf("current team = %v, want the root team the user joined", user.CurrentTeamID)
	}
	u18bAssertAudit(t, ctx, "ui.team_invitation.accepted")

	// A used link is gone.
	pat.Get("/invitations/" + invitation.UUID).AssertNotFound()
}

func TestU18BAdminInvitationCarriesNoGrants(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	invitation := u18bInvite(t, ctx, 7, "pat@example.com", "admin", []map[string]any{{"scope": "team", "levels": []string{"read"}}})
	app.client.ActingAs(app.pat).Post("/invitations/"+invitation.UUID, url.Values{}).AssertRedirectToRoute("team.index")

	membership := db.Table("team_user").WhereEq("user_id", app.pat.ID).WhereEq("team_id", 7)
	role, err := membership.Value[string](ctx, "role")
	if err != nil || role != "admin" {
		t.Fatalf("role = %q, %v; want admin", role, err)
	}
	access, err := db.Table("team_user").WhereEq("user_id", app.pat.ID).WhereEq("team_id", 7).Value[*string](ctx, "access")
	if err != nil || access != nil {
		t.Fatalf("access = %v, %v; want none for an admin", access, err)
	}
}

func TestU18BRootUserAcceptsAnInvitation(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	invitation := u18bInvite(t, ctx, 7, "root@example.com", "admin", nil)
	app.client.ActingAs(app.root).Post("/invitations/"+invitation.UUID, url.Values{}).AssertRedirectToRoute("team.index")

	if count := u18bMembers(t, ctx, 0, 7); count != 1 {
		t.Fatalf("the root user has %d memberships in team 7, want 1", count)
	}
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations left", count)
	}
	root, _ := model.Find[models.User](ctx, 0)
	if root.CurrentTeamID == nil || *root.CurrentTeamID != 7 {
		t.Fatalf("root current team = %v, want 7", root.CurrentTeamID)
	}
}

func TestU18BInvitationRefusals(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	invitation := u18bInvite(t, ctx, 7, "pat@example.com", "member", nil)
	path := "/invitations/" + invitation.UUID

	// A guest signs in first; another user may not use the invitation.
	app.client.Get(path).AssertRedirectToRoute("login")
	other := app.client.ActingAs(app.owner)
	other.Get(path).AssertBadRequest()
	other.Post(path, url.Values{}).AssertBadRequest()
	app.client.ActingAs(app.pat).Get("/invitations/unknown-invitation").AssertNotFound()
	if count := u18bMembers(t, ctx, app.owner.ID, 7); count != 1 {
		t.Fatalf("owner memberships in team 7 = %d, want the one they had", count)
	}

	// An account that must still set its password accepts nothing.
	if _, err := db.Table("users").WhereEq("id", app.pat.ID).Update(ctx, db.Values{"force_password_reset": true}); err != nil {
		t.Fatalf("force the reset: %v", err)
	}
	locked := app.client.ActingAs(&models.User{ID: app.pat.ID, Email: app.pat.Email, ForcePasswordReset: true})
	locked.Get(path).AssertRedirectToRoute("auth.force-password-reset")
	if _, err := db.Table("users").WhereEq("id", app.pat.ID).Update(ctx, db.Values{"force_password_reset": false}); err != nil {
		t.Fatalf("clear the reset: %v", err)
	}

	// Older than three days: refused and deleted.
	u18bAge(t, ctx, invitation.ID, 72*time.Hour+time.Minute)
	pat := app.client.ActingAs(app.pat)
	pat.Get(path).AssertBadRequest()
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations left, want the expired one deleted", count)
	}
	if count := u18bMembers(t, ctx, app.pat.ID, 7); count != 0 {
		t.Fatalf("pat joined with an expired invitation")
	}

	// Two days old is still valid.
	young := u18bInvite(t, ctx, 7, "pat@example.com", "member", nil)
	u18bAge(t, ctx, young.ID, 48*time.Hour)
	pat.Get("/invitations/" + young.UUID).AssertOK()
}

func TestU18BAlreadyMemberDismissesTheInvitation(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	invitation := u18bInvite(t, ctx, 0, "jane@example.com", "member", nil)
	owner := app.client.ActingAs(app.owner)

	owner.Get("/invitations/"+invitation.UUID).AssertOK().AssertProp("alreadyMember", true)
	owner.Post("/invitations/"+invitation.UUID, url.Values{}).AssertRedirectToRoute("team.index")

	if count := u18bMembers(t, ctx, app.owner.ID, 0); count != 1 {
		t.Fatalf("owner memberships = %d, want one", count)
	}
	if role := u18Role(t, ctx, app.owner.ID, 0); role != "owner" {
		t.Fatalf("role = %q, want the dismissed invitation to leave owner untouched", role)
	}
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations left", count)
	}
	u18bAssertAudit(t, ctx, "ui.team_invitation.accepted")
}

// u18bMagicLink makes the owner invite a new address by link and returns the
// token of the magic login link.
func u18bMagicLink(t *testing.T, app u18bFixture, email string) (string, models.TeamInvitation) {
	t.Helper()

	app.client.ActingAs(app.owner).From("/team/members").PostJSON("/team/invitations", map[string]any{
		"email": email,
		"role":  "member",
		"via":   "link",
		"grants": []map[string]any{
			{"targets": []string{"team"}, "levels": []string{"read"}},
		},
	}).AssertRedirectBack()

	invitation, err := model.Query[models.TeamInvitation]().WhereEq("email", email).First(app.client.Context())
	if err != nil {
		t.Fatalf("load the invitation of %s: %v", email, err)
	}
	link := invitation.PlainLink()
	_, raw, found := strings.Cut(link, "/auth/link?token=")
	if !found {
		t.Fatalf("link = %q, want a magic login link", link)
	}
	token, err := url.QueryUnescape(raw)
	if err != nil {
		t.Fatalf("decode the token: %v", err)
	}

	return token, invitation
}

func TestU18BMagicLinkSignsTheInvitedUserIn(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	token, _ := u18bMagicLink(t, app, "new.person@example.com")
	invited, err := models.UserByEmail(ctx, "new.person@example.com")
	if err != nil {
		t.Fatalf("load the invited account: %v", err)
	}
	oldHash := *invited.Password

	browser := app.client.NewBrowser()
	query := "/auth/link?token=" + url.QueryEscape(token)
	browser.Get(query).
		AssertOK().
		AssertInertia("Invitation/Accept").
		AssertProp("teamName", "Root Team").
		AssertProp("role", "Member").
		AssertProp("alreadyMember", false).
		AssertProp("formAction", "/auth/link").
		AssertProp("token", token)

	// The page does not use the invitation up.
	if count := u18bInvitationCount(t, ctx); count != 1 {
		t.Fatalf("%d invitations after opening the page, want 1", count)
	}

	browser.Post("/auth/link", url.Values{"token": {token}}).
		AssertRedirectToRoute("dashboard").
		AssertAuthenticatedAs(invited)

	if role := u18Role(t, ctx, invited.ID, 0); role != "member" {
		t.Fatalf("role in the root team = %q, want member", role)
	}
	access, err := db.Table("team_user").WhereEq("user_id", invited.ID).WhereEq("team_id", 0).Value[string](ctx, "access")
	if err != nil || !strings.Contains(access, `"read"`) {
		t.Fatalf("stored access = %q, %v; want the invited grants", access, err)
	}
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations after the accept, want it deleted", count)
	}
	reloaded, _ := model.Find[models.User](ctx, invited.ID)
	if *reloaded.Password == oldHash {
		t.Fatal("the temporary password still works")
	}
	if reloaded.EmailVerifiedAt != nil {
		t.Fatal("a copied link verified the address")
	}
	if !reloaded.ForcePasswordReset {
		t.Fatal("the account must still set its own password")
	}
	u18bAssertAudit(t, ctx, "ui.team_invitation.accepted")

	// The signed-in account is sent to set a password.
	browser.WithoutRedirects().Get("/").AssertRedirectToRoute("auth.force-password-reset")

	// The same link fails once it is used, even for the browser that must still
	// set a password: the force-reset redirect does not apply to the link.
	browser.WithoutRedirects().Get(query).AssertRedirectToRoute("login")
	app.client.NewBrowser().Get(query).AssertRedirectToRoute("login").AssertProp("error", "Invitation has expired or been revoked.")
	app.client.NewBrowser().Post("/auth/link", url.Values{"token": {token}}).AssertRedirectToRoute("login")
}

func TestU18BEmailedLinkVerifiesTheAddressAndReplacesTheSession(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	token, invitation := u18bMagicLink(t, app, "new.person@example.com")
	if _, err := db.Table("team_invitations").WhereEq("id", invitation.ID).Update(ctx, db.Values{"via": "email"}); err != nil {
		t.Fatalf("mark the invitation as emailed: %v", err)
	}
	invited, _ := models.UserByEmail(ctx, "new.person@example.com")

	// Another user holds the browser; the link still works for the invited one.
	owner := app.client.ActingAs(app.owner)
	owner.Get("/auth/link?token=" + url.QueryEscape(token)).AssertOK().AssertInertia("Invitation/Accept")
	owner.Post("/auth/link", url.Values{"token": {token}}).
		AssertRedirectToRoute("dashboard").
		AssertAuthenticatedAs(invited)

	reloaded, _ := model.Find[models.User](ctx, invited.ID)
	if reloaded.EmailVerifiedAt == nil {
		t.Fatal("an emailed link must verify the address")
	}
}

func TestU18BMagicLinkRefusals(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()
	browser := app.client.NewBrowser()

	token, invitation := u18bMagicLink(t, app, "new.person@example.com")

	// No token, junk, and a token that decrypts to something else.
	browser.Get("/auth/link").AssertRedirectToRoute("login").AssertProp("error", "Invitation has expired or been revoked.")
	browser.Get("/auth/link?token=junk").AssertRedirectToRoute("login")
	other, err := crypt.EncryptString(ctx, "new.person@example.com@@@"+invitation.UUID+"@@@wrong-password")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	browser.Get("/auth/link?token=" + url.QueryEscape(other)).AssertRedirectToRoute("login")
	browser.Post("/auth/link", url.Values{"token": {other}}).AssertRedirectToRoute("login").AssertGuest()
	if count := u18bInvitationCount(t, ctx); count != 1 {
		t.Fatalf("%d invitations, a refused link must not use it", count)
	}

	// Older than three days.
	u18bAge(t, ctx, invitation.ID, 72*time.Hour+time.Minute)
	browser.Get("/auth/link?token=" + url.QueryEscape(token)).AssertRedirectToRoute("login")
	browser.Post("/auth/link", url.Values{"token": {token}}).AssertRedirectToRoute("login").AssertGuest()
	if count := u18bMembers(t, ctx, 0, 0); count != 1 {
		t.Fatalf("memberships of the root user = %d", count)
	}
	invited, _ := models.UserByEmail(ctx, "new.person@example.com")
	if count := u18bMembers(t, ctx, invited.ID, 0); count != 0 {
		t.Fatal("an expired link added the user to the team")
	}
}

func TestU18BMagicLinkIsThrottled(t *testing.T) {
	app := u18bApp(t)
	browser := app.client.NewBrowser()

	for range 5 {
		browser.Post("/auth/link", url.Values{"token": {"junk"}}).AssertRedirectToRoute("login")
	}
	browser.Post("/auth/link", url.Values{"token": {"junk"}}).AssertTooManyRequests()
}

// The root user (id 0) can also be invited by a magic link: its password and
// team membership are written through the ID-0 safe paths, and the session
// remembers the joined team.
func TestU18BMagicLinkWritesTheRootUser(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()

	invitation := u18bInvite(t, ctx, 7, "root@example.com", "member", nil)
	token, err := crypt.EncryptString(ctx, "root@example.com@@@"+invitation.UUID+"@@@"+u18bPassword)
	if err != nil {
		t.Fatalf("encrypt the token: %v", err)
	}
	if _, err := db.Table("team_invitations").WhereEq("id", invitation.ID).Update(ctx, db.Values{
		"link": crypt.NewEncrypted("https://coolify.example.com/auth/link?token=" + url.QueryEscape(token)),
	}); err != nil {
		t.Fatalf("store the magic link: %v", err)
	}

	app.client.NewBrowser().Post("/auth/link", url.Values{"token": {token}}).
		AssertRedirectToRoute("dashboard").
		AssertAuthenticatedAs(app.root).
		AssertSessionHas("currentTeam", map[string]any{"id": 7, "name": "Beta Team"})

	root, err := model.Find[models.User](ctx, 0)
	if err != nil {
		t.Fatalf("reload the root user: %v", err)
	}
	if root.Password == nil || hash.Check(u18bPassword, *root.Password) {
		t.Fatal("the magic link must replace the root user's password")
	}
	if count := u18bMembers(t, ctx, 0, 7); count != 1 {
		t.Fatalf("the root user has %d memberships in team 7, want 1", count)
	}
	if count := u18bInvitationCount(t, ctx); count != 0 {
		t.Fatalf("%d invitations left, want the used one deleted", count)
	}
}
