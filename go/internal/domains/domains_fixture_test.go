package domains_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"app/internal/domains"
)

type fixtures struct {
	IsValidDomainURL []struct {
		Input *string `json:"input"`
		Want  bool    `json:"want"`
	} `json:"is_valid_domain_url"`

	CountDomains []struct {
		Input *string `json:"input"`
		Want  int     `json:"want"`
	} `json:"count_domains"`

	ConflictKey []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"domain_conflict_key"`

	Split []struct {
		Input *string          `json:"input"`
		Want  domains.URLParts `json:"want"`
	} `json:"url_parts_split"`

	Compose []struct {
		Scheme string  `json:"scheme"`
		Host   string  `json:"host"`
		Port   *string `json:"port"`
		Path   string  `json:"path"`
		Want   string  `json:"want"`
	} `json:"url_parts_compose"`

	HasDNSChange []struct {
		Old  string `json:"old"`
		New  string `json:"new"`
		Want bool   `json:"want"`
	} `json:"url_parts_has_dns_relevant_change"`

	FqdnWithoutPort []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"fqdn_without_port"`

	HostWithoutPort []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"host_without_port"`

	FirstDomainFromList []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"first_domain_from_list"`

	SortedOverrides []struct {
		Input json.RawMessage `json:"input"`
		Want  json.RawMessage `json:"want"`
	} `json:"domain_port_overrides_sorted"`

	WithoutPort []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"domain_port_overrides_without_port"`

	NormalizeOverrides []struct {
		FQDN     *string        `json:"fqdn"`
		Existing map[string]any `json:"existing"`
		Want     struct {
			FQDN      *string        `json:"fqdn"`
			Overrides map[string]int `json:"overrides"`
		} `json:"want"`
	} `json:"domain_port_overrides_normalize"`

	NormalizeComposeName []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"normalize_compose_service_name"`

	FindComposeName []struct {
		Candidate string   `json:"candidate"`
		Names     []string `json:"names"`
		Want      *string  `json:"want"`
	} `json:"find_compose_service_name"`

	PreferredComposeNames []struct {
		Input []string `json:"input"`
		Want  []string `json:"want"`
	} `json:"preferred_compose_service_names_from_domain_keys"`

	ComposeDomainString []struct {
		Domains domainMap `json:"domains"`
		Service string    `json:"service"`
		Want    *string   `json:"want"`
	} `json:"get_compose_service_domain_string"`

	HasComposeDomainEntry []struct {
		Domains domainMap `json:"domains"`
		Service string    `json:"service"`
		Want    bool      `json:"want"`
	} `json:"has_compose_service_domain_entry"`

	RekeyComposeDomains []struct {
		Domains      domainMap      `json:"domains"`
		ServiceNames []string       `json:"service_names"`
		Want         map[string]any `json:"want"`
	} `json:"rekey_compose_domains_to_service_names"`

	PutComposeDomain []struct {
		Domains      domainMap      `json:"domains"`
		Service      string         `json:"service"`
		Domain       *string        `json:"domain"`
		ServiceNames []string       `json:"service_names"`
		Want         map[string]any `json:"want"`
	} `json:"put_compose_service_domain"`

	ApplicationDomainList []struct {
		Input *string  `json:"input"`
		Want  []string `json:"want"`
	} `json:"application_domain_list"`

	ValidateApplicationDomains []struct {
		Input any      `json:"input"`
		Want  []string `json:"want"`
	} `json:"validate_application_domains"`

	NormalizeApplicationDomains []struct {
		Input *string `json:"input"`
		Want  *string `json:"want"`
	} `json:"normalize_application_domains"`

	NormalizeApplicationDomainURL []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"normalize_application_domain_url"`

	ValidHealthCheckHost []struct {
		Input *string `json:"input"`
		Want  bool    `json:"want"`
	} `json:"is_valid_health_check_host"`

	ValidPortMapping []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"is_valid_port_mapping"`

	ValidExposedPorts []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"is_valid_exposed_ports"`
}

// domainMap accepts the empty array PHP encodes for "no domains".
type domainMap map[string]any

func (m *domainMap) UnmarshalJSON(data []byte) error {
	if string(data) == "[]" || string(data) == "null" {
		*m = nil
		return nil
	}

	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*m = decoded

	return nil
}

func loadFixtures(t *testing.T) fixtures {
	t.Helper()

	raw, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var loaded fixtures
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return loaded
}

func value(input *string) string {
	if input == nil {
		return ""
	}
	return *input
}

// The fixtures are generated from the PHP implementation by
// testdata/gen_fixtures.php, so a failure here is a behaviour difference.
func TestDomainFixtures(t *testing.T) {
	f := loadFixtures(t)

	t.Run("is valid domain url", func(t *testing.T) {
		for _, test := range f.IsValidDomainURL {
			if got := domains.IsValidDomainURL(value(test.Input)); got != test.Want {
				t.Errorf("IsValidDomainURL(%q) = %v, want %v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("count domains", func(t *testing.T) {
		for _, test := range f.CountDomains {
			if got := domains.CountDomains(value(test.Input)); got != test.Want {
				t.Errorf("CountDomains(%q) = %d, want %d", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("conflict key", func(t *testing.T) {
		for _, test := range f.ConflictKey {
			if got := domains.ConflictKey(test.Input); got != test.Want {
				t.Errorf("ConflictKey(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("split", func(t *testing.T) {
		for _, test := range f.Split {
			got := domains.SplitDomainURL(value(test.Input))
			if got != test.Want {
				t.Errorf("SplitDomainURL(%q) = %+v, want %+v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("compose", func(t *testing.T) {
		for _, test := range f.Compose {
			got := domains.Compose(test.Scheme, test.Host, value(test.Port), test.Path)
			if got != test.Want {
				t.Errorf("Compose(%q, %q, %q, %q) = %q, want %q", test.Scheme, test.Host, value(test.Port), test.Path, got, test.Want)
			}
		}
	})

	t.Run("has dns relevant change", func(t *testing.T) {
		for _, test := range f.HasDNSChange {
			if got := domains.HasDNSRelevantChange(test.Old, test.New); got != test.Want {
				t.Errorf("HasDNSRelevantChange(%q, %q) = %v, want %v", test.Old, test.New, got, test.Want)
			}
		}
	})

	t.Run("fqdn without port", func(t *testing.T) {
		for _, test := range f.FqdnWithoutPort {
			if got := domains.FqdnWithoutPort(value(test.Input)); got != test.Want {
				t.Errorf("FqdnWithoutPort(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("host without port", func(t *testing.T) {
		for _, test := range f.HostWithoutPort {
			if got := domains.HostWithoutPort(value(test.Input)); got != test.Want {
				t.Errorf("HostWithoutPort(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("first domain from list", func(t *testing.T) {
		for _, test := range f.FirstDomainFromList {
			if got := domains.FirstDomainFromList(value(test.Input)); got != test.Want {
				t.Errorf("FirstDomainFromList(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("sorted port overrides", func(t *testing.T) {
		for _, test := range f.SortedOverrides {
			input := intMap(t, test.Input)
			want := intMap(t, test.Want)

			expected := make([]domains.PortOverride, 0, len(want))
			keys := make([]string, 0, len(want))
			for key := range want {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				expected = append(expected, domains.PortOverride{Domain: key, Port: want[key]})
			}

			got := domains.SortPortOverrides(input)
			if len(got) == 0 && len(expected) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, expected) {
				t.Errorf("SortPortOverrides(%v) = %v, want %v", input, got, expected)
			}
		}
	})

	t.Run("without port", func(t *testing.T) {
		for _, test := range f.WithoutPort {
			if got := domains.WithoutPort(test.Input); got != test.Want {
				t.Errorf("WithoutPort(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("normalize port overrides", func(t *testing.T) {
		for _, test := range f.NormalizeOverrides {
			got := domains.NormalizePortOverrides(value(test.FQDN), asIntMap(t, test.Existing))
			if !equalStringPointers(got.FQDN, test.Want.FQDN) || !reflect.DeepEqual(got.Overrides, test.Want.Overrides) {
				t.Errorf("NormalizePortOverrides(%q, %v) = %+v, want %+v", value(test.FQDN), test.Existing, got, test.Want)
			}
		}
	})

	t.Run("normalize compose service name", func(t *testing.T) {
		for _, test := range f.NormalizeComposeName {
			if got := domains.NormalizeComposeServiceName(test.Input); got != test.Want {
				t.Errorf("NormalizeComposeServiceName(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("find compose service name", func(t *testing.T) {
		for _, test := range f.FindComposeName {
			got, ok := domains.FindComposeServiceName(test.Candidate, test.Names)
			if test.Want == nil {
				if ok {
					t.Errorf("FindComposeServiceName(%q, %v) = %q, want none", test.Candidate, test.Names, got)
				}
				continue
			}
			if !ok || got != *test.Want {
				t.Errorf("FindComposeServiceName(%q, %v) = %q, %v, want %q", test.Candidate, test.Names, got, ok, *test.Want)
			}
		}
	})

	t.Run("preferred compose service names", func(t *testing.T) {
		for _, test := range f.PreferredComposeNames {
			got := domains.PreferredComposeServiceNamesFromDomainKeys(test.Input)
			if !reflect.DeepEqual(got, test.Want) && !(len(got) == 0 && len(test.Want) == 0) {
				t.Errorf("PreferredComposeServiceNamesFromDomainKeys(%v) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("compose service domain string", func(t *testing.T) {
		for _, test := range f.ComposeDomainString {
			got, ok := domains.ComposeServiceDomainString(map[string]any(test.Domains), test.Service)
			if test.Want == nil {
				if got != nil {
					t.Errorf("ComposeServiceDomainString(%v, %q) = %q, want null", test.Domains, test.Service, *got)
				}
				continue
			}
			if !ok || got == nil || *got != *test.Want {
				t.Errorf("ComposeServiceDomainString(%v, %q) = %v, %v, want %q", test.Domains, test.Service, printable(got), ok, *test.Want)
			}
		}
	})

	t.Run("has compose service domain entry", func(t *testing.T) {
		for _, test := range f.HasComposeDomainEntry {
			if got := domains.HasComposeServiceDomainEntry(map[string]any(test.Domains), test.Service); got != test.Want {
				t.Errorf("HasComposeServiceDomainEntry(%v, %q) = %v, want %v", test.Domains, test.Service, got, test.Want)
			}
		}
	})

	t.Run("rekey compose domains", func(t *testing.T) {
		for _, test := range f.RekeyComposeDomains {
			got := domains.RekeyComposeDomainsToServiceNames(map[string]any(test.Domains), test.ServiceNames)
			if !reflect.DeepEqual(got, test.Want) {
				t.Errorf("RekeyComposeDomainsToServiceNames(%v, %v) = %v, want %v", test.Domains, test.ServiceNames, got, test.Want)
			}
		}
	})

	t.Run("put compose service domain", func(t *testing.T) {
		for _, test := range f.PutComposeDomain {
			got := domains.PutComposeServiceDomain(map[string]any(test.Domains), test.Service, test.Domain, test.ServiceNames)
			if !reflect.DeepEqual(got, test.Want) {
				t.Errorf("PutComposeServiceDomain(%v, %q, %v, %v) = %v, want %v", test.Domains, test.Service, test.Domain, test.ServiceNames, got, test.Want)
			}
		}
	})

	t.Run("application domain list", func(t *testing.T) {
		for _, test := range f.ApplicationDomainList {
			got := domains.ApplicationDomainList(value(test.Input))
			if !equalStrings(got, test.Want) {
				t.Errorf("ApplicationDomainList(%q) = %v, want %v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("validate application domains", func(t *testing.T) {
		for _, test := range f.ValidateApplicationDomains {
			got := domains.ValidateApplicationDomains(test.Input)
			if !equalStrings(got, test.Want) {
				t.Errorf("ValidateApplicationDomains(%v) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("normalize application domains", func(t *testing.T) {
		for _, test := range f.NormalizeApplicationDomains {
			got := domains.NormalizeApplicationDomains(value(test.Input))
			if !equalStringPointers(got, test.Want) {
				t.Errorf("NormalizeApplicationDomains(%q) = %q, want %q", value(test.Input), printable(got), printable(test.Want))
			}
		}
	})

	t.Run("normalize application domain url", func(t *testing.T) {
		for _, test := range f.NormalizeApplicationDomainURL {
			if got := domains.NormalizeDomainURL(test.Input); got != test.Want {
				t.Errorf("NormalizeDomainURL(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("valid health check host", func(t *testing.T) {
		for _, test := range f.ValidHealthCheckHost {
			if got := domains.IsValidHealthCheckHost(value(test.Input)); got != test.Want {
				t.Errorf("IsValidHealthCheckHost(%q) = %v, want %v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("valid port mapping", func(t *testing.T) {
		for _, test := range f.ValidPortMapping {
			if got := domains.IsValidPortMapping(test.Input); got != test.Want {
				t.Errorf("IsValidPortMapping(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("valid exposed ports", func(t *testing.T) {
		for _, test := range f.ValidExposedPorts {
			if got := domains.IsValidExposedPorts(test.Input); got != test.Want {
				t.Errorf("IsValidExposedPorts(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})
}

// PHP returns an empty array (encoded as []) for no overrides.
func intMap(t *testing.T, raw json.RawMessage) map[string]int {
	t.Helper()

	if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" {
		return nil
	}

	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		t.Fatalf("decode map: %v", err)
	}

	return asIntMap(t, values)
}

func asIntMap(t *testing.T, values map[string]any) map[string]int {
	t.Helper()

	if len(values) == 0 {
		return nil
	}

	converted := make(map[string]int, len(values))
	for key, value := range values {
		switch typed := value.(type) {
		case float64:
			converted[key] = int(typed)
		case string:
			number, err := strconv.Atoi(typed)
			if err != nil {
				t.Fatalf("override %q is not a number: %v", key, err)
			}
			converted[key] = number
		default:
			t.Fatalf("override %q has unsupported type %T", key, value)
		}
	}

	return converted
}

func equalStringPointers(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func equalStrings(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func printable(value *string) string {
	if value == nil {
		return "<nil>"
	}
	return *value
}
