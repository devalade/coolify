package feature_test

import (
	"net/url"
	"testing"
	"time"
)

// U-18c: fixes found by U-18b. The expiry edge, the dashboard link and the
// second use of an accepted invitation.

func TestU18CInvitationEdgeOfThreeDays(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()
	pat := app.client.ActingAs(app.pat)

	fresh := u18bInvite(t, ctx, 7, "pat@example.com", "member", nil)
	u18bAge(t, ctx, fresh.ID, 71*time.Hour+59*time.Minute)
	pat.Get("/invitations/"+fresh.UUID).AssertOK().AssertProp("alreadyMember", false)

	stale := u18bInvite(t, ctx, 7, "pat@example.com", "member", nil)
	u18bAge(t, ctx, stale.ID, 72*time.Hour+time.Minute)
	pat.Post("/invitations/"+stale.UUID, url.Values{}).AssertBadRequest()
	if count := u18bMembers(t, ctx, app.pat.ID, 7); count != 0 {
		t.Fatalf("pat joined with an expired invitation")
	}

	pat.Post("/invitations/"+fresh.UUID, url.Values{}).AssertRedirectToRoute("team.index")
	if count := u18bMembers(t, ctx, app.pat.ID, 7); count != 1 {
		t.Fatalf("pat has %d memberships in team 7, want 1", count)
	}
}

func TestU18CUsedInvitationCannotAddTheUserTwice(t *testing.T) {
	app := u18bApp(t)
	ctx := app.client.Context()
	pat := app.client.ActingAs(app.pat)

	invitation := u18bInvite(t, ctx, 7, "pat@example.com", "member", nil)
	path := "/invitations/" + invitation.UUID

	pat.Post(path, url.Values{}).AssertRedirectToRoute("team.index")
	pat.Post(path, url.Values{}).AssertNotFound()

	if count := u18bMembers(t, ctx, app.pat.ID, 7); count != 1 {
		t.Fatalf("pat has %d memberships in team 7, want 1", count)
	}
}

func TestU18CDashboardLinksToTheInvitationRoute(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		Get("/").
		AssertOK().
		AssertProp("invitations.0.href", "/invitations/u01-invitation-0001")
}
