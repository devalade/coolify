package feature_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/services"
	"app/tests/dbname"
)

// U-25: subscription and billing screens (Coolify Cloud). The tests drive the
// real handlers over the PHP schema. Stripe is a local server that answers the
// calls the billing code makes and records every one.

const (
	u25Password     = "Password1!"
	u25APIKey       = "sk_test_u25secretkey"
	u25WebhookKey   = "whsec_u25secretkey"
	u25MonthlyID    = "price_u25_monthly"
	u25YearlyID     = "price_u25_yearly"
	u25PaidTeam     = int64(10)
	u25OtherTeam    = int64(11)
	u25UnpaidTeam   = int64(12)
	u25GraceTeam    = int64(13)
	u25PaidSubID    = "sub_u25_paid"
	u25OtherSubID   = "sub_u25_other"
	u25PaidCustomer = "cus_u25_paid"
)

// u25Fixture has four teams on a cloud instance: team 10 pays (owner Jane,
// admin Dana, member Alex), team 11 pays too (owner Casey, Dana is a member),
// team 12 has a lapsed subscription (owner Eli) and team 13 is cancelled but
// still inside its paid period (owner Fay). Team 0 is the root team.
type u25Fixture struct {
	client *laraveltest.Client
	stripe *u25Stripe
	root   *models.User
	jane   *models.User
	dana   *models.User
	alex   *models.User
	casey  *models.User
	eli    *models.User
	fay    *models.User
	pat    *models.User
	gus    *models.User
}

func u25Tables() []string {
	return append([]string{"subscriptions", "oauth_identities", "notification_throttles"}, u26Tables...)
}

func u25App(t *testing.T, env map[string]string) u25Fixture {
	t.Helper()

	environment := map[string]string{
		"APP_ENV":                         "testing",
		"APP_DEBUG":                       "true",
		"APP_URL":                         "http://localhost:8000",
		"APP_KEY":                         "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":                   "4",
		"CACHE_STORE":                     "memory",
		"DATABASE_URL":                    u25Database(t),
		"FEATURE_STORE":                   "memory",
		"INERTIA_SSR":                     "false",
		"MAIL_MAILER":                     "log",
		"OTEL_SDK_DISABLED":               "true",
		"QUEUE_CONNECTION":                "sync",
		"SEARCH_ENGINE":                   "database",
		"SELF_HOSTED":                     "false",
		"SESSION_DRIVER":                  "memory",
		"SMS_SENDER":                      "log",
		"SUBSCRIPTION_PROVIDER":           "stripe",
		"STRIPE_API_KEY":                  u25APIKey,
		"STRIPE_WEBHOOK_SECRET":           u25WebhookKey,
		"STRIPE_PRICE_ID_DYNAMIC_MONTHLY": u25MonthlyID,
		"STRIPE_PRICE_ID_DYNAMIC_YEARLY":  u25YearlyID,
		"WORKFLOW_STORE":                  "memory",
	}
	for key, value := range env {
		environment[key] = value
	}
	// The app shell reads isCloud() from the process environment.
	t.Setenv("SELF_HOSTED", environment["SELF_HOSTED"])

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(environment))
	ctx := client.Context()

	// Stripe is never reached for real: every call goes to the local server.
	fake := u25NewStripe(t)
	services.From(ctx).Billing.Client.BaseURL = fake.server.URL

	u25Seed(t, ctx)
	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u25Fixture{
		client: client, stripe: fake,
		root: load("root@example.com"), jane: load("jane@example.com"), dana: load("dana@example.com"),
		alex: load("alex@example.com"), casey: load("casey@example.com"), eli: load("eli@example.com"),
		fay: load("fay@example.com"), pat: load("pat@example.com"), gus: load("gus@example.com"),
	}
}

func u25Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-25 tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_u25")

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
	for _, table := range u25Tables() {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u25Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashed, err := bcrypt.GenerateFromPassword([]byte(u25Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}

	insert("instance_settings", db.Values{"id": 0})
	insert("teams", db.Values{"id": 0, "name": "Root Team", "personal_team": false, "created_at": now, "updated_at": now})
	for id, name := range map[int64]string{
		u25PaidTeam: "Team A", u25OtherTeam: "Team B", u25UnpaidTeam: "Team C", u25GraceTeam: "Team D",
	} {
		insert("teams", db.Values{"id": id, "name": name, "personal_team": false, "custom_server_limit": 3, "created_at": now, "updated_at": now})
	}

	users := []struct {
		id      int64
		name    string
		email   string
		team    int64
		verify  bool
		members map[int64]string
	}{
		{0, "Root User", "root@example.com", 0, true, map[int64]string{0: "owner"}},
		{1, "Jane Cooper", "jane@example.com", u25PaidTeam, true, map[int64]string{u25PaidTeam: "owner"}},
		{2, "Dana Admin", "dana@example.com", u25PaidTeam, true, map[int64]string{u25PaidTeam: "admin", u25OtherTeam: "member"}},
		{3, "Alex Member", "alex@example.com", u25PaidTeam, true, map[int64]string{u25PaidTeam: "member"}},
		{4, "Casey Other", "casey@example.com", u25OtherTeam, true, map[int64]string{u25OtherTeam: "owner"}},
		{5, "Eli Lapsed", "eli@example.com", u25UnpaidTeam, true, map[int64]string{u25UnpaidTeam: "owner"}},
		{6, "Fay Grace", "fay@example.com", u25GraceTeam, true, map[int64]string{u25GraceTeam: "owner"}},
		{7, "Pat Unverified", "pat@example.com", u25UnpaidTeam, false, map[int64]string{u25UnpaidTeam: "admin"}},
		{8, "Gus Member", "gus@example.com", u25UnpaidTeam, true, map[int64]string{u25UnpaidTeam: "member"}},
	}
	for _, user := range users {
		values := db.Values{
			"id": user.id, "name": user.name, "email": user.email, "password": string(hashed),
			"current_team_id": user.team, "created_at": now, "updated_at": now,
		}
		if user.verify {
			values["email_verified_at"] = now
		}
		insert("users", values)
		for team, role := range user.members {
			insert("team_user", db.Values{"team_id": team, "user_id": user.id, "role": role, "created_at": now, "updated_at": now})
		}
	}

	subscriptions := []db.Values{
		{
			"team_id": u25PaidTeam, "stripe_subscription_id": u25PaidSubID, "stripe_customer_id": u25PaidCustomer,
			"stripe_invoice_paid": true, "stripe_plan_id": u25MonthlyID,
		},
		{
			"team_id": u25OtherTeam, "stripe_subscription_id": u25OtherSubID, "stripe_customer_id": "cus_u25_other",
			"stripe_invoice_paid": true, "stripe_plan_id": u25MonthlyID,
		},
		{"team_id": u25UnpaidTeam, "stripe_customer_id": "cus_u25_lapsed", "stripe_invoice_paid": false},
		{
			"team_id": u25GraceTeam, "stripe_subscription_id": "sub_u25_grace", "stripe_customer_id": "cus_u25_grace",
			"stripe_invoice_paid": false, "stripe_cancel_at_period_end": true,
		},
	}
	for _, subscription := range subscriptions {
		subscription["created_at"] = now
		subscription["updated_at"] = now
		insert("subscriptions", subscription)
	}

	// Team 10 has three servers (its limit), team 11 has one.
	servers := map[int64]int64{10: u25PaidTeam, 11: u25PaidTeam, 12: u25PaidTeam, 20: u25OtherTeam}
	for id, team := range servers {
		insert("private_keys", db.Values{
			"id": id, "uuid": fmt.Sprintf("u25-key-%d", id), "name": fmt.Sprintf("key %d", id),
			"private_key": "not-a-real-key", "team_id": team, "created_at": now, "updated_at": now,
		})
		insert("servers", db.Values{
			"id": id, "uuid": fmt.Sprintf("u25-server-%d", id), "name": fmt.Sprintf("server-%d", id),
			"ip": fmt.Sprintf("10.0.0.%d", id), "team_id": team, "private_key_id": id,
		})
		insert("server_settings", db.Values{"id": id, "server_id": id, "is_reachable": true, "is_usable": true})
	}
}

// u25Stripe answers the Stripe calls of the billing code with canned JSON and
// records each one. A call without a canned answer gets Stripe's "no such
// object" error.
type u25Stripe struct {
	server *httptest.Server

	mu     sync.Mutex
	routes map[string]u25Answer
	calls  []u25Call
}

type u25Answer struct {
	status int
	body   string
}

type u25Call struct {
	Method string
	Path   string
	Body   url.Values

	IdempotencyKey string
}

func u25NewStripe(t *testing.T) *u25Stripe {
	t.Helper()

	fake := &u25Stripe{routes: map[string]u25Answer{}}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		values, _ := url.ParseQuery(string(payload))
		if r.Method == http.MethodGet {
			values = r.URL.Query()
		}

		fake.mu.Lock()
		fake.calls = append(fake.calls, u25Call{Method: r.Method, Path: r.URL.Path, Body: values, IdempotencyKey: r.Header.Get("Idempotency-Key")})
		answer, ok := fake.routes[r.Method+" "+r.URL.Path]
		fake.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such object"}}`)

			return
		}
		status := answer.status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer.body)
	}))
	t.Cleanup(fake.server.Close)

	return fake
}

func (s *u25Stripe) answer(method, path, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes[method+" "+path] = u25Answer{body: body}
}

func (s *u25Stripe) callsTo(method, path string) []u25Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []u25Call
	for _, call := range s.calls {
		if call.Method == method && call.Path == path {
			matched = append(matched, call)
		}
	}

	return matched
}

func (s *u25Stripe) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.calls)
}

// activeSubscription is the Stripe subscription of a team that pays for three
// servers and started five days ago.
func u25ActiveSubscription(id string, quantity int, metadataTeam int64) string {
	now := time.Now()

	return fmt.Sprintf(`{"id":%q,"status":"active","customer":"cus","cancel_at_period_end":false,
		"start_date":%d,"current_period_end":%d,"metadata":{"team_id":"%d"},
		"items":{"data":[{"id":"si_1","quantity":%d,"price":{"id":%q,"currency":"usd","lookup_key":"dynamic_monthly","recurring":{"interval":"month"}}}]}}`,
		id, now.Add(-5*24*time.Hour).Unix(), now.Add(25*24*time.Hour).Unix(), metadataTeam, quantity, u25MonthlyID)
}

// u25StripeForPaidTeam answers what the plan page and the billing actions of
// team 10 ask Stripe.
func (s *u25Stripe) forPaidTeam() {
	s.answer("GET", "/v1/subscriptions/"+u25PaidSubID, u25ActiveSubscription(u25PaidSubID, 3, u25PaidTeam))
	s.answer("GET", "/v1/invoices/upcoming", `{"amount_due":1500,"total":1500,"subtotal":1500,"tax":0,
		"lines":{"data":[{"amount":1200,"proration":false},{"amount":300,"proration":true}]},"total_tax_amounts":[]}`)
	s.answer("POST", "/v1/subscriptions/"+u25PaidSubID, `{"id":"`+u25PaidSubID+`","status":"active","latest_invoice":{"id":"in_new","status":"paid"}}`)
	s.answer("DELETE", "/v1/subscriptions/"+u25PaidSubID, `{"id":"`+u25PaidSubID+`","status":"canceled"}`)
	s.answer("GET", "/v1/invoices", `{"data":[{"id":"in_1","payment_intent":"pi_1"}],"has_more":false}`)
	s.answer("POST", "/v1/refunds", `{"id":"re_1","status":"succeeded"}`)
	s.answer("POST", "/v1/billing_portal/sessions", `{"id":"bps_1","url":"https://billing.stripe.test/session/abc"}`)
}

func u25Subscription(t *testing.T, ctx context.Context, teamID int64) models.Subscription {
	t.Helper()

	subscription, err := db.Table("subscriptions").WhereEq("team_id", teamID).First[models.Subscription](ctx)
	if err != nil {
		t.Fatalf("load the subscription of team %d: %v", teamID, err)
	}

	return subscription
}

func u25ServerLimit(t *testing.T, ctx context.Context, teamID int64) int32 {
	t.Helper()

	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil || team.CustomServerLimit == nil {
		t.Fatalf("load the server limit of team %d: %v", teamID, err)
	}

	return *team.CustomServerLimit
}

func u25AuditCount(t *testing.T, ctx context.Context, event string) int {
	t.Helper()

	count, err := db.Table("audit_events").WhereEq("event", event).Count(ctx)
	if err != nil {
		t.Fatalf("count %s events: %v", event, err)
	}

	return int(count)
}
