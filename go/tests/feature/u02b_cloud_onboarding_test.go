package feature_test

import (
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// These tests are the U-02b gate for the cloud order: the onboarding cards
// open the order pages with from_onboarding=1, and an order that carries the
// flag ends the onboarding of the team and opens the new server, as the
// PHP components with $from_onboarding do. The provider answers from the
// U-13b fixture server.

func u02bTurnOnBoarding(t *testing.T, fixture u13bFixture) {
	t.Helper()

	if _, err := db.Table("teams").WhereEq("id", 0).Update(fixture.client.Context(), db.Values{"show_boarding": true}); err != nil {
		t.Fatalf("turn the onboarding on: %v", err)
	}
}

func u02bShowBoarding(t *testing.T, fixture u13bFixture) bool {
	t.Helper()

	team, err := model.Find[models.Team](fixture.client.Context(), 0)
	if err != nil {
		t.Fatalf("load the root team: %v", err)
	}

	return team.ShowBoarding
}

func TestTheOrderPagesKnowThatTheyStartedOnTheOnboarding(t *testing.T) {
	fixture := u13bSetup(t)

	for _, address := range []string{
		"/servers/new/hetzner?from_onboarding=1",
		"/servers/new/hetzner/" + fixture.hetzner.UUID + "?from_onboarding=1",
	} {
		fixture.client.ActingAs(fixture.owner).Get(address).
			AssertOK().
			AssertInertia("Server/CreateCloud").
			AssertProp("fromOnboarding", true)
	}
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner").AssertProp("fromOnboarding", false)
}

func TestAHetznerOrderFromTheOnboardingEndsTheOnboarding(t *testing.T) {
	fixture := u13bSetup(t)
	u02bTurnOnBoarding(t, fixture)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID + "?from_onboarding=1"

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil))

	created, err := model.Query[models.Server]().WhereEq("hetzner_server_id", int64(4321)).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the server of the order: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if u02bShowBoarding(t, fixture) {
		t.Fatal("the onboarding is still on after a server was ordered from it")
	}
}

func TestADigitalOceanOrderFromTheOnboardingEndsTheOnboarding(t *testing.T) {
	fixture := u13bSetup(t)
	u02bTurnOnBoarding(t, fixture)
	url := "/servers/new/digital-ocean/" + fixture.digital.UUID + "?from_onboarding=1"

	fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bDigitalOceanForm(fixture, nil))

	if u02bShowBoarding(t, fixture) {
		t.Fatal("the onboarding is still on after a droplet was ordered from it")
	}
}

func TestAnOrderThatDidNotStartOnTheOnboardingLeavesItOn(t *testing.T) {
	fixture := u13bSetup(t)
	u02bTurnOnBoarding(t, fixture)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil))

	if _, err := model.Query[models.Server]().WhereEq("hetzner_server_id", int64(4321)).First(fixture.client.Context()); err != nil {
		t.Fatalf("the order did not create a server: %v", err)
	}
	if !u02bShowBoarding(t, fixture) {
		t.Fatal("an order from the server pages turned the onboarding off")
	}
}

func TestAFailedOrderFromTheOnboardingLeavesItOn(t *testing.T) {
	fixture := u13bSetup(t)
	u02bTurnOnBoarding(t, fixture)
	url := "/servers/new/hetzner/" + fixture.bad.UUID + "?from_onboarding=1"

	fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil))

	if !u02bShowBoarding(t, fixture) {
		t.Fatal("a provider error turned the onboarding off")
	}
}
