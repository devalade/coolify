package serveractions_test

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/internal/serveractions"
	"app/models"
)

// u14bRemote records the batches and the staged files of one server.
type u14bRemote struct {
	batches  [][]string
	uploads  map[string]string
	failures map[string]error
}

func (r *u14bRemote) Execute(_ context.Context, commands []string, _ serveractions.ExecOptions) (string, error) {
	r.batches = append(r.batches, commands)

	return "", nil
}

func (r *u14bRemote) Upload(_ context.Context, remotePath, contents string) error {
	if r.uploads == nil {
		r.uploads = map[string]string{}
	}
	r.uploads[remotePath] = contents

	return nil
}

func (r *u14bRemote) flat() []string {
	lines := []string{}
	for _, batch := range r.batches {
		lines = append(lines, batch...)
	}

	return lines
}

func u14bServer(proxyType models.ProxyType, proxy map[string]any, resolver string) *models.Server {
	values := map[string]any{"type": string(proxyType)}
	for key, value := range proxy {
		values[key] = value
	}
	settings := &models.ServerSetting{IsReachable: true, IsUsable: true}
	if resolver != "" {
		settings.TraefikCertificateResolver = &resolver
	}

	return &models.Server{ID: 7, UUID: "srv", IP: "10.0.0.7", User: "root", Proxy: &db.JSON[map[string]any]{V: values}, Settings: settings}
}

func u14bGolden(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/u14b/" + name)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

var u14bOptions = serveractions.ProxyPagesOptions{
	BaseConfigPath: "/data/coolify",
	RandomHex:      func() string { return "0123456789abcdef" },
}

// TestTheCatchAllConfigurationMatchesPHP compares the dumped YAML with the
// output of Symfony Yaml::dump() on the arrays of
// Server::defaultRedirectConfiguration() (testdata/u14b/gen.php).
func TestTheCatchAllConfigurationMatchesPHP(t *testing.T) {
	redirect := map[string]any{"redirect_url": "https://example.com/away?x=1"}
	swarm := u14bServer(models.ProxyTraefik, nil, "")
	swarm.Settings.IsSwarmManager = true
	cases := []struct {
		name   string
		server *models.Server
		golden string
	}{
		{"error page", u14bServer(models.ProxyTraefik, nil, ""), "catchall-error-page.yaml"},
		{"error page with a resolver", u14bServer(models.ProxyTraefik, nil, "letsencrypt"), "catchall-error-page-resolver.yaml"},
		{"redirect", u14bServer(models.ProxyTraefik, redirect, "letsencrypt"), "catchall-redirect.yaml"},
		{"swarm keeps the plain 503", swarm, "catchall-swarm.yaml"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := serveractions.DefaultRedirectConfiguration(test.server)
			if err != nil {
				t.Fatal(err)
			}
			if want := u14bGolden(t, test.golden); got != want {
				t.Fatalf("catch-all configuration differs from PHP.\nwant:\n%s\ngot:\n%s", want, got)
			}
		})
	}
}

func TestTheCaddyCatchAllUsesTheErrorPageContainer(t *testing.T) {
	got, err := serveractions.DefaultRedirectConfiguration(u14bServer(models.ProxyCaddy, nil, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := ":80, :443 {\n    reverse_proxy coolify-proxy-error-pages:80 {\n        rewrite /503.html\n        handle_response {\n            copy_response 503\n        }\n    }\n}"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	got, _ = serveractions.DefaultRedirectConfiguration(u14bServer(models.ProxyCaddy, map[string]any{"redirect_url": "https://example.com"}, ""))
	if got != ":80, :443 {\n   redir https://example.com\n}" {
		t.Fatalf("redirect: %q", got)
	}

	got, _ = serveractions.DefaultRedirectConfiguration(u14bServer(models.ProxyCaddy, map[string]any{"redirect_enabled": false}, ""))
	if got != ":80, :443 {\n    respond 503\n}" {
		t.Fatalf("plain 503: %q", got)
	}
}

func TestSetupDefaultRedirectRunsTheCommandsOfPHP(t *testing.T) {
	server := u14bServer(models.ProxyTraefik, nil, "letsencrypt")
	remote := &u14bRemote{}

	if err := serveractions.SetupDefaultRedirect(context.Background(), remote, server, u14bOptions); err != nil {
		t.Fatal(err)
	}

	if len(remote.batches) != 5 {
		t.Fatalf("expected 5 batches, got %d: %v", len(remote.batches), remote.batches)
	}
	wantBatches := [][]string{
		{"mkdir -p /data/coolify/proxy//dynamic", "rm -f /data/coolify/proxy//dynamic/default_redirect_404.yaml", "rm -f /data/coolify/proxy//dynamic/default_redirect_404.caddy"},
		{"mkdir -p /data/coolify/proxy/error-pages"},
		{"mv -f /tmp/coolify-upload-0123456789abcdef /data/coolify/proxy/error-pages/503.html", "chmod 644 /data/coolify/proxy/error-pages/503.html"},
	}
	for index, want := range wantBatches {
		if strings.Join(remote.batches[index], "\n") != strings.Join(want, "\n") {
			t.Fatalf("batch %d = %q, want %q", index, remote.batches[index], want)
		}
	}

	container := remote.batches[3]
	if len(container) != 3 ||
		!strings.HasPrefix(container[0], "sh -c ") ||
		container[1] != "docker start coolify-proxy-error-pages >/dev/null 2>&1 || docker run -d --name coolify-proxy-error-pages --network coolify --restart unless-stopped --label coolify.managed=true -v /data/coolify/proxy/error-pages:/www:ro busybox:musl httpd -f -p 80 -h /www" ||
		container[2] != "docker network connect coolify coolify-proxy >/dev/null 2>&1 || true" {
		t.Fatalf("error page container batch = %q", container)
	}

	if page := remote.uploads["/tmp/coolify-upload-0123456789abcdef"]; !strings.Contains(page, "This site is not available at the moment") {
		t.Fatalf("the default error page was not uploaded: %q", page)
	}

	write := remote.batches[4]
	if len(write) != 1 || !strings.HasSuffix(write[0], "| base64 -d | tee /data/coolify/proxy//dynamic/default_redirect_503.yaml > /dev/null") {
		t.Fatalf("write batch = %q", write)
	}
}

func TestACustomErrorPageIsUploadedInsteadOfTheDefault(t *testing.T) {
	server := u14bServer(models.ProxyTraefik, nil, "")
	page := "<html>Back soon</html>"
	server.ProxyErrorPage = &page
	remote := &u14bRemote{}

	if err := serveractions.SetupProxyErrorPageContainer(context.Background(), remote, server, u14bOptions); err != nil {
		t.Fatal(err)
	}
	if remote.uploads["/tmp/coolify-upload-0123456789abcdef"] != page {
		t.Fatalf("uploads = %v", remote.uploads)
	}
}

func TestTheErrorPageContainerIsRemovedWhenNothingUsesIt(t *testing.T) {
	// A redirect URL replaces the error page.
	server := u14bServer(models.ProxyTraefik, map[string]any{"redirect_url": "https://example.com"}, "")
	remote := &u14bRemote{}
	if err := serveractions.SetupProxyErrorPageContainer(context.Background(), remote, server, u14bOptions); err != nil {
		t.Fatal(err)
	}
	if got := remote.flat(); len(got) != 1 || got[0] != "docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true" {
		t.Fatalf("commands = %q", got)
	}

	// A resource in maintenance mode still needs the container.
	options := u14bOptions
	options.HasMaintenanceResources = func(context.Context) (bool, error) { return true, nil }
	remote = &u14bRemote{}
	if err := serveractions.SetupProxyErrorPageContainer(context.Background(), remote, server, options); err != nil {
		t.Fatal(err)
	}
	if len(remote.uploads) != 1 {
		t.Fatalf("the maintenance page container was not started: %q", remote.flat())
	}

	// Swarm servers are not supported.
	swarm := u14bServer(models.ProxyTraefik, nil, "")
	swarm.Settings.IsSwarmManager = true
	remote = &u14bRemote{}
	if err := serveractions.SetupProxyErrorPageContainer(context.Background(), remote, swarm, u14bOptions); err != nil || len(remote.batches) != 0 {
		t.Fatalf("swarm ran %q (%v)", remote.flat(), err)
	}
}

func TestADisabledDefaultRedirectRemovesTheFileAndKeepsNoContainer(t *testing.T) {
	server := u14bServer(models.ProxyCaddy, map[string]any{"redirect_enabled": false}, "")
	remote := &u14bRemote{}

	if err := serveractions.SetupDefaultRedirect(context.Background(), remote, server, u14bOptions); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"mkdir -p /data/coolify/proxy/caddy/dynamic",
		"rm -f /data/coolify/proxy/caddy/dynamic/default_redirect_404.yaml",
		"rm -f /data/coolify/proxy/caddy/dynamic/default_redirect_404.caddy",
		"docker rm -f coolify-proxy-error-pages >/dev/null 2>&1 || true",
		"rm -f /data/coolify/proxy/caddy/dynamic/default_redirect_503.caddy",
		"docker exec coolify-proxy caddy reload --config /config/caddy/Caddyfile.autosave",
	}
	if got := remote.flat(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheDashboardRoutesMatchPHP(t *testing.T) {
	cases := []struct {
		name    string
		fqdn    string
		force   bool
		resolve string
		golden  string
	}{
		{"https with a resolver", "https://coolify.example.com", false, "letsencrypt", "dashboard-https.yaml"},
		{"https with forced redirect", "https://coolify.example.com", true, "", "dashboard-https-force.yaml"},
		{"http by IP", "http://192.168.1.5", false, "", "dashboard-http.yaml"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			server := u14bServer(models.ProxyTraefik, nil, test.resolve)
			server.ID = 0
			remote := &u14bRemote{}
			options := u14bOptions
			options.InstanceFQDN, options.ForceHTTPS = test.fqdn, test.force

			if err := serveractions.SetupDynamicProxyConfiguration(context.Background(), remote, server, options); err != nil {
				t.Fatal(err)
			}
			commands := remote.flat()
			if len(commands) != 2 || commands[0] != "mkdir -p /data/coolify/proxy//dynamic" {
				t.Fatalf("commands = %q", commands)
			}
			encoded := strings.TrimSuffix(strings.TrimPrefix(commands[1], "echo '"), "' | base64 -d | tee /data/coolify/proxy//dynamic/coolify.yaml > /dev/null")
			if got := u14bDecode(t, encoded); got != u14bGolden(t, test.golden) {
				t.Fatalf("dashboard configuration differs from PHP.\nwant:\n%s\ngot:\n%s", u14bGolden(t, test.golden), got)
			}
		})
	}
}

func TestTheDashboardFileIsRemovedOnAServerThatIsNotTheCoolifyHost(t *testing.T) {
	remote := &u14bRemote{}
	options := u14bOptions
	options.InstanceFQDN = "https://coolify.example.com"

	if err := serveractions.SetupDynamicProxyConfiguration(context.Background(), remote, u14bServer(models.ProxyTraefik, nil, ""), options); err != nil {
		t.Fatal(err)
	}
	if got := remote.flat(); len(got) != 1 || got[0] != "rm -f /data/coolify/proxy//dynamic/coolify.yaml" {
		t.Fatalf("commands = %q", got)
	}
}

func TestTheCaddyDashboardRoutesAreWrittenAndReloaded(t *testing.T) {
	server := u14bServer(models.ProxyCaddy, nil, "")
	server.ID = 0
	remote := &u14bRemote{}
	options := u14bOptions
	options.InstanceFQDN = "https://coolify.example.com"

	if err := serveractions.SetupDynamicProxyConfiguration(context.Background(), remote, server, options); err != nil {
		t.Fatal(err)
	}
	commands := remote.flat()
	if len(commands) != 2 || commands[1] != "docker exec coolify-proxy caddy reload --config /config/caddy/Caddyfile.autosave" {
		t.Fatalf("commands = %q", commands)
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(commands[0], "echo '"), "' | base64 -d | tee /data/coolify/proxy/caddy/dynamic/coolify.caddy > /dev/null")
	want := "\nhttp://coolify.example.com, https://coolify.example.com {\n    encode zstd gzip\n    handle /app/* {\n        reverse_proxy coolify:6001 {\n            stream_close_delay 24h\n        }\n    }\n    handle /terminal/ws {\n        reverse_proxy coolify:6002 {\n            stream_close_delay 24h\n        }\n    }\n    reverse_proxy coolify:8080\n}"
	if got := u14bDecode(t, encoded); got != want {
		t.Fatalf("caddy dashboard:\n%q\nwant:\n%q", got, want)
	}
}

func u14bDecode(t *testing.T, encoded string) string {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}

	return string(decoded)
}
