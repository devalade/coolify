package secretmanagers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/crypt"

	"app/internal/secretmanagers"
	"app/models"
)

type x03Exchange struct {
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body"`
	Status          int               `json:"status"`
	ResponseHeaders map[string]string `json:"response_headers"`
	ResponseBody    string            `json:"response_body"`
}

type x03Scenario struct {
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Exchanges   []x03Exchange   `json:"exchanges"`
	Want        json.RawMessage `json:"want"`
	Error       *string         `json:"error"`
	Project     string          `json:"project"`
	Config      string          `json:"config"`
	ProjectID   string          `json:"project_id"`
	Environment string          `json:"environment"`
	SecretPath  string          `json:"secret_path"`
	Mount       string          `json:"mount"`
	Path        string          `json:"path"`
	Namespace   string          `json:"namespace"`
}

type x03Fixture struct {
	Scenarios []x03Scenario `json:"scenarios"`
	Rules     []struct {
		Name     string              `json:"name"`
		Provider string              `json:"provider"`
		Token    string              `json:"token"`
		Rules    map[string][]string `json:"rules"`
	} `json:"settings_rules"`
	Summaries []struct {
		Provider string         `json:"provider"`
		Settings map[string]any `json:"settings"`
		Want     string         `json:"want"`
	} `json:"source_summary"`
}

type x03Replay struct {
	t         *testing.T
	exchanges []x03Exchange
	index     int
}

func (r *x03Replay) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Helper()

	if r.index >= len(r.exchanges) {
		r.t.Fatalf("request %d is not recorded: %s %s", r.index+1, request.Method, request.URL)
	}

	exchange := r.exchanges[r.index]
	r.index++

	if request.Method != exchange.Method {
		r.t.Fatalf("request %d method = %s, PHP sent %s", r.index, request.Method, exchange.Method)
	}
	if !x03SameURL(exchange.URL, request.URL.String()) {
		r.t.Fatalf("request %d url = %s, PHP sent %s", r.index, request.URL, exchange.URL)
	}
	x03AssertHeaders(r.t, exchange.Headers, request.Header)

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			r.t.Fatalf("read request %d body: %v", r.index, err)
		}
		body = string(payload)
	}
	x03AssertBody(r.t, exchange.Body, body)

	headers := http.Header{}
	for name, value := range exchange.ResponseHeaders {
		headers.Set(name, value)
	}

	return &http.Response{
		StatusCode: exchange.Status,
		Header:     headers,
		Body:       io.NopCloser(strings.NewReader(exchange.ResponseBody)),
		Request:    request,
	}, nil
}

func (r *x03Replay) assertDone() {
	r.t.Helper()

	if r.index != len(r.exchanges) {
		r.t.Fatalf("port sent %d requests, PHP sent %d", r.index, len(r.exchanges))
	}
}

func x03Client(t *testing.T, exchanges []x03Exchange) (*http.Client, *x03Replay) {
	t.Helper()

	replay := &x03Replay{t: t, exchanges: exchanges}

	return &http.Client{Transport: replay}, replay
}

func x03SameURL(want, got string) bool {
	wantURL, wantErr := url.Parse(want)
	gotURL, gotErr := url.Parse(got)
	if wantErr != nil || gotErr != nil {
		return want == got
	}

	if wantURL.Scheme != gotURL.Scheme || wantURL.Host != gotURL.Host {
		return false
	}
	if strings.TrimSuffix(wantURL.Path, "/") != strings.TrimSuffix(gotURL.Path, "/") {
		return false
	}

	return reflect.DeepEqual(wantURL.Query(), gotURL.Query())
}

func x03AssertHeaders(t *testing.T, want map[string]string, got http.Header) {
	t.Helper()

	gotHeaders := map[string]string{}
	for name, values := range got {
		lower := strings.ToLower(name)
		if x03DroppedHeader(lower) {
			continue
		}
		gotHeaders[lower] = strings.Join(values, ", ")
	}

	if len(want) == 0 && len(gotHeaders) == 0 {
		return
	}
	if !reflect.DeepEqual(want, gotHeaders) {
		t.Fatalf("request headers = %v, PHP sent %v", gotHeaders, want)
	}
}

func x03DroppedHeader(name string) bool {
	switch name {
	case "user-agent", "host", "content-length", "accept-encoding", "connection", "te":
		return true
	default:
		return false
	}
}

func x03AssertBody(t *testing.T, want, got string) {
	t.Helper()

	if want == got {
		return
	}

	if json.Valid([]byte(want)) && json.Valid([]byte(got)) {
		var wantValue, gotValue any
		if json.Unmarshal([]byte(want), &wantValue) == nil && json.Unmarshal([]byte(got), &gotValue) == nil {
			if reflect.DeepEqual(wantValue, gotValue) {
				return
			}
		}
	}

	t.Fatalf("request body = %q, PHP sent %q", got, want)
}

func x03Load(t *testing.T) x03Fixture {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", "x03", "scenarios.json"))
	if err != nil {
		t.Fatalf("read the fixtures: %v", err)
	}

	var fixture x03Fixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode the fixtures: %v", err)
	}

	return fixture
}

func TestX03ProviderFixtures(t *testing.T) {
	for _, scenario := range x03Load(t).Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			client, replay := x03Client(t, scenario.Exchanges)
			ctx := context.Background()

			got, err := x03Run(t, ctx, client, scenario)
			if scenario.Error == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				x03AssertJSON(t, got, scenario.Want)
			} else {
				if err == nil {
					t.Fatalf("error = nil, PHP failed with %q", *scenario.Error)
				}
				if err.Error() != *scenario.Error {
					t.Fatalf("error = %q, PHP failed with %q", err.Error(), *scenario.Error)
				}
			}
			replay.assertDone()
		})
	}
}

func x03Run(t *testing.T, ctx context.Context, client *http.Client, scenario x03Scenario) (any, error) {
	t.Helper()

	switch scenario.Kind {
	case "doppler_validate":
		service := &secretmanagers.Doppler{Token: x03Bearer(scenario), HTTP: client}

		return service.Validate(ctx), nil
	case "doppler_fetch":
		service := &secretmanagers.Doppler{Token: x03Bearer(scenario), HTTP: client}

		return service.FetchSecrets(ctx, scenario.Project, scenario.Config)
	case "infisical_validate":
		service := x03Infisical(scenario, client)

		return service.Validate(ctx), nil
	case "infisical_fetch":
		service := x03Infisical(scenario, client)

		return service.FetchSecrets(ctx, scenario.ProjectID, scenario.Environment, scenario.SecretPath)
	case "vault_validate":
		service := x03Vault(scenario, client)

		return service.Validate(ctx), nil
	case "vault_fetch":
		service := x03Vault(scenario, client)

		return service.FetchSecrets(ctx, scenario.Mount, scenario.Path)
	default:
		t.Fatalf("no runner for scenario %s", scenario.Name)

		return nil, nil
	}
}

func x03Bearer(scenario x03Scenario) string {
	if len(scenario.Exchanges) == 0 {
		return ""
	}

	return strings.TrimPrefix(scenario.Exchanges[0].Headers["authorization"], "Bearer ")
}

func x03Infisical(scenario x03Scenario, client *http.Client) *secretmanagers.Infisical {
	login := scenario.Exchanges[0]
	var credentials struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	}
	_ = json.Unmarshal([]byte(login.Body), &credentials)

	return &secretmanagers.Infisical{
		BaseURL:      x03Origin(login.URL),
		ClientID:     credentials.ClientID,
		ClientSecret: credentials.ClientSecret,
		HTTP:         client,
	}
}

func x03Vault(scenario x03Scenario, client *http.Client) *secretmanagers.Vault {
	first := scenario.Exchanges[0]
	namespace := first.Headers["x-vault-namespace"]

	service := &secretmanagers.Vault{
		BaseURL: x03Origin(first.URL),
		Token:   first.Headers["x-vault-token"],
		HTTP:    client,
	}
	if namespace != "" {
		service.Namespace = &namespace
	}

	return service
}

func x03Origin(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	return parsed.Scheme + "://" + parsed.Host
}

func x03AssertJSON(t *testing.T, got any, want json.RawMessage) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode the result: %v", err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(encoded, &gotValue); err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("decode the fixture value %s: %v", want, err)
	}

	if !reflect.DeepEqual(gotValue, wantValue) {
		// PHP has one array type, so an empty result is [] while Go returns an
		// empty map.
		if x03EmptyContainer(gotValue) && x03EmptyContainer(wantValue) {
			return
		}
		t.Fatalf("result = %s, PHP gave %s", encoded, want)
	}
}

func x03EmptyContainer(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	default:
		return false
	}
}

func TestX03SettingsRulesFixtures(t *testing.T) {
	for _, want := range x03Load(t).Rules {
		t.Run(want.Name, func(t *testing.T) {
			token := models.IntegrationToken{
				Provider: want.Provider,
				Token:    crypt.Encrypted[string]{Value: want.Token},
			}

			got := secretmanagers.SettingsRules(want.Provider, token.DopplerTokenType())
			if !x03SameRules(want.Rules, got) {
				t.Fatalf("rules = %v, PHP gave %v", got, want.Rules)
			}
		})
	}
}

func x03SameRules(want, got map[string][]string) bool {
	if len(want) == 0 && len(got) == 0 {
		return true
	}

	return reflect.DeepEqual(want, got)
}

func TestX03SourceSummaryFixtures(t *testing.T) {
	for _, want := range x03Load(t).Summaries {
		t.Run(want.Provider, func(t *testing.T) {
			if got := models.SecretManagerSourceSummary(want.Provider, want.Settings); got != want.Want {
				t.Fatalf("summary = %q, PHP gave %q", got, want.Want)
			}
		})
	}
}
