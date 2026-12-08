package domainconnect_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"app/internal/domainconnect"
)

type x05Fixtures struct {
	PrivateKey   string            `json:"private_key"`
	Availability []x05Availability `json:"availability"`
	Apply        []x05Apply        `json:"apply"`
	Hosting      []x05Hosting      `json:"hosting"`
	Split        []x05Split        `json:"split"`
}

type x05Availability struct {
	Name       string  `json:"name"`
	SelfHosted bool    `json:"self_hosted"`
	PrivateKey *string `json:"private_key"`
	Configured bool    `json:"configured"`
	Available  bool    `json:"available"`
}

type x05Apply struct {
	Name       string      `json:"name"`
	SelfHosted bool        `json:"self_hosted"`
	PrivateKey string      `json:"private_key"`
	ProviderID string      `json:"provider_id"`
	ServiceID  string      `json:"service_id"`
	KeyID      string      `json:"key_id"`
	Domain     string      `json:"domain"`
	Variables  [][]*string `json:"variables"`
	Host       *string     `json:"host"`
	Redirect   *string     `json:"redirect_uri"`
	URL        *string     `json:"url"`
	Error      *string     `json:"error"`
}

type x05Hosting struct {
	Name       string  `json:"name"`
	SelfHosted bool    `json:"self_hosted"`
	Domain     string  `json:"domain"`
	IP         string  `json:"ip"`
	Host       *string `json:"host"`
	Redirect   *string `json:"redirect_uri"`
	URL        *string `json:"url"`
	Error      *string `json:"error"`
}

type x05Split struct {
	Hostname string  `json:"hostname"`
	Domain   *string `json:"domain"`
	Host     *string `json:"host"`
	Error    *string `json:"error"`
}

func x05Load(t *testing.T) x05Fixtures {
	t.Helper()

	data, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var fixtures x05Fixtures
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return fixtures
}

func x05String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func x05AssertError(t *testing.T, err error, expected *string) {
	t.Helper()

	if expected == nil {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		return
	}

	if err == nil {
		t.Fatalf("want error %q, got none", *expected)
	}
	if err.Error() != *expected {
		t.Fatalf("error = %q, want %q", err.Error(), *expected)
	}
}

func TestFixturesMatchPHP(t *testing.T) {
	fixtures := x05Load(t)

	t.Run("availability", func(t *testing.T) {
		for _, testCase := range fixtures.Availability {
			instance := domainconnect.NewCloudflare(domainconnect.Config{
				SelfHosted: testCase.SelfHosted,
				PrivateKey: x05String(testCase.PrivateKey),
			})

			if instance.IsConfigured() != testCase.Configured {
				t.Errorf("%s: IsConfigured = %t, want %t", testCase.Name, instance.IsConfigured(), testCase.Configured)
			}
			if instance.IsAvailable() != testCase.Available {
				t.Errorf("%s: IsAvailable = %t, want %t", testCase.Name, instance.IsAvailable(), testCase.Available)
			}
		}
	})

	t.Run("apply url", func(t *testing.T) {
		for _, testCase := range fixtures.Apply {
			variables := make([]domainconnect.Variable, 0, len(testCase.Variables))
			for _, pair := range testCase.Variables {
				var value string
				if len(pair) == 2 {
					value = x05String(pair[1])
				}
				variables = append(variables, domainconnect.Variable{Name: x05String(pair[0]), Value: value})
			}

			instance := domainconnect.NewCloudflare(domainconnect.Config{
				ProviderID: testCase.ProviderID,
				ServiceID:  testCase.ServiceID,
				KeyID:      testCase.KeyID,
				PrivateKey: testCase.PrivateKey,
				SelfHosted: testCase.SelfHosted,
			})

			url, err := instance.BuildApplyURL(testCase.Domain, variables, testCase.Host, testCase.Redirect)
			x05AssertError(t, err, testCase.Error)
			if testCase.Error == nil && url != x05String(testCase.URL) {
				t.Errorf("%s: url =\n%s\nwant\n%s", testCase.Name, url, x05String(testCase.URL))
			}
		}
	})

	t.Run("hosting url", func(t *testing.T) {
		for _, testCase := range fixtures.Hosting {
			instance := domainconnect.NewCloudflare(domainconnect.Config{
				PrivateKey: fixtures.PrivateKey,
				SelfHosted: testCase.SelfHosted,
			})

			url, err := instance.BuildHostingApplyURL(testCase.Domain, testCase.IP, testCase.Host, testCase.Redirect)
			x05AssertError(t, err, testCase.Error)
			if testCase.Error == nil && url != x05String(testCase.URL) {
				t.Errorf("%s: url =\n%s\nwant\n%s", testCase.Name, url, x05String(testCase.URL))
			}
		}
	})

	t.Run("split hostname", func(t *testing.T) {
		for _, testCase := range fixtures.Split {
			domain, host, err := domainconnect.SplitHostname(testCase.Hostname)
			x05AssertError(t, err, testCase.Error)
			if testCase.Error != nil {
				continue
			}
			if domain != x05String(testCase.Domain) || host != x05String(testCase.Host) {
				t.Errorf("%q: (%q, %q), want (%q, %q)",
					testCase.Hostname, domain, host, x05String(testCase.Domain), x05String(testCase.Host))
			}
		}
	})
}

func TestChoosePrivateKeyPrefersInstanceSetting(t *testing.T) {
	envKey := "-----BEGIN RSA PRIVATE KEY-----\nenv\n-----END RSA PRIVATE KEY-----"
	settingsKey := "-----BEGIN RSA PRIVATE KEY-----\r\nsettings\r\n-----END RSA PRIVATE KEY-----"

	if got := domainconnect.ChoosePrivateKey(&settingsKey, envKey); got != "-----BEGIN RSA PRIVATE KEY-----\nsettings\n-----END RSA PRIVATE KEY-----" {
		t.Fatalf("settings key not normalized: %q", got)
	}

	blank := "   "
	if got := domainconnect.ChoosePrivateKey(&blank, envKey); got != envKey {
		t.Fatalf("blank setting should fall back to env, got %q", got)
	}

	if got := domainconnect.ChoosePrivateKey(nil, `-----BEGIN RSA PRIVATE KEY-----\nliteral\n-----END RSA PRIVATE KEY-----`); got != "-----BEGIN RSA PRIVATE KEY-----\nliteral\n-----END RSA PRIVATE KEY-----" {
		t.Fatalf("literal \\n not expanded: %q", got)
	}

	if got := domainconnect.ChoosePrivateKey(nil, "  "); got != "" {
		t.Fatalf("blank env should give an empty key, got %q", got)
	}
}

func TestUnavailableIsReportedBeforeDomainValidation(t *testing.T) {
	instance := domainconnect.NewCloudflare(domainconnect.Config{SelfHosted: true, PrivateKey: "not a pem"})

	_, err := instance.BuildApplyURL("", nil, nil, nil)
	if !errors.Is(err, domainconnect.ErrNotAvailable) {
		t.Fatalf("err = %v, want ErrNotAvailable", err)
	}

	_, err = instance.BuildHostingApplyURL("example.com", "not-an-ip", nil, nil)
	if !errors.Is(err, domainconnect.ErrInvalidIP) {
		t.Fatalf("err = %v, want ErrInvalidIP", err)
	}
}

func TestInvalidKeyCannotSign(t *testing.T) {
	instance := domainconnect.NewCloudflare(domainconnect.Config{PrivateKey: "not a pem"})

	_, err := instance.BuildApplyURL("example.com", nil, nil, nil)
	if !errors.Is(err, domainconnect.ErrInvalidPrivateKey) {
		t.Fatalf("err = %v, want ErrInvalidPrivateKey", err)
	}
}
