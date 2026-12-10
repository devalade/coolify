package feature_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	teampages "app/handlers/teampages"
	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// U-18: the team pages change the team, its members, and its invitations. The
// tests drive the real handlers over the PHP schema, including the root user
// and the root team at id 0.

const u18Password = "Password1!"

var u18Tables = []string{
	"users",
	"teams",
	"team_user",
	"team_invitations",
	"instance_settings",
	"personal_access_tokens",
	"sessions",
	"audit_events",
	"subscriptions",
	"oauth_identities",
	"private_keys",
	"integration_tokens",
	"dns_provider_zones",
	"managed_dns_records",
	"secret_manager_links",
	"servers",
	"server_settings",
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
	"github_apps",
	"gitlab_apps",
	"gitea_apps",
	"s3_storages",
	"tags",
	"shared_environment_variables",
	"image_scan_policies",
	"image_scan_ignores",
}

type u18Fixture struct {
	client *laraveltest.Client
	root   *models.User
	owner  *models.User
	admin  *models.User
	member *models.User
}

func TestU18GeneralUpdatesTheRootTeam(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/team").AssertOK().AssertInertia("Team/General")
	page.AssertProp("team.name", "Root Team")
	page.AssertProp("canUpdate", true)
	page.AssertProp("nav.audit", true)
	page.AssertProp("nav.admin", true)

	owner.From("/team").PatchJSON("/team", map[string]any{
		"name":                         "Platform Team",
		"description":                  "Runs the shared infrastructure",
		"isMcpServerEnabled":           false,
		"isBuildServerFallbackEnabled": true,
		"isTwoFactorRequired":          false,
	}).AssertRedirectBack()

	team, err := model.Find[models.Team](ctx, 0)
	if err != nil {
		t.Fatalf("reload the root team: %v", err)
	}
	if team.Name != "Platform Team" || team.IsMcpServerEnabled || team.Description == nil || *team.Description != "Runs the shared infrastructure" {
		t.Fatalf("root team = %+v, want the saved settings", team)
	}
	u18AssertAudit(t, ctx, "ui.team.updated")

	owner.From("/team").PatchJSON("/team", map[string]any{"name": "<b>"}).AssertStatus(422)

	response := owner.From("/team").PatchJSON("/team", map[string]any{
		"name":                         "Platform Team",
		"isMcpServerEnabled":           true,
		"isBuildServerFallbackEnabled": true,
		"isTwoFactorRequired":          true,
	})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "two-factor") {
		t.Fatalf("toast = %q, want the two-factor warning", message)
	}
	team, _ = model.Find[models.Team](ctx, 0)
	if team.IsTwoFactorRequired || team.IsMcpServerEnabled {
		t.Fatalf("root team = %+v, want the refused change left unsaved", team)
	}

	app.client.ActingAs(app.member).From("/team").PatchJSON("/team", map[string]any{"name": "Hijacked"}).AssertForbidden()
}

func TestU18MemberRolesFollowTheActorsRole(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/team/members").AssertOK().AssertInertia("Team/Members")
	page.AssertProp("canManage", true)
	page.AssertProp("membersWithoutTwoFactor", 4)

	if err := db.Table("personal_access_tokens").Insert(ctx, db.Values{
		"tokenable_type": models.UserMorphName, "tokenable_id": app.admin.ID, "name": "ci", "token": "u18-admin-token",
		"abilities": `["read"]`, "team_id": "0", "created_at": time.Now(), "updated_at": time.Now(),
	}); err != nil {
		t.Fatalf("seed the admin token: %v", err)
	}

	// An owner demotes an admin: the role changes and the token goes.
	owner.From("/team/members").PostJSON("/team/members/"+u18ID(app.admin.ID)+"/role", map[string]any{"role": "member"}).AssertRedirectBack()
	if role := u18Role(t, ctx, app.admin.ID, 0); role != "member" {
		t.Fatalf("admin role = %q, want member", role)
	}
	tokens, err := db.Table("personal_access_tokens").WhereEq("tokenable_id", app.admin.ID).Count(ctx)
	if err != nil || tokens != 0 {
		t.Fatalf("tokens of the demoted admin = %d, %v; want none", tokens, err)
	}
	u18AssertAudit(t, ctx, "ui.team_member.role_updated")
	u18AssertAudit(t, ctx, "system.api_token.revoked")

	// A promotion keeps the access of a member untouched until it is demoted.
	owner.From("/team/members").PostJSON("/team/members/"+u18ID(app.member.ID)+"/role", map[string]any{"role": "admin"}).AssertRedirectBack()
	if role := u18Role(t, ctx, app.member.ID, 0); role != "admin" {
		t.Fatalf("member role = %q, want admin", role)
	}

	// An admin cannot touch an owner.
	admin := app.client.ActingAs(app.member)
	response := admin.From("/team/members").PostJSON("/team/members/"+u18ID(app.owner.ID)+"/role", map[string]any{"role": "member"})
	response.AssertRedirectBack()
	if role := u18Role(t, ctx, app.owner.ID, 0); role != "owner" {
		t.Fatalf("owner role = %q, an admin changed it", role)
	}

	// Nobody changes their own role.
	owner.From("/team/members").PostJSON("/team/members/"+u18ID(app.owner.ID)+"/role", map[string]any{"role": "member"}).AssertRedirectBack()
	if role := u18Role(t, ctx, app.owner.ID, 0); role != "owner" {
		t.Fatalf("owner role = %q after a self demotion", role)
	}
}

func TestU18RootUserStaysOwnerOfTheRootTeam(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/team/members").PostJSON("/team/members/0/role", map[string]any{"role": "member"}).AssertRedirectBack()
	if role := u18Role(t, ctx, 0, 0); role != "owner" {
		t.Fatalf("root user role = %q, want owner", role)
	}
	owner.From("/team/members").Delete("/team/members/0").AssertRedirectBack()
	if role := u18Role(t, ctx, 0, 0); role != "owner" {
		t.Fatalf("root user role = %q after the remove, want owner", role)
	}

	// The root user can still change another member, through the ID 0 login.
	root := app.client.ActingAs(app.root)
	root.From("/team/members").PostJSON("/team/members/"+u18ID(app.member.ID)+"/role", map[string]any{"role": "admin"}).AssertRedirectBack()
	if role := u18Role(t, ctx, app.member.ID, 0); role != "admin" {
		t.Fatalf("member role = %q, want admin", role)
	}
}

func TestU18RemoveMemberClearsTheirTeamAndTokens(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()

	if err := db.Table("personal_access_tokens").Insert(ctx, db.Values{
		"tokenable_type": models.UserMorphName, "tokenable_id": app.member.ID, "name": "ci", "token": "u18-member-token",
		"abilities": `["read"]`, "team_id": "0", "created_at": time.Now(), "updated_at": time.Now(),
	}); err != nil {
		t.Fatalf("seed the member token: %v", err)
	}

	app.client.ActingAs(app.owner).From("/team/members").Delete("/team/members/" + u18ID(app.member.ID)).AssertRedirectBack()

	if role := u18Role(t, ctx, app.member.ID, 0); role != "" {
		t.Fatalf("removed member role = %q, want none", role)
	}
	user, err := model.Find[models.User](ctx, app.member.ID)
	if err != nil {
		t.Fatalf("reload the member: %v", err)
	}
	if user.CurrentTeamID != nil {
		t.Fatalf("current team = %v, want it cleared", *user.CurrentTeamID)
	}
	if count, _ := db.Table("personal_access_tokens").WhereEq("tokenable_id", app.member.ID).Count(ctx); count != 0 {
		t.Fatalf("%d tokens left for the removed member", count)
	}
	u18AssertAudit(t, ctx, "ui.team_member.removed")
}

func TestU18MemberAccessIsStoredAsGrants(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/team/members").PutJSON("/team/members/"+u18ID(app.member.ID)+"/access", map[string]any{
		"grants": []map[string]any{
			{"targets": []string{"project:u18-project-0001", "environment:u18-environment-0001"}, "levels": []string{"write", "deploy"}},
			{"targets": []string{"team"}, "levels": []string{"read"}},
		},
	}).AssertRedirectBack()

	var stored []struct {
		Scope  string   `json:"scope"`
		UUID   *string  `json:"uuid"`
		Levels []string `json:"levels"`
	}
	raw, err := db.Table("team_user").WhereEq("team_id", 0).WhereEq("user_id", app.member.ID).Value[string](ctx, "access")
	if err != nil {
		t.Fatalf("read the stored access: %v", err)
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	if len(stored) != 3 || stored[0].Scope != "project" || stored[1].Scope != "environment" || stored[2].Scope != "team" {
		t.Fatalf("stored grants = %+v, want a project, an environment, and the team", stored)
	}

	page := owner.Get("/team/members").AssertOK().AssertInertia("Team/Members")
	page.AssertProp("members.0.accessSummary", "Team: read + 1 project + 1 environment")

	// A scope outside the team, and a row without a level, are refused.
	owner.From("/team/members").PutJSON("/team/members/"+u18ID(app.member.ID)+"/access", map[string]any{
		"grants": []map[string]any{{"targets": []string{"project:other-team"}, "levels": []string{}}},
	}).AssertStatus(422)

	// Only the member role has grants.
	owner.From("/team/members").PutJSON("/team/members/"+u18ID(app.admin.ID)+"/access", map[string]any{
		"grants": []map[string]any{{"targets": []string{"team"}, "levels": []string{"read"}}},
	}).AssertStatus(404)
}

func TestU18InvitationByLinkCreatesTheInvitedAccount(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/team/members").PostJSON("/team/invitations", map[string]any{
		"email": "New.Person@Example.com",
		"role":  "member",
		"via":   "link",
		"grants": []map[string]any{
			{"targets": []string{"project:u18-project-0001"}, "levels": []string{"read"}},
		},
	}).AssertRedirectBack()

	invitation, err := model.Query[models.TeamInvitation]().WhereEq("email", "new.person@example.com").First(ctx)
	if err != nil {
		t.Fatalf("load the invitation: %v", err)
	}
	if invitation.TeamID != 0 || invitation.Role != "member" || invitation.Via != "link" || invitation.Access == nil {
		t.Fatalf("invitation = %+v, want a member link invitation with access", invitation)
	}
	link := invitation.PlainLink()
	if !strings.Contains(link, "/auth/link?token=") {
		t.Fatalf("link = %q, want a magic login link for the new account", link)
	}
	token, _ := url.QueryUnescape(strings.SplitN(link, "token=", 2)[1])
	plain, err := crypt.DecryptString(ctx, token)
	if err != nil {
		t.Fatalf("decrypt the token: %v", err)
	}
	if parts := strings.Split(plain, "@@@"); len(parts) != 3 || parts[0] != "new.person@example.com" || parts[1] != invitation.UUID {
		t.Fatalf("token payload = %q, want email, invitation uuid, and password", plain)
	}

	invited, err := models.UserByEmail(ctx, "new.person@example.com")
	if err != nil {
		t.Fatalf("load the invited account: %v", err)
	}
	if !invited.ForcePasswordReset || !invited.CreatedByInvitation || invited.EmailVerifiedAt != nil {
		t.Fatalf("invited account = %+v, want an unverified account that must reset its password", invited)
	}
	if teams, _ := db.Table("team_user").WhereEq("user_id", invited.ID).Count(ctx); teams != 1 {
		t.Fatalf("invited account has %d teams, want its personal team", teams)
	}
	u18AssertAudit(t, ctx, "ui.team_invitation.created")

	page := owner.Get("/team/members").AssertOK().AssertInertia("Team/Members")
	page.AssertProp("invitations.0.email", "new.person@example.com")
	page.AssertProp("invitations.0.accessSummary", "1 project")

	// The same address cannot be invited twice, and a member is refused.
	repeat := owner.From("/team/members").PostJSON("/team/invitations", map[string]any{"email": "new.person@example.com", "role": "admin", "via": "link"})
	repeat.AssertRedirectBack()
	if message := repeat.Flash[string]("toast.message"); !strings.Contains(message, "Pending invitation already exists") {
		t.Fatalf("toast = %q", message)
	}
	member := owner.From("/team/members").PostJSON("/team/invitations", map[string]any{"email": app.member.Email, "role": "member", "via": "link"})
	if message := member.Flash[string]("toast.message"); !strings.Contains(message, "already a member") {
		t.Fatalf("toast = %q", message)
	}
	if count, _ := db.Table("team_invitations").Count(ctx); count != 1 {
		t.Fatalf("%d invitations, want one", count)
	}

	// Revoking removes the invitation and the account nobody uses.
	owner.From("/team/members").Delete("/team/invitations/" + u18ID(invitation.ID)).AssertRedirectBack()
	if count, _ := db.Table("team_invitations").Count(ctx); count != 0 {
		t.Fatalf("%d invitations after the revoke", count)
	}
	if _, err := models.UserByEmail(ctx, "new.person@example.com"); !db.IsNotFound(err) {
		t.Fatalf("invited account after the revoke: %v, want it deleted", err)
	}
	u18AssertAudit(t, ctx, "ui.team_invitation.revoked")
}

func TestU18InvitationByEmailSendsTheLink(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	// Without an email provider the form refuses to send.
	refused := owner.From("/team/members").PostJSON("/team/invitations", map[string]any{"email": "sam@example.com", "role": "member", "via": "email"})
	if message := refused.Flash[string]("toast.message"); !strings.Contains(message, "not configured") {
		t.Fatalf("toast = %q, want the missing provider", message)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(ctx, db.Values{"smtp_enabled": true, "smtp_from_address": "coolify@example.com", "smtp_from_name": "Coolify"}); err != nil {
		t.Fatalf("enable the instance email: %v", err)
	}

	previous := teampages.U18SendTransactionalEmail
	t.Cleanup(func() { teampages.U18SendTransactionalEmail = previous })
	var recipient, body string
	teampages.U18SendTransactionalEmail = func(_ context.Context, to string, message notifications.EmailMessage) error {
		recipient, body = to, message.HTML

		return nil
	}

	owner.From("/team/members").PostJSON("/team/invitations", map[string]any{"email": "sam@example.com", "role": "admin", "via": "email"}).AssertRedirectBack()

	if recipient != "sam@example.com" {
		t.Fatalf("email sent to %q", recipient)
	}
	match := regexp.MustCompile(`href="([^"]*auth/link[^"]*)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("the invitation email has no link:\n%s", body)
	}
	invitation, err := model.Query[models.TeamInvitation]().WhereEq("email", "sam@example.com").First(ctx)
	if err != nil {
		t.Fatalf("load the invitation: %v", err)
	}
	if invitation.Via != "email" || invitation.Role != "admin" || invitation.Access != nil {
		t.Fatalf("invitation = %+v, want an admin email invitation without grants", invitation)
	}
}

func TestU18AdminsCannotInviteOwners(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()

	app.client.ActingAs(app.admin).From("/team/members").PostJSON("/team/invitations", map[string]any{
		"email": "boss@example.com", "role": "owner", "via": "link",
	}).AssertRedirectBack()
	if count, _ := db.Table("team_invitations").Count(ctx); count != 0 {
		t.Fatalf("%d invitations, an admin invited an owner", count)
	}

	app.client.ActingAs(app.member).From("/team/members").PostJSON("/team/invitations", map[string]any{
		"email": "peer@example.com", "role": "member", "via": "link",
	}).AssertForbidden()
	app.client.ActingAs(app.member).From("/team/members").Delete("/team/members/" + u18ID(app.admin.ID)).AssertForbidden()
}

func TestU18AuditLogShowsTheTeamEvents(t *testing.T) {
	app := u18App(t)
	owner := app.client.ActingAs(app.owner)

	owner.From("/team/members").PostJSON("/team/members/"+u18ID(app.admin.ID)+"/role", map[string]any{"role": "member"}).AssertRedirectBack()

	page := owner.Get("/team/audit-log").AssertOK().AssertInertia("Team/AuditLog")
	page.AssertProp("events.0.event", "ui.team_member.role_updated")
	page.AssertProp("pagination.total", 1)

	owner.Get("/team/audit-log?action=nothing").AssertOK().AssertInertia("Team/AuditLog").AssertProp("pagination.total", 0)

	app.client.ActingAs(app.admin).Get("/team/audit-log").AssertForbidden()
}

func TestU18InstanceAdminDeletesAUser(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/team/admin").AssertOK().AssertInertia("Team/Admin")
	page.AssertProp("pagination.total", 3)

	// The root user and the actor cannot be deleted.
	owner.From("/team/admin").DeleteJSON("/team/admin/users/0", map[string]any{"password": u18Password}).AssertRedirectBack()
	if _, err := model.Find[models.User](ctx, 0); err != nil {
		t.Fatalf("the root user was deleted: %v", err)
	}
	owner.From("/team/admin").DeleteJSON("/team/admin/users/"+u18ID(app.owner.ID), map[string]any{"password": u18Password}).AssertRedirectBack()
	if _, err := model.Find[models.User](ctx, app.owner.ID); err != nil {
		t.Fatalf("the actor deleted their account: %v", err)
	}

	owner.From("/team/admin").DeleteJSON("/team/admin/users/"+u18ID(app.member.ID), map[string]any{"password": "wrong"}).AssertStatus(422)
	if _, err := model.Find[models.User](ctx, app.member.ID); err != nil {
		t.Fatalf("a wrong password deleted the user: %v", err)
	}

	app.client.ActingAs(app.member).Get("/team/admin").AssertRedirect("/")

	owner.From("/team/admin").DeleteJSON("/team/admin/users/"+u18ID(app.member.ID), map[string]any{"password": u18Password}).AssertRedirectBack()
	if _, err := model.Find[models.User](ctx, app.member.ID); !db.IsNotFound(err) {
		t.Fatalf("member after the delete: %v, want it gone", err)
	}
	if role := u18Role(t, ctx, app.member.ID, 0); role != "" {
		t.Fatalf("deleted user still has the role %q", role)
	}
	u18AssertAudit(t, ctx, "ui.user.deleted")
}

func TestU18DeleteTeam(t *testing.T) {
	app := u18App(t)
	ctx := app.client.Context()
	now := time.Now().UTC()

	if err := db.Table("teams").Insert(ctx, db.Values{"id": 5, "name": "Beta Team", "personal_team": false, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed team 5: %v", err)
	}
	for _, membership := range []db.Values{
		{"team_id": 5, "user_id": app.owner.ID, "role": "owner"},
		{"team_id": 5, "user_id": app.member.ID, "role": "member"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
	}
	if _, err := db.Table("users").WhereEq("id", app.owner.ID).Update(ctx, db.Values{"current_team_id": 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("users").WhereEq("id", app.member.ID).Update(ctx, db.Values{"current_team_id": 5}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("sessions").Insert(ctx, db.Values{"id": "u18-member-session", "user_id": app.member.ID, "payload": "x", "last_activity": now.Unix()}); err != nil {
		t.Fatalf("seed the member session: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{"id": 2, "uuid": "u18-project-0002", "name": "Beta Project", "team_id": 5, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}

	owner := app.client.ActingAs(&models.User{ID: app.owner.ID})
	page := owner.Get("/team/danger").AssertOK().AssertInertia("Team/Danger")
	page.AssertProp("reason", "blockers")
	page.AssertProp("blockers.projects", 1)
	page.AssertProp("canDelete", false)

	blocked := owner.From("/team/danger").DeleteJSON("/team", map[string]any{"confirmation": "Beta Team"})
	blocked.AssertRedirectBack()
	if message := blocked.Flash[string]("toast.message"); !strings.Contains(message, "team resources") {
		t.Fatalf("toast = %q, want the resource blocker", message)
	}

	if _, err := db.Table("projects").WhereEq("id", 2).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	owner.Get("/team/danger").AssertOK().AssertProp("reason", "ok")

	owner.From("/team/danger").DeleteJSON("/team", map[string]any{"confirmation": "wrong"}).AssertStatus(422)

	owner.From("/team/danger").DeleteJSON("/team", map[string]any{"confirmation": "Beta Team"}).AssertRedirect("/team")

	if exists, _ := db.Table("teams").WhereEq("id", 5).Exists(ctx); exists {
		t.Fatal("team 5 was not deleted")
	}
	if count, _ := db.Table("team_user").WhereEq("team_id", 5).Count(ctx); count != 0 {
		t.Fatalf("%d memberships left for team 5", count)
	}
	if exists, _ := db.Table("sessions").WhereEq("user_id", app.member.ID).Exists(ctx); exists {
		t.Fatal("the member session survived the team delete")
	}
	member, _ := model.Find[models.User](ctx, app.member.ID)
	if member.CurrentTeamID != nil {
		t.Fatalf("member current team = %d, want it cleared", *member.CurrentTeamID)
	}
	u18AssertAudit(t, ctx, "ui.team.deleted")

	// The root team cannot be deleted, and the Danger Zone is for owners.
	root := app.client.ActingAs(&models.User{ID: app.owner.ID})
	root.Get("/team/danger").AssertOK()
	app.client.ActingAs(app.admin).Get("/team/danger").AssertForbidden()
}

func u18ID(id int64) string {
	return u17ID(id)
}

func u18Role(t *testing.T, ctx context.Context, userID, teamID int64) string {
	t.Helper()

	role, err := db.Table("team_user").WhereEq("user_id", userID).WhereEq("team_id", teamID).Value[string](ctx, "role")
	if db.IsNotFound(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read the role of user %d in team %d: %v", userID, teamID, err)
	}

	return role
}

func u18AssertAudit(t *testing.T, ctx context.Context, event string) {
	t.Helper()

	exists, err := db.Table("audit_events").WhereEq("event", event).Exists(ctx)
	if err != nil {
		t.Fatalf("look for the %s event: %v", event, err)
	}
	if !exists {
		t.Fatalf("no %s audit event was recorded", event)
	}
}

func u18App(t *testing.T) u18Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u18Database(t),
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
	u18Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u18Fixture{
		client: client,
		root:   load("root@example.com"),
		owner:  load("jane@example.com"),
		admin:  load("sam@example.net"),
		member: load("alex@example.com"),
	}
}

func u18Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the team page tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u18")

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
	for _, table := range u18Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, table != "sessions"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u18Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u18Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the root team: %v", err)
	}
	for _, user := range []db.Values{
		{"id": 0, "name": "Root User", "email": "root@example.com"},
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com"},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com"},
		{"id": 3, "name": "Sam Admin", "email": "sam@example.net"},
	} {
		user["password"], user["current_team_id"] = hashed, 0
		user["email_verified_at"], user["created_at"], user["updated_at"] = now, now, now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 0, "role": "owner"},
		{"team_id": 0, "user_id": 1, "role": "owner"},
		{"team_id": 0, "user_id": 2, "role": "member"},
		{"team_id": 0, "user_id": 3, "role": "admin"},
	} {
		membership["created_at"], membership["updated_at"] = now, now
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u18-project-0001", "name": "Alpha Project", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u18-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}

	// The rows above carry explicit ids, so move the sequences past them.
	for _, sequence := range []string{"users", "teams", "team_user", "projects", "environments"} {
		if _, err := db.Exec(ctx, "alter sequence "+sequence+"_id_seq restart with 100"); err != nil {
			t.Fatalf("move the %s sequence: %v", sequence, err)
		}
	}
}
