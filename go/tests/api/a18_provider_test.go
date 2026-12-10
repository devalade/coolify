package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/handlers/cloudproviders"
	"app/internal/cloud"
	"app/models"
	"app/tests/api"
)

// a18FixtureTransport sends every provider request to the fixture server, so
// the create and catalog flows run without a live provider.
type a18FixtureTransport struct {
	target *url.URL
	inner  http.RoundTripper
}

func (t a18FixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host

	return t.inner.RoundTrip(clone)
}

// a18ProviderFixture answers the provider endpoints the create flows reach.
func a18ProviderFixture() http.Handler {
	mux := http.NewServeMux()
	jsonAnswer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}
	}

	mux.HandleFunc("GET /v1/ssh_keys", jsonAnswer(`{"ssh_keys":[]}`))
	mux.HandleFunc("POST /v1/ssh_keys", jsonAnswer(`{"ssh_key":{"id":77}}`))
	mux.HandleFunc("POST /v1/servers", jsonAnswer(`{"server":{"id":4321,"status":"running","public_net":{"ipv4":{"ip":"203.0.113.10"}}}}`))
	mux.HandleFunc("GET /v1/locations", jsonAnswer(`{"locations":[{"id":1,"name":"nbg1","city":"Nuremberg"}]}`))

	mux.HandleFunc("GET /v2/account/keys", jsonAnswer(`{"ssh_keys":[]}`))
	mux.HandleFunc("POST /v2/account/keys", jsonAnswer(`{"ssh_key":{"id":88,"fingerprint":"fixture"}}`))
	mux.HandleFunc("POST /v2/droplets", jsonAnswer(`{"droplet":{"id":1234,"status":"new","networks":{"v4":[{"type":"public","ip_address":"203.0.113.20"}]}}}`))

	mux.HandleFunc("GET /v2/ssh-keys", jsonAnswer(`{"ssh_keys":[]}`))
	mux.HandleFunc("POST /v2/ssh-keys", jsonAnswer(`{"ssh_key":{"id":"vkey-1"}}`))
	mux.HandleFunc("POST /v2/instances", jsonAnswer(`{"instance":{"id":"vinst-1","status":"active","main_ip":"203.0.113.30"}}`))

	mux.HandleFunc("GET /api/vps/v1/virtual-machines", jsonAnswer(`[]`))
	mux.HandleFunc("POST /api/vps/v1/virtual-machines", jsonAnswer(`{"virtual_machine":{"id":555,"state":"running","ipv4":[{"address":"203.0.113.40"}]}}`))

	return mux
}

// TestA18ProviderFlowsReplayOnFixtures proves that the provider catalog and
// create flows send the calls of the PHP controllers and write the server row
// they answer with. The API replay cases stop before the provider call, so this
// test covers that half.
func TestA18ProviderFlowsReplayOnFixtures(t *testing.T) {
	t.Setenv("API_FIXTURE_DATABASE", api.A00DatabaseName("a18")+"_handler")
	databaseURL := api.A00Seed(t, "a18")

	server := httptest.NewServer(a18ProviderFixture())
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse the fixture server URL: %v", err)
	}
	cloudproviders.A18UseProviderClient(&cloud.Client{
		HTTP:  &http.Client{Transport: a18FixtureTransport{target: target, inner: http.DefaultTransport}},
		Now:   time.Now,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	defer cloudproviders.A18UseProviderClient(nil)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))
	ctx := client.Context()

	hetznerToken := struct{ UUID string }{"a18-hetzner-alpha"}
	client.WithToken("9|a18-deploy-secret-000000000000000000000").
		PostJSON("/api/v1/servers/hetzner", map[string]any{
			"cloud_provider_token_uuid": hetznerToken.UUID,
			"location":                  "nbg1",
			"server_type":               "cx22",
			"image":                     15512617,
			"private_key_uuid":          "a18-key-alpha",
			"enable_backups":            true,
		}).
		AssertCreated().
		AssertJSONPath("hetzner_server_id", 4321).
		AssertJSONPath("ip", "203.0.113.10")

	created, err := model.Query[models.Server]().WhereEq("hetzner_server_id", int64(4321)).First(ctx)
	if err != nil {
		t.Fatalf("load the created Hetzner server: %v", err)
	}
	if created.IP != "203.0.113.10" || created.TeamID != 10 || created.Name == "" {
		t.Fatalf("the Hetzner server row is %+v", created)
	}
	if created.ProxyType() != models.ProxyTraefik {
		t.Fatalf("the proxy of the Hetzner server is %q, want TRAEFIK", created.ProxyType())
	}

	client.WithToken("9|a18-deploy-secret-000000000000000000000").
		PostJSON("/api/v1/servers/digitalocean", map[string]any{
			"cloud_provider_token_uuid": "a18-do-alpha",
			"region":                    "ams3",
			"size":                      "s-1vcpu-1gb",
			"image":                     "ubuntu-24-04-x64",
			"private_key_uuid":          "a18-key-alpha",
		}).
		AssertCreated().
		AssertJSONPath("digitalocean_droplet_id", 1234).
		AssertJSONPath("ip", "203.0.113.20")

	client.WithToken("9|a18-deploy-secret-000000000000000000000").
		PostJSON("/api/v1/servers/vultr", map[string]any{
			"cloud_provider_token_uuid": "a18-vultr-alpha",
			"region":                    "ams",
			"plan":                      "vc2-1c-1gb",
			"os_id":                     1743,
			"private_key_uuid":          "a18-key-alpha",
		}).
		AssertCreated().
		AssertJSONPath("vultr_instance_id", "vinst-1").
		AssertJSONPath("ip", "203.0.113.30")

	client.WithToken("9|a18-deploy-secret-000000000000000000000").
		PostJSON("/api/v1/servers/hostinger", map[string]any{
			"cloud_provider_token_uuid": "a18-hostinger-alpha",
			"item_id":                   "hostinger-vps-kvm2",
			"data_center_id":            19,
			"template_id":               1140,
			"private_key_uuid":          "a18-key-alpha",
		}).
		AssertCreated().
		AssertJSONPath("hostinger_virtual_machine_id", 555).
		AssertJSONPath("provisioning", false)

	response := client.WithToken("1|a18-read-secret-000000000000000000000000").
		Get("/api/v1/hetzner/locations?cloud_provider_token_uuid=" + hetznerToken.UUID).
		AssertOK()

	var locations []map[string]any
	if err := json.Unmarshal([]byte(response.Body), &locations); err != nil {
		t.Fatalf("decode the locations answer: %v", err)
	}
	if len(locations) != 1 || locations[0]["name"] != "nbg1" {
		t.Fatalf("the locations answer is %s", response.Body)
	}
}
