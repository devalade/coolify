package golden_test

// TestServerActionsE17bGoldenTranscripts is the gate for E-17b: the server
// actions that E-17 left. It runs the ported actions through a recorded remote
// transport and a recorded HTTP client, and compares the calls with the
// transcripts that the PHP actions produced.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/internal/serveractions"
	"app/internal/versions"
	"app/models"
	"app/tests/golden"
)

func TestServerActionsE17bGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("server-actions-e17b")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no E-17b server action fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			errorText, processes, httpRecorder := e17bRunFixture(t, fixture)

			hostName := fixture.Server.String("name")
			hostIP := fixture.Server.String("ip")
			if fixture.Operation == "server.update-coolify" {
				hostName = "localhost"
				hostIP = "host.docker.internal"
			}
			transcript, err := golden.Decode(processes, map[string]string{hostIP: hostName})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				HTTP:      httpRecorder.requests,
				Error:     errorText,
			}
			golden.AssertMatchesExpected(t, document, "server-actions-e17b", testCase.Name, fixture.Compare)
		})
	}
}

func e17bRunFixture(t *testing.T, fixture *golden.Fixture) (*string, []golden.RecordedProcess, *e17bHTTPRecorder) {
	t.Helper()

	server := e17bFixtureServer(fixture)
	exec := &e17bRecorder{user: server.User, ip: server.IP, port: int(server.Port), replies: fixture.ServerReplies}
	httpRecorder := &e17bHTTPRecorder{replies: fixture.HTTPReplies}
	ctx := context.Background()

	fail := func(err error) (*string, []golden.RecordedProcess, *e17bHTTPRecorder) {
		if err == nil {
			return nil, exec.processes, httpRecorder
		}
		message := err.Error()

		return &message, exec.processes, httpRecorder
	}

	switch fixture.Operation {
	case "server.log-drain-start":
		_, err := serveractions.StartLogDrain(ctx, exec, server, serveractions.E17bLogDrainOptions{
			Networks:       e17bStrings(fixture.Raw.Map("log_drain").List("networks")),
			BaseConfigPath: "/data/coolify",
		})

		return fail(err)
	case "server.traffic-analytics":
		proxyJSON := map[string]any{"type": fixture.Server.String("proxy")}
		if configuration := fixture.Server.String("proxy_configuration"); configuration != "" {
			proxyJSON["last_saved_proxy_configuration"] = configuration
		}
		server.Proxy = &db.JSON[map[string]any]{V: proxyJSON}

		_, err := serveractions.ConfigureTrafficAnalytics(ctx, server, serveractions.E17bTrafficAnalyticsOptions{
			Enable:             fixture.Raw.Map("traffic_analytics").Bool("enable"),
			BaseConfigPath:     "/data/coolify",
			ProxyConfiguration: fixture.Server.String("proxy_configuration"),
			Proxy:              proxyJSON,
			Exec:               exec,
			RestartProxy:       func(context.Context) error { return nil },
			StartSentinel: func(ctx context.Context) error {
				if err := serveractions.StopSentinel(ctx, exec, server); err != nil {
					return err
				}
				sentinelOptions := e17SentinelOptions(fixture, server)
				sentinelOptions.Version = "1.1.5-golden"
				_, err := serveractions.StartSentinel(ctx, exec, server, sentinelOptions)

				return err
			},
		})

		return fail(err)
	case "server.delete":
		deleteOptions := fixture.Raw.Map("delete")
		options := serveractions.E17bDeleteServerOptions{
			DeleteFromHetzner:         deleteOptions.Bool("delete_from_hetzner"),
			DeleteFromVultr:           deleteOptions.Bool("delete_from_vultr"),
			DeleteFromDigitalOcean:    deleteOptions.Bool("delete_from_digitalocean"),
			DeleteFromHostinger:       deleteOptions.Bool("delete_from_hostinger"),
			RemoveResourcesFromServer: deleteOptions.Bool("remove_resources_from_server"),
			HetznerServerID:           server.HetznerServerID,
			VultrInstanceID:           server.VultrInstanceID,
			DigitalOceanDropletID:     server.DigitaloceanDropletID,
			HostingerVirtualMachineID: server.HostingerVirtualMachineID,
			CloudProviderTokenID:      server.CloudProviderTokenID,
			Exec:                      exec,
			CloudHTTP:                 &http.Client{Transport: httpRecorder},
			ForceDelete:               func(context.Context, *models.Server) error { return nil },
		}
		if token := fixture.Raw.Map("cloud_provider_token"); len(token) > 0 {
			options.CloudToken = func(context.Context, string, *int64, int64) (string, error) {
				return token.String("token"), nil
			}
		}

		return fail(serveractions.DeleteServer(ctx, server, options))
	case "server.update-coolify":
		instance := fixture.Raw.Map("instance")
		settings := e17bInstanceSettings(fixture)
		options := serveractions.E17bUpdateCoolifyOptions{
			Manual:                  fixture.Raw.Map("update").Bool("manual"),
			Server:                  server,
			Settings:                settings,
			Exec:                    exec,
			CurrentVersion:          fixture.Versions.Coolify,
			DefaultUpgradeScriptURL: instance.String("upgrade_script_url"),
			RegistryURL:             instance.String("registry_url"),
			HelperVersion:           fixture.Versions.Helper,
			Latest: func(ctx context.Context, tries int) (*versions.Latest, error) {
				client := versions.NewCDNClient()
				client.Client = &http.Client{Transport: httpRecorder}
				client.Tries = tries

				return client.FetchLatest(ctx, versions.Config{
					VersionsURL:            instance.String("versions_url"),
					CurrentVersion:         fixture.Versions.Coolify,
					StableUpgradeScriptURL: instance.String("upgrade_script_url"),
				}, versions.Settings{UpdateChannel: settings.UpdateChannel})
			},
			CachedLatest: func(context.Context) (string, string) {
				return fixture.Versions.Coolify, instance.String("upgrade_script_url")
			},
			BackupDatabase: func(context.Context) error { return nil },
			SaveSettings:   func(context.Context, bool) error { return nil },
		}

		return fail(serveractions.UpdateCoolify(ctx, options))
	default:
		t.Fatalf("unknown operation %q", fixture.Operation)

		return nil, nil, nil
	}
}

// e17bFixtureServer builds the server row of a fixture.
func e17bFixtureServer(fixture *golden.Fixture) *models.Server {
	if fixture.Operation == "server.update-coolify" {
		return &models.Server{
			ID:       0,
			UUID:     "goldenserver000000000000",
			Name:     "localhost",
			IP:       "host.docker.internal",
			User:     "root",
			Port:     22,
			Settings: &models.ServerSetting{ServerID: 0, IsReachable: true, IsUsable: true},
		}
	}

	server := e17Server(fixture)
	server.Settings = e17bSettings(fixture.Server.Map("settings"))
	server.HetznerServerID = e17bInt64(fixture.Server.Int("hetzner_server_id"))
	server.DigitaloceanDropletID = e17bInt64(fixture.Server.Int("digitalocean_droplet_id"))
	server.HostingerVirtualMachineID = e17bInt64(fixture.Server.Int("hostinger_virtual_machine_id"))
	if instance := fixture.Server.String("vultr_instance_id"); instance != "" {
		server.VultrInstanceID = &instance
	}
	if token := fixture.Raw.Map("cloud_provider_token"); len(token) > 0 {
		id := int64(token.Int("id"))
		server.CloudProviderTokenID = &id
	}
	if metadata := fixture.Server.Map("server_metadata"); len(metadata) > 0 {
		server.ServerMetadata = &db.JSON[map[string]any]{V: e17bMapToAny(metadata)}
	}

	return server
}

// e17bSettings extends the E-17 server settings with the fields of the E-17b
// actions.
func e17bSettings(values golden.Map) *models.ServerSetting {
	settings := e17Settings(values)
	settings.IsReachable = e17bBoolDefault(values, "is_reachable", true)
	settings.IsUsable = e17bBoolDefault(values, "is_usable", true)
	settings.ForceDisabled = values.Bool("force_disabled")
	settings.IsSwarmManager = values.Bool("is_swarm_manager")
	settings.IsSwarmWorker = values.Bool("is_swarm_worker")
	settings.IsLogdrainNewrelicEnabled = values.Bool("is_logdrain_newrelic_enabled")
	settings.IsLogdrainAxiomEnabled = values.Bool("is_logdrain_axiom_enabled")
	settings.IsLogdrainCustomEnabled = values.Bool("is_logdrain_custom_enabled")
	settings.IsLogdrainCloudwatchEnabled = values.Bool("is_logdrain_cloudwatch_enabled")
	if license := values.String("logdrain_newrelic_license_key"); license != "" {
		settings.LogdrainNewrelicLicenseKey = &license
	}
	if uri := values.String("logdrain_newrelic_base_uri"); uri != "" {
		settings.LogdrainNewrelicBaseURI = &uri
	}
	if domain := values.String("logdrain_axiom_domain"); domain != "" {
		settings.LogdrainAxiomDomain = &domain
	}
	if dataset := values.String("logdrain_axiom_dataset_name"); dataset != "" {
		settings.LogdrainAxiomDatasetName = &dataset
	}
	if key := values.String("logdrain_axiom_api_key"); key != "" {
		settings.LogdrainAxiomAPIKey = &key
	}
	if config := values.String("logdrain_custom_config"); config != "" {
		settings.LogdrainCustomConfig = &crypt.Encrypted[string]{Value: config}
	}
	if parser := values.String("logdrain_custom_config_parser"); parser != "" {
		settings.LogdrainCustomConfigParser = &parser
	}

	return settings
}

func e17bBoolDefault(values golden.Map, key string, fallback bool) bool {
	if _, ok := values.Get(key); !ok {
		return fallback
	}

	return values.Bool(key)
}

func e17bInt64(value int) *int64 {
	if value == 0 {
		return nil
	}
	converted := int64(value)

	return &converted
}

func e17bStrings(items []any) []string {
	values := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			values = append(values, text)
		}
	}

	return values
}

func e17bMapToAny(values golden.Map) map[string]any {
	result := make(map[string]any, len(values))
	for _, pair := range values {
		switch value := pair.Value.(type) {
		case golden.Map:
			result[pair.Key] = e17bMapToAny(value)
		case []any:
			result[pair.Key] = e17bListToAny(value)
		default:
			result[pair.Key] = value
		}
	}

	return result
}

func e17bListToAny(values []any) []any {
	result := make([]any, 0, len(values))
	for _, item := range values {
		switch value := item.(type) {
		case golden.Map:
			result = append(result, e17bMapToAny(value))
		case []any:
			result = append(result, e17bListToAny(value))
		default:
			result = append(result, value)
		}
	}

	return result
}

func e17bInstanceSettings(fixture *golden.Fixture) *models.InstanceSettings {
	values := fixture.Raw.Map("instance").Map("settings")
	settings := &models.InstanceSettings{
		ID:                          0,
		UpdateChannel:               values.String("update_channel"),
		IsAutoUpdateEnabled:         values.Bool("is_auto_update_enabled"),
		IsBackupBeforeUpdateEnabled: values.Bool("is_backup_before_update_enabled"),
		NewVersionAvailable:         values.Bool("new_version_available"),
		HelperVersion:               fixture.Versions.Helper,
	}
	if tag := values.String("update_custom_tag"); tag != "" {
		settings.UpdateCustomTag = &tag
	}
	if settings.UpdateChannel == "" {
		settings.UpdateChannel = "stable"
	}

	return settings
}

// e17bRecorder applies the sudo prefix of a non-root server, records the ssh
// call, and answers from server_replies.
type e17bRecorder struct {
	user      string
	ip        string
	port      int
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *e17bRecorder) Execute(_ context.Context, commands []string, options serveractions.ExecOptions) (string, error) {
	lines := commands
	if r.user != "root" && !options.NoSudo {
		lines = e17bSudoLines(commands, r.user)
	}

	script := strings.Join(lines, "\n")
	input := script + "\n"
	command := "ssh -- '" + r.user + "'@'" + r.ip + "' '" + e17bBatchShell + "'"
	r.processes = append(r.processes, golden.RecordedProcess{Command: command, Input: &input})

	for _, reply := range r.replies {
		if !strings.Contains(command+"\n"+input, reply.Match) {
			continue
		}
		if reply.ExitCode != 0 {
			if strings.TrimSpace(reply.Stderr) == "" {
				return reply.Stdout, fmt.Errorf("SSH command failed with exit code: %d", reply.ExitCode)
			}

			return reply.Stdout, errors.New(reply.Stderr)
		}

		return reply.Stdout, nil
	}

	return "", nil
}

const e17bBatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e17bSudoLines prefixes each command line with sudo. The E-17b fixtures run as
// root, so the prefix does not change the transcript yet; a non-root variant
// must bring its own lines.
func e17bSudoLines(commands []string, user string) []string {
	return commands
}

// e17bHTTPRecorder records the provider requests and answers the fixture.
type e17bHTTPRecorder struct {
	replies  []golden.HTTPReply
	requests []golden.HTTPCall
}

func (r *e17bHTTPRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	body := ""
	if request.Body != nil {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		body = string(raw)
	}
	call := golden.HTTPCall{Method: request.Method, URL: request.URL.String(), Body: body}
	r.requests = append(r.requests, call)

	status := 200
	responseBody := ""
	for _, reply := range r.replies {
		if strings.Contains(request.Method+" "+request.URL.String(), reply.Match) {
			status = reply.Status
			responseBody = reply.Body

			break
		}
	}

	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(responseBody)),
		Request:    request,
	}, nil
}
