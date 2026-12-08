package proxy_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"app/internal/proxy"
)

type fixtures struct {
	Ports            []portCase        `json:"ports"`
	ACME             acmeFixture       `json:"acme"`
	AccessLog        accessLogFixture  `json:"access_log"`
	TrafficAnalytics []trafficScenario `json:"traffic_analytics"`
	CustomCommands   []customCase      `json:"custom_commands"`
	LegacyLabels     []legacyCase      `json:"legacy_labels"`
	Networks         networkFixture    `json:"networks"`
	DefaultConfig    []defaultCase     `json:"default_config"`
	Versions         versionsFixture   `json:"versions"`
	PageSize         pageSizeFixture   `json:"page_size"`
}

type portCase struct {
	Name          string          `json:"name"`
	Configuration string          `json:"configuration"`
	Ports         *[]int          `json:"ports"`
	Error         *string         `json:"error"`
	HostAddresses json.RawMessage `json:"host_addresses"`
	Unchecked     *bool           `json:"unchecked"`
}

type acmeFixture struct {
	Contents        string              `json:"contents"`
	Certificates    []proxy.Certificate `json:"certificates"`
	DeletedEmpty    errorCase           `json:"deleted_empty"`
	DeletedFirst    string              `json:"deleted_first"`
	DeletedOtherTwo string              `json:"deleted_other_two"`
	DeletedMissing  errorCase           `json:"deleted_missing"`
	Invalid         errorCase           `json:"invalid"`
	Hostnames       []hostnameCase      `json:"hostnames"`
	InUse           []inUseCase         `json:"in_use"`
}

type errorCase struct {
	Error *string `json:"error"`
}

type hostnameCase struct {
	Text string   `json:"text"`
	Want []string `json:"want"`
}

type inUseCase struct {
	Hosts       []string `json:"hosts"`
	Certificate struct {
		MainDomain string   `json:"main_domain"`
		SANs       []string `json:"sans"`
	} `json:"certificate"`
	Want bool `json:"want"`
}

type accessLogFixture struct {
	Enabled   []string `json:"enabled"`
	Disabled  []string `json:"disabled"`
	Script    string   `json:"script"`
	IsCommand []struct {
		Input any  `json:"input"`
		Want  bool `json:"want"`
	} `json:"is_command"`
	IsCaddyVolume []struct {
		Input any  `json:"input"`
		Want  bool `json:"want"`
	} `json:"is_caddy_volume"`
}

type trafficScenario struct {
	Name  string        `json:"name"`
	Steps []trafficStep `json:"steps"`
}

type trafficStep struct {
	Name          string   `json:"name"`
	Enabled       *bool    `json:"enabled"`
	Type          string   `json:"type"`
	Analytics     bool     `json:"analytics"`
	Swarm         bool     `json:"swarm"`
	Configuration string   `json:"configuration"`
	Want          any      `json:"want"`
	Error         *string  `json:"error"`
	Stored        []string `json:"stored"`
	StoredSet     bool     `json:"stored_set"`
}

type customCase struct {
	Type          string   `json:"type"`
	Configuration string   `json:"configuration"`
	Want          []string `json:"want"`
}

type legacyCase struct {
	Name          string `json:"name"`
	Configuration string `json:"configuration"`
	Want          string `json:"want"`
}

type networkFixture struct {
	Predefined []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"predefined"`
	Usable []struct {
		Input any  `json:"input"`
		Want  bool `json:"want"`
	} `json:"usable"`
	EnsureCommands []struct {
		Network string `json:"network"`
		Overlay bool   `json:"overlay"`
		Quiet   bool   `json:"quiet"`
		Want    string `json:"want"`
	} `json:"ensure_commands"`
	ProxyEnsure []struct {
		Network string `json:"network"`
		Want    string `json:"want"`
	} `json:"proxy_ensure"`
	ProxyConnect []struct {
		Network string `json:"network"`
		Want    string `json:"want"`
	} `json:"proxy_connect"`
}

type defaultCase struct {
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Swarm          bool     `json:"swarm"`
	Analytics      bool     `json:"analytics"`
	Networks       []string `json:"networks"`
	Development    bool     `json:"development"`
	CustomCommands []string `json:"custom_commands"`
	Want           any      `json:"want"`
}

type versionsFixture struct {
	Output []struct {
		Input string  `json:"input"`
		Want  *string `json:"want"`
	} `json:"output"`
	Image []struct {
		Input string  `json:"input"`
		Want  *string `json:"want"`
	} `json:"image"`
}

type pageSizeFixture struct {
	MaxBytes       int   `json:"max_bytes"`
	OKLengths      []int `json:"ok_lengths"`
	TooLargeLength int   `json:"too_large_length"`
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

// normalize compares values as JSON trees, where YAML ints and floats are both
// JSON numbers.
func normalize(t *testing.T, value any) any {
	t.Helper()

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal value: %v", err)
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode value: %v", err)
	}

	return decoded
}

func equalTree(t *testing.T, got any, want any) bool {
	t.Helper()

	return reflect.DeepEqual(normalize(t, got), want)
}

func TestPortFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.Ports {
		test := test
		t.Run(test.Name, func(t *testing.T) {
			ports, err := proxy.PortsFromConfiguration(test.Configuration)
			if test.Error != nil {
				if err == nil || err.Error() != *test.Error {
					t.Fatalf("error = %v, want %q", err, *test.Error)
				}
				if _, err := proxy.HostAddressesByPort(test.Configuration); err == nil || err.Error() != *test.Error {
					t.Fatalf("host addresses error = %v, want %q", err, *test.Error)
				}
				if _, err := proxy.PublishesOnlyUncheckedPorts(test.Configuration); err == nil || err.Error() != *test.Error {
					t.Fatalf("unchecked error = %v, want %q", err, *test.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("ports: %v", err)
			}
			if test.Ports != nil {
				want := append([]int{}, *test.Ports...)
				sort.Ints(want)
				if !equalInts(ports, want) {
					t.Errorf("ports = %v, want %v", ports, want)
				}
			}

			addresses, err := proxy.HostAddressesByPort(test.Configuration)
			if err != nil {
				t.Fatalf("host addresses: %v", err)
			}
			wantAddresses := map[int][]string{}
			if len(test.HostAddresses) > 0 && string(test.HostAddresses) != "[]" && string(test.HostAddresses) != "null" {
				var byPort map[string][]string
				if err := json.Unmarshal(test.HostAddresses, &byPort); err != nil {
					t.Fatalf("decode host addresses: %v", err)
				}
				for port, values := range byPort {
					number, err := jsonNumber(port)
					if err != nil {
						t.Fatalf("fixture port %q: %v", port, err)
					}
					wantAddresses[number] = values
				}
			}
			if !reflect.DeepEqual(addresses, wantAddresses) && !(len(addresses) == 0 && len(wantAddresses) == 0) {
				t.Errorf("host addresses = %v, want %v", addresses, wantAddresses)
			}

			unchecked, err := proxy.PublishesOnlyUncheckedPorts(test.Configuration)
			if err != nil {
				t.Fatalf("unchecked: %v", err)
			}
			if test.Unchecked != nil && unchecked != *test.Unchecked {
				t.Errorf("unchecked = %v, want %v", unchecked, *test.Unchecked)
			}
		})
	}
}

func TestACMEFixtures(t *testing.T) {
	f := loadFixtures(t)
	acme := f.ACME

	certificates, err := proxy.ACMECertificates(acme.Contents)
	if err != nil {
		t.Fatalf("certificates: %v", err)
	}
	if !equalTree(t, certificates, normalize(t, acme.Certificates)) {
		t.Fatalf("certificates = %#v, want %#v", certificates, acme.Certificates)
	}

	assertACMEError(t, acme.Invalid, func() error {
		_, err := proxy.ACMECertificates("{invalid")
		return err
	})

	for name, expected := range map[string]string{
		"first":     acme.DeletedFirst,
		"other two": acme.DeletedOtherTwo,
	} {
		ids := []string{certificates[0].ID}
		if name == "other two" {
			ids = []string{certificates[1].ID, certificates[2].ID}
		}

		deleted, err := proxy.DeleteACMECertificates(acme.Contents, ids)
		if err != nil {
			t.Fatalf("delete %s: %v", name, err)
		}
		var got, want any
		if err := json.Unmarshal([]byte(deleted), &got); err != nil {
			t.Fatalf("decode deleted %s: %v", name, err)
		}
		if err := json.Unmarshal([]byte(expected), &want); err != nil {
			t.Fatalf("decode expected %s: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("deleted %s = %s, want %s", name, deleted, expected)
		}
	}

	assertACMEError(t, acme.DeletedEmpty, func() error {
		_, err := proxy.DeleteACMECertificates(acme.Contents, nil)
		return err
	})
	assertACMEError(t, acme.DeletedMissing, func() error {
		_, err := proxy.DeleteACMECertificates(acme.Contents, []string{certificates[0].ID, "missing"})
		return err
	})

	for _, test := range acme.Hostnames {
		got := proxy.Hostnames(test.Text)
		names := make([]string, 0, len(got))
		for name := range got {
			names = append(names, name)
		}
		want := append([]string{}, test.Want...)
		sort.Strings(names)
		sort.Strings(want)
		if !reflect.DeepEqual(names, want) && !(len(names) == 0 && len(want) == 0) {
			t.Errorf("Hostnames(%q) = %v, want %v", test.Text, names, want)
		}
	}

	for _, test := range acme.InUse {
		hosts := map[string]bool{}
		for _, host := range test.Hosts {
			hosts[host] = true
		}
		certificate := proxy.Certificate{MainDomain: test.Certificate.MainDomain, SANs: test.Certificate.SANs}
		if got := proxy.IsCertificateInUse(certificate, hosts); got != test.Want {
			t.Errorf("IsCertificateInUse(%v, %v) = %v, want %v", certificate, test.Hosts, got, test.Want)
		}
	}
}

func assertACMEError(t *testing.T, expected errorCase, call func() error) {
	t.Helper()

	err := call()
	if expected.Error == nil {
		if err != nil {
			t.Fatalf("error = %v, want none", err)
		}
		return
	}
	if err == nil || err.Error() != *expected.Error {
		t.Fatalf("error = %v, want %q", err, *expected.Error)
	}
}

func TestAccessLogFixtures(t *testing.T) {
	f := loadFixtures(t)

	if got := proxy.TraefikAccessLogCommands(true); !reflect.DeepEqual(got, f.AccessLog.Enabled) {
		t.Errorf("enabled commands = %v", got)
	}
	if got := proxy.TraefikAccessLogCommands(false); len(got) != 0 || len(f.AccessLog.Disabled) != 0 {
		t.Errorf("disabled commands = %v, want %v", got, f.AccessLog.Disabled)
	}
	if got := proxy.TraefikAccessLogRotationScript(); got != f.AccessLog.Script {
		t.Errorf("rotation script = %q, want %q", got, f.AccessLog.Script)
	}
	for _, test := range f.AccessLog.IsCommand {
		if got := proxy.IsTraefikAccessLogCommand(test.Input); got != test.Want {
			t.Errorf("IsTraefikAccessLogCommand(%v) = %v, want %v", test.Input, got, test.Want)
		}
	}
	for _, test := range f.AccessLog.IsCaddyVolume {
		if got := proxy.IsCaddyTrafficVolume(test.Input); got != test.Want {
			t.Errorf("IsCaddyTrafficVolume(%v) = %v, want %v", test.Input, got, test.Want)
		}
	}
}

func TestTrafficAnalyticsFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, scenario := range f.TrafficAnalytics {
		scenario := scenario
		t.Run(scenario.Name, func(t *testing.T) {
			state := proxy.ServerState{Type: "TRAEFIK", ProxyPath: proxyPathForType("TRAEFIK")}
			configuration := ""
			for _, step := range scenario.Steps {
				if step.Type != "" {
					state = proxy.ServerState{
						Type:      step.Type,
						Swarm:     step.Swarm,
						Analytics: step.Analytics,
						ProxyPath: proxyPathForType(step.Type),
					}
					configuration = step.Configuration
				}
				if step.Enabled != nil {
					state.Analytics = *step.Enabled
				}
				if step.Configuration != "" {
					configuration = step.Configuration
				}

				result, err := proxy.ApplyTrafficAnalyticsToProxyConfiguration(&state, configuration)
				if step.Error != nil {
					if err == nil || err.Error() != *step.Error {
						t.Fatalf("%s: error = %v, want %q", step.Name, err, *step.Error)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", step.Name, err)
				}

				parsed, err := proxy.ParseYAML(result)
				if err != nil {
					t.Fatalf("%s: parse result: %v", step.Name, err)
				}
				if !equalTree(t, exportValue(parsed), step.Want) {
					t.Errorf("%s: configuration differs\n got: %v\nwant: %v", step.Name, exportValue(parsed), step.Want)
				}
				if !equalStrings(state.UserAccessLogCommands, step.Stored) {
					t.Errorf("%s: stored = %v, want %v", step.Name, state.UserAccessLogCommands, step.Stored)
				}
				if state.UserAccessLogCommandsSet != step.StoredSet {
					t.Errorf("%s: stored set = %v, want %v", step.Name, state.UserAccessLogCommandsSet, step.StoredSet)
				}
				configuration = result
			}
		})
	}
}

func TestCustomCommandFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.CustomCommands {
		state := proxy.ServerState{Type: test.Type}
		got := proxy.ExtractCustomProxyCommands(&state, test.Configuration)
		if !reflect.DeepEqual(got, test.Want) && !(len(got) == 0 && len(test.Want) == 0) {
			t.Errorf("%s configuration: custom commands = %v, want %v", test.Type, got, test.Want)
		}
	}
}

func TestLegacyLabelFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.LegacyLabels {
		if got := proxy.RemoveLegacyTraefikDashboardLabels(test.Configuration); got != test.Want {
			t.Errorf("%s:\n got: %q\nwant: %q", test.Name, got, test.Want)
		}
	}
}

func TestNetworkFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.Networks.Predefined {
		if got := proxy.IsDockerPredefinedNetwork(test.Input); got != test.Want {
			t.Errorf("IsDockerPredefinedNetwork(%q) = %v, want %v", test.Input, got, test.Want)
		}
	}
	for _, test := range f.Networks.Usable {
		if got := proxy.IsUsableDockerNetworkName(test.Input); got != test.Want {
			t.Errorf("IsUsableDockerNetworkName(%v) = %v, want %v", test.Input, got, test.Want)
		}
	}
	for _, test := range f.Networks.EnsureCommands {
		if got := proxy.DockerNetworkEnsureCommand(test.Network, test.Overlay, test.Quiet); got != test.Want {
			t.Errorf("DockerNetworkEnsureCommand(%q, %v, %v) = %q, want %q", test.Network, test.Overlay, test.Quiet, got, test.Want)
		}
	}
	for _, test := range f.Networks.ProxyEnsure {
		if got := proxy.DockerProxyNetworkEnsureCommand(test.Network); got != test.Want {
			t.Errorf("DockerProxyNetworkEnsureCommand(%q) = %q, want %q", test.Network, got, test.Want)
		}
	}
	for _, test := range f.Networks.ProxyConnect {
		if got := proxy.DockerProxyNetworkConnectCommand(test.Network); got != test.Want {
			t.Errorf("DockerProxyNetworkConnectCommand(%q) = %q, want %q", test.Network, got, test.Want)
		}
	}
}

func TestDefaultProxyConfigurationFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.DefaultConfig {
		test := test
		t.Run(test.Name, func(t *testing.T) {
			state := proxy.ServerState{
				Type:        test.Type,
				Swarm:       test.Swarm,
				Analytics:   test.Analytics,
				Networks:    test.Networks,
				Development: test.Development,
				ProxyPath:   proxyPathForType(test.Type),
			}

			configuration, err := proxy.GenerateDefaultProxyConfiguration(&state, test.CustomCommands)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			parsed, err := proxy.ParseYAML(configuration)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if !equalTree(t, exportValue(parsed), test.Want) {
				t.Errorf("configuration differs\n got: %v\nwant: %v", exportValue(parsed), test.Want)
			}
		})
	}
}

func TestVersionAndPageSizeFixtures(t *testing.T) {
	f := loadFixtures(t)

	for _, test := range f.Versions.Output {
		got := proxy.TraefikVersionFromVersionOutput(test.Input)
		if !equalStringPointers(got, test.Want) {
			t.Errorf("TraefikVersionFromVersionOutput(%q) = %v, want %v", test.Input, printable(got), printable(test.Want))
		}
	}
	for _, test := range f.Versions.Image {
		got := proxy.TraefikVersionFromImage(test.Input)
		if !equalStringPointers(got, test.Want) {
			t.Errorf("TraefikVersionFromImage(%q) = %v, want %v", test.Input, printable(got), printable(test.Want))
		}
	}

	if proxy.ProxyErrorPageMaxBytes != f.PageSize.MaxBytes {
		t.Errorf("ProxyErrorPageMaxBytes = %d, want %d", proxy.ProxyErrorPageMaxBytes, f.PageSize.MaxBytes)
	}
	for _, length := range f.PageSize.OKLengths {
		page := strings.Repeat("a", length)
		if err := proxy.ValidateProxyPageSize("page", page); err != nil {
			t.Errorf("page of %d bytes: %v", len(page), err)
		}
	}
	page := strings.Repeat("a", f.PageSize.TooLargeLength)
	if err := proxy.ValidateProxyPageSize("page", page); err == nil {
		t.Errorf("page of %d bytes was accepted", len(page))
	}
}

func TestCollectDockerNetworks(t *testing.T) {
	networks, allNetworks := proxy.CollectDockerNetworks(
		[]string{"coolify", "default"},
		[]proxy.ResourceNetworks{
			{Running: true, Networks: []string{"web", "bad name"}},
			{Running: false, Networks: []string{"stopped"}},
		},
		[]proxy.ResourceNetworks{
			{Running: true, Networks: []string{"app-uuid"}},
			{Running: false, Networks: []string{"preview-uuid"}},
		},
		false,
	)

	if !equalStrings(networks, []string{"coolify", "web", "app-uuid"}) {
		t.Errorf("networks = %v", networks)
	}
	if !equalStrings(allNetworks, []string{"coolify", "web", "stopped", "app-uuid", "preview-uuid"}) {
		t.Errorf("all networks = %v", allNetworks)
	}

	networks, allNetworks = proxy.CollectDockerNetworks([]string{"host"}, nil, nil, true)
	if !equalStrings(networks, []string{"coolify-overlay"}) || !equalStrings(allNetworks, []string{"coolify-overlay"}) {
		t.Errorf("swarm fallback = %v, %v", networks, allNetworks)
	}
}

// exportValue turns a parsed compose tree into the JSON shape of the fixtures.
func exportValue(value any) any {
	switch typed := value.(type) {
	case proxy.Tagged:
		return map[string]any{"@tag": strings.TrimPrefix(typed.Tag, "!"), "value": exportValue(typed.Value)}
	case map[string]any:
		mapping := make(map[string]any, len(typed))
		for key, item := range typed {
			mapping[key] = exportValue(item)
		}
		return mapping
	case []any:
		list := make([]any, len(typed))
		for index, item := range typed {
			list[index] = exportValue(item)
		}
		return list
	default:
		return value
	}
}

func proxyPathForType(proxyType string) string {
	if proxyType == "CADDY" {
		return "/data/coolify/proxy/caddy"
	}

	return "/data/coolify/proxy/"
}

func jsonNumber(value string) (int, error) {
	var number int
	err := json.Unmarshal([]byte(value), &number)

	return number, err
}

func equalInts(first []int, second []int) bool {
	if len(first) == 0 && len(second) == 0 {
		return true
	}

	return reflect.DeepEqual(first, second)
}

func equalStrings(first []string, second []string) bool {
	if len(first) == 0 && len(second) == 0 {
		return true
	}

	return reflect.DeepEqual(first, second)
}

func equalStringPointers(first *string, second *string) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}

	return *first == *second
}

func printable(value *string) string {
	if value == nil {
		return "<nil>"
	}

	return *value
}
