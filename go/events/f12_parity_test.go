package events_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"go.laravel.com/broadcast"

	"app/events"
)

// TestBroadcastsMatchPHP checks every event against events.json, which the PHP
// application produced with its own broadcast code. The frontend listens for
// the PHP class name, so a mismatch in the name, the channel, or a payload key
// breaks a page.
func TestBroadcastsMatchPHP(t *testing.T) {
	var fixture struct {
		Events []struct {
			Go       string         `json:"go"`
			Name     *string        `json:"name"`
			Channels []string       `json:"channels"`
			Payload  map[string]any `json:"payload"`
		} `json:"events"`
	}
	contents, err := os.ReadFile("testdata/f12/events.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if len(fixture.Events) == 0 {
		t.Fatal("the fixture has no events")
	}

	seen := map[string]int{}
	for _, want := range fixture.Events {
		t.Run(want.Go, func(t *testing.T) {
			event := f12Build(t, want.Go, seen[want.Go])
			seen[want.Go]++

			if want.Name == nil {
				if _, broadcasts := event.(broadcast.Event); broadcasts {
					t.Fatalf("%s broadcasts, but PHP only dispatches it", want.Go)
				}

				return
			}

			broadcasted, ok := event.(broadcast.Event)
			if !ok {
				t.Fatalf("%s doesn't broadcast, but PHP broadcasts it to %v", want.Go, want.Channels)
			}
			if got := broadcast.EventName(broadcasted); got != *want.Name {
				t.Errorf("the event name is %q, but PHP broadcasts %q", got, *want.Name)
			}

			var channels []string
			for _, channel := range broadcasted.BroadcastOn() {
				channels = append(channels, channel.String())
			}
			if !reflect.DeepEqual(channels, want.Channels) {
				t.Errorf("the channels are %v, but PHP broadcasts on %v", channels, want.Channels)
			}

			got := f12Payload(t, event)
			delete(want.Payload, "socket") // PHP's InteractsWithSockets adds it; Go excludes the socket when it publishes.
			f12AssertPayload(t, want.Go, got, want.Payload)
		})
	}
}

// f12Payload returns the JSON object that a subscriber receives for event.
func f12Payload(t *testing.T, event any) map[string]any {
	t.Helper()

	payload := event
	if shaped, ok := event.(interface{ BroadcastWith() any }); ok {
		payload = shaped.BroadcastWith()
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode the payload: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode the payload %s: %v", encoded, err)
	}

	return decoded
}

// f12AssertPayload compares the payloads, allowing only the encrypted payload
// of the two events whose ciphertext changes on every encryption.
func f12AssertPayload(t *testing.T, name string, got, want map[string]any) {
	t.Helper()

	switch name {
	case "ApplicationStopFailed", "DnsRecordConfigurationFinished":
		if len(got) != 1 || len(want) != 1 {
			t.Fatalf("the payload is %v, but PHP broadcasts %v", got, want)
		}
		if encrypted, _ := got["payload"].(string); encrypted == "" {
			t.Fatalf("the payload of %s isn't encrypted: %v", name, got)
		}

		return
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("the payload is %v, but PHP broadcasts %v", got, want)
	}
}

// f12Build returns the Go event that f12Count-th event of type name in the
// fixture stands for.
func f12Build(t *testing.T, name string, f12Count int) any {
	t.Helper()

	teamID := int64(1)
	serverTeamID := int64(3)
	serverUUID := "srv-uuid"
	userID := int64(42)
	activityID := int64(77)

	switch name {
	case "ApplicationConfigurationChanged":
		return events.ApplicationConfigurationChanged{TeamID: &teamID}
	case "ApplicationStatusChanged":
		return events.ApplicationStatusChanged{TeamID: &teamID}
	case "ApplicationStopFailed":
		return events.ApplicationStopFailed{
			TeamID:          1,
			ApplicationUUID: "app-uuid",
			Message:         "The driver failed.",
			Payload:         "ciphertext",
		}
	case "BackupCreated":
		return events.BackupCreated{TeamID: &teamID}
	case "CloudflareTunnelChanged":
		return events.CloudflareTunnelChanged{Data: map[string]any{"serverId": 9}}
	case "CloudflareTunnelConfigured":
		return events.CloudflareTunnelConfigured{TeamID: &teamID}
	case "DatabaseImportFinished":
		return events.DatabaseImportFinished{Data: map[string]any{"databaseUuid": "db-uuid"}}
	case "DatabaseProxyStopped":
		return events.DatabaseProxyStopped{TeamID: &teamID}
	case "DatabaseStatusChanged":
		return events.DatabaseStatusChanged{UserID: &userID}
	case "DnsRecordConfigurationFinished":
		return events.DnsRecordConfigurationFinished{
			TeamID:       1,
			ResourceType: f12String("application"),
			ResourceID:   "app-uuid",
			Hostname:     "example.test",
			Credential:   "cloudflare",
			Message:      "The record exists.",
			Conflict: map[string]any{
				"zone_id":   4,
				"record_id": "rec-1",
				"current":   "1.2.3.4",
				"proposed":  "5.6.7.8",
			},
			Payload: "ciphertext",
		}
	case "DockerCleanupDone":
		return events.DockerCleanupDone{
			TeamID:      &serverTeamID,
			ExecutionID: 55,
			ServerID:    9,
			Status:      "done",
		}
	case "FileStorageChanged":
		return events.FileStorageChanged{TeamID: &teamID}
	case "ImageScanUpdated":
		return events.ImageScanUpdated{
			TeamID:       &teamID,
			ResourceUUID: "app-uuid",
			ScanUUID:     "scan-uuid",
			Final:        f12Count == 0,
		}
	case "ProxyStatusChanged":
		return events.ProxyStatusChanged{Data: events.ProxyStatusChangedFor(9, 3)}
	case "ProxyStatusChangedUI":
		return events.ProxyStatusChangedUI{TeamID: &teamID, ActivityID: &activityID}
	case "RestoreJobFinished":
		return events.RestoreJobFinished{}
	case "S3RestoreJobFinished":
		return events.S3RestoreJobFinished{}
	case "ScheduledTaskDone":
		return events.ScheduledTaskDone{TeamID: &teamID}
	case "SentinelRestarted":
		return events.SentinelRestarted{
			TeamID:     &serverTeamID,
			ServerUUID: "srv-uuid",
			Version:    f12String("1.2.3"),
		}
	case "SentinelSynchronized":
		return events.SentinelSynchronized{TeamID: &serverTeamID, ServerUUID: "srv-uuid"}
	case "ServerPackagesUpdateFinished":
		return events.ServerPackagesUpdateFinished{Data: map[string]any{"server_uuid": "srv-uuid", "packages": []any{}}}
	case "ServerPatchCheckFinished":
		return events.ServerPatchCheckFinished{TeamID: &teamID, ServerUUID: &serverUUID}
	case "ServerReachabilityChanged":
		return events.ServerReachabilityChanged{}
	case "ServerValidated":
		return events.ServerValidated{TeamID: &teamID, ServerUUID: &serverUUID}
	case "ServiceChecked":
		return events.ServiceChecked{TeamID: &teamID}
	case "ServiceStartFinished":
		return events.ServiceStartFinished{Data: events.ServiceStartFinishedFor(12, 3)}
	case "ServiceStatusChanged":
		return events.ServiceStatusChanged{TeamID: &teamID}
	case "TestEvent":
		return events.TestEvent{TeamID: &teamID}
	case "TransferFinishChanged":
		return events.TransferFinishChanged{TeamID: &serverTeamID, ServerUUID: "srv-uuid"}
	}

	t.Fatalf("the test doesn't build %s", name)

	return nil
}

func f12String(value string) *string {
	return &value
}
