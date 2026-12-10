package servertransfer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	laravelconfig "go.laravel.com/config"

	"app/internal/secretmanagers"
)

// e20dDev reports isDev(): a local development instance may send a transfer to
// a loopback address.
func e20dDev() bool {
	return os.Getenv("APP_ENV") == "local"
}

// e20dLocalTarget reports whether url is the target of a local development
// instance. The transfer checks and the client options accept such a target.
func e20dLocalTarget(rawURL string) bool {
	if !e20dDev() {
		return false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "host.docker.internal":
		return true
	}

	return false
}

// e20dInsideContainer reports whether this process runs in a container, where
// a loopback target of the host is reached through host.docker.internal.
func e20dInsideContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}

	return false
}

// validateInstanceURL is ServerTransferMigrator::validateInstanceUrl(): the
// rules for the URL of another Coolify instance that this instance sends
// credentials to.
func validateInstanceURL(ctx context.Context, rawURL string, resolve secretmanagers.Resolver) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if trimmed == "" || !e20dValidURL(trimmed) {
		return "", errors.New("A valid target instance URL is required (e.g. https://coolify.example.com).")
	}
	if e20dLocalTarget(trimmed) {
		return trimmed, nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("A valid target instance URL is required (e.g. https://coolify.example.com).")
	}
	if strings.ToLower(parsed.Scheme) != "https" {
		return "", errors.New("The target instance URL must use https, because the transfer sends credentials.")
	}

	if err := e20dSafeWebhookURL(ctx, trimmed, resolve); err != nil {
		return "", err
	}

	return trimmed, nil
}

// IsValidInstanceURL reports whether validateInstanceURL accepts url.
func IsValidInstanceURL(ctx context.Context, rawURL string) bool {
	_, err := validateInstanceURL(ctx, rawURL, nil)

	return err == nil
}

// IsLinkableURL reports whether the UI may render a URL of another instance as
// a link: https, or http in development.
func IsLinkableURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)

	return scheme == "https" || (scheme == "http" && e20dDev())
}

// TransferBackTokenName is the name of the short-lived token that a transfer
// back gives the instance that manages the server now.
func TransferBackTokenName(serverUUID string) string {
	return "transfer back " + serverUUID
}

// e20dValidURL mirrors filter_var(..., FILTER_VALIDATE_URL): a scheme, a host,
// and nothing that PHP rejects.
func e20dValidURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" {
		return false
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return false
	}
	for _, r := range rawURL {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return false
		}
	}

	return true
}

// e20dSafeWebhookURL is the static part of SafeWebhookUrl: a public host,
// loopback and link-local addresses refused, and a host name resolved before
// the request. The instance allowlist does not apply: the migrator validates
// the target with the rule defaults.
func e20dSafeWebhookURL(ctx context.Context, rawURL string, resolve secretmanagers.Resolver) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return errors.New("The target url must be a valid URL.")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("The target url must use the http or https scheme.")
	}
	host := parsed.Hostname()
	if host == "" {
		return errors.New("The target url must contain a valid host.")
	}
	if strings.HasSuffix(host, ".") {
		return errors.New("The target url host must not end with a trailing dot.")
	}
	host = strings.ToLower(host)

	if e20dBlockedHostname(host) {
		return e20dPrivateTargetError(ctx)
	}

	if address, parseErr := netip.ParseAddr(host); parseErr == nil {
		if e20dLinkLocal(address) {
			return errors.New("The target url must not point to link-local addresses.")
		}
		if !e20dPublicAddress(address) {
			return e20dPrivateTargetError(ctx)
		}

		return nil
	}

	if resolve == nil {
		resolve = secretmanagers.SystemResolver
	}
	addresses, err := resolve(ctx, host)
	if err != nil || len(addresses) == 0 {
		return errors.New("The target url host could not be resolved.")
	}
	for _, address := range addresses {
		if e20dLinkLocal(address) {
			return errors.New("The target url must not resolve to a link-local address.")
		}
		if !e20dPublicAddress(address) {
			return e20dPrivateTargetError(ctx)
		}
	}

	return nil
}

// e20dPrivateTargetError is the message of SafeWebhookUrl for a private
// target.
func e20dPrivateTargetError(ctx context.Context) error {
	settingsURL := "/settings/advanced"
	if appURL := strings.TrimRight(laravelconfig.From(ctx).App.URL, "/"); appURL != "" {
		settingsURL = appURL + settingsURL
	}

	return errors.New("The target url points to a local or private address that is not allowed. Configure allowed internal targets: " + settingsURL + "#endpoint-section")
}

func e20dBlockedHostname(host string) bool {
	if host == "localhost" {
		return true
	}

	return strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}

func e20dLinkLocal(address netip.Addr) bool {
	address = address.Unmap()
	if address.Is4() {
		return netip.MustParsePrefix("169.254.0.0/16").Contains(address)
	}

	return netip.MustParsePrefix("fe80::/10").Contains(address)
}

var e20dSpecialPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
}

// e20dPublicAddress mirrors SafeWebhookUrl::isAllowedIp for a public target.
// The documentation ranges 192.0.2.0/24 and 203.0.113.0/24 are refused too, so
// a recorded fixture uses a public documentation host instead of an address.
func e20dPublicAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsValid() || !address.IsGlobalUnicast() || address.IsPrivate() ||
		address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsUnspecified() || address.IsMulticast() {
		return false
	}
	for _, prefix := range e20dSpecialPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}

	return true
}

// e20dNormalizeTargetURL is ServerTransferMigrator::normalizeTargetUrl(): the
// validated URL, with a loopback host replaced by host.docker.internal when a
// container reaches the host.
func e20dNormalizeTargetURL(ctx context.Context, rawURL string, resolve secretmanagers.Resolver) (string, error) {
	validated, err := validateInstanceURL(ctx, rawURL, resolve)
	if err != nil {
		return "", err
	}
	if e20dLocalTarget(validated) && e20dInsideContainer() {
		parsed, parseErr := url.Parse(validated)
		if parseErr == nil {
			switch strings.ToLower(parsed.Hostname()) {
			case "localhost", "127.0.0.1":
				parsed.Host = "host.docker.internal"
				if port := parsed.Port(); port != "" {
					parsed.Host += ":" + port
				}

				return parsed.String(), nil
			}
		}
	}

	return validated, nil
}

// e20dNormalizeToken trims a pasted token and accepts the "Bearer " prefix.
func e20dNormalizeToken(rawToken string) (string, error) {
	token := strings.TrimSpace(rawToken)
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token == "" {
		return "", errors.New("A target instance API token is required (root or write + deploy).")
	}

	return token, nil
}

// e20dPinnedClient builds the client of a transfer request. The target host is
// resolved once and the connection goes to the addresses that the check saw,
// as SafeWebhookUrl::httpClientOptions pins them. Redirects are off.
func e20dPinnedClient(ctx context.Context, rawURL string, timeout time.Duration, resolve secretmanagers.Resolver) (*http.Client, error) {
	client := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if e20dLocalTarget(rawURL) {
		return client, nil
	}

	pin, err := secretmanagers.ResolveExternalURL(ctx, rawURL, secretmanagers.URLPolicy{}, resolve)
	if err != nil {
		return nil, err
	}
	if len(pin.Addresses) == 0 {
		return client, nil
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	client.Transport = &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, splitErr := net.SplitHostPort(address)
			if splitErr != nil || !strings.EqualFold(host, pin.Host) {
				return dialer.DialContext(ctx, network, address)
			}
			var lastErr error
			for _, pinned := range pin.Addresses {
				connection, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(pinned.String(), port))
				if dialErr == nil {
					return connection, nil
				}
				lastErr = dialErr
			}

			return nil, fmt.Errorf("connect to %s: %w", pin.Host, lastErr)
		},
	}

	return client, nil
}
