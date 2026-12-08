// Package domainconnect ports Coolify's Cloudflare Domain Connect support:
// the signed "apply template" URLs that point a Cloudflare zone at a Coolify
// server, and the hostname split that finds the zone and relative host.
//
// Domain Connect is a Coolify Cloud feature. A self-hosted instance builds no
// URLs.
package domainconnect

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strings"
)

// CloudflareSyncUX is the Cloudflare Domain Connect entry point.
const CloudflareSyncUX = "https://dash.cloudflare.com/domainconnect"

var (
	// ErrNotAvailable is a cloud-only feature used on a self-hosted instance
	// or without a signing key.
	ErrNotAvailable = errors.New("Domain Connect is only available on Coolify Cloud when a Domain Connect private key is configured.")
	// ErrInvalidDomain means the domain has no registrable part.
	ErrInvalidDomain = errors.New("A valid domain is required for Cloudflare Domain Connect.")
	// ErrInvalidIP means the address is not an IPv4 or IPv6 literal.
	ErrInvalidIP = errors.New("A valid IPv4 or IPv6 address is required for DNS autoconfigure.")
	// ErrInvalidPrivateKey means the configured PEM cannot be parsed as RSA.
	ErrInvalidPrivateKey = errors.New("Invalid Domain Connect private key.")
	// ErrSign means the query could not be signed with the configured key.
	ErrSign = errors.New("Failed to sign Domain Connect apply URL.")
	// ErrHostnameWithoutDomain means the hostname has fewer than two labels.
	ErrHostnameWithoutDomain = errors.New("Hostname must include a domain (e.g. example.com or app.example.com).")
	// ErrHostnameWithoutRegistrableDomain means the hostname is only a public suffix.
	ErrHostnameWithoutRegistrableDomain = errors.New("Hostname must include a registrable domain.")
)

// Config is the services.domain_connect block of the PHP configuration. An
// empty field takes the PHP default; the PHP config can only be empty when it
// is set to an empty string on purpose, which builds an unusable URL anyway.
type Config struct {
	ProviderID string
	ServiceID  string
	KeyID      string
	PrivateKey string
	SelfHosted bool
}

// Variable is one template variable. A slice keeps the query order the PHP
// array has, because the signature covers the order.
type Variable struct {
	Name  string
	Value string
}

// Cloudflare builds Domain Connect apply URLs.
type Cloudflare struct {
	config Config
}

// NewCloudflare applies the PHP defaults and normalizes the private key.
func NewCloudflare(config Config) *Cloudflare {
	if config.ProviderID == "" {
		config.ProviderID = "coolify.io"
	}
	if config.ServiceID == "" {
		config.ServiceID = "hosting"
	}
	if config.KeyID == "" {
		config.KeyID = "_dcpubkeyv1"
	}
	config.PrivateKey = normalizePrivateKey(config.PrivateKey)

	return &Cloudflare{config: config}
}

// ChoosePrivateKey ports privateKeyPem: a non-blank instance setting wins over
// the env value, and the chosen key gets its line endings normalized.
func ChoosePrivateKey(settingsKey *string, envKey string) string {
	if settingsKey != nil && strings.TrimSpace(*settingsKey) != "" {
		return normalizePrivateKey(*settingsKey)
	}
	if strings.TrimSpace(envKey) != "" {
		return normalizePrivateKey(envKey)
	}

	return ""
}

func normalizePrivateKey(key string) string {
	key = strings.ReplaceAll(key, "\r\n", "\n")
	key = strings.ReplaceAll(key, "\r", "\n")
	if !strings.Contains(key, "\n") && strings.Contains(key, `\n`) {
		key = strings.ReplaceAll(key, `\n`, "\n")
	}

	return key
}

// IsConfigured reports whether a signing key is present.
func (c *Cloudflare) IsConfigured() bool {
	return strings.TrimSpace(c.config.PrivateKey) != ""
}

// IsAvailable reports whether this instance may offer Domain Connect.
func (c *Cloudflare) IsAvailable() bool {
	return !c.config.SelfHosted && c.IsConfigured()
}

// ProviderID returns the Domain Connect provider id.
func (c *Cloudflare) ProviderID() string { return c.config.ProviderID }

// ServiceID returns the Domain Connect service id.
func (c *Cloudflare) ServiceID() string { return c.config.ServiceID }

// KeyID returns the DNS label that publishes the public key.
func (c *Cloudflare) KeyID() string { return c.config.KeyID }

// BuildApplyURL builds the signed Cloudflare synchronous apply URL. Variables
// named domain, host, key, or sig are ignored, as the signature must not cover
// them.
func (c *Cloudflare) BuildApplyURL(domain string, variables []Variable, host, redirectURI *string) (string, error) {
	if !c.IsAvailable() {
		return "", ErrNotAvailable
	}

	domain = normalizeApplyDomain(domain)
	if domain == "" || !strings.Contains(domain, ".") {
		return "", ErrInvalidDomain
	}

	hostValue := ""
	if host != nil {
		hostValue = strings.TrimRight(strings.ToLower(strings.TrimSpace(*host)), ".")
		if hostValue == "@" {
			hostValue = ""
		}
	}

	params := make([]Variable, 0, len(variables)+3)
	params = append(params, Variable{Name: "domain", Value: domain}, Variable{Name: "host", Value: hostValue})
	for _, variable := range variables {
		switch variable.Name {
		case "domain", "host", "key", "sig":
			continue
		}
		params = append(params, variable)
	}
	if redirectURI != nil && strings.TrimSpace(*redirectURI) != "" {
		params = append(params, Variable{Name: "redirect_uri", Value: *redirectURI})
	}

	queryToSign := encodeParams(params)
	signature, err := c.sign(queryToSign)
	if err != nil {
		return "", err
	}

	finalQuery := queryToSign + "&key=" + rawURLEncode(c.config.KeyID) + "&sig=" + rawURLEncode(signature)

	return CloudflareSyncUX +
		"/v2/domainTemplates/providers/" + rawURLEncode(c.config.ProviderID) +
		"/services/" + rawURLEncode(c.config.ServiceID) +
		"/apply?" + finalQuery, nil
}

// BuildHostingApplyURL points the zone (and optional host) at the server IP.
func (c *Cloudflare) BuildHostingApplyURL(domain, ip string, host, redirectURI *string) (string, error) {
	if net.ParseIP(ip) == nil {
		return "", ErrInvalidIP
	}

	return c.BuildApplyURL(domain, []Variable{{Name: "ip", Value: ip}}, host, redirectURI)
}

// SplitHostname splits a hostname into its registrable domain and relative
// host. Only a short list of common multi-part suffixes is known; an unknown
// one falls back to the last two labels, and Cloudflare still matches a close
// guess.
func SplitHostname(hostname string) (domain string, host string, err error) {
	hostname = strings.ToLower(strings.TrimSpace(hostname))
	hostname = strings.TrimPrefix(strings.TrimPrefix(hostname, "https://"), "http://")
	if index := strings.IndexByte(hostname, '/'); index >= 0 {
		hostname = hostname[:index]
	}
	if index := strings.IndexByte(hostname, ':'); index >= 0 {
		hostname = hostname[:index]
	}
	hostname = strings.TrimRight(hostname, ".")

	labels := make([]string, 0, strings.Count(hostname, ".")+1)
	for _, label := range strings.Split(hostname, ".") {
		if label != "" {
			labels = append(labels, label)
		}
	}

	if len(labels) < 2 {
		return "", "", ErrHostnameWithoutDomain
	}

	suffixLabels := publicSuffixLabelCount(labels)
	registrableLabels := suffixLabels + 1
	if len(labels) < registrableLabels {
		return "", "", ErrHostnameWithoutRegistrableDomain
	}

	domain = strings.Join(labels[len(labels)-registrableLabels:], ".")
	host = strings.Join(labels[:len(labels)-registrableLabels], ".")

	return domain, host, nil
}

func publicSuffixLabelCount(labels []string) int {
	count := len(labels)
	longest := min(3, count-1)
	for length := longest; length >= 2; length-- {
		if _, exists := multiPartPublicSuffixes[strings.Join(labels[count-length:], ".")]; exists {
			return length
		}
	}

	return 1
}

func normalizeApplyDomain(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	if index := strings.IndexByte(domain, '/'); index >= 0 {
		domain = domain[:index]
	}

	return strings.TrimRight(domain, ".")
}

func encodeParams(params []Variable) string {
	parts := make([]string, 0, len(params))
	for _, param := range params {
		parts = append(parts, rawURLEncode(param.Name)+"="+rawURLEncode(param.Value))
	}

	return strings.Join(parts, "&")
}

// rawURLEncode matches PHP rawurlencode: unreserved characters only. Go's
// url.PathEscape leaves sub-delimiters such as : and & alone, which would
// change both the query and its signature.
func rawURLEncode(value string) string {
	const hex = "0123456789ABCDEF"

	var builder strings.Builder
	builder.Grow(len(value))
	for i := 0; i < len(value); i++ {
		char := value[i]
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') ||
			char == '-' || char == '_' || char == '.' || char == '~' {
			builder.WriteByte(char)

			continue
		}
		builder.WriteByte('%')
		builder.WriteByte(hex[char>>4])
		builder.WriteByte(hex[char&0x0f])
	}

	return builder.String()
}

func (c *Cloudflare) sign(query string) (string, error) {
	key, err := parseRSAPrivateKey(c.config.PrivateKey)
	if err != nil {
		return "", err
	}

	digest := sha256.Sum256([]byte(query))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrSign, err)
	}

	return base64.StdEncoding.EncodeToString(signature), nil
}

func parseRSAPrivateKey(privateKey string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(privateKey))
	if block == nil {
		return nil, ErrInvalidPrivateKey
	}

	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPrivateKey, err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, ErrInvalidPrivateKey
	}

	return key, nil
}

// multiPartPublicSuffixes holds keys only; the values are unused. It is not
// exhaustive, and it covers the zones Domain Connect users hit in practice.
var multiPartPublicSuffixes = map[string]struct{}{
	"ac.uk": {}, "co.uk": {}, "gov.uk": {}, "ltd.uk": {}, "me.uk": {}, "net.uk": {}, "org.uk": {},
	"plc.uk": {}, "sch.uk": {},
	"com.au": {}, "net.au": {}, "org.au": {}, "edu.au": {}, "gov.au": {}, "asn.au": {}, "id.au": {},
	"co.nz": {}, "net.nz": {}, "org.nz": {}, "govt.nz": {}, "ac.nz": {},
	"co.jp": {}, "or.jp": {}, "ne.jp": {}, "ac.jp": {}, "go.jp": {},
	"com.br": {}, "net.br": {}, "org.br": {}, "gov.br": {},
	"co.in": {}, "net.in": {}, "org.in": {}, "gen.in": {}, "firm.in": {}, "ind.in": {},
	"co.za": {}, "org.za": {}, "web.za": {}, "net.za": {},
	"com.mx": {}, "org.mx": {}, "gob.mx": {}, "com.ar": {}, "com.co": {}, "com.pe": {}, "com.cl": {},
	"com.cn": {}, "net.cn": {}, "org.cn": {}, "com.hk": {}, "com.sg": {}, "com.tw": {}, "com.my": {},
	"com.ph": {}, "com.tr": {}, "com.ua": {}, "com.pl": {}, "com.ru": {}, "co.kr": {}, "co.il": {},
	"com.sa": {}, "com.eg": {}, "com.ng": {},
	"co.at": {}, "or.at": {}, "co.nl": {}, "com.de": {},
	"github.io": {}, "pages.dev": {},
}
