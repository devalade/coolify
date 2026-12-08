package notifications_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
	"app/notifications"
)

// n07Fixture is the PHP output of every server notification: the message of
// each channel and the throttle row it claims.
type n07Fixture struct {
	Timestamp              int64                    `json:"timestamp"`
	AppURL                 string                   `json:"app_url"`
	Notifications          map[string]n07PhpMessage `json:"notifications"`
	HighDiskUsageRecovered []struct {
		DiskUsage float64 `json:"disk_usage"`
		Threshold float64 `json:"threshold"`
		Recovered bool    `json:"recovered"`
	} `json:"high_disk_usage_recovered"`
}

type n07PhpMessage struct {
	Event    string `json:"event"`
	Throttle *struct {
		Name            string `json:"name"`
		SubjectType     string `json:"subject_type"`
		SubjectID       int64  `json:"subject_id"`
		IntervalMinutes int    `json:"interval_minutes"`
	} `json:"throttle"`
	Mail struct {
		Subject string          `json:"subject"`
		View    string          `json:"view"`
		Data    json.RawMessage `json:"data"`
	} `json:"mail"`
	Discord json.RawMessage `json:"discord"`
	Slack   struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Color       string `json:"color"`
	} `json:"slack"`
	Telegram json.RawMessage `json:"telegram"`
	Pushover json.RawMessage `json:"pushover"`
	Webhook  json.RawMessage `json:"webhook"`
}

// n07Notification is the message side of a server notification.
type n07Notification interface {
	Mail() mail.Message
	Discord() notifications.DiscordMessage
	Slack() notifications.SlackMessage
	Telegram() notifications.TelegramMessage
	Pushover() notifications.PushoverMessage
	Webhook() notifications.WebhookPayload
}

// n07Throttled is the throttle side of a notification that repeats at most
// once per interval.
type n07Throttled interface {
	ThrottleName() string
	ThrottleSubject() (notifications.Subject, bool)
	ThrottleIntervalMinutes() int
}

// TestServerNotificationsMatchPHP is the N-07 gate: every server notification
// renders the same mail, Discord, Slack, Telegram, Pushover and webhook message
// as the PHP notification, and claims the same throttle row.
func TestServerNotificationsMatchPHP(t *testing.T) {
	fixture := n07LoadFixture(t)

	production := n07Server(7, "production", "srv-production-uuid", &models.ServerSetting{
		ServerDiskUsageNotificationIntervalHours: 24,
		ServerDiskUsageNotificationThreshold:     80,
	})
	staging := n07Server(8, "staging", "srv-staging-uuid", &models.ServerSetting{
		ServerDiskUsageNotificationIntervalHours: 6,
	})
	patched := n07Server(9, "patched", "srv-patched-uuid", &models.ServerSetting{
		IsAutoSecurityUpdatesEnabled: true,
		AutoSecurityUpdatesTime:      "04:30",
	})

	three, yes := 3, true
	patchData := notifications.PatchData{
		TotalUpdates:    7,
		SecurityUpdates: &three,
		Updates:         n07Updates(),
		RebootRequired:  &yes,
		OSID:            "ubuntu",
		PackageManager:  "apt",
	}
	patchError := notifications.PatchData{
		Error:          "apt-get update failed: Could not resolve archive.ubuntu.com",
		OSID:           "ubuntu",
		PackageManager: "apt",
	}
	patchMinimal := notifications.PatchData{
		TotalUpdates: 2,
		Updates: []map[string]any{
			{"package": "snapd", "current_version": "2.63", "new_version": "2.64"},
			{"package": "rsync", "current_version": "3.2.7", "new_version": "3.2.8"},
		},
		OSID:           "alpine",
		PackageManager: "apk",
	}

	traefik := []models.Server{
		*n07ServerValue(11, "edge-a", "srv-edge-a-uuid", map[string]any{
			"type": "patch_update", "current": "2.10.4", "latest": "2.11.0",
			"newer_branch_target": "v3.6", "newer_branch_latest": "3.6.2",
		}),
		*n07ServerValue(12, "edge-b", "srv-edge-b-uuid", map[string]any{
			"type": "patch_update", "current": "3.5.1", "latest": "3.5.4",
		}),
		*n07ServerValue(13, "edge-c", "srv-edge-c-uuid", map[string]any{
			"type": "minor_upgrade", "current": "3.4.0", "latest": "3.6.1", "upgrade_target": "3.6",
		}),
	}
	traefikPatchOnly := []models.Server{
		*n07ServerValue(14, "proxy-a", "srv-proxy-a-uuid", map[string]any{
			"type": "patch_update", "current": "3.5.1", "latest": "3.5.4",
		}),
		*n07ServerValue(15, "proxy-b", "srv-proxy-b-uuid", map[string]any{
			"type": "patch_update", "current": "3.5.3", "latest": "3.5.4",
		}),
	}

	sslResources := []notifications.SslResource{
		{Name: "coolify-db", UUID: "uuid-db-1", EnvironmentUUID: "uuid-env-1", ProjectUUID: "uuid-project-1"},
		{Name: "analytics", UUID: "uuid-db-2", EnvironmentUUID: "uuid-env-2", ProjectUUID: "uuid-project-2"},
	}

	appURL := fixture.AppURL
	options := notifications.PayloadOptions{
		Version: "4.0.0",
		AppURL:  appURL,
		Now:     time.Unix(fixture.Timestamp, 0).UTC(),
	}

	renderers := map[string]n07Notification{
		"docker_cleanup_failed":               notifications.NewDockerCleanupFailed(production, "Cleaned up 1.2GB of unused images.", appURL),
		"docker_cleanup_success":              notifications.NewDockerCleanupSuccess(production, "Cleaned up 4.5GB of unused images, containers and volumes.", appURL),
		"force_disabled":                      notifications.NewForceDisabled(staging, appURL),
		"force_enabled":                       notifications.NewForceEnabled(staging, appURL),
		"hetzner_deletion_failed":             notifications.NewHetznerDeletionFailed(12345678, 1, "Hetzner API returned 503 Service Unavailable.", appURL),
		"high_disk_usage":                     notifications.NewHighDiskUsage(production, 92, 80, appURL),
		"host_key_changed":                    notifications.NewHostKeyChanged(production, appURL),
		"reachable":                           notifications.NewReachable(staging, appURL, false),
		"unreachable":                         notifications.NewUnreachable(staging, appURL, false),
		"server_patch":                        notifications.NewServerPatchCheck(patched, patchData, appURL),
		"server_patch_error":                  notifications.NewServerPatchCheck(patched, patchError, appURL),
		"server_patch_minimal":                notifications.NewServerPatchCheck(patched, patchMinimal, appURL),
		"traefik_version_outdated":            notifications.NewTraefikVersionOutdated(traefik, appURL),
		"traefik_version_outdated_patch_only": notifications.NewTraefikVersionOutdated(traefikPatchOnly, appURL),
		"ssl_expiration":                      notifications.NewSslExpiration(sslResources, appURL),
	}

	for name, want := range fixture.Notifications {
		renderer, ok := renderers[name]
		if !ok {
			t.Fatalf("the PHP fixture has %s, which the Go test does not build", name)
		}

		t.Run(name, func(t *testing.T) {
			n07AssertMessageMatchesPHP(t, name, want, renderer, options)
		})
	}

	if len(renderers) != len(fixture.Notifications) {
		t.Fatalf("the Go test builds %d notifications, the PHP fixture has %d", len(renderers), len(fixture.Notifications))
	}

	t.Run("high disk usage recovery margin", func(t *testing.T) {
		for _, test := range fixture.HighDiskUsageRecovered {
			if got := notifications.HighDiskUsageHasRecovered(test.DiskUsage, test.Threshold); got != test.Recovered {
				t.Fatalf("hasRecovered(%v, %v) = %v, want %v", test.DiskUsage, test.Threshold, got, test.Recovered)
			}
		}
		if notifications.HighDiskUsageRecoveryMargin != 5 {
			t.Fatalf("recovery margin = %d, want 5", notifications.HighDiskUsageRecoveryMargin)
		}
	})

	t.Run("team channels and throttle", func(t *testing.T) {
		throttle, ok := renderers["high_disk_usage"].(n07Throttled)
		if !ok {
			t.Fatal("high disk usage is not throttled")
		}
		subject, ok := throttle.ThrottleSubject()
		if !ok || subject.Type != "App\\Models\\Server" || subject.ID != 7 {
			t.Fatalf("throttle subject = %+v, %v", subject, ok)
		}
		if throttle.ThrottleIntervalMinutes() != 24*60 {
			t.Fatalf("interval = %d, want %d", throttle.ThrottleIntervalMinutes(), 24*60)
		}
	})

	t.Run("messages follow the enabled channels", func(t *testing.T) {
		teamNotification, ok := renderers["high_disk_usage"].(interface {
			Messages(*notifications.Recipient) (notification.Messages, error)
		})
		if !ok {
			t.Fatal("high disk usage does not build messages")
		}

		all, err := teamNotification.Messages(&notifications.Recipient{Team: &models.Team{ID: 1}, Settings: n07ChannelSettings(true)})
		if err != nil {
			t.Fatalf("build the messages: %v", err)
		}
		if _, ok := all.Mail.(mail.Message); !ok {
			t.Fatalf("mail = %T, want a mail.Message", all.Mail)
		}
		if len(all.Channels) != 5 {
			t.Fatalf("%d channel messages, want 5", len(all.Channels))
		}
		for _, message := range all.Channels {
			switch message.(type) {
			case notifications.DiscordMessage, notifications.SlackMessage, notifications.TelegramMessage, notifications.PushoverMessage, notifications.WebhookPayload:
			default:
				t.Fatalf("unexpected channel message %T", message)
			}
		}

		discordOnly, err := teamNotification.Messages(&notifications.Recipient{Team: &models.Team{ID: 1}, Settings: n07ChannelSettings(false)})
		if err != nil {
			t.Fatalf("build the discord message: %v", err)
		}
		if discordOnly.Mail != nil || len(discordOnly.Channels) != 1 {
			t.Fatalf("discord only = %d channels and mail %v, want 1 channel and no mail", len(discordOnly.Channels), discordOnly.Mail)
		}

		limited, err := notifications.NewUnreachable(staging, appURL, true).Messages(&notifications.Recipient{Team: &models.Team{ID: 1}, Settings: n07ChannelSettings(true)})
		if err != nil {
			t.Fatalf("build the rate limited messages: %v", err)
		}
		if limited.Mail != nil || len(limited.Channels) != 0 {
			t.Fatalf("a rate limited notification built %d channels", len(limited.Channels))
		}
	})
}

// n07AssertMessageMatchesPHP compares every channel message of one notification
// with the PHP output.
func n07AssertMessageMatchesPHP(t *testing.T, name string, want n07PhpMessage, got n07Notification, options notifications.PayloadOptions) {
	t.Helper()

	renderer, ok := got.(interface{ Event() string })
	if !ok || renderer.Event() != want.Event {
		t.Fatalf("%s: event = %v, want %s", name, got, want.Event)
	}

	mailMessage := got.Mail()
	if mailMessage.Subject != want.Mail.Subject {
		t.Fatalf("%s: mail subject = %q, want %q", name, mailMessage.Subject, want.Mail.Subject)
	}
	if mailMessage.View != want.Mail.View {
		t.Fatalf("%s: mail view = %q, want %q", name, mailMessage.View, want.Mail.View)
	}
	n07AssertJSON(t, name+" mail data", want.Mail.Data, mailMessage.Data)

	n07AssertJSON(t, name+" discord", want.Discord, got.Discord().Payload(options))
	n07AssertJSON(t, name+" slack", n07Marshal(t, want.Slack), n07SlackPayload(got.Slack()))
	n07AssertJSON(t, name+" telegram", want.Telegram, got.Telegram())
	n07AssertJSON(t, name+" webhook", want.Webhook, got.Webhook())

	payload, err := got.Pushover().Payload(options, "pushover-token", "pushover-user")
	if err != nil {
		t.Fatalf("%s: build the pushover payload: %v", name, err)
	}
	n07AssertJSON(t, name+" pushover", want.Pushover, payload)

	throttle, isThrottled := got.(n07Throttled)
	if want.Throttle == nil {
		if isThrottled {
			t.Fatalf("%s: is throttled, the PHP notification is not", name)
		}

		return
	}
	if !isThrottled {
		t.Fatalf("%s: is not throttled, the PHP notification is", name)
	}

	subject, ok := throttle.ThrottleSubject()
	if !ok || subject.Type != want.Throttle.SubjectType || subject.ID != want.Throttle.SubjectID {
		t.Fatalf("%s: throttle subject = %+v, %v, want %s %d", name, subject, ok, want.Throttle.SubjectType, want.Throttle.SubjectID)
	}
	if throttle.ThrottleName() != want.Throttle.Name {
		t.Fatalf("%s: throttle name = %q, want %q", name, throttle.ThrottleName(), want.Throttle.Name)
	}
	if throttle.ThrottleIntervalMinutes() != want.Throttle.IntervalMinutes {
		t.Fatalf("%s: throttle interval = %d, want %d", name, throttle.ThrottleIntervalMinutes(), want.Throttle.IntervalMinutes)
	}
}

// n07LoadFixture loads the PHP messages recorded in testdata/n07/messages.json.
// When PHP and the app autoload are available, it rebuilds the messages and
// fails if the recorded fixture is stale, so the gate stays honest.
func n07LoadFixture(t *testing.T) n07Fixture {
	t.Helper()

	recorded, err := os.ReadFile("testdata/n07/messages.json")
	if err != nil {
		t.Fatalf("read the PHP fixture: %v", err)
	}

	if autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD"); autoload != "" {
		if _, err := exec.LookPath("php"); err == nil {
			generated, err := exec.Command("php", "testdata/n07/payloads.php", autoload).Output()
			if err != nil {
				t.Fatalf("generate the PHP messages: %v", err)
			}
			if !n07SameJSON(t, recorded, generated) {
				t.Fatal("testdata/n07/messages.json is stale; regenerate it with php testdata/n07/payloads.php <vendor/autoload.php>")
			}
		}
	}

	var fixture n07Fixture
	decoder := json.NewDecoder(bytes.NewReader(recorded))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode the PHP messages: %v", err)
	}

	return fixture
}

// n07SameJSON reports whether two JSON documents hold the same value.
func n07SameJSON(t *testing.T, left, right []byte) bool {
	t.Helper()

	var leftValue, rightValue any
	if err := json.Unmarshal(left, &leftValue); err != nil {
		t.Fatalf("decode the fixture: %v", err)
	}
	if err := json.Unmarshal(right, &rightValue); err != nil {
		t.Fatalf("decode the generated messages: %v", err)
	}

	return reflect.DeepEqual(leftValue, rightValue)
}

// n07Server builds a server with the settings row its notifications read.
func n07Server(id int64, name, uuid string, settings *models.ServerSetting) *models.Server {
	server := n07ServerValue(id, name, uuid, nil)
	server.Settings = settings

	return server
}

// n07ServerValue builds a server with the Traefik version information its
// proxy notification reads.
func n07ServerValue(id int64, name, uuid string, outdated map[string]any) *models.Server {
	server := &models.Server{ID: id, Name: name, UUID: uuid}
	if outdated != nil {
		server.TraefikOutdatedInfo = &db.JSON[map[string]any]{V: outdated}
	}

	return server
}

// n07Updates is the package update list the patch notification reports.
func n07Updates() []map[string]any {
	return []map[string]any{
		{"package": "docker-ce", "current_version": "5:27.3.1", "new_version": "5:27.4.0", "architecture": "amd64", "repository": "docker", "security": false, "risk": "docker"},
		{"package": "linux-image-generic", "current_version": "6.8.0-45", "new_version": "6.8.0-47", "architecture": "amd64", "repository": "ubuntu-security", "security": true, "risk": "kernel"},
		{"package": "openssl", "current_version": "3.0.2-0ubuntu1.15", "new_version": "3.0.2-0ubuntu1.16", "architecture": "amd64", "repository": "ubuntu-security", "security": true, "risk": "system"},
		{"package": "curl", "current_version": "7.81.0-1ubuntu1.15", "new_version": "7.81.0-1ubuntu1.16", "architecture": "amd64", "repository": "ubuntu-security", "security": true, "risk": "system"},
		{"package": "vim", "current_version": "8.2.1", "new_version": "8.2.2", "architecture": "amd64", "repository": "ubuntu", "security": false, "risk": nil},
		{"package": "git", "current_version": "1:2.34.1", "new_version": "1:2.34.2", "architecture": "amd64", "repository": "ubuntu", "security": false, "risk": nil},
		{"package": "nginx", "current_version": "1.18.0", "new_version": "1.18.1", "architecture": "amd64", "repository": "ubuntu", "security": false, "risk": nil},
	}
}

// n07ChannelSettings turns the server disk usage event on for every channel, or
// only for Discord. Every channel has a row, as a loaded team would, because a
// missing row is a nil pointer the settings helpers do not expect.
func n07ChannelSettings(all bool) models.TeamNotificationSettings {
	return models.TeamNotificationSettings{
		Email: &models.EmailNotificationSettings{
			UseInstanceEmailSettings:          all,
			ServerDiskUsageEmailNotifications: all,
		},
		Discord: &models.DiscordNotificationSettings{
			DiscordEnabled:                      true,
			ServerDiskUsageDiscordNotifications: true,
		},
		Slack: &models.SlackNotificationSettings{
			SlackEnabled:                      all,
			ServerDiskUsageSlackNotifications: all,
		},
		Telegram: &models.TelegramNotificationSettings{
			TelegramEnabled:                      all,
			ServerDiskUsageTelegramNotifications: all,
		},
		Pushover: &models.PushoverNotificationSettings{
			PushoverEnabled:                      all,
			ServerDiskUsagePushoverNotifications: all,
		},
		Webhook: &models.WebhookNotificationSettings{
			WebhookEnabled:                      all,
			ServerDiskUsageWebhookNotifications: all,
		},
	}
}

// n07SlackPayload names the Slack fields so they compare with the PHP object.
func n07SlackPayload(message notifications.SlackMessage) map[string]string {
	return map[string]string{
		"title":       message.Title,
		"description": message.Description,
		"color":       message.Color,
	}
}

// n07AssertJSON compares a Go value with the JSON the PHP code produced.
func n07AssertJSON(t *testing.T, name string, wantRaw json.RawMessage, got any) {
	t.Helper()

	gotJSON := n07Marshal(t, got)

	var want, gotValue any
	if err := json.Unmarshal(wantRaw, &want); err != nil {
		t.Fatalf("%s: decode the PHP value: %v", name, err)
	}
	if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
		t.Fatalf("%s: decode the Go value: %v", name, err)
	}

	if !reflect.DeepEqual(gotValue, want) {
		t.Fatalf("%s:\n Go:  %s\n PHP: %s", name, gotJSON, wantRaw)
	}
}

// n07Marshal encodes a Go value, failing the test when it cannot.
func n07Marshal(t *testing.T, value any) json.RawMessage {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	return encoded
}
