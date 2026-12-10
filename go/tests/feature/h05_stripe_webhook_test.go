package feature_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/internal/stripe"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests/dbname"
)

// The tests of H-05 port tests/Feature/StripeWebhookSecurityTest.php and prove
// that a signed Stripe event changes the billed state of a team.

func TestH05StripeWebhookRejectsMissingConfiguration(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	billing := services.From(ctx).Billing
	payload := h05Payload("customer.subscription.updated", `{"id":"sub_h05","customer":"cus_h05"}`)

	for _, secret := range []string{"", "   "} {
		billing.Settings.APIKey = "sk_test_h05"
		billing.Settings.WebhookSecret = secret

		h05AssertRejected(t, h05Post(client, payload, h05Signed(payload, strings.TrimSpace(secret), time.Now())), "Invalid signature.")
	}

	for _, apiKey := range []string{"", "   "} {
		billing.Settings.APIKey = apiKey
		billing.Settings.WebhookSecret = "whsec_h05"

		h05AssertRejected(t, h05Post(client, payload, h05Signed(payload, "whsec_h05", time.Now())), "Invalid signature.")
	}

	queued.AssertNothingPushed()
}

func TestH05StripeWebhookRejectsBadSignatures(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	billing := services.From(ctx).Billing
	billing.Settings.APIKey = "sk_test_h05"
	billing.Settings.WebhookSecret = "whsec_h05"
	payload := h05Payload("customer.subscription.updated", `{"id":"sub_h05","customer":"cus_h05"}`)

	signatures := []string{
		"",
		"not-a-stripe-signature",
		"t=123,v1=invalid",
		h05Signed(payload, "whsec_h05", time.Now().Add(-301*time.Second)),
		h05Signed(payload, "whsec_wrong", time.Now()),
	}
	for _, signature := range signatures {
		h05AssertRejected(t, h05Post(client, payload, signature), "Invalid signature.")
	}

	queued.AssertNothingPushed()
}

func TestH05StripeWebhookRejectsAMalformedPayload(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	billing := services.From(ctx).Billing
	billing.Settings.APIKey = "sk_test_h05"
	billing.Settings.WebhookSecret = "whsec_h05"
	payload := "{malformed"

	// The Go router rejects a malformed JSON body before the handler runs, as
	// the PHP controller's JSON decode does after the signature check. Both
	// answer 400 and dispatch nothing.
	h05Post(client, payload, h05Signed(payload, "whsec_h05", time.Now())).AssertBadRequest()

	queued.AssertNothingPushed()
}

func TestH05StripeWebhookQueuesASignedEvent(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	billing := services.From(ctx).Billing
	billing.Settings.APIKey = "sk_test_h05"
	billing.Settings.WebhookSecret = "whsec_h05"
	payload := h05Payload("customer.subscription.updated", `{"id":"sub_h05","customer":"cus_h05","metadata":{"team_id":"999"},"status":"unpaid"}`)

	for _, selfHosted := range []bool{false, true} {
		billing.Settings.SelfHosted = selfHosted

		res := h05Post(client, payload, h05Signed(payload, "whsec_h05", time.Now())).AssertOK()
		if res.Body != "Webhook received. Cool cool cool cool cool." {
			t.Fatalf("body = %q", res.Body)
		}
	}

	pushed := queued.Pushed[jobs.H05StripeProcess]()
	if len(pushed) != 2 {
		t.Fatalf("pushed %d jobs", len(pushed))
	}
	if pushed[0].Queue != "go-webhooks" || pushed[1].Queue != "go-high" {
		t.Fatalf("queues = %q, %q", pushed[0].Queue, pushed[1].Queue)
	}
}

func TestH05StripeProcessCheckoutCompletedMarksTheTeamPaid(t *testing.T) {
	client, ctx := h05App(t)
	queuetest.New(client)
	team := h05Team(t, ctx)
	user := h05User(t, ctx)
	h05Member(t, ctx, team.ID, user.ID, "owner")

	object := fmt.Sprintf(`{"id":"cs_h05","client_reference_id":"%d:%d","customer":"cus_h05","subscription":"sub_h05"}`, user.ID, team.ID)
	h05Attempt(t, client, "checkout.session.completed", object)

	subscription := h05SubscriptionOf(t, ctx, team.ID)
	if !subscription.StripeInvoicePaid || subscription.StripePastDue {
		t.Fatalf("subscription = %+v", subscription)
	}
	if h05Text(subscription.StripeSubscriptionID) != "sub_h05" || h05Text(subscription.StripeCustomerID) != "cus_h05" {
		t.Fatalf("subscription = %+v", subscription)
	}
}

func TestH05StripeProcessAnUnpaidSubscriptionEndsTheTeam(t *testing.T) {
	client, ctx := h05App(t)
	queuetest.New(client)
	team := h05Team(t, ctx)
	server := h05Server(t, ctx, team.ID)
	h05Subscription(t, ctx, team.ID, "cus_h05", "sub_h05", true)

	object := `{"id":"sub_h05","customer":"cus_h05","status":"unpaid","cancel_at_period_end":false,` +
		fmt.Sprintf(`"metadata":{"team_id":"%d"},`, team.ID) +
		`"items":{"data":[{"id":"si_h05","subscription":"sub_h05","quantity":2,"plan":{"id":"price_monthly"},"price":{"id":"price_monthly","lookup_key":"dynamic-monthly"}}]}}`
	h05Attempt(t, client, "customer.subscription.updated", object)

	subscription := h05SubscriptionOf(t, ctx, team.ID)
	if subscription.StripeInvoicePaid || subscription.StripeSubscriptionID != nil || subscription.EndedAt == nil {
		t.Fatalf("subscription = %+v", subscription)
	}
	usable := h05Value[bool](t, ctx, "server_settings", "is_usable", "server_id", server.ID)
	if usable {
		t.Error("the server is still usable")
	}
}

func TestH05StripeProcessCheckoutExpiredSendsOneReminder(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	team := h05Team(t, ctx)
	user := h05User(t, ctx)
	h05Member(t, ctx, team.ID, user.ID, "admin")
	h05Subscription(t, ctx, team.ID, "cus_h05", "", false)

	object := fmt.Sprintf(`{"id":"cs_h05","mode":"subscription","status":"expired","client_reference_id":"%d:%d",`, user.ID, team.ID) +
		`"after_expiration":{"recovery":{"url":"https://buy.stripe.com/recover"}}}`
	h05Attempt(t, client, "checkout.session.expired", object)
	h05Attempt(t, client, "checkout.session.expired", object)

	queued.AssertPushedTimes[jobs.SubscriptionCheckoutReminder](1)
	queued.AssertPushed(func(job queuetest.Job[jobs.SubscriptionCheckoutReminder]) bool {
		return job.Job.UserID == user.ID && job.Job.CheckoutURL == "https://buy.stripe.com/recover"
	})
}

func TestH05StripeProcessInvoicePaidMarksTheSubscriptionPaid(t *testing.T) {
	client, ctx := h05App(t)
	queued := queuetest.New(client)
	replay := h05NewStripe(t)
	replay.respond("GET", "/v1/subscriptions/sub_h05", `{"id":"sub_h05","status":"active","customer":"cus_h05"}`)
	services.From(ctx).Billing = h05Billing(replay)

	team := h05Team(t, ctx)
	h05Subscription(t, ctx, team.ID, "cus_h05", "sub_h05", false)

	object := `{"id":"in_h05","customer":"cus_h05","subscription":"sub_h05","amount_paid":2000,"lines":{"data":[{"plan":{"id":"price_monthly"}}]}}`
	h05Attempt(t, client, "invoice.paid", object)

	subscription := h05SubscriptionOf(t, ctx, team.ID)
	if !subscription.StripeInvoicePaid || subscription.StripePastDue || subscription.EndedAt != nil {
		t.Fatalf("subscription = %+v", subscription)
	}
	queued.AssertNothingPushed()
}

// h05App starts the application on its own database, named after this task.
func h05App(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":               "testing",
		"APP_DEBUG":             "true",
		"APP_URL":               "http://localhost:8000",
		"CACHE_STORE":           "memory",
		"DATABASE_URL":          h05PrepareDatabase(t),
		"FEATURE_STORE":         "memory",
		"INERTIA_SSR":           "false",
		"MAIL_MAILER":           "log",
		"OTEL_SDK_DISABLED":     "true",
		"QUEUE_CONNECTION":      "sync",
		"SELF_HOSTED":           "false",
		"SESSION_DRIVER":        "memory",
		"SMS_SENDER":            "log",
		"SUBSCRIPTION_PROVIDER": "stripe",
		"WORKFLOW_STORE":        "memory",
	}))

	return client, client.Context()
}

func h05PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the Stripe webhook tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_h05")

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
	for _, table := range h05Tables {
		exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
		if err != nil {
			t.Fatalf("look for %s: %v", table, err)
		}
		if len(exists) == 0 {
			ddl, err := h05CreateTableSQL(string(dump), table)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, ddl); err != nil {
				t.Fatalf("create %s: %v", table, err)
			}
			if _, err := db.Exec(ctx, "alter table public."+table+" alter column id add generated by default as identity"); err != nil {
				t.Fatalf("add the identity of %s: %v", table, err)
			}
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

var h05Tables = []string{
	"audit_events",
	"notification_throttles",
	"server_settings",
	"servers",
	"subscriptions",
	"team_user",
	"teams",
	"users",
}

func h05CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n)")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	semicolon := strings.Index(rest[end:], ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no terminator", table)
	}

	return rest[:end+semicolon+1], nil
}

func h05Post(client *laraveltest.Client, payload, signature string) *webtest.Response {
	if signature == "" {
		return client.PostBody("/webhooks/payments/stripe/events", "application/json", []byte(payload))
	}

	return client.WithHeader("Stripe-Signature", signature).
		PostBody("/webhooks/payments/stripe/events", "application/json", []byte(payload))
}

func h05AssertRejected(t *testing.T, res *webtest.Response, body string) {
	t.Helper()

	res.AssertBadRequest()
	if res.Body != body {
		t.Fatalf("body = %q, want %q", res.Body, body)
	}
}

func h05Signed(payload, secret string, at time.Time) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", at.Unix(), payload)

	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(mac.Sum(nil)))
}

func h05Payload(eventType, object string) string {
	return `{"id":"evt_h05","type":"` + eventType + `","data":{"object":` + object + `}}`
}

func h05Attempt(t *testing.T, client *laraveltest.Client, eventType, object string) {
	t.Helper()

	var event stripe.H05Event
	if err := json.Unmarshal([]byte(h05Payload(eventType, object)), &event); err != nil {
		t.Fatalf("decode the event: %v", err)
	}
	if err := (jobs.H05StripeProcess{Event: event}).Handle(client.Context()); err != nil {
		t.Fatalf("process %s: %v", eventType, err)
	}
}

func h05Team(t *testing.T, ctx context.Context) models.Team {
	t.Helper()

	team, err := db.Table("teams").InsertReturning[models.Team](ctx, db.Values{"name": "Cloud team"})
	if err != nil {
		t.Fatalf("insert team: %v", err)
	}

	return team
}

func h05User(t *testing.T, ctx context.Context) models.User {
	t.Helper()

	user, err := db.Table("users").InsertReturning[models.User](ctx, db.Values{"name": "Jane Cooper", "email": "jane@example.com"})
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	return user
}

func h05Member(t *testing.T, ctx context.Context, teamID, userID int64, role string) {
	t.Helper()

	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": teamID,
		"user_id": userID,
		"role":    role,
	}); err != nil {
		t.Fatalf("insert membership: %v", err)
	}
}

func h05Server(t *testing.T, ctx context.Context, teamID int64) models.Server {
	t.Helper()

	server, err := db.Table("servers").InsertReturning[models.Server](ctx, db.Values{
		"uuid":           "h05-server",
		"name":           "Server h05",
		"ip":             "10.0.0.5",
		"team_id":        teamID,
		"private_key_id": 1,
	})
	if err != nil {
		t.Fatalf("insert server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"server_id":    server.ID,
		"is_usable":    true,
		"is_reachable": true,
	}); err != nil {
		t.Fatalf("insert server settings: %v", err)
	}

	return server
}

func h05Subscription(t *testing.T, ctx context.Context, teamID int64, customer, subscriptionID string, paid bool) {
	t.Helper()

	values := db.Values{"team_id": teamID, "stripe_invoice_paid": paid}
	if customer != "" {
		values["stripe_customer_id"] = customer
	}
	if subscriptionID != "" {
		values["stripe_subscription_id"] = subscriptionID
	}
	if _, err := db.Table("subscriptions").InsertReturning[models.Subscription](ctx, values); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
}

func h05SubscriptionOf(t *testing.T, ctx context.Context, teamID int64) models.Subscription {
	t.Helper()

	subscription, err := db.Table("subscriptions").WhereEq("team_id", teamID).OrderBy("id").First[models.Subscription](ctx)
	if err != nil {
		t.Fatalf("load the subscription of team %d: %v", teamID, err)
	}

	return subscription
}

func h05Value[T any](t *testing.T, ctx context.Context, table, column, keyColumn string, key any) T {
	t.Helper()

	value, err := db.Table(table).WhereEq(keyColumn, key).Value[T](ctx, column)
	if err != nil {
		t.Fatalf("read %s.%s: %v", table, column, err)
	}

	return value
}

func h05Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// h05Stripe replays the Stripe API responses a test records.
type h05Stripe struct {
	t         *testing.T
	server    *httptest.Server
	mu        sync.Mutex
	responses map[string]string
}

func h05NewStripe(t *testing.T) *h05Stripe {
	t.Helper()

	replay := &h05Stripe{t: t, responses: map[string]string{}}
	replay.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replay.mu.Lock()
		body, ok := replay.responses[r.Method+" "+r.URL.Path]
		replay.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such object"}}`)

			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(replay.server.Close)

	return replay
}

func (s *h05Stripe) respond(method, path, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.responses[method+" "+path] = body
}

func h05Billing(replay *h05Stripe) *stripe.Billing {
	billing := stripe.NewBilling(stripe.Settings{
		Provider:       "stripe",
		APIKey:         "sk_test_h05",
		PriceIDMonthly: "price_monthly",
		PriceIDYearly:  "price_yearly",
		SelfHosted:     false,
	})
	billing.Client.BaseURL = replay.server.URL
	billing.Client.MaxNetworkRetries = 0

	return billing
}
