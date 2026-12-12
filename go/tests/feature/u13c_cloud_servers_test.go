package feature_test

import (
	"context"
	"encoding/base64"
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

// These tests are the U-13c gate for the Go side: the Vultr and Hostinger
// provisioning pages of the new server flow. The providers answer from a
// fixture server, never from the real APIs.

const (
	u13cGoodToken = "u13c-good-secret"
	u13cBadToken  = "u13c-bad-secret"
)

// u13cProviderFixture answers the Vultr and Hostinger endpoints the two pages
// reach and records what they sent. The Vultr and DigitalOcean paths overlap,
// so it tells the providers apart by the host the client asked for.
type u13cProviderFixture struct {
	mu       sync.Mutex
	requests []string
	bodies   map[string]string
	// vultrKeys is the list of SSH keys the Vultr account reports.
	vultrKeys string
	// vultrCreate and hostingerPurchase override the answer of the order call.
	vultrCreate       func(w http.ResponseWriter)
	hostingerPurchase func(w http.ResponseWriter)
	// hostingerKeysDenied makes the optional Hostinger lists answer 403.
	hostingerKeysDenied bool
	hostingerPolls      int
}

func (f *u13cProviderFixture) recorded(method, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, request := range f.requests {
		if request == method+" "+path {
			return true
		}
	}

	return false
}

func (f *u13cProviderFixture) body(method, path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var decoded map[string]any
	_ = json.Unmarshal([]byte(f.bodies[method+" "+path]), &decoded)

	return decoded
}

func (f *u13cProviderFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	payload, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.bodies[r.Method+" "+r.URL.Path] = string(payload)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	answer := func(body string) { _, _ = w.Write([]byte(body)) }
	vultr := strings.Contains(r.Host, "vultr")
	if r.Header.Get("Authorization") == "Bearer "+u13cBadToken {
		w.WriteHeader(http.StatusUnauthorized)
		if vultr {
			answer(`{"error":"Invalid API token.","status":401}`)
		} else {
			answer(`{"message":"Unauthenticated."}`)
		}

		return
	}

	if vultr {
		f.serveVultr(w, r, answer)

		return
	}
	f.serveHostinger(w, r, answer)
}

func (f *u13cProviderFixture) serveVultr(w http.ResponseWriter, r *http.Request, answer func(string)) {
	page := `"meta":{"total":2,"links":{"next":"","prev":""}}`
	switch r.Method + " " + r.URL.Path {
	case "GET /v2/regions":
		answer(`{"regions":[` +
			`{"id":"sgp","city":"Singapore","country":"SG","continent":"Asia"},` +
			`{"id":"ams","city":"Amsterdam","country":"NL","continent":"Europe"}],` + page + `}`)
	case "GET /v2/plans":
		answer(`{"plans":[` +
			`{"id":"vc2-2c-4gb","vcpu_count":2,"ram":4096,"disk":80,"monthly_cost":20,"locations":["ams"]},` +
			`{"id":"vc2-1c-1gb","vcpu_count":1,"ram":1024,"disk":25,"monthly_cost":5,"locations":[]},` +
			`{"id":"vc2-6c-16gb","vcpu_count":6,"ram":16384,"disk":320,"monthly_cost":80,"locations":["sgp"]}],` + page + `}`)
	case "GET /v2/os":
		answer(`{"os":[{"id":1743,"name":"Ubuntu 22.04 LTS x64"},{"id":2284,"name":"Ubuntu 24.04 LTS x64"},{"id":477,"name":"Debian 12 x64"}],` + page + `}`)
	case "GET /v2/ssh-keys":
		answer(`{"ssh_keys":` + f.vultrKeys + `,` + page + `}`)
	case "POST /v2/ssh-keys":
		answer(`{"ssh_key":{"id":"uploaded-key-id","name":"coolify"}}`)
	case "POST /v2/instances":
		if f.vultrCreate != nil {
			f.vultrCreate(w)

			return
		}
		answer(`{"instance":{"id":"inst-4321","status":"pending","main_ip":"0.0.0.0","v6_main_ip":""}}`)
	case "GET /v2/instances/inst-4321":
		answer(`{"instance":{"id":"inst-4321","status":"active","main_ip":"203.0.113.30","v6_main_ip":"2001:db8::30"}}`)
	case "DELETE /v2/instances/inst-4321":
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		answer(`{"error":"no fixture for ` + r.Method + " " + r.URL.Path + `"}`)
	}
}

func (f *u13cProviderFixture) serveHostinger(w http.ResponseWriter, r *http.Request, answer func(string)) {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/vps/v1/data-centers":
		answer(`[{"id":9,"name":"Phoenix","city":"Phoenix","location":"us","country":"US"},` +
			`{"id":13,"name":"Kaunas","city":"Kaunas","location":"lt","country":"LT"},` +
			`{"id":4,"name":"Mumbai"}]`)
	case "GET /api/vps/v1/templates":
		answer(`[{"id":1002,"name":"Ubuntu 22.04 LTS"},{"id":1077,"name":"Ubuntu 24.04 LTS"},` +
			`{"id":1130,"name":"Ubuntu 24.04 with Coolify"},{"id":1007,"name":"AlmaLinux 9","description":"Alma"},` +
			`{"id":1200,"name":"Ubuntu 22.04 with CyberPanel"}]`)
	case "GET /api/billing/v1/catalog":
		answer(`[` +
			`{"id":"hostingercom-vps-kvm4","name":"KVM 4","category":"VPS","prices":[` +
			`{"id":"hostingercom-vps-kvm4-usd-12m","currency":"USD","price":1199,"first_period_price":999,"period":12,"period_unit":"month"},` +
			`{"id":"hostingercom-vps-kvm4-usd-1m","currency":"USD","price":1999,"first_period_price":1999,"period":1,"period_unit":"month"}]},` +
			`{"id":"hostingercom-vps-kvm1","name":"KVM 1","category":"VPS","prices":[` +
			`{"id":"hostingercom-vps-kvm1-usd-1m","currency":"USD","price":599,"first_period_price":499,"period":1,"period_unit":"month"}]},` +
			`{"id":"hostingercom-gamepanel-small","name":"Game Panel","category":"VPS","prices":[{"id":"game-1","currency":"USD","price":1,"period":1,"period_unit":"month"}]}]`)
	case "GET /api/vps/v1/public-keys":
		if f.hostingerKeysDenied {
			w.WriteHeader(http.StatusForbidden)
			answer(`{"message":"This action is unauthorized."}`)

			return
		}
		answer(`{"data":[{"id":71,"name":"laptop"},{"id":72,"name":"ci"}]}`)
	case "GET /api/vps/v1/post-install-scripts":
		if f.hostingerKeysDenied {
			w.WriteHeader(http.StatusForbidden)
			answer(`{"message":"This action is unauthorized."}`)

			return
		}
		answer(`{"data":[{"id":5,"name":"Harden SSH"}]}`)
	case "GET /api/vps/v1/virtual-machines":
		answer(`[{"id":1,"state":"running","ipv4":[{"address":"198.51.100.1"}]}]`)
	case "POST /api/vps/v1/virtual-machines":
		if f.hostingerPurchase != nil {
			f.hostingerPurchase(w)

			return
		}
		answer(`{"id":"order-1","status":"completed","virtual_machine":{"id":7777,"state":"creating","ipv4":[],"ipv6":[]}}`)
	case "GET /api/vps/v1/virtual-machines/7777":
		f.mu.Lock()
		f.hostingerPolls++
		f.mu.Unlock()
		answer(`{"id":7777,"state":"running","ipv4":[{"address":"192.0.2.77"}],"ipv6":[]}`)
	case "POST /api/vps/v1/public-keys/attach/7777":
		answer(`{}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		answer(`{"message":"no fixture for ` + r.Method + " " + r.URL.Path + `"}`)
	}
}

type u13cFixture struct {
	u13Fixture
	provider  *u13cProviderFixture
	queue     *queuetest.Fake
	vultr     models.CloudProviderToken
	vultrBad  models.CloudProviderToken
	hostinger models.CloudProviderToken
	hostBad   models.CloudProviderToken
	foreign   models.CloudProviderToken
	script    models.CloudInitScript
}

func u13cSetup(t *testing.T) u13cFixture {
	t.Helper()

	base := u13Setup(t)
	provider := &u13cProviderFixture{bodies: map[string]string{}, vultrKeys: `[]`}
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

	return u13cFixture{
		u13Fixture: base,
		provider:   provider,
		queue:      queuetest.New(base.client),
		vultr:      seed(0, "vultr", "Vultr production", u13cGoodToken, "Used for the Singapore edge"),
		vultrBad:   seed(0, "vultr", "Vultr revoked token with a very long name that must not break the card layout", u13cBadToken, ""),
		hostinger:  seed(0, "hostinger", "Hostinger VPS", u13cGoodToken, ""),
		hostBad:    seed(0, "hostinger", "Hostinger expired", u13cBadToken, "Rotated in October"),
		foreign:    seed(1, "vultr", "Other team token", u13cGoodToken, ""),
		script:     script,
	}
}

func u13cVultrForm(fixture u13cFixture, overrides map[string]any) map[string]any {
	form := map[string]any{
		"server_name":         "Edge-SG-1",
		"region":              "sgp",
		"plan":                "vc2-1c-1gb",
		"os_id":               2284,
		"private_key_id":      fixture.key.ID,
		"enable_ipv6":         true,
		"disable_public_ipv4": false,
		"scan_images":         "off",
	}
	for key, value := range overrides {
		form[key] = value
	}

	return form
}

func u13cHostingerForm(fixture u13cFixture, overrides map[string]any) map[string]any {
	form := map[string]any{
		"server_name":    "Vps-Lt-1",
		"data_center_id": 13,
		"price_id":       "hostingercom-vps-kvm1-usd-1m",
		"template_id":    1077,
		"private_key_id": fixture.key.ID,
		"enable_backups": false,
		"scan_images":    "off",
	}
	for key, value := range overrides {
		form[key] = value
	}

	return form
}

func TestTheChooserListsVultrAndHostingerInTheOrderOfThePHPPage(t *testing.T) {
	fixture := u13cSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new").
		AssertOK().
		AssertInertia("Server/Create").
		AssertProp("providers.0.type", "hetzner").
		AssertProp("providers.1.type", "vultr").
		AssertProp("providers.1.description", "Provision from Vultr Cloud.").
		AssertProp("providers.2.type", "digital-ocean").
		AssertProp("providers.3.type", "hostinger").
		AssertProp("providers.3.description", "Purchase and provision a new VPS.")
	fixture.client.ActingAs(fixture.member).Get("/servers/new").AssertForbidden()
}

func TestTheVultrAndHostingerTokenPickersListOnlyTheirOwnTokens(t *testing.T) {
	fixture := u13cSetup(t)

	page := fixture.client.ActingAs(fixture.owner).Get("/servers/new/vultr").
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("provider.label", "Vultr").
		AssertProp("provider.accountUrl", "https://coolify.io/vultr").
		AssertProp("tokens.0.name", "Vultr production").
		AssertProp("tokens.0.description", "Used for the Singapore edge").
		AssertProp("tokens.1.description", "Use this token to provision the server.").
		AssertPropMissing("tokens.2").
		AssertProp("token", nil).
		AssertPropMissing("catalog")
	page.AssertPropMissing("tokens.0.token")

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hostinger").
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("provider.label", "Hostinger").
		AssertProp("provider.accountUrl", "https://www.hostinger.com/vps/coolify-hosting?ref=coolify.io").
		AssertProp("tokens.0.name", "Hostinger VPS").
		AssertProp("tokens.1.description", "Rotated in October").
		AssertPropMissing("tokens.2")

	fixture.client.ActingAs(fixture.member).Get("/servers/new/vultr").AssertForbidden()
	fixture.client.ActingAs(fixture.member).Get("/servers/new/hostinger").AssertForbidden()
}

func TestAnotherTeamsOrProvidersTokenOpensThePickerAndNeverTheForm(t *testing.T) {
	fixture := u13cSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/vultr/"+fixture.foreign.UUID).
		AssertOK().
		AssertProp("token", nil).
		AssertPropMissing("catalog")
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/vultr/"+fixture.hostinger.UUID).
		AssertOK().
		AssertProp("token", nil)
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hostinger/"+fixture.vultr.UUID).
		AssertOK().
		AssertProp("token", nil).
		AssertPropMissing("catalog")
}

func TestTheVultrCatalogLoadsAfterThePageRenders(t *testing.T) {
	fixture := u13cSetup(t)

	page := fixture.client.ActingAs(fixture.owner).Get("/servers/new/vultr/"+fixture.vultr.UUID).
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("token.uuid", fixture.vultr.UUID).
		AssertProp("privateKeys.0.name", "u13-alpha-key").
		AssertProp("scripts.0.name", "Harden SSH").
		AssertDeferred("catalog").
		AssertPropMissing("catalog")

	page.LoadDeferredProps().
		AssertProp("catalog.error", "").
		AssertProp("catalog.regions.0.value", "ams").
		AssertProp("catalog.regions.0.label", "Amsterdam · NL").
		AssertProp("catalog.plans.0.id", "vc2-1c-1gb").
		AssertProp("catalog.plans.0.label", "vc2-1c-1gb · 1 vCPU · 1.0 GB RAM · 25 GB · $5.00/mo").
		AssertProp("catalog.plans.1.price", "$20.00").
		AssertProp("catalog.plans.1.locations", []string{"ams"}).
		AssertProp("catalog.plans.2.id", "vc2-6c-16gb").
		AssertProp("catalog.systems.0.label", "Debian 12 x64").
		AssertProp("catalog.systems.2.id", 2284)
}

func TestABadVultrTokenShowsTheProviderError(t *testing.T) {
	fixture := u13cSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/vultr/"+fixture.vultrBad.UUID).
		AssertOK().
		AssertDeferred("catalog").
		LoadDeferredProps().
		AssertProp("catalog.error", "Vultr API error: Invalid API token.").
		AssertProp("catalog.regions", []any{})
}

func TestTheHostingerCatalogLoadsAfterThePageRenders(t *testing.T) {
	fixture := u13cSetup(t)

	page := fixture.client.ActingAs(fixture.owner).Get("/servers/new/hostinger/"+fixture.hostinger.UUID).
		AssertOK().
		AssertInertia("Server/CreateCloud").
		AssertProp("token.uuid", fixture.hostinger.UUID).
		AssertDeferred("catalog").
		AssertPropMissing("catalog")

	page.LoadDeferredProps().
		AssertProp("catalog.error", "").
		AssertProp("catalog.dataCenters.0.label", "Phoenix · US").
		AssertProp("catalog.dataCenters.2.label", "Mumbai").
		AssertProp("catalog.osTemplates.0.label", "AlmaLinux 9").
		AssertProp("catalog.osTemplates.2.id", 1077).
		AssertProp("catalog.appTemplates.0.label", "Ubuntu 22.04 with CyberPanel").
		AssertProp("catalog.appTemplates.1.label", "Ubuntu 24.04 with Coolify").
		AssertProp("catalog.defaultTemplateId", 1077).
		AssertProp("catalog.prices.0.value", "hostingercom-vps-kvm1-usd-1m").
		AssertProp("catalog.prices.0.label", "KVM 1 — USD 4.99 for 1 month, then USD 5.99").
		AssertProp("catalog.prices.1.value", "hostingercom-vps-kvm4-usd-1m").
		AssertProp("catalog.prices.2.label", "KVM 4 — USD 9.99 for 12 months, then USD 11.99").
		AssertPropMissing("catalog.prices.3").
		AssertProp("catalog.publicKeys.0.label", "laptop").
		AssertProp("catalog.scripts.0.value", "5")
}

func TestAHostingerTokenThatCannotReadTheOptionalListsStillGetsTheForm(t *testing.T) {
	fixture := u13cSetup(t)
	fixture.provider.hostingerKeysDenied = true

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hostinger/"+fixture.hostinger.UUID).
		AssertOK().
		LoadDeferredProps().
		AssertProp("catalog.error", "").
		AssertProp("catalog.publicKeys", []any{}).
		AssertProp("catalog.scripts", []any{}).
		AssertProp("catalog.dataCenters.0.value", "9")
}

func TestABadHostingerTokenShowsTheProviderError(t *testing.T) {
	fixture := u13cSetup(t)

	fixture.client.ActingAs(fixture.owner).Get("/servers/new/hostinger/"+fixture.hostBad.UUID).
		AssertOK().
		AssertDeferred("catalog").
		LoadDeferredProps().
		AssertProp("catalog.error", "Hostinger API error: Unauthenticated.").
		AssertProp("catalog.dataCenters", []any{})
}

func TestTheOwnerOrdersAVultrServer(t *testing.T) {
	fixture := u13cSetup(t)
	ctx := fixture.client.Context()
	url := "/servers/new/vultr/" + fixture.vultr.UUID

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, map[string]any{
		"vultr_ssh_key_ids":      []string{"acct-key-1", "uploaded-key-id"},
		"cloud_init_script":      "#cloud-config\npackages:\n  - htop\n",
		"cloud_init_script_id":   fixture.script.ID,
		"save_cloud_init_script": true,
		"cloud_init_script_name": "Install htop",
		"scan_images":            "on",
	}))

	created, err := model.Query[models.Server]().WhereEq("vultr_instance_id", "inst-4321").First(ctx)
	if err != nil {
		t.Fatalf("load the server the form tracked: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if created.Name != "edge-sg-1" || created.IP != "203.0.113.30" || created.User != "root" || created.Port != 22 {
		t.Fatalf("created server = %+v, want the lower-case name and the address the instance got", created)
	}
	if created.TeamID != 0 || created.PrivateKeyID != fixture.key.ID || created.CloudProviderTokenID == nil || *created.CloudProviderTokenID != fixture.vultr.ID {
		t.Fatalf("created server = %+v, want the key and token of the form", created)
	}
	if created.VultrInstanceStatus == nil || *created.VultrInstanceStatus != "active" || created.ProxyType() != models.ProxyTraefik {
		t.Fatalf("created server = %+v, want the status the instance reached and a Traefik proxy", created)
	}
	fixture.client.AssertDatabaseHas("server_settings", db.Values{"server_id": created.ID, "is_image_scan_enabled": true})
	fixture.client.AssertDatabaseHas("standalone_dockers", db.Values{"server_id": created.ID})
	fixture.client.AssertDatabaseHas("cloud_init_scripts", db.Values{"name": "Install htop", "team_id": 0})

	order := fixture.provider.body("POST", "/v2/instances")
	if order["region"] != "sgp" || order["plan"] != "vc2-1c-1gb" || order["os_id"] != float64(2284) || order["label"] != "edge-sg-1" || order["hostname"] != "edge-sg-1" {
		t.Fatalf("the order to Vultr = %v", order)
	}
	if fmt.Sprint(order["sshkey_id"]) != "[uploaded-key-id acct-key-1]" || order["enable_ipv6"] != true || order["disable_public_ipv4"] != false {
		t.Fatalf("the order to Vultr = %v, want the uploaded key first, once, and the chosen key", order)
	}
	userData, err := base64.StdEncoding.DecodeString(fmt.Sprint(order["user_data"]))
	if err != nil || string(userData) != "#cloud-config\npackages:\n  - htop" {
		t.Fatalf("user_data = %v (%v), want the script of the form, base64 encoded", order["user_data"], err)
	}
	if !fixture.provider.recorded("POST", "/v2/ssh-keys") || !fixture.provider.recorded("GET", "/v2/instances/inst-4321") {
		t.Fatalf("the key upload or the address poll is missing: %v", fixture.provider.requests)
	}

	fixture.queue.AssertPushedTimes[jobs.ValidateNewCloudServer](1)
	fixture.queue.AssertPushed(func(job queuetest.Job[jobs.ValidateNewCloudServer]) bool {
		return job.Job.Server.ID == created.ID
	})
}

func TestAKeyThatVultrAlreadyHasIsNotUploadedAgain(t *testing.T) {
	fixture := u13cSetup(t)
	parts := strings.Fields(fixture.key.PublicKey())
	// Another comment on the same key still matches: type and key data decide.
	fixture.provider.vultrKeys = fmt.Sprintf(`[{"id":"acct-key-9","name":"coolify","ssh_key":%q}]`, parts[0]+" "+parts[1]+" renamed@laptop")
	url := "/servers/new/vultr/" + fixture.vultr.UUID

	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, nil)).AssertOK().AssertInertia("Server/Show")

	if fixture.provider.recorded("POST", "/v2/ssh-keys") {
		t.Fatalf("the key was uploaded again: %v", fixture.provider.requests)
	}
	if order := fixture.provider.body("POST", "/v2/instances"); fmt.Sprint(order["sshkey_id"]) != "[acct-key-9]" {
		t.Fatalf("sshkey_id = %v, want the key of the account", order["sshkey_id"])
	}
}

func TestAVultrInstanceWithPublicIPv4DisabledGetsItsIPv6Address(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/vultr/" + fixture.vultr.UUID

	// Public IPv4 off and IPv6 on: only the IPv6 address counts, and the instance reports it on the second read.
	fixture.provider.vultrCreate = func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"instance":{"id":"inst-4321","status":"pending","main_ip":"0.0.0.0","v6_main_ip":""}}`))
	}
	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, map[string]any{"disable_public_ipv4": true})).AssertOK().AssertInertia("Server/Show")

	created, err := model.Query[models.Server]().WhereEq("vultr_instance_id", "inst-4321").First(fixture.client.Context())
	if err != nil {
		t.Fatalf("the server must be tracked: %v", err)
	}
	if created.IP != "2001:db8::30" {
		t.Fatalf("ip = %q, want the IPv6 address the instance got while IPv4 is disabled", created.IP)
	}
}

func TestTheVultrFormExplainsEachInvalidField(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/vultr/" + fixture.vultr.UUID
	other := u13SeedKey(t, fixture.client.Context(), 1, "u13c-foreign-key")

	cases := []struct {
		name      string
		overrides map[string]any
		field     string
		message   string
	}{
		{"no region", map[string]any{"region": ""}, "region", "The selected region field is required."},
		{"no plan", map[string]any{"plan": ""}, "plan", "The selected plan field is required."},
		{"no operating system", map[string]any{"os_id": nil}, "os_id", "The selected os id field is required."},
		{"no name", map[string]any{"server_name": ""}, "server_name", "The server name field is required."},
		{"a name with a space", map[string]any{"server_name": "my server"}, "server_name", "The server name contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."},
		{"a name that starts with a dot", map[string]any{"server_name": ".edge"}, "server_name", "The server name cannot start or end with a dot."},
		{"a key of another team", map[string]any{"private_key_id": other.ID}, "private_key_id", "The selected private key id is invalid."},
		{"no key", map[string]any{"private_key_id": nil}, "private_key_id", "The private key id field is required."},
		{"a script of another team", map[string]any{"cloud_init_script_id": 9999}, "cloud_init_script_id", "The selected cloud init script id is invalid."},
		{"a script that is not YAML", map[string]any{"cloud_init_script": "packages: [unclosed"}, "cloud_init_script", "The cloud init script must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: "},
		{"no public address", map[string]any{"disable_public_ipv4": true, "enable_ipv6": false}, "enable_ipv6", "Enable IPv6 when disabling public IPv4."},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, testCase.overrides)).
				AssertUnprocessable().
				AssertInvalidMessage(testCase.field, testCase.message)
		})
	}

	fixture.client.AssertDatabaseMissing("servers", db.Values{"vultr_instance_id": "inst-4321"})
	if fixture.provider.recorded("POST", "/v2/instances") {
		t.Fatalf("an invalid form reached the provider order: %v", fixture.provider.requests)
	}
}

func TestOnlyAnAdminOfTheTeamCanOrderAVultrOrHostingerServer(t *testing.T) {
	fixture := u13cSetup(t)
	vultrURL := "/servers/new/vultr/" + fixture.vultr.UUID
	hostingerURL := "/servers/new/hostinger/" + fixture.hostinger.UUID

	fixture.client.ActingAs(fixture.member).From(vultrURL).PostJSON(vultrURL, u13cVultrForm(fixture, nil)).AssertForbidden()
	fixture.client.ActingAs(fixture.member).From(hostingerURL).PostJSON(hostingerURL, u13cHostingerForm(fixture, nil)).AssertForbidden()
	fixture.client.ActingAs(fixture.other).From(vultrURL).PostJSON(vultrURL, u13cVultrForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")
	fixture.client.ActingAs(fixture.other).From(hostingerURL).PostJSON(hostingerURL, u13cHostingerForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")
	// A token of the wrong provider is not a token of this page.
	fixture.client.ActingAs(fixture.owner).From(vultrURL).PostJSON("/servers/new/vultr/"+fixture.hostinger.UUID, u13cVultrForm(fixture, nil)).
		AssertUnprocessable().
		AssertInvalidMessage("selected_token_id", "Selected token not found.")

	if fixture.provider.recorded("POST", "/v2/instances") || fixture.provider.recorded("POST", "/api/vps/v1/virtual-machines") {
		t.Fatalf("a refused order reached the provider: %v", fixture.provider.requests)
	}
}

func TestAVultrProviderErrorLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13cSetup(t)
	fixture.provider.vultrCreate = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"Invalid plan for this region."}`))
	}
	url := "/servers/new/vultr/" + fixture.vultr.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, nil)).AssertRedirect(url)

	fixture.client.AssertDatabaseMissing("servers", db.Values{"vultr_instance_id": "inst-4321"})
	fixture.queue.AssertNothingPushed()
	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Vultr API error: Invalid plan for this region." {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
}

func TestABadVultrTokenAtSubmitLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/vultr/" + fixture.vultrBad.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, nil)).AssertRedirect(url)

	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Vultr API error: Invalid API token." {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
	fixture.client.AssertDatabaseCount("servers", 3)
	fixture.queue.AssertNothingPushed()
}

func TestTheServerLimitStopsAVultrOrderBeforeTheProvider(t *testing.T) {
	t.Setenv("SELF_HOSTED", "false")
	fixture := u13cSetup(t)
	url := "/servers/new/vultr/" + fixture.vultr.UUID

	fixture.client.ActingAs(fixture.owner).Get(url).AssertProp("limitReached", true)
	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cVultrForm(fixture, nil)).AssertRedirect(url)

	if fixture.provider.recorded("POST", "/v2/instances") {
		t.Fatalf("the limit did not stop the order: %v", fixture.provider.requests)
	}
	toast := response.Flash[map[string]any]("toast")
	if toast["message"] != "You have reached the server limit for your subscription." {
		t.Fatalf("toast = %v, want the limit message", toast)
	}
}

func TestTheOwnerOrdersAHostingerServer(t *testing.T) {
	fixture := u13cSetup(t)
	ctx := fixture.client.Context()
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, map[string]any{
		"enable_backups":           true,
		"hostinger_public_key_ids": []int{71},
		"post_install_script_id":   5,
		"scan_images":              "on",
	}))

	created, err := model.Query[models.Server]().WhereEq("hostinger_virtual_machine_id", int64(7777)).First(ctx)
	if err != nil {
		t.Fatalf("load the server the form tracked: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if created.Name != "vps-lt-1" || created.IP != "192.0.2.77" || created.User != "root" || created.Port != 22 {
		t.Fatalf("created server = %+v, want the lower-case name and the address the VPS got", created)
	}
	if created.TeamID != 0 || created.PrivateKeyID != fixture.key.ID || created.CloudProviderTokenID == nil || *created.CloudProviderTokenID != fixture.hostinger.ID {
		t.Fatalf("created server = %+v, want the key and token of the form", created)
	}
	if created.HostingerVirtualMachineStatus == nil || *created.HostingerVirtualMachineStatus != "running" || created.ProxyType() != models.ProxyTraefik {
		t.Fatalf("created server = %+v, want the state the VPS reached and a Traefik proxy", created)
	}
	fixture.client.AssertDatabaseHas("server_settings", db.Values{"server_id": created.ID, "is_image_scan_enabled": true})
	fixture.client.AssertDatabaseHas("standalone_dockers", db.Values{"server_id": created.ID})

	order := fixture.provider.body("POST", "/api/vps/v1/virtual-machines")
	setup, _ := order["setup"].(map[string]any)
	publicKey, _ := setup["public_key"].(map[string]any)
	if order["item_id"] != "hostingercom-vps-kvm1-usd-1m" || setup["data_center_id"] != float64(13) || setup["template_id"] != float64(1077) {
		t.Fatalf("the order to Hostinger = %v", order)
	}
	if setup["enable_backups"] != true || setup["post_install_script_id"] != float64(5) || publicKey["name"] != "u13-alpha-key" || !strings.HasPrefix(fmt.Sprint(publicKey["key"]), "ssh-") {
		t.Fatalf("the setup sent to Hostinger = %v, want backups, the script and the Coolify key", setup)
	}
	if _, present := setup["hostname"]; present {
		t.Fatalf("hostname = %v, want none: Hostinger accepts only a fully qualified hostname", setup["hostname"])
	}
	if attach := fixture.provider.body("POST", "/api/vps/v1/public-keys/attach/7777"); fmt.Sprint(attach["ids"]) != "[71]" {
		t.Fatalf("the keys attached to the VPS = %v, want the key of the form", attach)
	}

	fixture.queue.AssertPushedTimes[jobs.ValidateNewCloudServer](1)
	fixture.queue.AssertPushed(func(job queuetest.Job[jobs.ValidateNewCloudServer]) bool {
		return job.Job.Server.ID == created.ID
	})
}

func TestAHostingerHostnameWithADotIsSent(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID

	fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, map[string]any{"server_name": "Edge.Example.com"})).AssertOK().AssertInertia("Server/Show")

	order := fixture.provider.body("POST", "/api/vps/v1/virtual-machines")
	if setup, _ := order["setup"].(map[string]any); setup["hostname"] != "edge.example.com" {
		t.Fatalf("setup = %v, want the lower-case fully qualified hostname", setup)
	}
}

func TestTheHostingerFormExplainsEachInvalidField(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID
	other := u13SeedKey(t, fixture.client.Context(), 1, "u13c-foreign-key")

	cases := []struct {
		name      string
		overrides map[string]any
		field     string
		message   string
	}{
		{"no data center", map[string]any{"data_center_id": nil}, "data_center_id", "The selected data center id field is required."},
		{"no plan", map[string]any{"price_id": ""}, "price_id", "The selected price id field is required."},
		{"no operating system", map[string]any{"template_id": nil}, "template_id", "The selected template id field is required."},
		{"no name", map[string]any{"server_name": ""}, "server_name", "The server name field is required."},
		{"a name with an underscore", map[string]any{"server_name": "my_server"}, "server_name", "The server name contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."},
		{"a key of another team", map[string]any{"private_key_id": other.ID}, "private_key_id", "The selected private key id is invalid."},
		{"a plan that is gone", map[string]any{"price_id": "hostingercom-vps-kvm9-usd-1m"}, "price_id", "The selected Hostinger plan or billing period is no longer available."},
		{"a game panel plan", map[string]any{"price_id": "game-1"}, "price_id", "The selected Hostinger plan or billing period is no longer available."},
		{"a data center that is gone", map[string]any{"data_center_id": 99}, "data_center_id", "The selected Hostinger data center is no longer available."},
		{"an operating system that is gone", map[string]any{"template_id": 5}, "template_id", "The selected Hostinger operating system is no longer available."},
		{"an SSH key that is gone", map[string]any{"hostinger_public_key_ids": []int{71, 500}}, "hostinger_public_key_ids", "One or more selected Hostinger SSH keys are no longer available."},
		{"a script that is gone", map[string]any{"post_install_script_id": 6}, "post_install_script_id", "The selected Hostinger post-install script is no longer available."},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, testCase.overrides)).
				AssertUnprocessable().
				AssertInvalidMessage(testCase.field, testCase.message)
		})
	}

	fixture.client.AssertDatabaseMissing("servers", db.Values{"hostinger_virtual_machine_id": int64(7777)})
	if fixture.provider.recorded("POST", "/api/vps/v1/virtual-machines") {
		t.Fatalf("an invalid form reached the provider purchase: %v", fixture.provider.requests)
	}
}

func TestAHostingerPurchaseErrorLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13cSetup(t)
	fixture.provider.hostingerPurchase = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"The payment method was declined."}`))
	}
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, nil)).AssertRedirect(url)

	fixture.client.AssertDatabaseMissing("servers", db.Values{"hostinger_virtual_machine_id": int64(7777)})
	fixture.queue.AssertNothingPushed()
	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Hostinger API error: The payment method was declined." {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
}

func TestAHostingerOrderThatWaitsForPaymentLeavesNoServer(t *testing.T) {
	fixture := u13cSetup(t)
	fixture.provider.hostingerPurchase = func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"id":"order-9","status":"pending"}`))
	}
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, nil)).AssertRedirect(url)

	fixture.client.AssertDatabaseCount("servers", 3)
	fixture.queue.AssertNothingPushed()
	toast := response.Flash[map[string]any]("toast")
	if toast["message"] != "Hostinger order order-9 is waiting for payment. Finish the VPS setup in hPanel." {
		t.Fatalf("toast = %v, want the pending order message", toast)
	}
}

func TestABadHostingerTokenAtSubmitLeavesNoServerAndShowsAToast(t *testing.T) {
	fixture := u13cSetup(t)
	url := "/servers/new/hostinger/" + fixture.hostBad.UUID

	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, nil)).AssertRedirect(url)

	toast := response.Flash[map[string]any]("toast")
	if toast["type"] != "error" || toast["message"] != "Hostinger API error: Unauthenticated." {
		t.Fatalf("toast = %v, want the provider error", toast)
	}
	fixture.client.AssertDatabaseCount("servers", 3)
	fixture.queue.AssertNothingPushed()
}

func TestTheServerLimitStopsAHostingerPurchaseBeforeTheProvider(t *testing.T) {
	t.Setenv("SELF_HOSTED", "false")
	fixture := u13cSetup(t)
	url := "/servers/new/hostinger/" + fixture.hostinger.UUID

	fixture.client.ActingAs(fixture.owner).Get(url).AssertProp("limitReached", true)
	response := fixture.client.ActingAs(fixture.owner).From(url).PostJSON(url, u13cHostingerForm(fixture, nil)).AssertRedirect(url)

	if fixture.provider.recorded("POST", "/api/vps/v1/virtual-machines") {
		t.Fatalf("the limit did not stop the purchase: %v", fixture.provider.requests)
	}
	toast := response.Flash[map[string]any]("toast")
	if toast["message"] != "You have reached the server limit for your subscription." {
		t.Fatalf("toast = %v, want the limit message", toast)
	}
}
