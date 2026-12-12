package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/handlers/servers"
	"app/internal/cloud"
	"app/jobs"
	"app/models"
)

// These tests are the U-13b gate for the Go side: the Hetzner and DigitalOcean
// provisioning pages of the new server flow. The provider answers from a
// fixture server, never from the real API.

const (
	u13bGoodToken = "u13b-good-secret"
	u13bBadToken  = "u13b-bad-secret"
)

// u13bProviderFixture answers the provider endpoints the two pages reach and
// records what they sent.
type u13bProviderFixture struct {
	mu       sync.Mutex
	requests []string
	bodies   map[string]string
	// existingKeys is the list of SSH keys the Hetzner and DigitalOcean accounts report.
	existingKeys string
	// hetznerCreate and doCreate override the answer of the create call.
	hetznerCreate func(w http.ResponseWriter)
	doDropletGets int
}

func (f *u13bProviderFixture) recorded(method, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, request := range f.requests {
		if request == method+" "+path {
			return true
		}
	}

	return false
}

func (f *u13bProviderFixture) body(method, path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var decoded map[string]any
	_ = json.Unmarshal([]byte(f.bodies[method+" "+path]), &decoded)

	return decoded
}

func (f *u13bProviderFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	payload, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.bodies[r.Method+" "+r.URL.Path] = string(payload)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") == "Bearer "+u13bBadToken {
		w.WriteHeader(http.StatusUnauthorized)
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unable to authenticate"}}`))
		} else {
			_, _ = w.Write([]byte(`{"id":"unauthorized","message":"Unable to authenticate you"}`))
		}

		return
	}

	answer := func(body string) { _, _ = w.Write([]byte(body)) }
	page := `"meta":{"pagination":{"next_page":null}}`
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/locations":
		answer(`{"locations":[` +
			`{"id":1,"name":"fsn1","city":"Falkenstein","country":"DE","network_zone":"eu-central"},` +
			`{"id":2,"name":"ash","city":"Ashburn, VA","country":"US","network_zone":"us-east"}],` + page + `}`)
	case "GET /v1/server_types":
		answer(`{"server_types":[` +
			`{"id":1,"name":"cx22","description":"CX22","cores":2,"memory":4,"disk":40,"architecture":"x86","deprecated":false,` +
			`"prices":[{"price_monthly":{"gross":"4.5100"}}],"locations":[{"name":"fsn1","available":true},{"name":"ash","available":false}]},` +
			`{"id":2,"name":"cax11","description":"CAX11","cores":2,"memory":4,"disk":40,"architecture":"arm","deprecated":false,` +
			`"prices":[{"price_monthly":{"gross":"3.7900"}}],"locations":[{"name":"fsn1","available":true}]}],` + page + `}`)
	case "GET /v1/images":
		answer(`{"images":[` +
			`{"id":103,"name":"ubuntu-24.04","description":"Ubuntu 24.04","type":"system","architecture":"x86","deprecated":false},` +
			`{"id":104,"name":"ubuntu-24.04","description":"Ubuntu 24.04","type":"system","architecture":"arm","deprecated":false},` +
			`{"id":105,"name":"debian-9","description":"Debian 9","type":"system","architecture":"x86","deprecated":true},` +
			`{"id":106,"name":"snapshot","description":"My snapshot","type":"snapshot","architecture":"x86"}],` + page + `}`)
	case "GET /v1/ssh_keys":
		answer(`{"ssh_keys":` + f.existingKeys + `,` + page + `}`)
	case "POST /v1/ssh_keys":
		answer(`{"ssh_key":{"id":77}}`)
	case "GET /v1/firewalls":
		answer(`{"firewalls":[{"id":31,"name":"web"},{"id":30,"name":"admin only"}],` + page + `}`)
	case "GET /v1/networks":
		answer(`{"networks":[` +
			`{"id":41,"name":"private-eu","ip_range":"10.0.0.0/16","subnets":[{"type":"cloud","network_zone":"eu-central"}]},` +
			`{"id":42,"name":"vswitch-only","ip_range":"10.1.0.0/16","subnets":[{"type":"vswitch","network_zone":"eu-central"}]}],` + page + `}`)
	case "POST /v1/servers":
		if f.hetznerCreate != nil {
			f.hetznerCreate(w)

			return
		}
		answer(`{"server":{"id":4321,"status":"initializing","public_net":{"ipv4":{"ip":"203.0.113.10"},"ipv6":{"ip":"2a01:4f8:c016:bd23::/64"}}}}`)
	case "DELETE /v1/servers/4321":
		answer(`{}`)
	case "POST /v1/servers/4321/actions/enable_backup":
		answer(`{"action":{"id":1}}`)

	case "GET /v2/regions":
		answer(`{"regions":[{"slug":"ams3","name":"Amsterdam 3","available":true},{"slug":"nyc1","name":"New York 1","available":true}],"links":{}}`)
	case "GET /v2/sizes":
		answer(`{"sizes":[` +
			`{"slug":"s-1vcpu-1gb","memory":1024,"vcpus":1,"disk":25,"price_monthly":6,"available":true,"regions":["ams3","nyc1"]},` +
			`{"slug":"s-4vcpu-8gb","memory":8192,"vcpus":4,"disk":160,"price_monthly":48,"available":true,"regions":["nyc1"]}],"links":{}}`)
	case "GET /v2/images":
		answer(`{"images":[` +
			`{"id":9001,"slug":"ubuntu-24-04-x64","name":"24.04 (LTS) x64","distribution":"Ubuntu","public":true,"regions":["ams3","nyc1"]},` +
			`{"id":9002,"slug":"debian-12-x64","name":"12 x64","distribution":"Debian","public":true,"regions":["nyc1"]}],"links":{}}`)
	case "GET /v2/account/keys":
		answer(`{"ssh_keys":` + f.existingKeys + `,"links":{}}`)
	case "POST /v2/account/keys":
		answer(`{"ssh_key":{"id":88,"fingerprint":"uploaded"}}`)
	case "POST /v2/droplets":
		answer(`{"droplet":{"id":1234,"status":"new","networks":{"v4":[],"v6":[]}}}`)
	case "GET /v2/droplets/1234":
		f.mu.Lock()
		f.doDropletGets++
		f.mu.Unlock()
		answer(`{"droplet":{"id":1234,"status":"active","networks":{"v4":[{"type":"private","ip_address":"10.0.0.5"},{"type":"public","ip_address":"203.0.113.20"}],"v6":[]}}}`)
	case "DELETE /v2/droplets/1234":
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		answer(`{"error":{"code":"not_found","message":"no fixture for ` + r.Method + " " + r.URL.Path + `"},"id":"not_found","message":"no fixture"}`)
	}
}

// fixtureTransport sends every provider request to the fixture server.
type u13bTransport struct {
	target *url.URL
}

func (t u13bTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

type u13bFixture struct {
	u13Fixture
	provider *u13bProviderFixture
	queue    *queuetest.Fake
	hetzner  models.CloudProviderToken
	bad      models.CloudProviderToken
	digital  models.CloudProviderToken
	foreign  models.CloudProviderToken
	script   models.CloudInitScript
}

func u13bSetup(t *testing.T) u13bFixture {
	t.Helper()

	base := u13Setup(t)
	provider := &u13bProviderFixture{bodies: map[string]string{}, existingKeys: `[]`}
	upstream := httptest.NewServer(provider)
	t.Cleanup(upstream.Close)
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse the fixture URL: %v", err)
	}
	servers.U13bUseProviderClient(&cloud.Client{
		HTTP:  &http.Client{Transport: u13bTransport{target: target}},
		Now:   time.Now,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	t.Cleanup(func() { servers.U13bUseProviderClient(nil) })

	ctx := base.client.Context()
	seed := func(teamID int64, providerName, name, secret, description string) models.CloudProviderToken {
		token := models.CloudProviderToken{
			TeamID:   teamID,
			Provider: providerName,
			Name:     &name,
			Token:    crypt.Encrypted[string]{Value: secret},
		}
		if description != "" {
			token.Description = &description
		}
		if err := model.Create(ctx, &token); err != nil {
			t.Fatalf("seed token %q: %v", name, err)
		}

		return token
	}
	script := models.CloudInitScript{TeamID: 0, Name: "Harden SSH", Script: crypt.Encrypted[string]{Value: "#cloud-config\npackages:\n  - fail2ban\n"}}
	if err := model.Create(ctx, &script); err != nil {
		t.Fatalf("seed the cloud-init script: %v", err)
	}

	return u13bFixture{
		u13Fixture: base,
		provider:   provider,
		queue:      queuetest.New(base.client),
		hetzner:    seed(0, "hetzner", "Hetzner production", u13bGoodToken, "Used for the EU cluster"),
		bad:        seed(0, "hetzner", "Hetzner revoked token with a very long name that must not break the card layout", u13bBadToken, ""),
		digital:    seed(0, "digitalocean", "DigitalOcean main", u13bGoodToken, ""),
		foreign:    seed(1, "hetzner", "Other team token", u13bGoodToken, ""),
		script:     script,
	}
}

func u13bHetznerForm(fixture u13bFixture, overrides map[string]any) map[string]any {
	form := map[string]any{
		"server_name":    "Prod-App-1",
		"location":       "fsn1",
		"server_type":    "cx22",
		"image":          103,
		"private_key_id": fixture.key.ID,
		"enable_ipv4":    true,
		"enable_ipv6":    true,
		"scan_images":    "off",
	}
	for key, value := range overrides {
		form[key] = value
	}

	return form
}

func u13bDigitalOceanForm(fixture u13bFixture, overrides map[string]any) map[string]any {
	form := map[string]any{
		"server_name":    "do-app-1",
		"region":         "ams3",
		"size":           "s-1vcpu-1gb",
		"image":          "ubuntu-24-04-x64",
		"private_key_id": fixture.key.ID,
		"enable_ipv6":    true,
		"monitoring":     true,
		"scan_images":    "off",
	}
	for key, value := range overrides {
		form[key] = value
	}

	return form
}

func TestTheChooserListsTheCloudProvidersForAnAdmin(t *testing.T) {
	fixture := u13bSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new").
		AssertOK().
		AssertInertia("Server/Create").
		AssertProp("providers.0.type", "hetzner").
		AssertProp("providers.1.type", "vultr").
		AssertProp("providers.2.type", "digital-ocean").
		AssertProp("providers.3.type", "hostinger")
	fixture.client.ActingAs(fixture.member).Get("/servers/new").AssertForbidden()
}

func TestTheTokenPickerListsOnlyTheTokensOfThisProviderAndTeam(t *testing.T) {
	fixture := u13bSetup(t)

	page := fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner").
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("provider.label", "Hetzner").
		AssertProp("tokens.0.name", "Hetzner production").
		AssertProp("tokens.0.description", "Used for the EU cluster").
		AssertProp("tokens.1.description", "Use this token to provision the server.").
		AssertPropMissing("tokens.2").
		AssertProp("token", nil).
		AssertPropMissing("catalog")
	page.AssertPropMissing("tokens.0.token")

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/digital-ocean").
		AssertOK().
		AssertProp("tokens.0.name", "DigitalOcean main").
		AssertPropMissing("tokens.1")

	fixture.client.ActingAs(fixture.member).Get("/servers/new/hetzner").AssertForbidden()
}

func TestAnotherTeamsTokenOpensThePickerAndNeverTheForm(t *testing.T) {
	fixture := u13bSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner/"+fixture.foreign.UUID).
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("token", nil).
		AssertPropMissing("catalog")
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner/"+fixture.digital.UUID).
		AssertOK().
		AssertProp("token", nil)
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/manual/" + fixture.hetzner.UUID).AssertNotFound()
}

func TestTheHetznerCatalogLoadsAfterThePageRenders(t *testing.T) {
	fixture := u13bSetup(t)

	page := fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner/"+fixture.hetzner.UUID).
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("token.uuid", fixture.hetzner.UUID).
		AssertProp("privateKeys.0.name", "u13-alpha-key").
		AssertProp("selectedKeyId", fixture.key.ID).
		AssertProp("scripts.0.name", "Harden SSH").
		AssertDeferred("catalog").
		AssertPropMissing("catalog")

	page.LoadDeferredProps().
		AssertProp("catalog.error", "").
		AssertProp("catalog.locations.0.label", "Falkenstein · DE").
		AssertProp("catalog.locations.1.networkZone", "us-east").
		AssertProp("catalog.serverTypes.0.name", "cx22").
		AssertProp("catalog.serverTypes.0.label", "CX22 · 2 vCPU · 4 GB RAM · 40 GB · €4.51/mo").
		AssertProp("catalog.serverTypes.0.price", "€4.51").
		AssertProp("catalog.serverTypes.0.backupPrice", "€0.90").
		AssertProp("catalog.serverTypes.0.locations.1.available", false).
		AssertProp("catalog.images.0.id", 103).
		AssertProp("catalog.images.0.label", "Ubuntu 24.04 · x86").
		AssertPropMissing("catalog.images.2").
		AssertProp("catalog.firewalls.0.label", "admin only").
		AssertProp("catalog.networks.0.name", "private-eu").
		AssertPropMissing("catalog.networks.1")
}

func TestABadHetznerTokenShowsTheProviderError(t *testing.T) {
	fixture := u13bSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hetzner/"+fixture.bad.UUID).
		AssertOK().
		AssertDeferred("catalog").
		LoadDeferredProps().
		AssertProp("catalog.error", "Hetzner API error: unable to authenticate").
		AssertProp("catalog.locations", []any{})
}

func TestTheDigitalOceanCatalogLoadsAfterThePageRenders(t *testing.T) {
	fixture := u13bSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/digital-ocean/"+fixture.digital.UUID).
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertDeferred("catalog").
		LoadDeferredProps().
		AssertProp("catalog.error", "").
		AssertProp("catalog.regions.0.label", "Amsterdam 3").
		AssertProp("catalog.sizes.0.label", "s-1vcpu-1gb · 1024 MB RAM · 1 vCPU · 25 GB · $6.00/mo").
		AssertProp("catalog.sizes.1.regions", []string{"nyc1"}).
		AssertProp("catalog.images.0.value", "debian-12-x64").
		AssertProp("catalog.images.1.label", "Ubuntu 24.04 (LTS) x64")
}

func TestTheOwnerOrdersAHetznerServer(t *testing.T) {
	fixture := u13bSetup(t)
	ctx := fixture.client.Context()
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, map[string]any{
		"hetzner_ssh_key_ids":    []int{5, 77},
		"hetzner_firewall_ids":   []int{30},
		"hetzner_network_ids":    []int{41},
		"enable_backups":         true,
		"cloud_init_script":      "#cloud-config\npackages:\n  - htop\n",
		"cloud_init_script_id":   fixture.script.ID,
		"save_cloud_init_script": true,
		"cloud_init_script_name": "Install htop",
		"scan_images":            "on",
	}))

	created, err := model.Query[models.Server]().WhereEq("hetzner_server_id", int64(4321)).First(ctx)
	if err != nil {
		t.Fatalf("load the server the form tracked: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if created.Name != "Prod-App-1" || created.IP != "203.0.113.10" || created.User != "root" || created.Port != 22 {
		t.Fatalf("created server = %+v, want the Hetzner address and the form name", created)
	}
	if created.TeamID != 0 || created.PrivateKeyID != fixture.key.ID || created.CloudProviderTokenID == nil || *created.CloudProviderTokenID != fixture.hetzner.ID {
		t.Fatalf("created server = %+v, want the key and token of the form", created)
	}
	if created.HetznerServerStatus == nil || *created.HetznerServerStatus != "initializing" || created.ProxyType() != models.ProxyTraefik {
		t.Fatalf("created server = %+v, want the provider status and a Traefik proxy", created)
	}
	fixture.client.AssertDatabaseHas("server_settings", db.Values{"server_id": created.ID, "is_image_scan_enabled": true})
	fixture.client.AssertDatabaseHas("standalone_dockers", db.Values{"server_id": created.ID})
	fixture.client.AssertDatabaseHas("cloud_init_scripts", db.Values{"name": "Install htop", "team_id": 0})
	fixture.client.AssertDatabaseHas("audit_events", db.Values{"event": "ui.cloud_init_script.created"})

	order := fixture.provider.body("POST", "/v1/servers")
	if order["name"] != "prod-app-1" || order["server_type"] != "cx22" || order["location"] != "fsn1" || order["image"] != float64(103) {
		t.Fatalf("the order to Hetzner = %v", order)
	}
	if fmt.Sprint(order["ssh_keys"]) != "[77 5]" || fmt.Sprint(order["networks"]) != "[41]" || fmt.Sprint(order["firewalls"]) != "[map[firewall:30]]" {
		t.Fatalf("the order to Hetzner = %v, want the uploaded key first and the chosen keys, firewall, network", order)
	}
	if order["user_data"] != "#cloud-config\npackages:\n  - htop" {
		t.Fatalf("user_data = %v, want the script of the form", order["user_data"])
	}
	if !fixture.provider.recorded("POST", "/v1/ssh_keys") || !fixture.provider.recorded("POST", "/v1/servers/4321/actions/enable_backup") {
		t.Fatalf("the key upload or the backup call is missing: %v", fixture.provider.requests)
	}

	fixture.queue.AssertPushedTimes[jobs.ValidateNewCloudServer](1)
	fixture.queue.AssertPushed(func(job queuetest.Job[jobs.ValidateNewCloudServer]) bool {
		return job.Job.Server.ID == created.ID
	})
}

func TestAKeyThatHetznerAlreadyHasIsNotUploadedAgain(t *testing.T) {
	fixture := u13bSetup(t)
	fingerprint, err := models.GenerateMD5Fingerprint(fixture.key.PrivateKey.Value)
	if err != nil {
		t.Fatalf("fingerprint of the key: %v", err)
	}
	fixture.provider.existingKeys = fmt.Sprintf(`[{"id":9,"name":"coolify","fingerprint":%q}]`, fingerprint)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertOK().AssertInertia("Server/Show")

	if fixture.provider.recorded("POST", "/v1/ssh_keys") {
		t.Fatalf("the key was uploaded again: %v", fixture.provider.requests)
	}
	if order := fixture.provider.body("POST", "/v1/servers"); fmt.Sprint(order["ssh_keys"]) != "[9]" {
		t.Fatalf("ssh_keys = %v, want the key of the account", order["ssh_keys"])
	}
}

func TestAHetznerServerWithoutAnAddressKeepsThePlaceholder(t *testing.T) {
	fixture := u13bSetup(t)
	fixture.provider.hetznerCreate = func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"server":{"id":4321,"status":"initializing","public_net":{}}}`))
	}
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertOK().AssertInertia("Server/Show")

	created, err := model.Query[models.Server]().WhereEq("hetzner_server_id", int64(4321)).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("the server must be tracked even without an address: %v", err)
	}
	if created.IP != models.PlaceholderIP {
		t.Fatalf("ip = %q, want the placeholder", created.IP)
	}
}

func TestTheHetznerFormExplainsEachInvalidField(t *testing.T) {
	fixture := u13bSetup(t)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID
	other := u13SeedKey(t, fixture.client.Context(), 1, "u13b-foreign-key")

	cases := []struct {
		name      string
		overrides map[string]any
		field     string
		message   string
	}{
		{"no location", map[string]any{"location": ""}, "location", "The selected location field is required."},
		{"no server type", map[string]any{"server_type": ""}, "server_type", "The selected server type field is required."},
		{"no image", map[string]any{"image": nil}, "image", "The selected image field is required."},
		{"no name", map[string]any{"server_name": ""}, "server_name", "The server name field is required."},
		{"a name with a space", map[string]any{"server_name": "my server"}, "server_name", "The server name contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."},
		{"a name that ends with a hyphen", map[string]any{"server_name": "app-"}, "server_name", "The server name contains an invalid label. Labels cannot start or end with a hyphen."},
		{"a name with a double dot", map[string]any{"server_name": "a..b"}, "server_name", "The server name cannot contain consecutive dots."},
		{"a name that is too long", map[string]any{"server_name": strings.Repeat("a", 254)}, "server_name", "The server name must not exceed 253 characters."},
		{"a key of another team", map[string]any{"private_key_id": other.ID}, "private_key_id", "The selected private key id is invalid."},
		{"no key", map[string]any{"private_key_id": nil}, "private_key_id", "The private key id field is required."},
		{"a script of another team", map[string]any{"cloud_init_script_id": 9999}, "cloud_init_script_id", "The selected cloud init script id is invalid."},
		{"a script that is not YAML", map[string]any{"cloud_init_script": "packages: [unclosed"}, "cloud_init_script", "The cloud init script must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: "},
		{"no public address", map[string]any{"enable_ipv4": false, "enable_ipv6": false}, "enable_ipv4", "Enable at least one public IP protocol."},
		{"a server type that is out of stock", map[string]any{"location": "ash"}, "server_type", "This server type is out of stock in the selected location. Select a different server type or location."},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, testCase.overrides)).
				AssertUnprocessable().
				AssertInvalidMessage(testCase.field, testCase.message)
		})
	}

	fixture.client.AssertDatabaseMissing("servers", db.Values{"hetzner_server_id": int64(4321)})
	if fixture.provider.recorded("POST", "/v1/servers") {
		t.Fatalf("an invalid form reached the provider order: %v", fixture.provider.requests)
	}
}

func TestOnlyAnAdminOfTheTeamCanOrderAServer(t *testing.T) {
	fixture := u13bSetup(t)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	fixture.client.ActingAs(fixture.member).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertForbidden()
	fixture.client.ActingAs(fixture.other).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")
	fixture.client.ActingAs(fixture.owner).From(url).PostJSON("/servers/new/hetzner/"+fixture.digital.UUID, u13bHetznerForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")

	if fixture.provider.recorded("POST", "/v1/servers") || fixture.provider.recorded("POST", "/v2/droplets") {
		t.Fatalf("a refused order reached the provider: %v", fixture.provider.requests)
	}
}

func TestAProviderErrorLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13bSetup(t)
	fixture.provider.hetznerCreate = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"code":"resource_limit_exceeded","message":"server limit reached"}}`))
	}
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertRedirect(url)

	fixture.client.AssertDatabaseMissing("servers", db.Values{"hetzner_server_id": int64(4321)})
	fixture.queue.AssertNothingPushed()
	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Hetzner API error: server limit reached" {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
}

func TestABadTokenAtSubmitLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13bSetup(t)
	url := "/servers/new/hetzner/" + fixture.bad.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertRedirect(url)

	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Hetzner API error: unable to authenticate" {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
	fixture.client.AssertDatabaseCount("servers", 3)
	fixture.queue.AssertNothingPushed()
}

func TestTheServerLimitStopsTheOrderBeforeTheProvider(t *testing.T) {
	t.Setenv("SELF_HOSTED", "false")
	fixture := u13bSetup(t)
	url := "/servers/new/hetzner/" + fixture.hetzner.UUID

	fixture.client.ActingAs(fixture.owner).Get(url).AssertProp("limitReached", true)
	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bHetznerForm(fixture, nil)).AssertRedirect(url)

	if fixture.provider.recorded("POST", "/v1/servers") {
		t.Fatalf("the limit did not stop the order: %v", fixture.provider.requests)
	}
	toast := response.Flash[map[string]any]("toast")
	if toast["message"] != "You have reached the server limit for your subscription." {
		t.Fatalf("toast = %v, want the limit message", toast)
	}
}

func TestTheOwnerOrdersADigitalOceanDroplet(t *testing.T) {
	fixture := u13bSetup(t)
	ctx := fixture.client.Context()
	url := "/servers/new/digital-ocean/" + fixture.digital.UUID

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13bDigitalOceanForm(fixture, map[string]any{
		"digitalocean_ssh_key_ids": []int{12},
		"monitoring":               false,
	}))

	created, err := model.Query[models.Server]().WhereEq("digitalocean_droplet_id", int64(1234)).First(ctx)
	if err != nil {
		t.Fatalf("load the server the form tracked: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if created.Name != "do-app-1" || created.IP != "203.0.113.20" || created.TeamID != 0 {
		t.Fatalf("created server = %+v, want the address the droplet got", created)
	}
	if created.DigitaloceanDropletStatus == nil || *created.DigitaloceanDropletStatus != "active" {
		t.Fatalf("created server = %+v, want the status the droplet reached", created)
	}
	order := fixture.provider.body("POST", "/v2/droplets")
	if order["region"] != "ams3" || order["size"] != "s-1vcpu-1gb" || order["image"] != "ubuntu-24-04-x64" || order["monitoring"] != false || order["ipv6"] != true {
		t.Fatalf("the order to DigitalOcean = %v", order)
	}
	if fmt.Sprint(order["ssh_keys"]) != "[88 12]" {
		t.Fatalf("ssh_keys = %v, want the uploaded key and the chosen key", order["ssh_keys"])
	}
	fixture.queue.AssertPushedTimes[jobs.ValidateNewCloudServer](1)
}

func TestTheDigitalOceanFormExplainsEachInvalidField(t *testing.T) {
	fixture := u13bSetup(t)
	url := "/servers/new/digital-ocean/" + fixture.digital.UUID

	cases := []struct {
		name      string
		overrides map[string]any
		field     string
		message   string
	}{
		{"no region", map[string]any{"region": ""}, "region", "The selected region field is required."},
		{"no size", map[string]any{"size": ""}, "size", "The selected size field is required."},
		{"no image", map[string]any{"image": ""}, "image", "The selected image field is required."},
		{"a name with an underscore", map[string]any{"server_name": "my_server"}, "server_name", "The server name contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bDigitalOceanForm(fixture, testCase.overrides)).
				AssertUnprocessable().
				AssertInvalidMessage(testCase.field, testCase.message)
		})
	}
	if fixture.provider.recorded("POST", "/v2/droplets") {
		t.Fatalf("an invalid form reached the provider order: %v", fixture.provider.requests)
	}
}

func TestADigitalOceanProviderErrorLeavesNoServer(t *testing.T) {
	fixture := u13bSetup(t)
	url := "/servers/new/digital-ocean/" + fixture.bad.UUID

	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bDigitalOceanForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")

	badDigital := models.CloudProviderToken{TeamID: 0, Provider: "digitalocean", Token: crypt.Encrypted[string]{Value: u13bBadToken}}
	if err := model.Create(fixture.client.Context(), &badDigital); err != nil {
		t.Fatalf("seed the bad token: %v", err)
	}
	url = "/servers/new/digital-ocean/" + badDigital.UUID
	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13bDigitalOceanForm(fixture, nil)).AssertRedirect(url)

	fixture.client.AssertDatabaseCount("servers", 3)
	fixture.queue.AssertNothingPushed()
	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "DigitalOcean API error: Unable to authenticate you" {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
}
