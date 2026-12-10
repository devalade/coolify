package stripe_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/stripe"
	"app/models"
	"app/services"
	"app/tests/dbname"
)

// x02Stripe replays the Stripe fixtures in testdata/x02 and records every
// request, so a test proves both the calls the billing code makes and the
// state it leaves behind.
type x02Stripe struct {
	t      *testing.T
	server *httptest.Server

	mu     sync.Mutex
	routes map[string]x02Route
	calls  []x02Call
}

type x02Route struct {
	status int
	body   string
}

type x02Call struct {
	Method         string
	Path           string
	Body           url.Values
	IdempotencyKey string
}

func x02NewStripe(t *testing.T) *x02Stripe {
	t.Helper()

	replay := &x02Stripe{t: t, routes: map[string]x02Route{}}
	replay.server = httptest.NewServer(http.HandlerFunc(replay.handle))
	t.Cleanup(replay.server.Close)

	return replay
}

func (s *x02Stripe) handle(w http.ResponseWriter, r *http.Request) {
	payload, _ := io.ReadAll(r.Body)
	values, _ := url.ParseQuery(string(payload))

	key := r.Method + " " + r.URL.Path
	s.mu.Lock()
	s.calls = append(s.calls, x02Call{
		Method:         r.Method,
		Path:           r.URL.Path,
		Body:           values,
		IdempotencyKey: r.Header.Get("Idempotency-Key"),
	})
	route, ok := s.routes[key]
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such object"}}`)

		return
	}

	status := route.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, route.body)
}

// fixture answers a request with a recorded Stripe response.
func (s *x02Stripe) fixture(method, path, file string) {
	s.t.Helper()

	body, err := os.ReadFile("testdata/x02/" + file)
	if err != nil {
		s.t.Fatalf("read the %s fixture: %v", file, err)
	}
	s.response(method, path, http.StatusOK, string(body))
}

func (s *x02Stripe) response(method, path string, status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes[method+" "+path] = x02Route{status: status, body: body}
}

func (s *x02Stripe) callsTo(method, path string) []x02Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matched []x02Call
	for _, call := range s.calls {
		if call.Method == method && call.Path == path {
			matched = append(matched, call)
		}
	}

	return matched
}

func (s *x02Stripe) onlyCall(t *testing.T, method, path string) x02Call {
	t.Helper()

	calls := s.callsTo(method, path)
	if len(calls) != 1 {
		t.Fatalf("expected one %s %s request, got %d", method, path, len(calls))
	}

	return calls[0]
}

func (s *x02Stripe) assertNoCall(t *testing.T, method, path string) {
	t.Helper()

	if calls := s.callsTo(method, path); len(calls) != 0 {
		t.Fatalf("expected no %s %s request, got %d", method, path, len(calls))
	}
}

// x02Billing returns a billing client pointed at the fixture server.
func x02Billing(replay *x02Stripe) *stripe.Billing {
	billing := stripe.NewBilling(stripe.Settings{
		Provider:       "stripe",
		APIKey:         "sk_test_x02",
		PriceIDMonthly: "price_monthly",
		PriceIDYearly:  "price_yearly",
		SelfHosted:     false,
	})
	billing.Client.BaseURL = replay.server.URL
	billing.Client.MaxNetworkRetries = 0

	return billing
}

// x02App starts the application on its own database, named after this task.
// It returns the app client and a context whose services point at the fixture
// server.
func x02App(t *testing.T, replay *x02Stripe) (*laraveltest.Client, context.Context) {
	t.Helper()

	dsn := x02PrepareDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":               "testing",
		"APP_DEBUG":             "true",
		"APP_URL":               "http://localhost:8000",
		"CACHE_STORE":           "memory",
		"DATABASE_URL":          dsn,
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
	ctx := client.Context()
	services.From(ctx).Billing = x02Billing(replay)

	return client, ctx
}

// x02PrepareDatabase creates coolify_x02 from the PHP schema, with the tables
// this task writes, and returns its URL.
func x02PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the Stripe billing tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_x02")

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
	for _, table := range x02Tables {
		if _, err := db.Exec(ctx, "drop table if exists public."+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := x02CreateTableSQL(string(dump), table)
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

	return targetURL.String()
}

var x02Tables = []string{"subscriptions", "team_user", "server_settings", "servers", "teams", "users", "notification_throttles"}

func x02CreateTableSQL(dump, table string) (string, error) {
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

func x02Team(t *testing.T, ctx context.Context, name string) models.Team {
	t.Helper()

	team, err := db.Table("teams").InsertReturning[models.Team](ctx, db.Values{"name": name})
	if err != nil {
		t.Fatalf("insert team: %v", err)
	}

	return team
}

func x02User(t *testing.T, ctx context.Context, email string) models.User {
	t.Helper()

	user, err := db.Table("users").InsertReturning[models.User](ctx, db.Values{"name": "Owner", "email": email})
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	return user
}

func x02Member(t *testing.T, ctx context.Context, teamID, userID int64, role string) {
	t.Helper()

	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": teamID,
		"user_id": userID,
		"role":    role,
	}); err != nil {
		t.Fatalf("insert membership: %v", err)
	}
}

type x02SubscriptionRow struct {
	TeamID      int64
	Customer    string
	StripeSub   string
	InvoicePaid bool
}

func x02Subscription(t *testing.T, ctx context.Context, row x02SubscriptionRow) models.Subscription {
	t.Helper()

	values := db.Values{
		"team_id":             row.TeamID,
		"stripe_invoice_paid": row.InvoicePaid,
	}
	if row.Customer != "" {
		values["stripe_customer_id"] = row.Customer
	}
	if row.StripeSub != "" {
		values["stripe_subscription_id"] = row.StripeSub
	}
	subscription, err := db.Table("subscriptions").InsertReturning[models.Subscription](ctx, values)
	if err != nil {
		t.Fatalf("insert subscription: %v", err)
	}

	return subscription
}

func x02Reload(t *testing.T, ctx context.Context, id int64) models.Subscription {
	t.Helper()

	subscription, err := model.Find[models.Subscription](ctx, id)
	if err != nil {
		t.Fatalf("reload subscription %d: %v", id, err)
	}

	return subscription
}

func x02JSON(t *testing.T, value any) string {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode JSON: %v", err)
	}

	return string(encoded)
}

// x02DaysAgo is the Unix time of a moment the given number of days ago.
func x02DaysAgo(days int) int64 {
	return time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
}

func x02Int(value int64) string {
	return strconv.FormatInt(value, 10)
}

// billingLimit reads a team's custom server limit, with 0 for NULL.
func billingLimit(ctx context.Context, teamID int64) (int32, error) {
	limit, err := db.Table("teams").WhereEq("id", teamID).Value[*int32](ctx, "custom_server_limit")
	if err != nil {
		if db.IsNotFound(err) {
			return 0, nil
		}

		return 0, err
	}
	if limit == nil {
		return 0, nil
	}

	return *limit, nil
}

// billingPaid reports whether the team's subscription row is marked paid.
func billingPaid(ctx context.Context, teamID int64) (bool, error) {
	subscription, err := stripe.TeamSubscription(ctx, teamID)
	if err != nil || subscription == nil {
		return false, err
	}

	return subscription.StripeInvoicePaid, nil
}

func x02Server(t *testing.T, ctx context.Context, teamID int64, ip string) models.Server {
	t.Helper()

	server, err := db.Table("servers").InsertReturning[models.Server](ctx, db.Values{
		"uuid":           "x02-" + ip,
		"name":           "Server " + ip,
		"ip":             ip,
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
