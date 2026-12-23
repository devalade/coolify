package deploy

import (
	"strconv"
	"strings"

	"app/internal/compose"
)

// generateLabelsApplication is generateLabelsApplication(): the proxy labels of
// the container, followed by the Coolify labels of every container.
func (e *Engine) generateLabelsApplication() []string {
	labels := e.proxyLabels()
	labels = e.useDestinationNetworkInCaddyLabels(labels)
	if preview := e.e07Preview(); preview != nil {
		labels = append(labels, e.App.PreviewCustomLabels...)
	}
	if e.App.Settings.IsContainerLabelEscape {
		for index, label := range labels {
			labels[index] = e01EscapeDollarSign(label)
		}
	}

	return append(labels, e.defaultLabels()...)
}

// ProxyLabelsForApplication is generateLabelsApplication($application) without
// a preview: the Traefik and Caddy labels of the domains of an application. A
// read-only application stores them as its custom labels.
func ProxyLabelsForApplication(app Application, server Server, destination Destination) []string {
	engine := &Engine{App: app, Server: server, Destination: destination}

	return engine.proxyLabels()
}

// proxyLabels are the router, middleware and service labels of the domains.
func (e *Engine) proxyLabels() []string {
	ports := e.mainPorts()
	var onlyPort *int
	if len(ports) > 0 {
		if value, err := strconv.Atoi(ports[0]); err == nil {
			onlyPort = &value
		}
	}

	labels := []string{}
	domains := e01SplitList(e.e07Domains())
	uuid := e.App.UUID
	noindexDomains := e.App.NoindexDomains
	domainPortOverrides := e.App.DomainPortOverrides
	preview := e.e07Preview()
	if preview != nil {
		uuid = e01ApplyPreviewSuffix(uuid, preview.PullRequestID)
		// Previews are ephemeral: every domain is noindex.
		noindexDomains = domains
		domainPortOverrides = preview.DomainPortOverrides
	}
	if len(domains) > 0 {
		traefik := compose.TraefikLabels{
			UUID:                uuid,
			Domains:             domains,
			ForceHTTPS:          e.App.Settings.ForceHTTPS,
			OnlyPort:            onlyPort,
			GzipEnabled:         e.App.Settings.Gzip,
			StripprefixEnabled:  e.App.Settings.Stripprefix,
			RedirectDirection:   e.App.Redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: domainPortOverrides,
			CertificateResolver: e.Server.Settings.TraefikCertificateResolver,
			PermanentRedirect:   e.App.Settings.PermanentRedirect,
			BasicAuth:           e.App.HTTPBasicAuth.forTraefik(),
		}
		caddy := compose.CaddyLabels{
			UUID:                uuid,
			Network:             e.Destination.Network,
			Domains:             domains,
			ForceHTTPS:          e.App.Settings.ForceHTTPS,
			OnlyPort:            onlyPort,
			GzipEnabled:         e.App.Settings.Gzip,
			StripprefixEnabled:  e.App.Settings.Stripprefix,
			RedirectDirection:   e.App.Redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: domainPortOverrides,
			IsTrafficAnalytics:  e.Server.Settings.IsTrafficAnalyticsEnabled,
			SupportsLogAppend:   e.Server.Settings.CaddySupportsLogAppend,
			PermanentRedirect:   e.App.Settings.PermanentRedirect,

			BasicAuth:                  e.App.HTTPBasicAuth.forCaddy(e.Server.Settings.CaddySupportsArgon2idBasicAuth),
			SupportsBasicAuthDirective: e.Server.Settings.CaddySupportsBasicAuth,
		}

		if e.Server.Settings.GenerateExactLabels {
			switch e.Server.Proxy {
			case "CADDY":
				labels = append(labels, compose.FQDNLabelsForCaddy(caddy)...)
			default:
				labels = append(labels, compose.FQDNLabelsForTraefik(traefik)...)
			}
		} else {
			labels = append(labels, compose.FQDNLabelsForTraefik(traefik)...)
			labels = append(labels, compose.FQDNLabelsForCaddy(caddy)...)
		}
		labels = e06RawRedirectReplacement(labels)
	}

	return labels
}

// useDestinationNetworkInCaddyLabels swaps the network of the labels when a
// destination differs from the primary network of the application. The core
// model has one destination, so it is the identity.
func (e *Engine) useDestinationNetworkInCaddyLabels(labels []string) []string {
	return labels
}

// defaultLabels is defaultLabels() for an application.
func (e *Engine) defaultLabels() []string {
	return []string{
		"coolify.managed=true",
		"coolify.version=" + e.Versions.Coolify,
		"coolify.applicationUuid=" + e.App.UUID,
		"coolify.type=application",
		"coolify.name=" + e01Slug(e.App.UUID),
		"coolify.resourceName=" + e01Slug(e.App.Name),
		"coolify.projectName=" + e01Slug(e.App.Environment.ProjectName),
		"coolify.serviceName=" + e01Slug(e.App.Name),
		"coolify.environmentName=" + e01Slug(e.App.Environment.Name),
		"coolify.pullRequestId=" + strconv.Itoa(int(e.Deployment.PullRequestID)),
	}
}

// mainPorts is main_port(): the ports that the container exposes.
func (e *Engine) mainPorts() []string {
	if e.App.Settings.IsStatic {
		return []string{"80"}
	}

	return e01SplitList(e.App.PortsExposes)
}

// portsMappings are the host port mappings.
func (e *Engine) portsMappings() []string {
	return e01SplitList(e.App.PortsMappings)
}

// customNetworkAliases is custom_network_aliases_array.
func (e *Engine) customNetworkAliases() []string {
	return e.App.CustomNetworkAliases
}

// fqdnValue is the COOLIFY_URL value that set_coolify_variables() writes: the
// domains of the application comma joined, each without its port
// (Url::withPort(null)).
func (e *Engine) fqdnValue() string {
	domains := e01SplitList(e.e07Domains())
	urls := make([]string, 0, len(domains))
	for _, domain := range domains {
		urls = append(urls, e02WithoutPort(domain))
	}

	return strings.Join(urls, ",")
}

// hostsFromFqdn is hostsFromFqdn(): the host names of the domains, without
// scheme, port or path.
func (e *Engine) hostsFromFqdn() string {
	hosts := make([]string, 0)
	for _, domain := range e01SplitList(e.e07Domains()) {
		hosts = append(hosts, e01HostOf(domain))
	}

	return strings.Join(hosts, ",")
}

// e01HostOf reads the host of a domain the way the PHP Url helper does.
func e01HostOf(domain string) string {
	value := strings.TrimSpace(domain)
	if index := strings.Index(value, "://"); index >= 0 {
		value = value[index+3:]
	}
	if index := strings.IndexAny(value, "/?#"); index >= 0 {
		value = value[:index]
	}
	if index := strings.LastIndex(value, "@"); index >= 0 {
		value = value[index+1:]
	}
	if strings.HasPrefix(value, "[") {
		if end := strings.Index(value, "]"); end >= 0 {
			return value[1:end]
		}
	}
	if index := strings.LastIndex(value, ":"); index >= 0 && !strings.Contains(value[index+1:], ":") {
		value = value[:index]
	}

	return value
}

// active is the condition of fqdnLabelsFor*(): basic auth is on and both the
// user name and the password exist.
func (a HTTPBasicAuth) active() bool {
	return a.Enabled && a.Username != nil && a.Password != nil
}

// forTraefik is the basic auth of the Traefik labels, always bcrypt.
func (a HTTPBasicAuth) forTraefik() *compose.BasicAuth {
	if !a.active() {
		return nil
	}

	return &compose.BasicAuth{Username: *a.Username, Password: *a.Password, BcryptCost: a.BcryptCost}
}

// forCaddy is the basic auth of the Caddy labels: Argon2id when the application
// asks for it and the proxy knows it (usesArgon2idBasicAuth()), else bcrypt.
func (a HTTPBasicAuth) forCaddy(proxySupportsArgon2id bool) *compose.BasicAuth {
	auth := a.forTraefik()
	if auth == nil {
		return nil
	}
	if a.Argon2id && proxySupportsArgon2id {
		auth.Argon2id = &compose.Argon2idOptions{MemoryCost: uint32(a.Argon2idMemoryCost), TimeCost: uint32(a.Argon2idTimeCost)}
	}

	return auth
}

// ApplicationLabels are the labels that generate_compose_file() writes for the
// container of the deployment: the proxy labels, then the Coolify labels.
func (e *Engine) ApplicationLabels() []string {
	return e.generateLabelsApplication()
}
