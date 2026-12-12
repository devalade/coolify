package serveractions

// This file ports the proxy pages of App\Models\Server: the catch-all
// configuration for requests that no resource handles, the container that
// serves the error page, and the dynamic configuration of the Coolify
// dashboard.

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"app/internal/database"
	"app/internal/proxy"
	"app/models"
)

// ProxyErrorPageImage is Server::PROXY_ERROR_PAGE_IMAGE.
const ProxyErrorPageImage = "busybox:musl"

// caddyStreamCloseDelay is CADDY_STREAM_CLOSE_DELAY.
const caddyStreamCloseDelay = "24h"

// restartMode is RESTART_MODE.
const restartMode = "unless-stopped"

// defaultProxyErrorPage is view('proxy.error-page')->render().
//
//go:embed templates/proxy-error-page.html
var defaultProxyErrorPage string

// Uploader stages a file on the server. PHP stages it with scp (instant_scp);
// the transports in Go write it through the standard input of tee, which leaves
// the same file and keeps the content out of the command line.
type Uploader interface {
	Upload(ctx context.Context, remotePath, contents string) error
}

// ProxyPagesOptions are the instance values that the proxy page setup reads.
type ProxyPagesOptions struct {
	// BaseConfigPath is constants.coolify.base_config_path.
	BaseConfigPath string
	// DevDataVolume and DevBackupsVolume map the testing-host volume paths.
	DevDataVolume    string
	DevBackupsVolume string
	// HasMaintenanceResources is Server::maintenanceResources()->isNotEmpty().
	// Nil means no resource is in maintenance mode.
	HasMaintenanceResources func(ctx context.Context) (bool, error)
	// InstanceFQDN and ForceHTTPS are the instance settings that the dashboard
	// routes read. IsCloud is isCloud().
	InstanceFQDN string
	ForceHTTPS   bool
	IsCloud      bool
	// RandomHex returns the random part of the upload path. Nil uses 8 random
	// bytes, as random_bytes(8) does.
	RandomHex func() string
}

func (o ProxyPagesOptions) devPath(server *models.Server, path string) string {
	return DevHostDockerPath(server, path, o.BaseConfigPath, o.DevDataVolume, o.DevBackupsVolume)
}

func (o ProxyPagesOptions) randomHex() string {
	if o.RandomHex != nil {
		return o.RandomHex()
	}
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "0000000000000000"
	}

	return hex.EncodeToString(buffer)
}

// ProxyErrorPagesPath is Server::proxyErrorPagesPath().
func ProxyErrorPagesPath(baseConfigPath string) string {
	return baseConfigPath + "/proxy/error-pages"
}

// ProxyRedirectURL is data_get($server->proxy, 'redirect_url').
func proxyRedirectURL(server *models.Server) string {
	if server.Proxy == nil {
		return ""
	}
	value, _ := server.Proxy.V["redirect_url"].(string)

	return value
}

// UsesProxyErrorPage is Server::usesProxyErrorPage(): the catch-all shows the
// error page on a standalone Traefik or Caddy proxy with the default redirect
// on and no redirect URL. Swarm servers keep the plain 503.
func UsesProxyErrorPage(server *models.Server) bool {
	return !server.IsSwarm() &&
		(server.ProxyType() == models.ProxyTraefik || server.ProxyType() == models.ProxyCaddy) &&
		server.ProxyRedirectEnabled() &&
		strings.TrimSpace(proxyRedirectURL(server)) == ""
}

// ProxyErrorPageHTML is Server::proxyErrorPageHtml(): the custom error page, or
// the Coolify default page.
func ProxyErrorPageHTML(server *models.Server) string {
	if server.ProxyErrorPage != nil && strings.TrimSpace(*server.ProxyErrorPage) != "" {
		return *server.ProxyErrorPage
	}

	return defaultProxyErrorPage
}

// DefaultRedirectConfiguration is Server::defaultRedirectConfiguration(): the
// catch-all configuration without its banner.
func DefaultRedirectConfiguration(server *models.Server) (string, error) {
	redirectURL := proxyRedirectURL(server)
	filled := strings.TrimSpace(redirectURL) != ""
	usesErrorPage := UsesProxyErrorPage(server)

	if server.ProxyType() == models.ProxyCaddy {
		switch {
		case filled:
			return ":80, :443 {\n   redir " + redirectURL + "\n}", nil
		case usesErrorPage:
			// busybox httpd answers 200, so copy_response sets the 503 status.
			return ":80, :443 {\n    reverse_proxy " + proxy.E14ProxyErrorPageContainer + ":80 {\n        rewrite /503.html\n        handle_response {\n            copy_response 503\n        }\n    }\n}", nil
		}

		return ":80, :443 {\n    respond 503\n}", nil
	}

	// Symfony dumps an empty PHP array as {}.
	var tlsValue any = database.OrderedMap{}
	if resolver := server.TraefikCertificateResolver(nil); resolver != nil {
		tlsValue = database.OrderedMap{{Key: "certResolver", Value: *resolver}}
	}
	catchall := database.OrderedMap{
		{Key: "entryPoints", Value: []any{"http", "https"}},
		{Key: "service", Value: "noop"},
		{Key: "rule", Value: "PathPrefix(`/`)"},
		{Key: "tls", Value: tlsValue},
		{Key: "priority", Value: -1000},
	}
	var noopServers any = database.OrderedMap{}
	services := database.OrderedMap{}
	var middlewares database.OrderedMap

	switch {
	case filled:
		catchall.Set("middlewares", []any{"redirect-regexp"})
		noopServers = []any{database.OrderedMap{{Key: "url", Value: ""}}}
		middlewares = database.OrderedMap{{Key: "redirect-regexp", Value: database.OrderedMap{
			{Key: "redirectRegex", Value: database.OrderedMap{
				{Key: "regex", Value: "(.*)"},
				{Key: "replacement", Value: redirectURL},
				{Key: "permanent", Value: false},
			}},
		}}}
	case usesErrorPage:
		// The noop service (no servers) keeps the 503; the errors middleware
		// only replaces the body.
		catchall.Set("middlewares", []any{"error-pages"})
		middlewares = database.OrderedMap{{Key: "error-pages", Value: database.OrderedMap{
			{Key: "errors", Value: database.OrderedMap{
				{Key: "status", Value: []any{"503"}},
				{Key: "service", Value: "error-pages"},
				{Key: "query", Value: "/503.html"},
			}},
		}}}
	}
	services.Set("noop", database.OrderedMap{{Key: "loadBalancer", Value: database.OrderedMap{{Key: "servers", Value: noopServers}}}})
	if !filled && usesErrorPage {
		services.Set("error-pages", database.OrderedMap{{Key: "loadBalancer", Value: database.OrderedMap{
			{Key: "servers", Value: []any{database.OrderedMap{{Key: "url", Value: "http://" + proxy.E14ProxyErrorPageContainer + ":80"}}}},
		}}})
	}

	routers := database.OrderedMap{{Key: "catchall", Value: catchall}}
	// A router with `tls` matches only HTTPS, so plain HTTP needs its own
	// catch-all router.
	if !server.IsSwarm() {
		httpRouter := database.OrderedMap{}
		for _, entry := range catchall {
			if entry.Key == "tls" {
				continue
			}
			httpRouter = append(httpRouter, entry)
		}
		httpRouter.Set("entryPoints", []any{"http"})
		httpsRouter := append(database.OrderedMap{}, catchall...)
		httpsRouter.Set("entryPoints", []any{"https"})
		routers = database.OrderedMap{
			{Key: "catchall", Value: httpsRouter},
			{Key: "catchall-http", Value: httpRouter},
		}
	}

	httpSection := database.OrderedMap{
		{Key: "routers", Value: routers},
		{Key: "services", Value: services},
	}
	if middlewares != nil {
		httpSection = database.OrderedMap{
			{Key: "routers", Value: routers},
			{Key: "services", Value: services},
			{Key: "middlewares", Value: middlewares},
		}
	}

	return database.DumpYAML(database.OrderedMap{{Key: "http", Value: httpSection}}, 2, 12)
}

// defaultRedirectBanner is the header of the catch-all file.
const defaultRedirectBanner = "# This file is generated by Coolify, do not edit it manually.\n" +
	"# Disable the default redirect to customize (only if you know what are you doing).\n\n"

// SetupDefaultRedirect is Server::setupDefaultRedirect(): it writes the
// catch-all configuration for requests that no resource handles. The priority
// is the redirect URL, then the custom error page, then the Coolify error page.
func SetupDefaultRedirect(ctx context.Context, exec Executor, server *models.Server, options ProxyPagesOptions) error {
	proxyType := server.ProxyType()
	dynamicPath := ProxyPath(server, options.BaseConfigPath) + "/dynamic"
	file := ""
	switch proxyType {
	case models.ProxyTraefik:
		file = dynamicPath + "/default_redirect_503.yaml"
	case models.ProxyCaddy:
		file = dynamicPath + "/default_redirect_503.caddy"
	}

	if _, err := exec.Execute(ctx, []string{
		"mkdir -p " + dynamicPath,
		"rm -f " + dynamicPath + "/default_redirect_404.yaml",
		"rm -f " + dynamicPath + "/default_redirect_404.caddy",
	}, ExecOptions{}); err != nil {
		return err
	}
	// The error page container must run before the catch-all points to it.
	if err := SetupProxyErrorPageContainer(ctx, exec, server, options); err != nil {
		return err
	}

	if !server.ProxyRedirectEnabled() {
		if _, err := exec.Execute(ctx, []string{"rm -f " + file}, ExecOptions{}); err != nil {
			return err
		}
	} else {
		configuration, err := DefaultRedirectConfiguration(server)
		if err != nil {
			return err
		}
		if _, err := exec.Execute(ctx, []string{
			"echo '" + base64Encode(defaultRedirectBanner+configuration) + "' | base64 -d | tee " + file + " > /dev/null",
		}, ExecOptions{}); err != nil {
			return err
		}
	}

	if proxyType == models.ProxyCaddy {
		return ReloadCaddy(ctx, exec)
	}

	return nil
}

// ReloadCaddy is Server::reloadCaddy().
func ReloadCaddy(ctx context.Context, exec Executor) error {
	_, err := exec.Execute(ctx, []string{"docker exec coolify-proxy caddy reload --config /config/caddy/Caddyfile.autosave"}, ExecOptions{})

	return err
}

// SetupProxyErrorPageContainer is Server::setupProxyErrorPageContainer(): it
// writes 503.html and starts the error page container, or removes the container
// when neither the catch-all nor a maintenance page uses it. Swarm servers are
// not supported.
func SetupProxyErrorPageContainer(ctx context.Context, exec Executor, server *models.Server, options ProxyPagesOptions) error {
	if server.IsSwarm() {
		return nil
	}

	container := proxy.E14ProxyErrorPageContainer
	if !UsesProxyErrorPage(server) {
		maintenance := false
		if options.HasMaintenanceResources != nil {
			var err error
			maintenance, err = options.HasMaintenanceResources(ctx)
			if err != nil {
				return err
			}
		}
		if !maintenance {
			_, err := exec.Execute(ctx, []string{"docker rm -f " + container + " >/dev/null 2>&1 || true"}, ExecOptions{})

			return err
		}
	}

	path := ProxyErrorPagesPath(options.BaseConfigPath)
	mount := options.devPath(server, path)

	if _, err := exec.Execute(ctx, []string{"mkdir -p " + path}, ExecOptions{}); err != nil {
		return err
	}
	if err := UploadProxyFile(ctx, exec, options, path+"/503.html", ProxyErrorPageHTML(server)); err != nil {
		return err
	}
	_, err := exec.Execute(ctx, []string{
		proxy.DockerProxyNetworkEnsureCommand("coolify"),
		"docker start " + container + " >/dev/null 2>&1 || docker run -d --name " + container + " --network coolify --restart " + restartMode + " --label coolify.managed=true -v " + mount + ":/www:ro " + ProxyErrorPageImage + " httpd -f -p 80 -h /www",
		// A proxy on custom networks only must still reach the error page container.
		"docker network connect coolify coolify-proxy >/dev/null 2>&1 || true",
	}, ExecOptions{})

	return err
}

// UploadProxyFile is Server::uploadProxyFile(): it writes contents to path on
// the server. A shell command is limited to 128 KiB, so large pages and proxy
// files cannot go inside one command.
func UploadProxyFile(ctx context.Context, exec Executor, options ProxyPagesOptions, path, contents string) error {
	uploader, ok := exec.(Uploader)
	if !ok {
		return errors.New("the server transport cannot upload files")
	}
	uploadPath := "/tmp/coolify-upload-" + options.randomHex()
	if err := uploader.Upload(ctx, uploadPath, contents); err != nil {
		return err
	}

	// The proxy and the page container read the file as root, other users do
	// not need it.
	_, err := exec.Execute(ctx, []string{"mv -f " + uploadPath + " " + path, "chmod 644 " + path}, ExecOptions{})

	return err
}

// dashboardHost is the host of the instance URL as Spatie\Url reads it: an
// IPv6 address keeps its brackets.
func dashboardHost(fqdn string) (host, scheme string, err error) {
	parsed, err := url.Parse(fqdn)
	if err != nil {
		return "", "", err
	}
	host = parsed.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	return host, parsed.Scheme, nil
}

// SetupDynamicProxyConfiguration is Server::setupDynamicProxyConfiguration():
// the routes of the Coolify dashboard on the Traefik or Caddy proxy of the
// Coolify host. Any other server removes the file.
func SetupDynamicProxyConfiguration(ctx context.Context, exec Executor, server *models.Server, options ProxyPagesOptions) error {
	dynamicPath := ProxyPath(server, options.BaseConfigPath) + "/dynamic"
	remove := options.InstanceFQDN == "" || (options.IsCloud && server.ID != 0) || !server.IsLocalhost()

	switch server.ProxyType() {
	case models.ProxyTraefik:
		file := dynamicPath + "/coolify.yaml"
		if remove {
			_, err := exec.Execute(ctx, []string{"rm -f " + file}, ExecOptions{})

			return err
		}
		host, scheme, err := dashboardHost(options.InstanceFQDN)
		if err != nil {
			return err
		}
		configuration, err := dashboardTraefikConfiguration(server, options, strings.Trim(host, "[]"), scheme)
		if err != nil {
			return err
		}
		_, err = exec.Execute(ctx, []string{
			"mkdir -p " + dynamicPath,
			"echo '" + base64Encode(configuration) + "' | base64 -d | tee " + file + " > /dev/null",
		}, ExecOptions{})

		return err
	case models.ProxyCaddy:
		file := dynamicPath + "/coolify.caddy"
		if remove {
			if _, err := exec.Execute(ctx, []string{"rm -f " + file}, ExecOptions{}); err != nil {
				return err
			}

			return ReloadCaddy(ctx, exec)
		}
		host, scheme, err := dashboardHost(options.InstanceFQDN)
		if err != nil {
			return err
		}
		siteAddress := dashboardCaddySiteAddress(options.ForceHTTPS, scheme, host)
		caddyFile := "\n" + siteAddress + " {\n    encode zstd gzip\n    handle /app/* {\n        reverse_proxy coolify:6001 {\n            stream_close_delay " + caddyStreamCloseDelay + "\n        }\n    }\n    handle /terminal/ws {\n        reverse_proxy coolify:6002 {\n            stream_close_delay " + caddyStreamCloseDelay + "\n        }\n    }\n    reverse_proxy coolify:8080\n}"
		if _, err := exec.Execute(ctx, []string{"echo '" + base64Encode(caddyFile) + "' | base64 -d | tee " + file + " > /dev/null"}, ExecOptions{}); err != nil {
			return err
		}

		return ReloadCaddy(ctx, exec)
	}

	return nil
}

// dashboardCaddySiteAddress is Server::dashboardCaddySiteAddress().
func dashboardCaddySiteAddress(forceHTTPS bool, scheme, host string) string {
	if scheme == "https" && !forceHTTPS {
		return "http://" + host + ", https://" + host
	}

	return scheme + "://" + host
}

func dashboardTraefikConfiguration(server *models.Server, options ProxyPagesOptions, host, scheme string) (string, error) {
	rule := func(suffix string) string { return "Host(`" + host + "`)" + suffix }
	router := func(entryPoint, service, ruleText string, middlewares []any, tls any) database.OrderedMap {
		entries := database.OrderedMap{}
		if middlewares != nil {
			entries = append(entries, database.Entry{Key: "middlewares", Value: middlewares})
		}
		entries = append(entries,
			database.Entry{Key: "entryPoints", Value: []any{entryPoint}},
			database.Entry{Key: "service", Value: service},
			database.Entry{Key: "rule", Value: ruleText},
		)
		if tls != nil {
			entries = append(entries, database.Entry{Key: "tls", Value: tls})
		}

		return entries
	}
	service := func(port string) database.OrderedMap {
		return database.OrderedMap{{Key: "loadBalancer", Value: database.OrderedMap{
			{Key: "servers", Value: []any{database.OrderedMap{{Key: "url", Value: "http://coolify:" + port}}}},
		}}}
	}

	httpMiddlewares := []any{"gzip"}
	if scheme == "https" && options.ForceHTTPS {
		httpMiddlewares = []any{"redirect-to-https"}
	}
	routers := database.OrderedMap{}
	routers.Set("coolify-http", router("http", "coolify", rule(""), httpMiddlewares, nil))
	routers.Set("coolify-reverb-ws", router("http", "coolify-reverb", rule(" && PathPrefix(`/app/`)"), nil, nil))
	routers.Set("coolify-terminal-ws", router("http", "coolify-terminal", rule(" && PathPrefix(`/terminal/ws`)"), nil, nil))

	if scheme == "https" {
		var tls any = database.OrderedMap{}
		if resolver := server.TraefikCertificateResolver(nil); resolver != nil {
			tls = database.OrderedMap{{Key: "certresolver", Value: *resolver}}
		}
		routers.Set("coolify-https", router("https", "coolify", rule(""), []any{"gzip"}, tls))
		routers.Set("coolify-reverb-wss", router("https", "coolify-reverb", rule(" && PathPrefix(`/app/`)"), nil, tls))
		routers.Set("coolify-terminal-wss", router("https", "coolify-terminal", rule(" && PathPrefix(`/terminal/ws`)"), nil, tls))
	}

	configuration := database.OrderedMap{{Key: "http", Value: database.OrderedMap{
		{Key: "middlewares", Value: database.OrderedMap{
			{Key: "redirect-to-https", Value: database.OrderedMap{{Key: "redirectscheme", Value: database.OrderedMap{{Key: "scheme", Value: "https"}}}}},
			{Key: "gzip", Value: database.OrderedMap{{Key: "compress", Value: true}}},
		}},
		{Key: "routers", Value: routers},
		{Key: "services", Value: database.OrderedMap{
			{Key: "coolify", Value: service("8080")},
			{Key: "coolify-reverb", Value: service("6001")},
			{Key: "coolify-terminal", Value: service("6002")},
		}},
	}}}
	dumped, err := database.DumpYAML(configuration, 2, 12)
	if err != nil {
		return "", fmt.Errorf("dump the dashboard configuration: %w", err)
	}

	return "# This file is automatically generated by Coolify.\n" +
		"# Do not edit it manually (only if you know what are you doing).\n\n" + dumped, nil
}
