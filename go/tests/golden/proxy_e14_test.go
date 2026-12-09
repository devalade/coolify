package golden_test

import (
	"strings"
	"testing"

	"app/internal/proxy"
	"app/internal/ssh"
	"app/tests/golden"
)

// e14BatchShell is the remote command that runs a script from stdin, as GoldenDecoder expects.
const e14BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// TestE14ProxyGoldenFixtures runs the ported proxy actions against the fixtures that the PHP
// app recorded, so the commands Coolify sends stay identical.
func TestE14ProxyGoldenFixtures(t *testing.T) {
	cases, err := golden.Cases("proxy")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no proxy fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			server := e14Server(fixture)
			user := fixture.Server.String("user")
			if user == "" {
				user = "root"
			}

			var (
				document = golden.Document{Operation: fixture.Operation}
				calls    [][]string
				failure  string
			)

			switch fixture.Operation {
			case "proxy.start":
				calls, failure = e14Start(fixture, server)
			case "proxy.stop":
				calls = [][]string{proxy.E14StopCommands(server, 30)}
			case "proxy.restart":
				calls, failure = e14Start(fixture, server)
			default:
				t.Fatalf("unknown proxy operation %q", fixture.Operation)
			}

			if failure != "" {
				document.Error = &failure
			}
			if len(calls) > 0 {
				decoded, err := golden.Decode(e14Processes(fixture, user, calls), map[string]string{
					fixture.Server.String("ip"): fixture.Server.String("name"),
				})
				if err != nil {
					t.Fatalf("decode: %v", err)
				}
				document.Calls = decoded.Calls
				document.Files = decoded.Files
			}

			golden.AssertMatchesExpected(t, document, "proxy", testCase.Name, fixture.Compare)
		})
	}
}

// e14Start is the synchronous StartProxy path and the restart path: resolve the stored
// configuration, write it, then start the proxy.
func e14Start(fixture *golden.Fixture, server proxy.E14Server) ([][]string, string) {
	state := fixture.Server.Map("proxy_state")
	configuration := state.String("last_saved_proxy_configuration")
	storedHash := state.String("last_saved_settings")

	if configuration == "" && server.ProxyType != "NONE" {
		return nil, "ErrorException: Configuration is not synced"
	}

	if fixed, changed := proxy.E14RemoveLegacyDashboardExposure(server.ProxyType, configuration); changed {
		configuration = fixed
		storedHash = proxy.E14ConfigurationHash(fixed)
	}

	if server.ProxyType == "NONE" {
		return nil, ""
	}

	saveCommands, err := proxy.E14SaveConfigurationCommands(server, configuration, fixture.Now, storedHash)
	if err != nil {
		return nil, "ValidationException: " + err.Error()
	}

	return [][]string{saveCommands, proxy.E14StartCommands(server)}, ""
}

func e14Server(fixture *golden.Fixture) proxy.E14Server {
	proxyType := fixture.Server.String("proxy")
	if proxyType == "" {
		proxyType = "TRAEFIK"
	}
	proxyPath := fixture.Server.String("proxy_path")
	if proxyPath == "" {
		switch proxyType {
		case "CADDY":
			proxyPath = "/data/coolify/proxy/caddy"
		case "NGINX":
			proxyPath = "/data/coolify/proxy/nginx"
		default:
			proxyPath = "/data/coolify/proxy/"
		}
	}

	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}

	settings := fixture.Server.Map("settings")

	return proxy.E14Server{
		ProxyType:     proxyType,
		Swarm:         fixture.Server.Bool("swarm"),
		NonRoot:       fixture.Server.String("user") != "" && fixture.Server.String("user") != "root",
		DockerVersion: settings.String("docker_version"),
		ProxyPath:     proxyPath,
		Networks:      []string{network},
		AllNetworks:   []string{network},
	}
}

// e14Processes turns the planned batch calls into the recorded processes that GoldenDecoder
// reads, applying the sudo prefix of a non-root SSH user like instant_remote_process.
func e14Processes(fixture *golden.Fixture, user string, calls [][]string) []golden.RecordedProcess {
	host := fixture.Server.String("ip")
	processes := make([]golden.RecordedProcess, 0, len(calls))
	for _, lines := range calls {
		if user != "root" {
			lines = ssh.SudoLines(lines, user)
		}
		input := ssh.BatchInput(strings.Join(lines, "\n"))
		processes = append(processes, golden.RecordedProcess{
			Command: "ssh -- '" + user + "'@'" + host + "' '" + e14BatchShell + "'",
			Input:   &input,
		})
	}

	return processes
}
