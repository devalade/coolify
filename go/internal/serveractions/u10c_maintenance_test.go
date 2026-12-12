package serveractions_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"app/internal/serveractions"
	"app/models"
)

type u10cSpec struct {
	Scenarios []struct {
		Name      string         `json:"name"`
		Resources []u10cResource `json:"resources"`
	} `json:"scenarios"`
}

type u10cResource struct {
	Kind                 string `json:"kind"`
	UUID                 string `json:"uuid"`
	BuildPack            string `json:"build_pack"`
	FQDN                 *string
	DockerComposeDomains *string `json:"docker_compose_domains"`
	ForceHTTPS           bool    `json:"force_https"`
	ReadonlyLabels       *bool   `json:"readonly_labels"`
	CustomLabels         *string `json:"custom_labels"`
	CustomLabelsBase64   bool    `json:"custom_labels_base64"`
	MaintenancePage      *string `json:"maintenance_page"`
	Domains              []struct {
		URL        string `json:"url"`
		ForceHTTPS bool   `json:"force_https"`
	} `json:"domains"`
}

func (r *u10cResource) UnmarshalJSON(data []byte) error {
	type plain u10cResource
	var raw struct {
		plain
		FQDN *string `json:"fqdn"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = u10cResource(raw.plain)
	r.FQDN = raw.FQDN

	return nil
}

// resource builds the model of the spec and reads it with the production
// constructors.
func (spec u10cResource) resource() serveractions.MaintenanceResource {
	if spec.Kind == "service" {
		service := &models.Service{UUID: spec.UUID, MaintenancePage: spec.MaintenancePage}
		for _, domain := range spec.Domains {
			url := domain.URL
			service.Applications = append(service.Applications, models.ServiceApplication{FQDN: &url, IsForceHTTPSEnabled: domain.ForceHTTPS})
		}

		return serveractions.NewServiceMaintenanceResource(service)
	}

	readonly := true
	if spec.ReadonlyLabels != nil {
		readonly = *spec.ReadonlyLabels
	}
	labels := spec.CustomLabels
	if labels != nil && spec.CustomLabelsBase64 {
		encoded := base64.StdEncoding.EncodeToString([]byte(*labels))
		labels = &encoded
	}
	application := &models.Application{
		UUID: spec.UUID, BuildPack: models.BuildPackType(spec.BuildPack), FQDN: spec.FQDN,
		DockerComposeDomains: spec.DockerComposeDomains, CustomLabels: labels, MaintenancePage: spec.MaintenancePage,
		Settings: &models.ApplicationSetting{IsForceHTTPSEnabled: spec.ForceHTTPS, IsContainerLabelReadonlyEnabled: readonly},
	}

	return serveractions.NewApplicationMaintenanceResource(application)
}

func u10cGolden(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/u10c/" + name)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func u10cResources(t *testing.T, name string) []serveractions.MaintenanceResource {
	t.Helper()
	var spec u10cSpec
	if err := json.Unmarshal([]byte(u10cGolden(t, "scenarios.json")), &spec); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range spec.Scenarios {
		if scenario.Name != name {
			continue
		}
		resources := []serveractions.MaintenanceResource{}
		for _, resource := range scenario.Resources {
			resources = append(resources, resource.resource())
		}

		return resources
	}
	t.Fatalf("scenario %q is not in scenarios.json", name)

	return nil
}

// The goldens come from Server::maintenanceTraefikConfiguration() and
// Server::caddyBaseCaddyfile() run on real models (testdata/u10c/gen.php).
func TestMaintenanceConfigurationMatchesPHP(t *testing.T) {
	for _, name := range []string{"domains", "labels", "none", "nodomains"} {
		t.Run(name, func(t *testing.T) {
			resources := u10cResources(t, name)

			got, ok, err := serveractions.MaintenanceTraefikConfiguration(resources)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				got = "__NULL__"
			}
			if want := u10cGolden(t, name+".traefik.yaml"); got != want {
				t.Fatalf("Traefik configuration differs from PHP.\nwant:\n%s\ngot:\n%s", want, got)
			}
			if want, got := u10cGolden(t, name+".Caddyfile"), serveractions.CaddyBaseCaddyfile(resources); got != want {
				t.Fatalf("Caddyfile differs from PHP.\nwant:\n%s\ngot:\n%s", want, got)
			}
		})
	}
}

func TestTheDefaultMaintenancePageIsTheRenderedView(t *testing.T) {
	resource := serveractions.MaintenanceResource{UUID: "x"}
	if got, want := resource.PageHTML(), u10cGolden(t, "maintenance-page.html"); got != want {
		t.Fatal("the default maintenance page differs from view('proxy.maintenance-page')->render()")
	}
	resource.Page = "   "
	if resource.PageHTML() != u10cGolden(t, "maintenance-page.html") {
		t.Fatal("a blank custom page must fall back to the default page")
	}
	resource.Page = "<h1>Back soon</h1>"
	if resource.PageHTML() != "<h1>Back soon</h1>" {
		t.Fatal("a custom page is used as stored")
	}
}

func u10cServer(proxyType models.ProxyType) *models.Server {
	server := u14bServer(proxyType, nil, "")

	return server
}

func u10cCommands(remote *u14bRemote) []string {
	return remote.flat()
}

func TestSetupMaintenancePagesForTraefik(t *testing.T) {
	resources := u10cResources(t, "domains")
	remote := &u14bRemote{}
	if err := serveractions.SetupMaintenancePages(context.Background(), remote, u10cServer(models.ProxyTraefik), resources, u14bOptions); err != nil {
		t.Fatal(err)
	}

	commands := u10cCommands(remote)
	wantPrefix := []string{
		"mkdir -p /data/coolify/proxy/error-pages",
		"find /data/coolify/proxy/error-pages -maxdepth 1 -name 'maintenance-*.html' ! -name 'maintenance-appone.html' ! -name 'maintenance-apptwo.html' ! -name 'maintenance-svcone.html' -delete",
		"mkdir -p /data/coolify/proxy/error-pages",
		"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy/error-pages/503.html",
	}
	for index, want := range wantPrefix {
		if commands[index] != want {
			t.Fatalf("command %d = %q, want %q\nall:\n%s", index, commands[index], want, strings.Join(commands, "\n"))
		}
	}
	for _, want := range []string{
		"docker start coolify-proxy-error-pages >/dev/null 2>&1 || docker run -d --name coolify-proxy-error-pages --network coolify --restart unless-stopped --label coolify.managed=true -v /data/coolify/proxy/error-pages:/www:ro busybox:musl httpd -f -p 80 -h /www",
		"docker network connect coolify coolify-proxy >/dev/null 2>&1 || true",
		"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy/error-pages/maintenance-appone.html",
		"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy/error-pages/maintenance-svcone.html",
		"mkdir -p /data/coolify/proxy//dynamic",
		"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy//dynamic/coolify-maintenance.yaml",
		"chmod 644 /data/coolify/proxy//dynamic/coolify-maintenance.yaml",
	} {
		if !u14bContains(commands, want) {
			t.Fatalf("missing command %q\nall:\n%s", want, strings.Join(commands, "\n"))
		}
	}
	if u14bContains(commands, "docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true") {
		t.Fatal("the error page container must stay while a resource is in maintenance mode")
	}
	if got := remote.uploads["/tmp/coolify-upload-0123456789abcdef"]; got != u10cGolden(t, "domains.traefik.yaml") {
		t.Fatalf("the last staged file is not the maintenance configuration:\n%s", got)
	}
}

func TestSetupMaintenancePagesForCaddyWritesTheBaseCaddyfile(t *testing.T) {
	resources := u10cResources(t, "domains")
	remote := &u14bRemote{}
	if err := serveractions.SetupMaintenancePages(context.Background(), remote, u10cServer(models.ProxyCaddy), resources, u14bOptions); err != nil {
		t.Fatal(err)
	}

	commands := u10cCommands(remote)
	for _, want := range []string{
		"mkdir -p /data/coolify/proxy/caddy/dynamic",
		"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy/caddy/dynamic/Caddyfile",
		"chmod 644 /data/coolify/proxy/caddy/dynamic/Caddyfile",
	} {
		if !u14bContains(commands, want) {
			t.Fatalf("missing command %q\nall:\n%s", want, strings.Join(commands, "\n"))
		}
	}
	if u14bContains(commands, "mkdir -p /data/coolify/proxy/caddy/dynamic/coolify-maintenance.yaml") || strings.Contains(strings.Join(commands, "\n"), "coolify-maintenance.yaml") {
		t.Fatal("Caddy has no Traefik configuration file")
	}
	if got := remote.uploads["/tmp/coolify-upload-0123456789abcdef"]; got != u10cGolden(t, "domains.Caddyfile") {
		t.Fatalf("the Caddyfile differs from PHP:\n%s", got)
	}
}

func TestLeavingMaintenanceModeRemovesTheRoutesAndTheContainer(t *testing.T) {
	traefik := &u14bRemote{}
	redirecting := u14bServer(models.ProxyTraefik, map[string]any{"redirect_url": "https://example.com"}, "")
	if err := serveractions.SetupMaintenancePages(context.Background(), traefik, redirecting, nil, u14bOptions); err != nil {
		t.Fatal(err)
	}
	commands := u10cCommands(traefik)
	for _, want := range []string{
		"find /data/coolify/proxy/error-pages -maxdepth 1 -name 'maintenance-*.html' -delete",
		"rm -f /data/coolify/proxy//dynamic/coolify-maintenance.yaml",
		"docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true",
	} {
		if !u14bContains(commands, want) {
			t.Fatalf("missing command %q\nall:\n%s", want, strings.Join(commands, "\n"))
		}
	}

	// The catch-all error page still needs the container.
	keep := &u14bRemote{}
	if err := serveractions.SetupMaintenancePages(context.Background(), keep, u10cServer(models.ProxyTraefik), nil, u14bOptions); err != nil {
		t.Fatal(err)
	}
	if u14bContains(u10cCommands(keep), "docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true") {
		t.Fatal("the container must stay while the catch-all shows the error page")
	}
}

func TestSwarmAndOtherProxiesGetNoMaintenancePages(t *testing.T) {
	swarm := u10cServer(models.ProxyTraefik)
	swarm.Settings.IsSwarmManager = true
	for name, server := range map[string]*models.Server{"swarm": swarm, "none": u10cServer(models.ProxyNone)} {
		remote := &u14bRemote{}
		if err := serveractions.SetupMaintenancePages(context.Background(), remote, server, u10cResources(t, "domains"), u14bOptions); err != nil {
			t.Fatal(err)
		}
		if len(remote.batches) != 0 {
			t.Fatalf("%s: wrote commands %v", name, remote.batches)
		}
	}
}

func TestDecodeBase64EncodedLabels(t *testing.T) {
	labels := "a=b\nc=d"
	once := base64.StdEncoding.EncodeToString([]byte(labels))
	twice := base64.StdEncoding.EncodeToString([]byte(once))
	for name, value := range map[string]string{"once": once, "twice": twice} {
		got, ok := serveractions.DecodeBase64EncodedLabels(value)
		if !ok || got != labels {
			t.Fatalf("%s: got %q %v", name, got, ok)
		}
	}
	if _, ok := serveractions.DecodeBase64EncodedLabels("a=b"); ok {
		t.Fatal("plain labels are not base64")
	}
}

func u14bContains(commands []string, want string) bool {
	for _, command := range commands {
		if command == want {
			return true
		}
	}

	return false
}
