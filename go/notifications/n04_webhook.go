package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/httpclient"
	"go.laravel.com/notification"

	"app/models"
)

// WebhookPayload is the JSON body a team's custom webhook receives. Every
// notification builds its own fields, so the payload is the notification's
// toWebhook array in PHP.
type WebhookPayload map[string]any

// WebhookDelivery is where a team's webhook message goes, and the settings row
// that counts a permanent delivery failure. SettingsID is 0 for a test
// notification, whose failures never turn the channel off.
type WebhookDelivery struct {
	URL        string
	SettingsID int64
}

// WebhookResolver looks up the addresses of a host name. A test passes its own,
// so no case needs DNS. The zero resolver asks the system resolver.
type WebhookResolver func(ctx context.Context, host string) ([]string, error)

// WebhookDelivery returns the team's webhook URL, or the zero target when the
// webhook channel is off or has no URL.
func (r *Recipient) WebhookDelivery() WebhookDelivery {
	settings := r.Settings.Webhook
	if settings == nil || !settings.IsEnabled() || settings.WebhookURL == nil {
		return WebhookDelivery{}
	}

	return WebhookDelivery{URL: settings.WebhookURL.Value, SettingsID: settings.ID}
}

// WebhookChannel delivers team notifications to a team's own webhook. The URL
// is checked and pinned at send time, so a DNS change or a redirect cannot send
// the request inside the network.
func WebhookChannel() notification.Channel {
	return WebhookChannelWithResolver(nil)
}

// WebhookChannelWithResolver builds the webhook channel with a resolver of its
// own, for a test that must not send DNS queries.
func WebhookChannelWithResolver(resolve WebhookResolver) notification.Channel {
	return notification.NewChannel("webhook", func(r *Recipient) WebhookDelivery {
		return r.WebhookDelivery()
	}, func(ctx context.Context, target WebhookDelivery, message WebhookPayload) error {
		return n04SendWebhook(ctx, target, message, resolve)
	})
}

// n04SendWebhook posts one payload. A URL that points inside the network is
// refused, as SendWebhookJob does: it logs the URL without its secret path and
// returns, so the queue does not retry an unsafe target.
func n04SendWebhook(ctx context.Context, target WebhookDelivery, payload WebhookPayload, resolve WebhookResolver) error {
	checked, err := n04CheckWebhookURL(ctx, target.URL, resolve)
	if err != nil {
		slog.WarnContext(ctx, "SendWebhookJob: blocked unsafe webhook URL",
			"url", n04RedactedURL(target.URL),
			"error", err,
		)

		return nil
	}

	settings, err := n04WebhookSettings(ctx, target.SettingsID)
	if err != nil {
		return err
	}

	response, err := n04SendRequest("Webhook", target.URL, func() (*httpclient.Response, error) {
		return httpclient.JSON(payload).
			Transport(n04PinnedTransport(checked)).
			CheckRedirect(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }).
			Post(ctx, target.URL)
	})
	if err != nil {
		return err
	}

	return n04HandleResponse(ctx, response, "Webhook", n04WebhookConfigurationError(response), settings)
}

// n04WebhookConfigurationError reports whether the endpoint rejects us (401,
// 403) or does not exist anymore (404, 410), which retrying cannot fix.
func n04WebhookConfigurationError(response *httpclient.Response) bool {
	switch response.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	}

	return false
}

// n04WebhookTarget is a checked webhook URL with the addresses of its host, so
// the request dials them and not whatever DNS answers at send time.
type n04WebhookTarget struct {
	host      string
	port      string
	addresses []string
}

// n04WebhookAllowlist is the instance's set of internal targets the operator
// trusts: host names, IP addresses, and CIDR ranges.
type n04WebhookAllowlist struct {
	hosts          map[string]bool
	addresses      []netip.Addr
	prefixes       []netip.Prefix
	allowLocalhost bool
}

// n04CheckWebhookURL validates a webhook URL and resolves its host. Loopback,
// link-local (cloud metadata), and private targets stay blocked unless the
// operator allowlisted them, and a link-local target is never allowed.
func n04CheckWebhookURL(ctx context.Context, target string, resolve WebhookResolver) (n04WebhookTarget, error) {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return n04WebhookTarget{}, errors.New("the webhook URL is invalid")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return n04WebhookTarget{}, errors.New("the webhook URL scheme is unsafe")
	}

	host := parsed.Hostname()
	if host == "" {
		return n04WebhookTarget{}, errors.New("the webhook URL has no host")
	}
	if strings.HasSuffix(host, ".") {
		return n04WebhookTarget{}, errors.New("the webhook URL host must not end with a trailing dot")
	}

	port := parsed.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[scheme]
	}

	settings := n04WebhookInstanceSettings(ctx)
	hostname := strings.ToLower(host)

	if n04BlockedWebhookHostname(hostname) && !settings.allowsHostname(hostname) {
		return n04WebhookTarget{}, errors.New("the webhook URL host is unsafe")
	}

	if address, err := netip.ParseAddr(hostname); err == nil {
		if !settings.allowsAddress(address, hostname) {
			return n04WebhookTarget{}, errors.New("the webhook URL resolved to an unsafe IP address")
		}

		return n04WebhookTarget{host: hostname, port: port}, nil
	}

	addresses, err := n04ResolveWebhookHost(ctx, hostname, resolve)
	if err != nil {
		return n04WebhookTarget{}, err
	}
	if len(addresses) == 0 {
		return n04WebhookTarget{}, errors.New("the webhook URL host could not be resolved")
	}

	for _, address := range addresses {
		ip, err := netip.ParseAddr(address)
		if err != nil {
			return n04WebhookTarget{}, fmt.Errorf("the webhook URL host resolved to an invalid address %q", address)
		}
		if !settings.allowsAddress(ip, hostname) {
			return n04WebhookTarget{}, errors.New("the webhook URL resolved to an unsafe IP address")
		}
	}

	return n04WebhookTarget{host: hostname, port: port, addresses: addresses}, nil
}

// n04ResolveWebhookHost looks up the addresses of host, with the caller's
// resolver when it has one.
func n04ResolveWebhookHost(ctx context.Context, host string, resolve WebhookResolver) ([]string, error) {
	if resolve != nil {
		addresses, err := resolve(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("resolve the webhook URL host: %w", err)
		}

		return addresses, nil
	}

	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve the webhook URL host: %w", err)
	}

	return addresses, nil
}

// n04PinnedTransport dials only the addresses that the check allowed, for the
// host and port it checked, so a DNS answer that changes after the check cannot
// send the request somewhere else.
func n04PinnedTransport(target n04WebhookTarget) *http.Transport {
	if len(target.addresses) == 0 {
		return nil
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}

	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var lastErr error
			for _, address := range target.addresses {
				conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address, target.port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}

			return nil, lastErr
		},
	}
}

// n04BlockedWebhookHostname reports whether host names its own network, so it
// is blocked unless the operator trusts it. SafeWebhookUrl in PHP blocks these
// names for a webhook on every instance.
func n04BlockedWebhookHostname(host string) bool {
	return host == "localhost" ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}

// n04SpecialUsePrefixes are the ranges that are never a public destination,
// matching the list SafeWebhookUrl blocks in PHP.
var n04SpecialUsePrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// allowsAddress reports whether the webhook may connect to address, which
// belongs to host. A link-local address is never allowed, because it reaches
// the cloud metadata service.
func (a n04WebhookAllowlist) allowsAddress(address netip.Addr, host string) bool {
	address = address.Unmap()

	if address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() {
		return false
	}

	if a.isPublicAddress(address) {
		return true
	}

	if address.IsLoopback() {
		return a.allowLocalhost && (a.allowsHostname(host) || a.allowsAddressEntry(address))
	}

	if address.IsPrivate() {
		return a.allowsHostname(host) || a.allowsAddressEntry(address)
	}

	return a.allowsAddressEntry(address)
}

// isPublicAddress reports whether address is a globally routable destination,
// as filter_var's NO_PRIV_RANGE | NO_RES_RANGE check does in PHP.
func (a n04WebhookAllowlist) isPublicAddress(address netip.Addr) bool {
	if !address.IsValid() || address.IsPrivate() || address.IsLoopback() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() ||
		address.IsMulticast() || address.IsInterfaceLocalMulticast() || address.IsUnspecified() {
		return false
	}

	for _, prefix := range n04SpecialUsePrefixes {
		if prefix.Contains(address) {
			return false
		}
	}

	return true
}

// allowsHostname reports whether the operator trusts the host name.
func (a n04WebhookAllowlist) allowsHostname(host string) bool {
	return a.hosts[strings.TrimSuffix(strings.ToLower(host), ".")]
}

// allowsAddressEntry reports whether an allowlisted IP or range covers address.
func (a n04WebhookAllowlist) allowsAddressEntry(address netip.Addr) bool {
	for _, entry := range a.addresses {
		if entry == address {
			return true
		}
	}
	for _, prefix := range a.prefixes {
		if prefix.Contains(address) {
			return true
		}
	}

	return false
}

// n04WebhookInstanceSettings reads the instance's allowlist. The settings row
// can be missing, as on an instance that has not finished updating, and then
// nothing is trusted.
func n04WebhookInstanceSettings(ctx context.Context) n04WebhookAllowlist {
	settings := n04WebhookAllowlist{hosts: map[string]bool{}}

	instance, err := models.InstanceSettingsFor(ctx)
	if err != nil || instance == nil {
		return settings
	}

	settings.allowLocalhost = instance.WebhookAllowLocalhost

	if instance.WebhookAllowedInternalHosts != nil {
		for _, entry := range instance.WebhookAllowedInternalHosts.V {
			entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
			if entry == "" {
				continue
			}
			if strings.Contains(entry, "/") {
				if prefix, err := netip.ParsePrefix(entry); err == nil {
					settings.prefixes = append(settings.prefixes, prefix)
				}

				continue
			}
			if address, err := netip.ParseAddr(entry); err == nil {
				settings.addresses = append(settings.addresses, address)

				continue
			}
			settings.hosts[entry] = true
		}
	}

	return settings
}
