package proxy_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/internal/proxy"
)

type e14Cases struct {
	Check         []e14CheckCase   `json:"check"`
	Save          []e14SaveCase    `json:"save"`
	Version       []e14VersionCase `json:"version"`
	Configuration e14ConfigCases   `json:"configuration"`
	ACME          e14ACMECase      `json:"acme"`
}

type e14ConfigCases struct {
	Matches            []e14ConfigMatch `json:"matches"`
	BackfillStored     string           `json:"backfill_stored"`
	BackfillScript     string           `json:"backfill_script"`
	BackfillProxyPath  string           `json:"backfill_proxy_path"`
	TooLargeError      string           `json:"too_large_error"`
	RegenerateExisting string           `json:"regenerate_existing"`
	RegenerateWant     string           `json:"regenerate_want"`
}

type e14ConfigMatch struct {
	Name          string `json:"name"`
	ProxyType     string `json:"proxy_type"`
	Configuration string `json:"configuration"`
	Returned      string `json:"returned"`
	Want          bool   `json:"want"`
}

type e14CheckCase struct {
	Name                   string               `json:"name"`
	Functional             bool                 `json:"functional"`
	BuildServer            bool                 `json:"build_server"`
	ProxyType              string               `json:"proxy_type"`
	ForceStop              bool                 `json:"force_stop"`
	FromUI                 bool                 `json:"from_ui"`
	Swarm                  bool                 `json:"swarm"`
	Cloudflare             bool                 `json:"cloudflare"`
	Status                 string               `json:"status"`
	HostAddressesByPort    map[string]*[]string `json:"host_addresses_by_port"`
	PublishesOnlyUnchecked bool                 `json:"publishes_only_unchecked"`
	Conflicts              map[string]bool      `json:"conflicts"`
	Want                   bool                 `json:"want"`
	Error                  *string              `json:"error"`
	PortScripts            []string             `json:"port_scripts"`
}

type e14SaveCase struct {
	Name          string   `json:"name"`
	Configuration string   `json:"configuration"`
	Proxy         string   `json:"proxy"`
	Swarm         bool     `json:"swarm"`
	Error         *string  `json:"error"`
	Scripts       []string `json:"scripts"`
}

type e14VersionCase struct {
	Name           string            `json:"name"`
	CurrentVersion string            `json:"current_version"`
	ImageTag       string            `json:"image_tag"`
	Versions       map[string]string `json:"versions"`
	Previous       map[string]any    `json:"previous"`
	Detected       *string           `json:"detected"`
	Outdated       map[string]any    `json:"outdated"`
	Notified       bool              `json:"notified"`
}

type e14ACMECase struct {
	ListOutput          string                `json:"list_output"`
	List                []proxy.E14ACMEBackup `json:"list"`
	BackupScript        string                `json:"backup_script"`
	BackupTemporaryPath string                `json:"backup_temporary_path"`
	Prune               string                `json:"prune"`
	RestoreCalls        []string              `json:"restore_calls"`
	SaveCalls           []e14SaveCall         `json:"save_calls"`
	DeleteCalls         []string              `json:"delete_calls"`
	InvalidError        *string               `json:"invalid_error"`
}

type e14SaveCall struct {
	Via    string `json:"via"`
	Host   string `json:"host"`
	Upload string `json:"upload"`
	Script string `json:"script"`
}

func e14LoadCases(t *testing.T) e14Cases {
	t.Helper()

	content, err := os.ReadFile("testdata/e14/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases e14Cases
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatal(err)
	}

	return cases
}

func e14Now() time.Time {
	return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
}

func e14ServerFor(proxyType string, swarm bool) proxy.E14Server {
	path := "/data/coolify/proxy/"
	switch proxyType {
	case "CADDY":
		path = "/data/coolify/proxy/caddy"
	case "NGINX":
		path = "/data/coolify/proxy/nginx"
	}

	return proxy.E14Server{ProxyType: proxyType, Swarm: swarm, ProxyPath: path, Networks: []string{"coolify"}, AllNetworks: []string{"coolify"}}
}

func TestE14CheckProxyDecisions(t *testing.T) {
	cases := e14LoadCases(t)
	for _, testCase := range cases.Check {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			input := proxy.E14CheckInput{
				Functional:                  testCase.Functional,
				BuildServer:                 testCase.BuildServer,
				ProxyType:                   testCase.ProxyType,
				ForceStop:                   testCase.ForceStop,
				FromUI:                      testCase.FromUI,
				Swarm:                       testCase.Swarm,
				Cloudflare:                  testCase.Cloudflare,
				Status:                      testCase.Status,
				PublishesOnlyUncheckedPorts: testCase.PublishesOnlyUnchecked,
				PortConflicts:               map[int]bool{},
			}
			for port, addresses := range testCase.HostAddressesByPort {
				input.HostAddressesByPort = map[int]*[]string{}
				parsed := e14Port(t, port)
				input.HostAddressesByPort[parsed] = addresses
			}
			for port, conflict := range testCase.Conflicts {
				if input.PortConflicts == nil {
					input.PortConflicts = map[int]bool{}
				}
				input.PortConflicts[e14Port(t, port)] = conflict
			}

			start, err := proxy.E14ShouldStartProxy(input)
			if start != testCase.Want {
				t.Fatalf("start = %v, want %v", start, testCase.Want)
			}
			switch {
			case testCase.Error == nil && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case testCase.Error != nil && err == nil:
				t.Fatalf("missing error %q", *testCase.Error)
			case testCase.Error != nil && err.Error() != *testCase.Error:
				t.Fatalf("error = %q, want %q", err.Error(), *testCase.Error)
			}
		})
	}
}

func TestE14PortCheckScriptsMatchPHP(t *testing.T) {
	cases := e14LoadCases(t)
	for _, testCase := range cases.Check {
		if len(testCase.PortScripts) == 0 {
			continue
		}
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			ports := make([]int, 0, len(testCase.HostAddressesByPort))
			for port := range testCase.HostAddressesByPort {
				ports = append(ports, e14Port(t, port))
			}
			sort.Ints(ports)
			if len(ports) != len(testCase.PortScripts) {
				t.Fatalf("%d ports but %d scripts", len(ports), len(testCase.PortScripts))
			}
			for index, port := range ports {
				addresses := testCase.HostAddressesByPort[sortKey(port)]
				script := proxy.E14PortCheckScript(port, "coolify-proxy", addresses)
				if script != testCase.PortScripts[index] {
					t.Fatalf("port %d script differs:\nwant %q\ngot  %q", port, testCase.PortScripts[index], script)
				}
			}
		})
	}
}

func TestE14SaveConfigurationMatchesPHP(t *testing.T) {
	cases := e14LoadCases(t)
	for _, testCase := range cases.Save {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			server := e14ServerFor(testCase.Proxy, testCase.Swarm)
			commands, err := proxy.E14SaveConfigurationCommands(server, testCase.Configuration, e14Now(), "")
			switch {
			case testCase.Error == nil && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case testCase.Error != nil && err == nil:
				t.Fatalf("missing error %q", *testCase.Error)
			case testCase.Error != nil && err.Error() != *testCase.Error:
				t.Fatalf("error = %q, want %q", err.Error(), *testCase.Error)
			}
			if testCase.Error != nil {
				return
			}
			if len(testCase.Scripts) != 1 || strings.Join(commands, "\n") != testCase.Scripts[0] {
				t.Fatalf("scripts = %q, want %q", strings.Join(commands, "\n"), testCase.Scripts)
			}
		})
	}
}

func TestE14TraefikVersionMatchesPHP(t *testing.T) {
	cases := e14LoadCases(t)
	for _, testCase := range cases.Version {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			decision := proxy.E14TraefikVersion(testCase.CurrentVersion, testCase.ImageTag, testCase.Versions, testCase.Previous, e14Now())
			if !reflect.DeepEqual(decision.Detected, testCase.Detected) {
				t.Fatalf("detected = %v, want %v", decision.Detected, testCase.Detected)
			}
			if !reflect.DeepEqual(decision.Outdated, testCase.Outdated) {
				t.Fatalf("outdated = %#v, want %#v", decision.Outdated, testCase.Outdated)
			}
			if decision.Notified != testCase.Notified {
				t.Fatalf("notified = %v, want %v", decision.Notified, testCase.Notified)
			}
		})
	}
}

func TestE14ConfigurationMatchesPHP(t *testing.T) {
	cases := e14LoadCases(t)
	configuration := cases.Configuration

	for _, testCase := range configuration.Matches {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			if got := proxy.E14ConfigurationMatchesProxyType(testCase.ProxyType, testCase.Configuration); got != testCase.Want {
				t.Fatalf("matches = %v, want %v", got, testCase.Want)
			}
		})
	}

	if got := strings.Join(proxy.E14BackfillCommands(configuration.BackfillProxyPath), "\n"); got != configuration.BackfillScript {
		t.Fatalf("backfill commands differ:\nwant %q\ngot  %q", configuration.BackfillScript, got)
	}

	if _, err := proxy.E14BackfillResult("__COOLIFY_PROXY_CONFIG_TOO_LARGE__"); err == nil || err.Error() != configuration.TooLargeError {
		t.Fatalf("too large error = %v, want %q", err, configuration.TooLargeError)
	}

	regenerated, err := proxy.E14RegenerateConfiguration(e14ServerFor("TRAEFIK", false), configuration.RegenerateExisting, true)
	if err != nil {
		t.Fatal(err)
	}
	// P-05 writes the same configuration with another key order and quoting, so compare
	// the parsed document like the semantic golden compare does.
	wantConfig, err := proxy.ParseComposeYAML(configuration.RegenerateWant)
	if err != nil {
		t.Fatal(err)
	}
	gotConfig, err := proxy.ParseComposeYAML(regenerated)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotConfig, wantConfig) {
		t.Fatalf("regenerated configuration differs:\nwant %#v\ngot  %#v", wantConfig, gotConfig)
	}
}

func TestE14ACMEMatchesPHP(t *testing.T) {
	cases := e14LoadCases(t)
	acme := cases.ACME
	now := e14Now()

	if got := proxy.E14ACMEBackups(acme.ListOutput); !reflect.DeepEqual(got, acme.List) {
		t.Fatalf("backups = %#v, want %#v", got, acme.List)
	}

	script, temporaryPath := proxy.E14ACMEBackupCommands("/data/coolify/proxy/", now, "00000000")
	if script != acme.BackupScript || temporaryPath != acme.BackupTemporaryPath {
		t.Fatalf("backup = %q %q, want %q %q", script, temporaryPath, acme.BackupScript, acme.BackupTemporaryPath)
	}

	if got := proxy.E14ACMEPruneCommand("/data/coolify/proxy/"); got != acme.Prune {
		t.Fatalf("prune = %q, want %q", got, acme.Prune)
	}

	restoreScript, _ := proxy.E14ACMERestoreScript("/data/coolify/proxy/", "acme.json.backup-20251231T235959Z-ffffffff", now, "00000000", "0000000000000000")
	if len(acme.RestoreCalls) != 2 {
		t.Fatalf("restore calls = %d", len(acme.RestoreCalls))
	}
	if got := "sh -c " + proxy.ShellQuote(restoreScript); got != acme.RestoreCalls[1] {
		t.Fatalf("restore script differs:\nwant %q\ngot  %q", acme.RestoreCalls[1], got)
	}

	saveScript, _ := proxy.E14ACMESaveScript("/data/coolify/proxy/", "/tmp/coolify-acme-0000000000000000.json", now, "00000000", "0000000000000000")
	if len(acme.SaveCalls) != 2 || acme.SaveCalls[0].Via != "scp" || acme.SaveCalls[0].Upload != "/tmp/coolify-acme-0000000000000000.json" {
		t.Fatalf("save calls = %#v", acme.SaveCalls)
	}
	if got := "sh -c " + proxy.ShellQuote(saveScript); got != acme.SaveCalls[1].Script {
		t.Fatalf("save script differs:\nwant %q\ngot  %q", acme.SaveCalls[1].Script, got)
	}

	if len(acme.DeleteCalls) != 2 {
		t.Fatalf("delete calls = %d", len(acme.DeleteCalls))
	}
	if got := proxy.E14ACMEDeleteCommand("/data/coolify/proxy/", "acme.json.backup-20251231T235959Z-ffffffff"); got != acme.DeleteCalls[1] {
		t.Fatalf("delete = %q, want %q", got, acme.DeleteCalls[1])
	}

	if acme.InvalidError == nil {
		t.Fatal("the missing backup has no error")
	}
	if proxy.E14ValidACMEBackupName("acme.json.backup-20250101T000000Z-aaaaaaaa") != true {
		t.Fatal("a well formed backup name was rejected")
	}
	if proxy.E14ValidACMEBackupName("acme.json.backup-2025-01-01") != false {
		t.Fatal("a malformed backup name was accepted")
	}
}

func e14Port(t *testing.T, value string) int {
	t.Helper()

	port, err := strconv.Atoi(value)
	if err != nil {
		t.Fatalf("port %q: %v", value, err)
	}

	return port
}

func sortKey(port int) string {
	return strconv.Itoa(port)
}

func TestE14ParsePortCheckOutput(t *testing.T) {
	cases := []struct {
		exitCode int
		output   string
		want     bool
	}{
		{0, "port_conflict|0.0.0.0:80", true},
		{0, "  port_conflict|proc_net_tcp\n", true},
		{0, "port_free", false},
		{0, "proxy_using_port", false},
		{1, "port_conflict|0.0.0.0:80", false},
	}
	for _, testCase := range cases {
		if got := proxy.E14ParsePortCheckOutput(testCase.exitCode, testCase.output); got != testCase.want {
			t.Fatalf("exit %d output %q = %v, want %v", testCase.exitCode, testCase.output, got, testCase.want)
		}
	}
}
