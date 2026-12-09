package golden_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cryptossh "golang.org/x/crypto/ssh"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/internal/serveractions"
	"app/internal/ssh"
	"app/models"
	"app/tests/golden"
)

// e17BatchShell is the remote shell that the SSH helper runs, so Decode sees
// the same call as the PHP helper.
const e17BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// TestServerActionsGoldenTranscripts runs every fixture of
// tests/Fixtures/golden/server-actions through the ported actions and compares
// the calls with the transcript that the PHP actions produced.
func TestServerActionsGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("server-actions")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no server action fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			errorText, processes := e17RunFixture(t, fixture)

			transcript, err := golden.Decode(processes, map[string]string{fixture.Server.String("ip"): fixture.Server.String("name")})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				Error:     errorText,
			}
			golden.AssertMatchesExpected(t, document, "server-actions", testCase.Name, fixture.Compare)
		})
	}
}

// e17RunFixture runs one operation with a recorded remote transport and
// returns the message the user sees and the recorded calls.
func e17RunFixture(t *testing.T, fixture *golden.Fixture) (*string, []golden.RecordedProcess) {
	t.Helper()

	server := e17Server(fixture)
	exec := &e17Recorder{user: server.User, ip: server.IP, port: int(server.Port), replies: fixture.ServerReplies}
	ctx := context.Background()

	fail := func(err error) (*string, []golden.RecordedProcess) {
		if err == nil {
			return nil, exec.processes
		}
		message := err.Error()

		return &message, exec.processes
	}

	switch fixture.Operation {
	case "server.keys-add":
		oldKey := e17PrivateKey(t, fixture, "old")
		newKey := e17PrivateKey(t, fixture, "new")
		oldBody, err := oldKey.PublicKeyBody()
		if err != nil {
			t.Fatal(err)
		}
		newLine, err := newKey.AuthorizedKeysLine(e17Instance(fixture))
		if err != nil {
			t.Fatal(err)
		}

		return fail(serveractions.Add(ctx, exec, server, serveractions.AddOptions{
			AuthorizedKeysLine: newLine,
			OldPublicKeyBody:   oldBody,
		}))
	case "server.keys-undo-add":
		oldKey := e17PrivateKey(t, fixture, "old")
		newKey := e17PrivateKey(t, fixture, "new")
		oldBody, err := oldKey.PublicKeyBody()
		if err != nil {
			t.Fatal(err)
		}
		newBody, err := newKey.PublicKeyBody()
		if err != nil {
			t.Fatal(err)
		}
		newLine, err := newKey.AuthorizedKeysLine(e17Instance(fixture))
		if err != nil {
			t.Fatal(err)
		}

		return fail(serveractions.UndoAdd(ctx, exec, server, serveractions.UndoAddOptions{
			NewPublicKeyBody:   newBody,
			AuthorizedKeysLine: newLine,
			OldPublicKeyBody:   oldBody,
			UsedOnSameHost:     false,
		}))
	case "server.keys-remove":
		oldKey := e17PrivateKey(t, fixture, "old")
		oldBody, err := oldKey.PublicKeyBody()
		if err != nil {
			t.Fatal(err)
		}

		return fail(serveractions.RemovePublicKey(ctx, exec, server, oldBody, false))
	case "server.cloudflared-configure":
		tunnel := fixture.Raw.Map("tunnel")

		return fail(serveractions.ConfigureCloudflared(ctx, exec, tunnel.String("token")))
	case "server.cloudflared-update":
		return fail(serveractions.UpdateCloudflared(ctx, exec))
	case "server.sentinel-start":
		options := e17SentinelOptions(fixture, server)
		options.Restart = fixture.Raw.Map("sentinel").Bool("restart")
		_, err := serveractions.StartSentinel(ctx, exec, server, options)

		return fail(err)
	case "server.sentinel-stop":
		return fail(serveractions.StopSentinel(ctx, exec, server))
	case "server.sentinel-check":
		options := serveractions.SentinelCheckOptions{
			Start:               e17SentinelOptions(fixture, server),
			LatestVersion:       fixture.Raw.Map("sentinel").String("latest_version"),
			WaitingSince:        server.SentinelWaitingSince,
			UpdatedAt:           server.SentinelUpdatedAt,
			PushIntervalSeconds: e17Int32Ptr(server.Settings.SentinelPushIntervalSeconds),
			Now:                 fixture.Now,
			AllowStallRestart:   func() bool { return true },
			RememberPushProblem: func(string) {},
		}
		_, err := serveractions.CheckAndStartSentinel(ctx, exec, server, options)

		return fail(err)
	case "server.cleanup":
		cleanup := fixture.Raw.Map("cleanup")
		if cleanup.Bool("only_above_threshold") {
			usage, err := serveractions.DiskUsage(ctx, exec)
			if err != nil {
				return fail(err)
			}
			if isNumeric(usage) && atoi(usage) < int(server.Settings.DockerCleanupThreshold) {
				return nil, exec.processes
			}
		}
		options := e17CleanupOptions(fixture, server)
		options.DeleteUnusedVolumes = cleanup.Bool("delete_unused_volumes")
		options.DeleteUnusedNetworks = cleanup.Bool("delete_unused_networks")

		_, err := serveractions.Cleanup(ctx, exec, options)

		return fail(err)
	default:
		t.Fatalf("unknown operation %q", fixture.Operation)

		return nil, nil
	}
}

// e17Server builds the server row that the fixture describes.
func e17Server(fixture *golden.Fixture) *models.Server {
	settings := fixture.Server.Map("settings")
	server := &models.Server{
		ID:       1,
		UUID:     fixture.Server.String("uuid"),
		Name:     fixture.Server.String("name"),
		IP:       fixture.Server.String("ip"),
		User:     fixture.Server.String("user"),
		Port:     int32(fixture.Server.Int("port")),
		Settings: e17Settings(settings),
	}
	if server.User == "" {
		server.User = "root"
	}
	if server.Port == 0 {
		server.Port = 22
	}
	proxyType := fixture.Server.String("proxy")
	if proxyType == "" {
		proxyType = "NONE"
	}
	server.Proxy = &db.JSON[map[string]any]{V: map[string]any{"type": proxyType}}
	if since, ok := parseOptionalTime(fixture.Server.String("sentinel_waiting_since")); ok {
		server.SentinelWaitingSince = &since
	}
	if updated, ok := parseOptionalTime(fixture.Server.String("sentinel_updated_at")); ok {
		server.SentinelUpdatedAt = updated
	}

	return server
}

func e17Settings(values golden.Map) *models.ServerSetting {
	settings := &models.ServerSetting{
		ServerID:                          1,
		IsReachable:                       true,
		IsUsable:                          true,
		IsSentinelEnabled:                 values.Bool("is_sentinel_enabled"),
		IsMetricsEnabled:                  values.Bool("is_metrics_enabled"),
		SentinelMetricsRefreshRateSeconds: int32(values.Int("sentinel_metrics_refresh_rate_seconds")),
		SentinelMetricsHistoryDays:        int32(values.Int("sentinel_metrics_history_days")),
		SentinelPushIntervalSeconds:       int32(values.Int("sentinel_push_interval_seconds")),
		IsSentinelDebugEnabled:            values.Bool("is_sentinel_debug_enabled"),
		DockerCleanupThreshold:            int32(values.Int("docker_cleanup_threshold")),
		DisableApplicationImageRetention:  values.Bool("disable_application_image_retention"),
		DynamicTimeout:                    int32(values.Int("dynamic_timeout")),
		IsTrafficAnalyticsEnabled:         values.Bool("is_traffic_analytics_enabled"),
		TrafficTopn:                       int32(values.Int("traffic_topn")),
		TrafficSampleThreshold:            int32(values.Int("traffic_sample_threshold")),
		TrafficRetention1hDays:            int32(values.Int("traffic_retention_1h_days")),
		TrafficRetention1dDays:            int32(values.Int("traffic_retention_1d_days")),
		IsGeoipEnabled:                    values.Bool("is_geoip_enabled"),
		GeoipRefreshDays:                  int32(values.Int("geoip_refresh_days")),
		TrafficIPMode:                     models.TrafficIPMode(values.String("traffic_ip_mode")),
	}
	if token := values.String("sentinel_token"); token != "" {
		settings.SentinelToken = &crypt.Encrypted[string]{Value: token}
	}
	if url := values.String("sentinel_custom_url"); url != "" {
		settings.SentinelCustomURL = &url
	}
	if license := values.String("geoip_maxmind_license_key"); license != "" {
		settings.GeoipMaxmindLicenseKey = &crypt.Encrypted[string]{Value: license}
	}
	if settings.DockerCleanupThreshold == 0 {
		settings.DockerCleanupThreshold = 80
	}

	return settings
}

func e17SentinelOptions(fixture *golden.Fixture, server *models.Server) serveractions.SentinelOptions {
	settings := server.Settings
	token := ""
	if settings.SentinelToken != nil {
		token = settings.SentinelToken.Value
	}
	endpoint := ""
	if settings.SentinelCustomURL != nil {
		endpoint = *settings.SentinelCustomURL
	}
	license := (*string)(nil)
	if settings.GeoipMaxmindLicenseKey != nil {
		value := settings.GeoipMaxmindLicenseKey.Value
		license = &value
	}
	basePath := "/data/coolify"

	return serveractions.SentinelOptions{
		Version:                   fixture.Raw.Map("sentinel").String("latest_version"),
		Token:                     token,
		Endpoint:                  endpoint,
		IsDev:                     false,
		RegistryURL:               e17RegistryURL(fixture),
		BaseConfigPath:            basePath,
		MetricsEnabled:            settings.IsMetricsEnabled,
		MetricsRefreshRateSeconds: e17Int32Ptr(settings.SentinelMetricsRefreshRateSeconds),
		MetricsHistoryDays:        e17Int32Ptr(settings.SentinelMetricsHistoryDays),
		PushIntervalSeconds:       e17Int32Ptr(settings.SentinelPushIntervalSeconds),
		Traffic: serveractions.SentinelTrafficOptions{
			CollectsTraffic:        server.IsTrafficAnalyticsEnabled() && server.HasTrafficAnalyticsProxy(),
			LogDirectory:           serveractions.TrafficLogDirectory(server, basePath, "", ""),
			TopN:                   e17Int32Ptr(settings.TrafficTopn),
			SampleThreshold:        e17Int32Ptr(settings.TrafficSampleThreshold),
			Retention1hDays:        e17Int32Ptr(settings.TrafficRetention1hDays),
			Retention1dDays:        e17Int32Ptr(settings.TrafficRetention1dDays),
			GeoIPEnabled:           settings.IsGeoipEnabled,
			GeoIPRefreshDays:       e17Int32Ptr(settings.GeoipRefreshDays),
			GeoIPMaxmindLicenseKey: license,
			TrafficIPMode:          settings.TrafficIPMode,
		},
	}
}

func e17CleanupOptions(fixture *golden.Fixture, server *models.Server) serveractions.CleanupOptions {
	applications := []serveractions.CleanupApplication{}
	for _, item := range fixture.Raw.List("applications") {
		values, ok := item.(golden.Map)
		if !ok {
			continue
		}
		keep := values.Int("docker_images_to_keep")
		applications = append(applications, serveractions.CleanupApplication{
			UUID:               values.String("uuid"),
			DockerImagesToKeep: e17Int32Ptr(int32(keep)),
		})
	}

	var activeDeployment *string
	deploying := map[string]bool{}
	for _, item := range fixture.Raw.List("deployments") {
		if values, ok := item.(golden.Map); ok {
			uuid := values.String("uuid")
			activeDeployment = &uuid
			for _, application := range applications {
				deploying[application.UUID] = true
			}

			break
		}
	}

	return serveractions.CleanupOptions{
		Applications:              applications,
		DeployingApplicationUUIDs: deploying,
		DisableImageRetention:     server.Settings.DisableApplicationImageRetention,
		ActiveDeploymentUUID:      activeDeployment,
		HelperVersion:             fixture.Versions.Helper,
		HelperImage:               e17RegistryURL(fixture) + "/coollabsio/coolify-helper",
		RcloneImage:               fixture.Raw.Map("instance").String("rclone_image"),
		BuildxMetadataVolume:      "$HOME/.docker/buildx",
	}
}

func e17RegistryURL(fixture *golden.Fixture) string {
	if registry := fixture.Raw.Map("instance").String("registry_url"); registry != "" {
		return registry
	}

	return "docker.io"
}

func e17Instance(fixture *golden.Fixture) string {
	instance := fixture.Raw.Map("instance")
	if id := instance.String("id"); id != "" {
		return id
	}

	return instance.String("url")
}

func e17PrivateKey(t *testing.T, fixture *golden.Fixture, name string) *models.PrivateKey {
	t.Helper()

	values := fixture.Raw.Map("keys").Map(name)
	pem := values.String("private_key")
	if _, err := cryptossh.ParsePrivateKey([]byte(pem)); err != nil {
		t.Fatalf("key %q: %v", name, err)
	}

	return &models.PrivateKey{
		UUID:       values.String("uuid"),
		PrivateKey: &crypt.Encrypted[string]{Value: pem},
	}
}

func e17Int32Ptr(value int32) *int32 {
	return &value
}

func parseOptionalTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, value)

	return parsed, err == nil
}

func isNumeric(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}

func atoi(value string) int {
	number := 0
	for _, char := range value {
		number = number*10 + int(char-'0')
	}

	return number
}

// e17Recorder applies the sudo prefix of a non-root server, records the ssh
// call, and answers from server_replies.
type e17Recorder struct {
	user      string
	ip        string
	port      int
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *e17Recorder) Execute(_ context.Context, commands []string, options serveractions.ExecOptions) (string, error) {
	lines := commands
	if r.user != "root" && !options.NoSudo {
		lines = ssh.SudoLines(commands, r.user)
	}

	script := strings.Join(lines, "\n")
	input := script + "\n"
	command := "ssh -- '" + r.user + "'@'" + r.ip + "' '" + e17BatchShell + "'"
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
