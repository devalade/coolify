package stripe_test

import (
	"testing"

	"go.laravel.com/db"

	"app/internal/stripe"
)

func TestFindOpenSubscriptionsReadsEveryCustomerOfTheEmail(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/customers", "customers_by_email.json")
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_active_list.json")

	_, ctx := x02App(t, replay)
	billing := x02Billing(replay)

	subscriptions, err := billing.FindOpenSubscriptions(ctx, []string{"Owner@example.com"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(subscriptions) != 1 || subscriptions[0].ID != "sub_x02" {
		t.Fatalf("subscriptions = %+v", subscriptions)
	}

	// The email filter is case-sensitive, so Stripe is asked for both forms.
	if calls := replay.callsTo("GET", "/v1/customers"); len(calls) != 2 {
		t.Errorf("customer list requests = %d", len(calls))
	}
}

func TestFindOpenSubscriptionsSkipsIncompleteExpired(t *testing.T) {
	replay := x02NewStripe(t)
	replay.response("GET", "/v1/subscriptions", 200, `{"data":[{"id":"sub_gone","status":"incomplete_expired","customer":"cus_x02"}],"has_more":false}`)

	_, ctx := x02App(t, replay)
	billing := x02Billing(replay)

	subscriptions, err := billing.FindOpenSubscriptions(ctx, nil, []string{"cus_x02"})
	if err != nil {
		t.Fatal(err)
	}
	if len(subscriptions) != 0 {
		t.Fatalf("subscriptions = %+v", subscriptions)
	}
}

func TestTeamIDOfPrefersTheLocalRow(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)

	team := x02Team(t, ctx, "Cloud team")
	other := x02Team(t, ctx, "Other team")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02"})

	remote := stripe.Subscription{ID: "sub_x02", Metadata: map[string]string{"team_id": x02Int(other.ID)}}
	teamID, ok := stripe.TeamIDOf(ctx, remote)
	if !ok || teamID != team.ID {
		t.Errorf("team id = %d, ok = %v, want %d", teamID, ok, team.ID)
	}

	fromMetadata := stripe.Subscription{ID: "sub_unknown", Metadata: map[string]string{"team_id": x02Int(other.ID)}}
	teamID, ok = stripe.TeamIDOf(ctx, fromMetadata)
	if !ok || teamID != other.ID {
		t.Errorf("metadata team id = %d, ok = %v, want %d", teamID, ok, other.ID)
	}
}

func TestEndTeamSubscriptionDisablesTheServers(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)

	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})
	server := x02Server(t, ctx, team.ID, "server.example.com")

	if err := stripe.EndTeamSubscription(ctx, &subscription); err != nil {
		t.Fatal(err)
	}

	settings, err := db.Table("server_settings").WhereEq("server_id", server.ID).First[struct {
		IsUsable    bool `json:"is_usable"`
		IsReachable bool `json:"is_reachable"`
	}](ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings.IsUsable || settings.IsReachable {
		t.Errorf("settings = %+v", settings)
	}

	reloaded, err := db.Table("servers").WhereEq("id", server.ID).First[struct {
		UnreachableCount int32 `json:"unreachable_count"`
	}](ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UnreachableCount != 3 {
		t.Errorf("unreachable count = %d", reloaded.UnreachableCount)
	}

	throttle, err := db.Table("notification_throttles").
		WhereEq("notifiable_type", stripe.ServerMorphClass).
		WhereEq("notifiable_id", server.ID).
		WhereEq("notification", stripe.UnreachableNotification).
		Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if throttle != 1 {
		t.Errorf("notification throttles = %d", throttle)
	}
}

func TestEndTeamSubscriptionKeepsPayingTeamsReachable(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)

	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})
	other := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_new", InvoicePaid: true})
	server := x02Server(t, ctx, team.ID, "server.example.com")
	_ = other

	if err := stripe.EndTeamSubscription(ctx, &subscription); err != nil {
		t.Fatal(err)
	}

	reachable, err := db.Table("server_settings").WhereEq("server_id", server.ID).Value[bool](ctx, "is_reachable")
	if err != nil {
		t.Fatal(err)
	}
	if !reachable {
		t.Error("the server was marked unreachable while the team still pays")
	}
}
