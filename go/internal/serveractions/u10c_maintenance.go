package serveractions

// This file ports the maintenance pages of the proxy: the HasMaintenancePage
// trait (routes, Traefik routers and Caddy sites of a resource) and
// Server::setupMaintenancePages with the configuration it writes. A resource in
// maintenance mode keeps its containers; the proxy answers its domains with the
// maintenance page and status 503.

import (
	"context"
	_ "embed"
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/database"
	"app/internal/proxy"
	"app/models"
)

// defaultMaintenancePage is view('proxy.maintenance-page')->render().
//
//go:embed templates/proxy-maintenance-page.html
var defaultMaintenancePage string

// MaintenanceDomain is one entry of HasMaintenancePage::maintenanceDomains().
type MaintenanceDomain struct {
	URL        string
	ForceHTTPS bool
}

// MaintenanceResource is an application or a service in maintenance mode, with
// the values that the trait reads.
type MaintenanceResource struct {
	UUID string
	// Page is the custom page HTML; blank means the Coolify page.
	Page string
	// Domains are maintenanceDomains().
	Domains []MaintenanceDomain
	// HasLabels is maintenanceProxyLabels() !== null: the user edits the proxy
	// labels, so the routes come from them and not from the domains.
	HasLabels bool
	Labels    []string
}

// MaintenanceTraefikRouter is one element of maintenanceTraefikRouters().
type MaintenanceTraefikRouter struct {
	Name string
	Rule string
	// EntryPoints is nil when the router has none, which PHP leaves out.
	EntryPoints []string
	// TLS is nil without TLS.
	TLS      database.OrderedMap
	Priority int
}

// MaintenanceCaddySite is one element of maintenanceCaddySites().
type MaintenanceCaddySite struct {
	Address string
	Path    string
}

type maintenanceRoute struct {
	scheme, host, path string
}

var (
	maintenanceHostPattern = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	maintenancePathPattern = regexp.MustCompile(`^/[A-Za-z0-9/._~%-]*$`)
	maintenanceURLPattern  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://([^/?#]*)([^?#]*)`)

	maintenanceRouterLabel  = regexp.MustCompile(`^traefik\.http\.routers\.([A-Za-z0-9_-]+)\.(.+)$`)
	maintenanceCaddyKey     = regexp.MustCompile(`^caddy(_\d+)?$`)
	maintenanceCaddyAddress = regexp.MustCompile(`^[A-Za-z0-9.*:/_\[\], -]+$`)
	maintenanceCaddyPath    = regexp.MustCompile(`^/[A-Za-z0-9/._~%*-]*$`)
	maintenanceNumeric      = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r\v\f]*$`)
)

// PageFile is maintenancePageFile().
func (r MaintenanceResource) PageFile() string {
	return "maintenance-" + r.UUID + ".html"
}

// PageHTML is maintenancePageHtml(): the custom page, or the Coolify page.
func (r MaintenanceResource) PageHTML() string {
	if strings.TrimSpace(r.Page) != "" {
		return r.Page
	}

	return defaultMaintenancePage
}

// parseMaintenanceURL reads scheme, host and path of a domain the way
// Url::fromString does with parse_url(). It reports false for a domain that
// PHP cannot parse or that fails the checks of maintenanceRoutes().
func parseMaintenanceURL(raw string) (maintenanceRoute, bool) {
	matches := maintenanceURLPattern.FindStringSubmatch(strings.Trim(raw, " \t\n\r\x00\x0B"))
	if matches == nil {
		return maintenanceRoute{}, false
	}
	scheme, authority, path := matches[1], matches[2], matches[3]
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	host := authority
	if !strings.HasPrefix(authority, "[") {
		if colon := strings.LastIndex(authority, ":"); colon >= 0 {
			host = authority[:colon]
			port := authority[colon+1:]
			if port != "" {
				number, err := strconv.Atoi(port)
				if err != nil || number > 65535 {
					return maintenanceRoute{}, false
				}
			}
		}
	}
	if path == "" {
		path = "/"
	}
	if (scheme != "http" && scheme != "https") || !maintenanceHostPattern.MatchString(host) || !maintenancePathPattern.MatchString(path) {
		return maintenanceRoute{}, false
	}

	return maintenanceRoute{scheme: scheme, host: host, path: path}, true
}

// routes is maintenanceRoutes(): the domains that pass the host and path
// checks, once each, with the force HTTPS flag of their first occurrence.
func (r MaintenanceResource) routes() []maintenanceRoute {
	routes := []maintenanceRoute{}
	seen := map[string]bool{}
	for _, domain := range r.Domains {
		route, ok := parseMaintenanceURL(domain.URL)
		if !ok {
			continue
		}
		key := route.scheme + "://" + route.host + route.path
		if seen[key] {
			continue
		}
		seen[key] = true
		routes = append(routes, route)
	}

	return routes
}

// routeForceHTTPS is the force_https value that PHP carries with a route: the
// one of its first domain.
func (r MaintenanceResource) routeForceHTTPS(route maintenanceRoute) bool {
	for _, domain := range r.Domains {
		parsed, ok := parseMaintenanceURL(domain.URL)
		if ok && parsed == route {
			return domain.ForceHTTPS
		}
	}

	return false
}

// TraefikRouters is maintenanceTraefikRouters().
func (r MaintenanceResource) TraefikRouters() []MaintenanceTraefikRouter {
	if r.HasLabels {
		return maintenanceTraefikRoutersFromLabels(r.Labels)
	}

	routers := []MaintenanceTraefikRouter{}
	for index, route := range r.routes() {
		rule := "Host(`" + route.host + "`) && PathPrefix(`" + route.path + "`)"
		router := MaintenanceTraefikRouter{Name: strconv.Itoa(index) + "-http", Rule: rule, EntryPoints: []string{"http"}, Priority: len(rule) + 1}
		routers = append(routers, router)
		if route.scheme == "https" {
			secure := router
			secure.Name = strconv.Itoa(index) + "-https"
			secure.EntryPoints = []string{"https"}
			secure.TLS = database.OrderedMap{{Key: "certResolver", Value: "letsencrypt"}}
			routers = append(routers, secure)
		}
	}

	return routers
}

// CaddySites is maintenanceCaddySites().
func (r MaintenanceResource) CaddySites() []MaintenanceCaddySite {
	if r.HasLabels {
		return maintenanceCaddySitesFromLabels(r.Labels)
	}

	sites := []MaintenanceCaddySite{}
	for _, route := range r.routes() {
		sites = append(sites, MaintenanceCaddySite{
			Address: caddySiteAddress(route.scheme, route.host, r.routeForceHTTPS(route)),
			Path:    route.path + "*",
		})
	}

	return sites
}

// caddySiteAddress is the PHP helper of the same name.
func caddySiteAddress(scheme, host string, forceHTTPS bool) string {
	if scheme == "https" && !forceHTTPS {
		return "http://" + host + ", https://" + host
	}

	return scheme + "://" + host
}

// labelValue is one `key=value` label; the order of first appearance is kept.
type labelValue struct {
	key, value string
}

// maintenanceLabelValues is maintenanceLabelValues(): the `key=value` labels,
// a later label with the same key replaces the value in place.
func maintenanceLabelValues(labels []string) []labelValue {
	values := []labelValue{}
	for _, label := range labels {
		label = strings.Trim(label, " \t\n\r\x00\x0B")
		if !strings.Contains(label, "=") || strings.HasPrefix(label, "#") {
			continue
		}
		key, value, _ := strings.Cut(label, "=")
		key = strings.Trim(key, " \t\n\r\x00\x0B")
		replaced := false
		for index := range values {
			if values[index].key == key {
				values[index].value = value
				replaced = true

				break
			}
		}
		if !replaced {
			values = append(values, labelValue{key: key, value: value})
		}
	}

	return values
}

func lookupLabel(values []labelValue, key string) (string, bool) {
	for _, entry := range values {
		if entry.key == key {
			return entry.value, true
		}
	}

	return "", false
}

// phpBlank is blank() of a string.
func phpBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// phpIntFromNumeric is (int) of a string that is_numeric() accepts.
func phpIntFromNumeric(value string) (int, bool) {
	if !maintenanceNumeric.MatchString(value) {
		return 0, false
	}
	trimmed := strings.Trim(value, " \t\n\r\v\f")
	if number, err := strconv.Atoi(strings.TrimPrefix(trimmed, "+")); err == nil {
		return number, true
	}
	number, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0, false
	}

	return int(number), true
}

type labelRouter struct {
	name    string
	options []labelValue
}

// maintenanceTraefikRoutersFromLabels is maintenanceTraefikRoutersFromLabels():
// one maintenance router per router of the labels, with the same rule.
func maintenanceTraefikRoutersFromLabels(labels []string) []MaintenanceTraefikRouter {
	values := maintenanceLabelValues(labels)
	if enable, ok := lookupLabel(values, "traefik.enable"); ok && strings.EqualFold(enable, "false") {
		return []MaintenanceTraefikRouter{}
	}

	routers := []*labelRouter{}
	for _, entry := range values {
		matches := maintenanceRouterLabel.FindStringSubmatch(entry.key)
		if matches == nil {
			continue
		}
		var router *labelRouter
		for _, candidate := range routers {
			if candidate.name == matches[1] {
				router = candidate

				break
			}
		}
		if router == nil {
			router = &labelRouter{name: matches[1]}
			routers = append(routers, router)
		}
		router.options = append(router.options, labelValue{key: matches[2], value: entry.value})
	}

	result := []MaintenanceTraefikRouter{}
	for _, router := range routers {
		rule, _ := lookupLabel(router.options, "rule")
		if phpBlank(rule) {
			continue
		}
		// array_change_key_case: a later key with the same lower-case name wins.
		options := []labelValue{}
		for _, option := range router.options {
			lowered := strings.ToLower(option.key)
			replaced := false
			for index := range options {
				if options[index].key == lowered {
					options[index].value = option.value
					replaced = true

					break
				}
			}
			if !replaced {
				options = append(options, labelValue{key: lowered, value: option.value})
			}
		}

		var tls database.OrderedMap
		hasTLSKey := false
		for _, option := range options {
			if strings.HasPrefix(option.key, "tls.") {
				hasTLSKey = true
			}
		}
		tlsFlag, _ := lookupLabel(options, "tls")
		if hasTLSKey || strings.ToLower(tlsFlag) == "true" {
			if resolver, _ := lookupLabel(options, "tls.certresolver"); !phpBlank(resolver) {
				tls = database.OrderedMap{{Key: "certResolver", Value: resolver}}
			} else {
				tlsOptions, ok := lookupLabel(options, "tls.options")
				if !ok {
					tlsOptions = "default"
				}
				tls = database.OrderedMap{{Key: "options", Value: tlsOptions}}
			}
		}

		var entryPoints []string
		if value, _ := lookupLabel(options, "entrypoints"); !phpBlank(value) {
			entryPoints = []string{}
			for _, part := range strings.Split(value, ",") {
				part = strings.Trim(part, " \t\n\r\x00\x0B")
				if part != "" && part != "0" {
					entryPoints = append(entryPoints, part)
				}
			}
		}

		priority := len(rule)
		if value, _ := lookupLabel(options, "priority"); value != "" {
			if number, ok := phpIntFromNumeric(value); ok {
				priority = number
			}
		}

		result = append(result, MaintenanceTraefikRouter{Name: router.name, Rule: rule, EntryPoints: entryPoints, TLS: tls, Priority: priority + 1})
	}

	return result
}

// maintenanceCaddySitesFromLabels is maintenanceCaddySitesFromLabels(): the
// site addresses of the `caddy` and `caddy_N` labels with their handle path.
func maintenanceCaddySitesFromLabels(labels []string) []MaintenanceCaddySite {
	values := maintenanceLabelValues(labels)
	sites := []MaintenanceCaddySite{}
	for _, entry := range values {
		if !maintenanceCaddyKey.MatchString(entry.key) {
			continue
		}
		address := strings.Trim(entry.value, " \t\n\r\x00\x0B")
		path, ok := lookupLabel(values, entry.key+".handle_path")
		if !ok {
			path, _ = lookupLabel(values, entry.key+".handle")
		}
		path = strings.Trim(path, " \t\n\r\x00\x0B")
		// PHP `?:` also replaces the string "0".
		if path == "" || path == "0" {
			path = "/*"
		}
		// The values go into the Caddyfile as plain text.
		if !maintenanceCaddyAddress.MatchString(address) || !maintenanceCaddyPath.MatchString(path) {
			continue
		}
		sites = append(sites, MaintenanceCaddySite{Address: address, Path: path})
	}

	return sites
}

// DecodeBase64EncodedLabels is decodeBase64EncodedLabels(): custom labels are
// stored as base64, and an older save may have encoded them more than once.
// It reports false when the value is not base64 or not UTF-8.
func DecodeBase64EncodedLabels(value string) (string, bool) {
	decoded, ok := decodeStrictBase64(value)
	if !ok {
		return "", false
	}
	labels := decoded

	for decoded != "" {
		next, ok := decodeStrictBase64(decoded)
		if !ok {
			break
		}
		decoded = next
		if utf8.ValidString(decoded) {
			onlyLabels := true
			for _, line := range splitLines(decoded) {
				if line != "" && (!strings.Contains(line, "=") || strings.HasPrefix(line, "=")) {
					onlyLabels = false
				}
			}
			if onlyLabels {
				labels = decoded
			}
		}
	}
	if !utf8.ValidString(labels) {
		return "", false
	}

	return labels, true
}

// decodeStrictBase64 is base64_decode($value, true) for a value that
// isBase64Encoded() accepts: re-encoding gives the same string.
func decodeStrictBase64(value string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || base64.StdEncoding.EncodeToString(decoded) != value {
		return "", false
	}

	return string(decoded), true
}

var lineBreak = regexp.MustCompile(`\r\n|\n|\r`)

func splitLines(value string) []string {
	return lineBreak.Split(value, -1)
}

// MaintenanceLabels is Application::maintenanceProxyLabels() for the stored
// custom labels: nil when the labels are not edited by the user.
func MaintenanceLabels(customLabels string) []string {
	labels := customLabels
	if decoded, ok := DecodeBase64EncodedLabels(customLabels); ok {
		labels = decoded
	}

	return splitLines(labels)
}

// supportsMaintenance reports whether the proxy can show a maintenance page:
// Traefik or Caddy outside a Swarm.
func supportsMaintenance(server *models.Server) bool {
	return !server.IsSwarm() && (server.ProxyType() == models.ProxyTraefik || server.ProxyType() == models.ProxyCaddy)
}

// MaintenanceTraefikConfiguration is Server::maintenanceTraefikConfiguration():
// routers with the rules of the resources and a higher priority, that answer
// 503 and let the errors middleware add the page. It returns false when no
// resource has a route.
func MaintenanceTraefikConfiguration(resources []MaintenanceResource) (string, bool, error) {
	routers := database.OrderedMap{}
	middlewares := database.OrderedMap{}
	for _, resource := range resources {
		routes := resource.TraefikRouters()
		if len(routes) == 0 {
			continue
		}
		middleware := "coolify-maintenance-" + resource.UUID
		middlewares.Set(middleware, database.OrderedMap{{Key: "errors", Value: database.OrderedMap{
			{Key: "status", Value: []any{"503"}},
			{Key: "service", Value: "coolify-maintenance-pages"},
			{Key: "query", Value: "/" + resource.PageFile()},
		}}})
		for _, route := range routes {
			router := database.OrderedMap{}
			if route.EntryPoints != nil {
				entryPoints := []any{}
				for _, entryPoint := range route.EntryPoints {
					entryPoints = append(entryPoints, entryPoint)
				}
				router = append(router, database.Entry{Key: "entryPoints", Value: entryPoints})
			}
			router = append(router,
				database.Entry{Key: "rule", Value: route.Rule},
				database.Entry{Key: "service", Value: "coolify-maintenance-noop"},
				database.Entry{Key: "middlewares", Value: []any{"coolify-maintenance-headers", middleware}},
				database.Entry{Key: "priority", Value: route.Priority},
			)
			if route.TLS != nil {
				router = append(router, database.Entry{Key: "tls", Value: route.TLS})
			}
			routers.Set("coolify-maintenance-"+resource.UUID+"-"+route.Name, router)
		}
	}
	if len(routers) == 0 {
		return "", false, nil
	}

	middlewares.Set("coolify-maintenance-headers", database.OrderedMap{{Key: "headers", Value: database.OrderedMap{
		{Key: "customResponseHeaders", Value: database.OrderedMap{{Key: "Retry-After", Value: "300"}}},
	}}})
	dumped, err := database.DumpYAML(database.OrderedMap{{Key: "http", Value: database.OrderedMap{
		{Key: "routers", Value: routers},
		{Key: "middlewares", Value: middlewares},
		{Key: "services", Value: database.OrderedMap{
			// No servers: Traefik answers 503 and the errors middleware adds the page.
			{Key: "coolify-maintenance-noop", Value: database.OrderedMap{{Key: "loadBalancer", Value: database.OrderedMap{{Key: "servers", Value: database.OrderedMap{}}}}}},
			{Key: "coolify-maintenance-pages", Value: database.OrderedMap{{Key: "loadBalancer", Value: database.OrderedMap{
				{Key: "servers", Value: []any{database.OrderedMap{{Key: "url", Value: "http://" + proxy.E14ProxyErrorPageContainer + ":80"}}}},
			}}}},
		}},
	}}}, 2, 12)
	if err != nil {
		return "", false, err
	}

	return "# This file is generated by Coolify, do not edit it manually.\n\n" + dumped, true, nil
}

// CaddyBaseCaddyfile is Server::caddyBaseCaddyfile(): the base Caddyfile of
// caddy-docker-proxy. A maintenance block uses the same site address as the
// resource labels, so caddy-docker-proxy merges both into one site block. Its
// named matcher has the same path as the resource handle, so Caddy runs it first.
func CaddyBaseCaddyfile(resources []MaintenanceResource) string {
	type site struct {
		address string
		blocks  []string
	}
	sites := []*site{}
	for _, resource := range resources {
		for index, caddySite := range resource.CaddySites() {
			matcher := "@coolify-maintenance-" + resource.UUID + "-" + strconv.Itoa(index)
			block := strings.Join([]string{
				"\t" + matcher + " path " + caddySite.Path,
				"\thandle " + matcher + " {",
				"\t\treverse_proxy " + proxy.E14ProxyErrorPageContainer + ":80 {",
				"\t\t\trewrite /" + resource.PageFile(),
				"\t\t\theader_down Retry-After 300",
				"\t\t\thandle_response {",
				"\t\t\t\tcopy_response 503",
				"\t\t\t}",
				"\t\t}",
				"\t}",
			}, "\n")
			var target *site
			for _, candidate := range sites {
				if candidate.address == caddySite.Address {
					target = candidate

					break
				}
			}
			if target == nil {
				target = &site{address: caddySite.Address}
				sites = append(sites, target)
			}
			target.blocks = append(target.blocks, block)
		}
	}

	caddyfile := "import /dynamic/*.caddy"
	for _, entry := range sites {
		caddyfile += "\n\n" + entry.address + " {\n" + strings.Join(entry.blocks, "\n") + "\n}"
	}

	return caddyfile + "\n"
}

// SetupMaintenancePages is Server::setupMaintenancePages(): it writes the
// maintenance page of every resource in maintenance mode on the server, removes
// the pages of other resources, starts or removes the error page container, and
// writes the Traefik configuration or the base Caddyfile that shows the pages.
// Swarm servers are not supported.
func SetupMaintenancePages(ctx context.Context, exec Executor, server *models.Server, resources []MaintenanceResource, options ProxyPagesOptions) error {
	if !supportsMaintenance(server) {
		return nil
	}

	path := ProxyErrorPagesPath(options.BaseConfigPath)
	keep := ""
	for _, resource := range resources {
		keep += "! -name '" + resource.PageFile() + "' "
	}
	if _, err := exec.Execute(ctx, []string{
		"mkdir -p " + path,
		"find " + path + " -maxdepth 1 -name 'maintenance-*.html' " + keep + "-delete",
	}, ExecOptions{}); err != nil {
		return err
	}

	// The container is removed only when no resource uses it, and the resources
	// are the ones that this setup writes.
	options.HasMaintenanceResources = func(context.Context) (bool, error) {
		return len(resources) > 0, nil
	}
	if err := SetupProxyErrorPageContainer(ctx, exec, server, options); err != nil {
		return err
	}

	for _, resource := range resources {
		if err := UploadProxyFile(ctx, exec, options, path+"/"+resource.PageFile(), resource.PageHTML()); err != nil {
			return err
		}
	}

	dynamicPath := ProxyPath(server, options.BaseConfigPath) + "/dynamic"
	if _, err := exec.Execute(ctx, []string{"mkdir -p " + dynamicPath}, ExecOptions{}); err != nil {
		return err
	}
	if server.ProxyType() == models.ProxyTraefik {
		file := dynamicPath + "/coolify-maintenance.yaml"
		configuration, ok, err := MaintenanceTraefikConfiguration(resources)
		if err != nil {
			return err
		}
		if !ok {
			_, err := exec.Execute(ctx, []string{"rm -f " + file}, ExecOptions{})

			return err
		}

		return UploadProxyFile(ctx, exec, options, file, configuration)
	}

	// caddy-docker-proxy reads the base Caddyfile again on its next poll.
	return UploadProxyFile(ctx, exec, options, dynamicPath+"/Caddyfile", CaddyBaseCaddyfile(resources))
}
