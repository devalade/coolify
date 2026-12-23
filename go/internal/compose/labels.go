package compose

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// coolifyVersion is the version that the parser stamps on the labels.
// CoolifyVersion is the version that the parser stamps on the labels.
const CoolifyVersion = "4.0.0-beta.420.7"

const coolifyVersion = CoolifyVersion

// traefikGzipMiddleware is the shared compression middleware of Coolify.
const traefikGzipMiddleware = "gzip-no-media"

// caddyStreamCloseDelay is the stream_close_delay of the Caddy reverse proxy.
const caddyStreamCloseDelay = "24h"

// traefikGzipExcludedContentTypes are the media types that Coolify never compresses.
var traefikGzipExcludedContentTypes = []string{
	"text/event-stream",
	"video/mp4", "video/webm", "video/ogg", "video/quicktime", "video/x-matroska", "video/x-msvideo",
	"video/mpeg", "video/mp2t", "video/3gpp", "video/x-m4v", "video/x-flv",
	"audio/mpeg", "audio/mp4", "audio/aac", "audio/ogg", "audio/opus", "audio/webm", "audio/wav",
	"audio/x-wav", "audio/flac", "audio/x-m4a",
	"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif",
	"application/pdf", "application/octet-stream", "application/zip", "application/gzip",
	"application/x-gzip", "application/zstd", "application/x-7z-compressed", "application/x-rar-compressed",
	"application/x-bzip2", "application/x-xz", "application/x-tar",
}

// defaultLabels are the labels that every Coolify container carries.
func defaultLabels(uuid string, name string, projectName string, resourceName string, environment string, pullRequestID int, resourceType string, subType string, subUUID string, subName string) []string {
	labels := []string{
		"coolify.managed=true",
		"coolify.version=" + coolifyVersion,
		"coolify." + resourceType + "Uuid=" + uuid,
		"coolify.type=" + resourceType,
		"coolify.name=" + slug(name, "-"),
		"coolify.resourceName=" + slug(resourceName, "-"),
		"coolify.projectName=" + slug(projectName, "-"),
		"coolify.serviceName=" + slug(subName, "-"),
		"coolify.environmentName=" + slug(environment, "-"),
		"coolify.pullRequestId=" + strconv.Itoa(pullRequestID),
	}
	if resourceType == "service" {
		if subUUID != "" {
			labels = append(labels, "coolify.service.subUuid="+subUUID)
		}
		if subType != "" {
			labels = append(labels, "coolify.service.subType="+subType)
		}
		if subName != "" {
			labels = append(labels, "coolify.service.subName="+slug(subName, "-"))
		}
	}

	return labels
}

// traefikServiceNameHash is the stable hash of a compose service name in
// Traefik router ids.
func traefikServiceNameHash(serviceName string) string {
	sum := md5.Sum([]byte(serviceName))

	return hex.EncodeToString(sum[:])[:4]
}

// traefikSafeServiceNameSegment is the label-safe segment of a compose service name.
func traefikSafeServiceNameSegment(serviceName string) string {
	var builder strings.Builder
	lastDash := false
	for _, char := range serviceName {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
			builder.WriteRune(char)
			lastDash = false
		default:
			if !lastDash && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			lastDash = true
		}
	}
	normalized := strings.Trim(builder.String(), "-")
	if normalized == "" {
		normalized = "service"
	}

	return normalized + "-" + traefikServiceNameHash(serviceName)
}

// addTraefikNetworkLabel adds the Docker network label unless the user set it.
func addTraefikNetworkLabel(labels []string, network string) []string {
	for _, label := range labels {
		key, _, _ := strings.Cut(label, "=")
		if key == "traefik.docker.network" {
			return labels
		}
	}

	return append(labels, "traefik.docker.network="+network)
}

// domainWithoutPort is a domain without its port, the key of a port override.
func domainWithoutPort(raw string) string {
	parts := parseURL(raw)
	if parts.Host == "" {
		return raw
	}
	result := parts.Host
	if parts.Scheme != "" {
		result = parts.Scheme + "://" + parts.Host
	}
	if parts.Path != "/" {
		result += parts.Path
	}

	return result
}

// isNoindexDomain compares a domain with the stored noindex flags, portless.
func isNoindexDomain(domain string, noindex []string) bool {
	target := domainWithoutPort(domain)
	for _, candidate := range noindex {
		if domainWithoutPort(candidate) == target {
			return true
		}
	}

	return false
}

// TraefikLabels are the options of fqdnLabelsForTraefik().
type TraefikLabels struct {
	UUID                string
	Domains             []string
	ForceHTTPS          bool
	OnlyPort            *int
	ServiceLabels       []string
	GzipEnabled         bool
	StripprefixEnabled  bool
	ServiceName         string
	Image               string
	RedirectDirection   string
	NoindexDomains      []string
	DomainPortOverrides map[string]int
	CertificateResolver string
	PermanentRedirect   bool
	// BasicAuth turns on the basicauth middleware, hashed with bcrypt.
	BasicAuth *BasicAuth
}

// FQDNLabelsForTraefik ports fqdnLabelsForTraefik(): the router, middleware and
// service labels of one container domain list.
func FQDNLabelsForTraefik(options TraefikLabels) []string {
	labels := &labelList{}
	labels.push("traefik.enable=true")
	if options.GzipEnabled {
		labels.push("traefik.http.middlewares." + traefikGzipMiddleware + ".compress.excludedcontenttypes=" + strings.Join(traefikGzipExcludedContentTypes, ","))
	}
	labels.push("traefik.http.middlewares.redirect-to-https.redirectscheme.scheme=https")
	redirectToHTTPS := "redirect-to-https"
	if options.PermanentRedirect {
		redirectToHTTPS = "redirect-to-https-permanent"
		labels.push(
			"traefik.http.middlewares.redirect-to-https-permanent.redirectscheme.scheme=https",
			"traefik.http.middlewares.redirect-to-https-permanent.redirectscheme.permanent=true",
		)
	}
	redirectPermanent := "false"
	if options.PermanentRedirect {
		redirectPermanent = "true"
	}

	basicAuthName := "http-basic-auth-" + options.UUID
	if options.BasicAuth != nil {
		labels.push(fmt.Sprintf("traefik.http.middlewares.%s.basicauth.users=%s:%s", basicAuthName, options.BasicAuth.Username, options.BasicAuth.passwordHash()))
	}

	middlewaresFromLabels := collectLabelMiddlewares(options.ServiceLabels)

	for loop, domain := range options.Domains {
		parts := parseURL(domain)
		host := parts.Host
		traefikHost := strings.Trim(host, "[]")
		path := parts.Path
		scheme := parts.Scheme
		portlessDomain := domainWithoutPort(domain)
		port := parts.Port
		if port == "" {
			if override, ok := options.DomainPortOverrides[portlessDomain]; ok {
				port = strconv.Itoa(override)
			}
		}
		if port == "" && options.OnlyPort != nil {
			port = strconv.Itoa(*options.OnlyPort)
		}
		httpLabel := fmt.Sprintf("http-%d-%s", loop, options.UUID)
		httpsLabel := fmt.Sprintf("https-%d-%s", loop, options.UUID)
		if options.ServiceName != "" {
			safe := traefikSafeServiceNameSegment(options.ServiceName)
			httpLabel = fmt.Sprintf("http-%d-%s-%s", loop, options.UUID, safe)
			httpsLabel = fmt.Sprintf("https-%d-%s-%s", loop, options.UUID, safe)
		}
		routerLabel := httpLabel
		if scheme == "https" {
			routerLabel = httpsLabel
		}
		ghost := strings.Contains(options.Image, "ghost")
		if ghost {
			labels.push(
				fmt.Sprintf("traefik.http.middlewares.redir-ghost-%s.redirectregex.regex=^%s/(.*)", options.UUID, path),
				fmt.Sprintf("traefik.http.middlewares.redir-ghost-%s.redirectregex.replacement=/$1", options.UUID),
				fmt.Sprintf("caddy_%d.handle_path.%d_redir-ghost-%s.handler=rewrite", loop, loop, options.UUID),
				fmt.Sprintf("caddy_%d.handle_path.%d_redir-ghost-%s.rewrite.regexp=^%s/(.*)", loop, loop, options.UUID, path),
				fmt.Sprintf("caddy_%d.handle_path.%d_redir-ghost-%s.rewrite.replacement=/$1", loop, loop, options.UUID),
			)
		}

		noindexName := fmt.Sprintf("%d-%s-noindex", loop, options.UUID)
		noindex := isNoindexDomain(domain, options.NoindexDomains)
		if noindex {
			labels.push(fmt.Sprintf("traefik.http.middlewares.%s.headers.customresponseheaders.X-Robots-Tag=noindex, nofollow", noindexName))
		}

		toWwwName := fmt.Sprintf("%d-%s-to-www", loop, options.UUID)
		toNonWwwName := fmt.Sprintf("%d-%s-to-non-www", loop, options.UUID)
		redirectToNonWww := []string{
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.regex=^(http|https)://www\\.(.+)", toNonWwwName),
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.replacement=$${1}://$${2}", toNonWwwName),
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.permanent=%s", toNonWwwName, redirectPermanent),
		}
		redirectToWww := []string{
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.regex=^(http|https)://(?:www\\.)?(.+)", toWwwName),
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.replacement=$${1}://www.$${2}", toWwwName),
			fmt.Sprintf("traefik.http.middlewares.%s.redirectregex.permanent=%s", toWwwName, redirectPermanent),
		}
		toWww := options.RedirectDirection == "www" && !strings.HasPrefix(host, "www.")
		toNonWww := options.RedirectDirection == "non-www" && strings.HasPrefix(host, "www.")

		middlewares := func(withStripprefix bool) []string {
			list := []string{}
			if withStripprefix && options.StripprefixEnabled && !ghost {
				labels.push(fmt.Sprintf("traefik.http.middlewares.%s-stripprefix.stripprefix.prefixes=%s", routerLabel, path))
				list = append(list, routerLabel+"-stripprefix")
			}
			if options.GzipEnabled {
				list = append(list, traefikGzipMiddleware)
			}
			if ghost {
				list = append(list, "redir-ghost-"+options.UUID)
			}
			if toNonWww {
				labels.push(redirectToNonWww...)
				list = append(list, toNonWwwName)
			}
			if toWww {
				labels.push(redirectToWww...)
				list = append(list, toWwwName)
			}
			if options.BasicAuth != nil {
				list = append(list, basicAuthName)
			}
			if noindex {
				list = append(list, noindexName)
			}
			list = append(list, middlewaresFromLabels...)

			return list
		}

		if scheme == "https" {
			labels.push(
				fmt.Sprintf("traefik.http.routers.%s.rule=Host(`%s`) && PathPrefix(`%s`)", httpsLabel, traefikHost, path),
				fmt.Sprintf("traefik.http.routers.%s.entryPoints=https", httpsLabel),
			)
			if port != "" {
				labels.push(
					fmt.Sprintf("traefik.http.routers.%s.service=%s", httpsLabel, httpsLabel),
					fmt.Sprintf("traefik.http.services.%s.loadbalancer.server.port=%s", httpsLabel, port),
				)
			}
			list := middlewares(path != "/")
			if len(list) > 0 {
				labels.push(fmt.Sprintf("traefik.http.routers.%s.middlewares=%s", httpsLabel, strings.Join(list, ",")))
			}
			labels.push(fmt.Sprintf("traefik.http.routers.%s.tls=true", httpsLabel))
			if options.CertificateResolver != "" {
				labels.push(fmt.Sprintf("traefik.http.routers.%s.tls.certresolver=%s", httpsLabel, options.CertificateResolver))
			}

			labels.push(
				fmt.Sprintf("traefik.http.routers.%s.rule=Host(`%s`) && PathPrefix(`%s`)", httpLabel, traefikHost, path),
				fmt.Sprintf("traefik.http.routers.%s.entryPoints=http", httpLabel),
			)
			if port != "" {
				labels.push(
					fmt.Sprintf("traefik.http.services.%s.loadbalancer.server.port=%s", httpLabel, port),
					fmt.Sprintf("traefik.http.routers.%s.service=%s", httpLabel, httpLabel),
				)
			}
			httpMiddlewares := list
			if options.ForceHTTPS {
				httpMiddlewares = nil
				if noindex {
					httpMiddlewares = append(httpMiddlewares, noindexName)
				}
				httpMiddlewares = append(httpMiddlewares, redirectToHTTPS)
			}
			if len(httpMiddlewares) > 0 {
				labels.push(fmt.Sprintf("traefik.http.routers.%s.middlewares=%s", httpLabel, strings.Join(httpMiddlewares, ",")))
			}

			continue
		}

		labels.push(
			fmt.Sprintf("traefik.http.routers.%s.rule=Host(`%s`) && PathPrefix(`%s`)", httpLabel, traefikHost, path),
			fmt.Sprintf("traefik.http.routers.%s.entryPoints=http", httpLabel),
		)
		if port != "" {
			labels.push(
				fmt.Sprintf("traefik.http.services.%s.loadbalancer.server.port=%s", httpLabel, port),
				fmt.Sprintf("traefik.http.routers.%s.service=%s", httpLabel, httpLabel),
			)
		}
		list := middlewares(path != "/")
		if len(list) > 0 {
			labels.push(fmt.Sprintf("traefik.http.routers.%s.middlewares=%s", httpLabel, strings.Join(list, ",")))
		}
	}

	sort.Strings(labels.items)

	return labels.items
}

// labelList collects labels in the order the parser pushes them.
type labelList struct {
	items []string
}

func (l *labelList) push(values ...string) {
	l.items = append(l.items, values...)
}

func collectLabelMiddlewares(labels []string) []string {
	seen := map[string]bool{}
	list := []string{}
	for _, label := range labels {
		if strings.Contains(label, "traefik.http.middlewares.") {
			rest := label[strings.Index(label, "traefik.http.middlewares.")+len("traefik.http.middlewares."):]
			name := rest
			if index := strings.IndexAny(rest, "=."); index >= 0 {
				name = rest[:index]
			}
			if name != "" && !seen[name] {
				seen[name] = true
				list = append(list, name)
			}
		}
		if strings.HasPrefix(label, "coolify.traefik.middlewares=") {
			for _, name := range strings.Split(strings.TrimPrefix(label, "coolify.traefik.middlewares="), ",") {
				if name != "" && !seen[name] {
					seen[name] = true
					list = append(list, name)
				}
			}
		}
	}

	return list
}

// CaddyLabels are the options of fqdnLabelsForCaddy().
type CaddyLabels struct {
	UUID                string
	Network             string
	Domains             []string
	ForceHTTPS          bool
	OnlyPort            *int
	PredefinedPort      *int
	ServiceLabels       []string
	GzipEnabled         bool
	StripprefixEnabled  bool
	ServiceName         string
	RedirectDirection   string
	NoindexDomains      []string
	DomainPortOverrides map[string]int
	IsTrafficAnalytics  bool
	SupportsLogAppend   bool
	PermanentRedirect   bool
	// BasicAuth adds the basic_auth directive, or basicauth on a Caddy that
	// predates the rename (SupportsBasicAuthDirective).
	BasicAuth                  *BasicAuth
	SupportsBasicAuthDirective bool
}

// FQDNLabelsForCaddy ports fqdnLabelsForCaddy(): the caddy-docker-proxy labels of one container.
func FQDNLabelsForCaddy(options CaddyLabels) []string {
	labels := []string{}
	if len(options.ServiceLabels) > 0 {
		labels = append(labels, "caddy_ingress_network="+options.UUID)
	} else {
		labels = append(labels, "caddy_ingress_network="+options.Network)
	}

	trafficAppKey := caddyTrafficAppKey(options.UUID, options.ServiceName)
	basicAuthHash := ""
	if options.BasicAuth != nil {
		basicAuthHash = options.BasicAuth.passwordHash()
	}

	for loop, domain := range options.Domains {
		parts := parseURL(domain)
		host := parts.Host
		path := parts.Path
		hostWithoutWww := strings.Replace(host, "www.", "", 1)
		scheme := parts.Scheme
		siteAddress := caddySiteAddress(scheme, host, options.ForceHTTPS)
		portlessDomain := domainWithoutPort(domain)
		port := parts.Port
		if port == "" {
			if override, ok := options.DomainPortOverrides[portlessDomain]; ok {
				port = strconv.Itoa(override)
			}
		}
		handle := "handle_path"
		if !options.StripprefixEnabled {
			handle = "handle"
		}
		if port == "" && options.OnlyPort != nil {
			port = strconv.Itoa(*options.OnlyPort)
		}
		if port == "" && options.PredefinedPort != nil {
			port = strconv.Itoa(*options.PredefinedPort)
		}
		labels = append(labels, fmt.Sprintf("caddy_%d=%s", loop, siteAddress))
		if isNoindexDomain(domain, options.NoindexDomains) {
			labels = append(labels,
				fmt.Sprintf("caddy_%d.header.0_-Server=", loop),
				fmt.Sprintf("caddy_%d.header.1_X-Robots-Tag=\"noindex, nofollow\"", loop),
			)
		} else {
			labels = append(labels, fmt.Sprintf("caddy_%d.header=-Server", loop))
		}
		labels = append(labels, fmt.Sprintf("caddy_%d.try_files={path} /index.html /index.php", loop))
		if port != "" {
			labels = append(labels, fmt.Sprintf("caddy_%d.%s.%d_reverse_proxy={{upstreams %s}}", loop, handle, loop, port))
		} else {
			labels = append(labels, fmt.Sprintf("caddy_%d.%s.%d_reverse_proxy={{upstreams}}", loop, handle, loop))
		}
		labels = append(labels, fmt.Sprintf("caddy_%d.%s.%d_reverse_proxy.stream_close_delay=%s", loop, handle, loop, caddyStreamCloseDelay))
		labels = append(labels, fmt.Sprintf("caddy_%d.%s=%s*", loop, handle, path))
		if options.GzipEnabled {
			labels = append(labels, fmt.Sprintf("caddy_%d.encode=zstd gzip", loop))
		}
		redirectScheme := "{scheme}"
		if options.ForceHTTPS {
			redirectScheme = scheme
		}
		redirectCode := ""
		if options.PermanentRedirect {
			redirectCode = " permanent"
		}
		if options.RedirectDirection == "www" && !strings.HasPrefix(host, "www.") {
			labels = append(labels, fmt.Sprintf("caddy_%d.redir=%s://www.%s{uri}%s", loop, redirectScheme, host, redirectCode))
		}
		if options.RedirectDirection == "non-www" && strings.HasPrefix(host, "www.") {
			labels = append(labels, fmt.Sprintf("caddy_%d.redir=%s://%s{uri}%s", loop, redirectScheme, hostWithoutWww, redirectCode))
		}
		if options.BasicAuth != nil {
			directive := "basicauth"
			if options.SupportsBasicAuthDirective {
				directive = "basic_auth"
			}
			if options.BasicAuth.Argon2id != nil {
				labels = append(labels, fmt.Sprintf("caddy_%d.%s=argon2id", loop, directive))
			}
			labels = append(labels, fmt.Sprintf("caddy_%d.%s.%s=\"%s\"", loop, directive, options.BasicAuth.Username, basicAuthHash))
		}
		if options.IsTrafficAnalytics {
			labels = append(labels,
				fmt.Sprintf("caddy_%d.log.output=file /traffic/access.log", loop),
				fmt.Sprintf("caddy_%d.log.output.roll_size=20MiB", loop),
				fmt.Sprintf("caddy_%d.log.output.roll_keep=5", loop),
				fmt.Sprintf("caddy_%d.log.output.roll_keep_for=168h", loop),
				fmt.Sprintf("caddy_%d.log.format=json", loop),
			)
			if options.SupportsLogAppend {
				labels = append(labels, fmt.Sprintf("caddy_%d.log_append=coolify_app_id %s", loop, trafficAppKey))
			}
		}
	}

	sort.Strings(labels)

	return labels
}

// caddySiteAddress is the Caddy site address of a domain.
func caddySiteAddress(scheme string, host string, forceHTTPS bool) string {
	if scheme == "https" && !forceHTTPS {
		return "http://" + host + ", https://" + host
	}

	return scheme + "://" + host
}

// caddyTrafficAppKey is the Sentinel grouping key of a container.
func caddyTrafficAppKey(uuid string, serviceName string) string {
	key := uuid
	if serviceName != "" {
		key = uuid + "-" + traefikSafeServiceNameSegment(serviceName)
	}

	var builder strings.Builder
	for _, char := range key {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9', char == '-':
			builder.WriteRune(char)
		default:
			builder.WriteByte('-')
		}
	}

	return builder.String()
}

// generateLogDrainConfiguration is generate_log_drain_configuration().
func generateLogDrainConfiguration(server *Server) map[string]any {
	if server.IsFluentBitLogDrainEnabled() {
		return map[string]any{
			"driver": "fluentd",
			"options": map[string]any{
				"fluentd-address":              "tcp://127.0.0.1:24224",
				"fluentd-async":                "true",
				"fluentd-sub-second-precision": "true",
				"env":                          "COOLIFY_APP_NAME,COOLIFY_PROJECT_NAME,COOLIFY_SERVER_IP,COOLIFY_ENVIRONMENT_NAME",
				"labels":                       "coolify.projectName,coolify.environmentName,coolify.resourceName,coolify.serviceName",
			},
		}
	}

	options := map[string]any{}
	if region := server.Settings.LogdrainCloudwatchRegion; region != "" {
		options["awslogs-region"] = region
	}
	if group := server.Settings.LogdrainCloudwatchGroup; group != "" {
		options["awslogs-group"] = group
	}
	options["awslogs-create-group"] = "true"
	options["mode"] = "non-blocking"
	options["tag"] = server.Settings.LogdrainCloudwatchPrefix + "{{.Name}}"

	return map[string]any{
		"driver":  "awslogs",
		"options": options,
	}
}
