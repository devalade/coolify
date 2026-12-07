package stripe_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"app/internal/stripe"
)

func TestClientSendsFormAndIdempotencyKey(t *testing.T) {
	var request *http.Request
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request = r
		payload, _ := io.ReadAll(r.Body)
		body = string(payload)
		_, _ = io.WriteString(w, `{"id":"cus_1","email":"owner@example.com"}`)
	}))
	t.Cleanup(server.Close)

	client := stripe.NewClient("sk_test_x02")
	client.BaseURL = server.URL

	var customer stripe.Customer
	err := client.Post(context.Background(), "/v1/customers", url.Values{
		"email":             {"owner@example.com"},
		"metadata[team_id]": {"7"},
	}, "coolify-team-7-customer", &customer)
	if err != nil {
		t.Fatal(err)
	}

	if request.Method != http.MethodPost || request.URL.Path != "/v1/customers" {
		t.Errorf("sent %s %s, want POST /v1/customers", request.Method, request.URL.Path)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer sk_test_x02" {
		t.Errorf("Authorization = %q", got)
	}
	if got := request.Header.Get("Idempotency-Key"); got != "coolify-team-7-customer" {
		t.Errorf("Idempotency-Key = %q", got)
	}
	if want := "email=owner%40example.com&metadata%5Bteam_id%5D=7"; body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
	if customer.ID != "cus_1" || customer.Email != "owner@example.com" {
		t.Errorf("customer = %+v", customer)
	}
}

func TestClientReportsAResourceMissingError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such subscription"}}`)
	}))
	t.Cleanup(server.Close)

	client := stripe.NewClient("sk_test_x02")
	client.BaseURL = server.URL
	client.MaxNetworkRetries = 0

	err := client.Get(context.Background(), "/v1/subscriptions/sub_gone", nil, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !stripe.IsResourceMissing(err) {
		t.Errorf("IsResourceMissing(%v) = false", err)
	}
	if !stripe.IsAPIError(err) {
		t.Errorf("IsAPIError(%v) = false", err)
	}
}

func TestGetAllFollowsThePaginationCursor(t *testing.T) {
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("starting_after")
		cursors = append(cursors, after)
		if after == "" {
			_, _ = io.WriteString(w, `{"data":[{"id":"cus_1"}],"has_more":true}`)

			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"cus_2"}],"has_more":false}`)
	}))
	t.Cleanup(server.Close)

	client := stripe.NewClient("sk_test_x02")
	client.BaseURL = server.URL
	client.MaxNetworkRetries = 0

	customers, err := stripe.GetAll(context.Background(), client, "/v1/customers", url.Values{"limit": {"1"}}, func(c stripe.Customer) string { return c.ID })
	if err != nil {
		t.Fatal(err)
	}
	if len(customers) != 2 || customers[0].ID != "cus_1" || customers[1].ID != "cus_2" {
		t.Fatalf("customers = %+v", customers)
	}
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "cus_1" {
		t.Errorf("cursors = %v, want ['', cus_1]", cursors)
	}
}
