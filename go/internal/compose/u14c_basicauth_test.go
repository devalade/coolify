package compose

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

type u14cScenario struct {
	Name                      string   `json:"name"`
	Proxy                     string   `json:"proxy"`
	UUID                      string   `json:"uuid"`
	Network                   string   `json:"network"`
	Domains                   []string `json:"domains"`
	OnlyPort                  int      `json:"only_port"`
	ForceHTTPS                bool     `json:"force_https"`
	Gzip                      bool     `json:"gzip"`
	Stripprefix               bool     `json:"stripprefix"`
	Redirect                  string   `json:"redirect"`
	PermanentRedirect         bool     `json:"permanent_redirect"`
	Noindex                   []string `json:"noindex"`
	Resolver                  string   `json:"resolver"`
	TrafficAnalytics          bool     `json:"traffic_analytics"`
	SupportsLogAppend         bool     `json:"supports_log_append"`
	SupportsBasicAuthDirected bool     `json:"supports_basic_auth_directive"`
	BasicAuth                 *struct {
		Username   string  `json:"username"`
		Password   *string `json:"password"`
		BcryptCost int     `json:"bcrypt_cost"`
		Argon2id   *struct {
			MemoryCost uint32 `json:"memory_cost"`
			TimeCost   uint32 `json:"time_cost"`
		} `json:"argon2id"`
	} `json:"basic_auth"`
}

var u14cHash = regexp.MustCompile(`\$(2y\$\d+\$[./A-Za-z0-9]{53}|argon2id\$[^"\s]+)`)

func u14cLoad(t *testing.T) ([]u14cScenario, map[string][]string) {
	t.Helper()

	var scenarios []u14cScenario
	var expected map[string][]string
	for path, target := range map[string]any{"testdata/u14c/scenarios.json": &scenarios, "testdata/u14c/expected.json": &expected} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if err := json.Unmarshal(raw, target); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}

	return scenarios, expected
}

func (s u14cScenario) basicAuth(caddy bool) *BasicAuth {
	if s.BasicAuth == nil || s.BasicAuth.Password == nil {
		return nil
	}
	auth := &BasicAuth{Username: s.BasicAuth.Username, Password: *s.BasicAuth.Password, BcryptCost: s.BasicAuth.BcryptCost}
	if caddy && s.BasicAuth.Argon2id != nil {
		auth.Argon2id = &Argon2idOptions{MemoryCost: s.BasicAuth.Argon2id.MemoryCost, TimeCost: s.BasicAuth.Argon2id.TimeCost}
	}

	return auth
}

func (s u14cScenario) labels() []string {
	port := s.OnlyPort
	if s.Proxy == "traefik" {
		return FQDNLabelsForTraefik(TraefikLabels{
			UUID: s.UUID, Domains: s.Domains, ForceHTTPS: s.ForceHTTPS, OnlyPort: &port, GzipEnabled: s.Gzip,
			StripprefixEnabled: s.Stripprefix, RedirectDirection: s.Redirect, NoindexDomains: s.Noindex,
			CertificateResolver: s.Resolver, BasicAuth: s.basicAuth(false),
		})
	}

	return FQDNLabelsForCaddy(CaddyLabels{
		UUID: s.UUID, Network: s.Network, Domains: s.Domains, ForceHTTPS: s.ForceHTTPS, OnlyPort: &port,
		GzipEnabled: s.Gzip, StripprefixEnabled: s.Stripprefix, RedirectDirection: s.Redirect,
		PermanentRedirect: s.PermanentRedirect, NoindexDomains: s.Noindex, IsTrafficAnalytics: s.TrafficAnalytics,
		SupportsLogAppend: s.SupportsLogAppend, BasicAuth: s.basicAuth(true), SupportsBasicAuthDirective: s.SupportsBasicAuthDirected,
	})
}

// TestU14cLabelsMatchPHPWithBasicAuthAndNoindex compares the labels with the
// output of fqdnLabelsForTraefik() and fqdnLabelsForCaddy() of the PHP app
// (testdata/u14c/gen.php). The hashes are random, so both sides replace them.
func TestU14cLabelsMatchPHPWithBasicAuthAndNoindex(t *testing.T) {
	scenarios, expected := u14cLoad(t)

	for _, scenario := range scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			got := []string{}
			for _, label := range scenario.labels() {
				got = append(got, u14cHash.ReplaceAllString(label, "<HASH>"))
			}
			sort.Strings(got)
			want := append([]string{}, expected[scenario.Name]...)
			sort.Strings(want)

			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("labels differ from PHP\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

// TestU14cHashesVerifyTheirPassword proves the placeholders hide real hashes:
// bcrypt with the cost of the application and Argon2id with its parameters.
func TestU14cHashesVerifyTheirPassword(t *testing.T) {
	scenarios, _ := u14cLoad(t)

	for _, scenario := range scenarios {
		auth := scenario.basicAuth(scenario.Proxy == "caddy")
		if auth == nil {
			continue
		}
		hash := u14cHash.FindString(strings.Join(scenario.labels(), "\n"))
		if hash == "" {
			t.Fatalf("%s: no hash in the labels", scenario.Name)
		}

		switch {
		case auth.Argon2id != nil:
			var memory, time, threads uint32
			parts := strings.Split(hash, "$")
			if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
				t.Fatalf("%s: read the parameters %q: %v", scenario.Name, parts[3], err)
			}
			salt, _ := base64.RawStdEncoding.DecodeString(parts[4])
			key, _ := base64.RawStdEncoding.DecodeString(parts[5])
			if memory != auth.Argon2id.MemoryCost || time != auth.Argon2id.TimeCost {
				t.Errorf("%s: parameters m=%d t=%d, want m=%d t=%d", scenario.Name, memory, time, auth.Argon2id.MemoryCost, auth.Argon2id.TimeCost)
			}
			if string(argon2.IDKey([]byte(auth.Password), salt, time, memory, uint8(threads), uint32(len(key)))) != string(key) {
				t.Errorf("%s: the Argon2id hash does not match the password", scenario.Name)
			}
		default:
			if !strings.HasPrefix(hash, "$2y$") {
				t.Errorf("%s: hash %q is not a PHP bcrypt hash", scenario.Name, hash)
			}
			if err := bcrypt.CompareHashAndPassword([]byte("$2a$"+strings.TrimPrefix(hash, "$2y$")), []byte(auth.Password)); err != nil {
				t.Errorf("%s: the bcrypt hash does not match the password: %v", scenario.Name, err)
			}
			cost, err := bcrypt.Cost([]byte("$2a$" + strings.TrimPrefix(hash, "$2y$")))
			if err != nil || cost != auth.BcryptCost {
				t.Errorf("%s: cost %d (%v), want %d", scenario.Name, cost, err, auth.BcryptCost)
			}
		}
	}
}

func TestU14cBasicAuthFailsClosedWhenTheHashFails(t *testing.T) {
	labels := FQDNLabelsForTraefik(TraefikLabels{
		UUID: "app", Domains: []string{"https://app.example.com"}, GzipEnabled: false,
		BasicAuth: &BasicAuth{Username: "admin", Password: "secret", BcryptCost: 99},
	})

	var users string
	for _, label := range labels {
		if strings.Contains(label, ".basicauth.users=") {
			users = label
		}
	}
	if !strings.HasSuffix(users, "=admin:!") {
		t.Errorf("users label = %q, want a hash that no password matches", users)
	}
}
