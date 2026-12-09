package imagescan_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"go.laravel.com/db"
	"testing"

	"go.laravel.com/model"

	"app/internal/imagescan"
	"app/models"
)

// TestE21CDeploymentGate proves the deploy gate of one application
// deployment: a new image with an exploited problem blocks the start, and a
// problem the running image already has only warns.
func TestE21CDeploymentGate(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the image scan gate")
	}
	dsn := e21bPrepareNamedDatabase(t, baseURL, "coolify_e21c_gate")
	client := e21cTestClient(t, dsn)
	ctx := client.Context()

	runningID := "sha256:" + strings.Repeat("c", 64)
	newID := "sha256:" + strings.Repeat("d", 64)

	blocked := false
	for _, testCase := range []struct {
		name     string
		findings []map[string]any
		blocked  bool
	}{
		{"a new exploited problem blocks", []map[string]any{{"id": "CVE-2024-1", "severity": "high", "package": "openssl", "version": "3.0.1", "type": "deb", "kev": true, "epss": 0.02}}, true},
		{"a problem the running image has only warns", []map[string]any{{"id": "CVE-2024-9", "severity": "low", "package": "zlib", "version": "1.3", "type": "deb"}}, false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			e21cTruncate(t, dsn)
			server := e21cSeedServer(t, ctx, dsn)
			application := e21cSeedApplication(t, ctx, dsn, server)
			e21cSeedGatePolicy(t, ctx)
			previous := e21cSeedDeployment(t, ctx, application, 1, models.DeploymentFinished)
			current := e21cSeedDeployment(t, ctx, application, 2, models.DeploymentInProgress)
			e21cSeedCompletedScan(t, ctx, server, application, previous.ID, runningID, []map[string]any{{"id": "CVE-2024-9", "severity": "low", "package": "zlib", "version": "1.3", "type": "deb"}})
			e21cSeedCompletedScan(t, ctx, server, application, current.ID, newID, testCase.findings)
			blocked = false

			var commands []string
			inspect := ""
			step := imagescan.E21cNewDeploymentImageScan(application, current, imagescan.Deps{})
			step.Read = func(name string) any {
				switch name {
				case "server":
					return server
				case "mainServer":
					return server
				case "pull_request_id":
					return int64(0)
				case "timeout":
					return int64(3600)
				case "production_image_name":
					return "nginx:1.27"
				case "container_name":
					return "golden-app"
				}

				return nil
			}
			step.Write = func(name, value string) {}
			step.SavedOutput = func(name string) string { return inspect }
			step.Run = func(ctx context.Context, entries ...imagescan.DeploymentCommand) error {
				for _, entry := range entries {
					commands = append(commands, entry.Command)
					if entry.Save == "image_scan_inspect" {
						inspect = newID + " nginx@sha256:" + strings.Repeat("b", 64)
					}
				}

				return nil
			}
			step.AddLog = func(message string, stderr bool) { blocked = blocked || strings.Contains(message, "Deploy blocked") }

			err := step.CheckGate(ctx, "nginx:1.27")
			var refused *imagescan.DeploymentBlocked
			if testCase.blocked {
				if !errors.As(err, &refused) {
					t.Fatalf("CheckGate error = %v, want DeploymentBlocked\ncommands: %v", err, commands)
				}
			} else if err != nil {
				t.Fatalf("CheckGate error = %v, want none\ncommands: %v", err, commands)
			}
			row, err := model.Find[models.ApplicationDeploymentQueue](ctx, current.ID)
			if err != nil {
				t.Fatalf("read the deployment: %v", err)
			}
			if row.ScanGateResult == nil {
				t.Fatal("scan_gate_result is nil")
			}
			got, _ := row.ScanGateResult.V["blocked"].(bool)
			if got != testCase.blocked {
				t.Fatalf("scan_gate_result.blocked = %v, want %v", got, testCase.blocked)
			}
			if testCase.blocked {
				if top, _ := row.ScanGateResult.V["top"].([]any); len(top) != 1 {
					t.Fatalf("top = %v, want one blocking problem", top)
				}
			} else if blocked {
				t.Fatal("a passing gate logged a blocked line")
			}
		})
	}
}

func e21cSeedGatePolicy(t *testing.T, ctx context.Context) {
	t.Helper()
	mode := models.ImageScanGateOn
	row := models.ImageScanPolicy{ScopeType: nil, ScopeID: nil, GateMode: &mode}
	if err := model.Create(ctx, &row); err != nil {
		t.Fatalf("create the scan policy: %v", err)
	}
}

func e21cSeedDeployment(t *testing.T, ctx context.Context, application *models.Application, id int64, status models.ApplicationDeploymentStatus) *models.ApplicationDeploymentQueue {
	t.Helper()
	row := models.ApplicationDeploymentQueue{
		ID: id, ApplicationID: e21cItoa(application.ID), DeploymentUUID: "e21cdep00000000000000" + e21cItoa(id),
		Commit: "abc" + e21cItoa(id), Status: status, PullRequestID: 0,
	}
	if err := model.Create(ctx, &row); err != nil {
		t.Fatalf("create deployment %d: %v", id, err)
	}

	return &row
}

func e21cSeedCompletedScan(t *testing.T, ctx context.Context, server *models.Server, application *models.Application, deploymentID int64, imageID string, findings []map[string]any) *models.ImageScan {
	t.Helper()
	var queueID *int64
	if deploymentID != 0 {
		queueID = &deploymentID
	}
	summary := models.ImageScan{
		UUID: "e21cscn" + e21cItoa(deploymentID) + imageID[len(imageID)-8:], ServerID: server.ID, ImageID: imageID,
		ResourceType: `App\Models\Application`, ResourceID: application.ID, ImageRef: "nginx:1.27",
		DeploymentQueueID: queueID, Status: models.ImageScanCompleted,
		Findings: e21cFindings(findings), Summary: e21cSummary(), ScannedAt: e21cNowPointer(),
	}
	if err := model.Create(ctx, &summary); err != nil {
		t.Fatalf("create scan %s: %v", imageID, err)
	}

	return &summary
}

func e21cItoa(value int64) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}

	return string(digits)
}

// TestE21CScanNotifications proves the baseline and the alert bookkeeping of
// the image scan notifications: the first completed scan records what it saw
// without notifying, and a new exploited problem after that is recorded as
// notified.
func TestE21CScanNotifications(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the image scan gate")
	}
	dsn := e21bPrepareNamedDatabase(t, baseURL, "coolify_e21c_notify")
	client := e21cTestClient(t, dsn)
	ctx := client.Context()
	e21cTruncate(t, dsn)
	server := e21cSeedServer(t, ctx, dsn)
	application := e21cSeedApplication(t, ctx, dsn, server)

	first := e21cSeedCompletedScan(t, ctx, server, application, 0, e21cImageID(), []map[string]any{
		{"id": "CVE-2024-1", "severity": "high", "package": "openssl", "version": "3.0.1", "type": "deb", "kev": true, "epss": 0.02},
	})
	first.DeploymentQueueID = nil
	if err := model.Save(ctx, first); err != nil {
		t.Fatalf("save the first scan: %v", err)
	}
	if err := imagescan.E21cAfterScan(ctx, first, nil, false, false, nil); err != nil {
		t.Fatalf("AfterScan: %v", err)
	}
	state, err := model.Query[models.ImageScanNotificationState]().
		WhereEq("resource_type", `App\Models\Application`).
		WhereEq("resource_id", application.ID).
		First(ctx)
	if err != nil {
		t.Fatalf("read the notification state: %v", err)
	}
	if !state.IsBaseline {
		t.Fatal("the first scan must start a baseline")
	}
	if ids := e21cJSONStrings(state.NotifiedIDs); !e21cHas(ids, "CVE-2024-1") {
		t.Fatalf("notified ids = %v, want CVE-2024-1", ids)
	}

	plan, err := imagescan.E21cDigestPlanFor(ctx, mustOwnerForTest(t, ctx, application))
	if err != nil {
		t.Fatalf("DigestPlan: %v", err)
	}
	if plan == nil || !plan.Baseline {
		t.Fatalf("digest plan = %v, want a baseline plan", plan)
	}
	if err := imagescan.E21cApplyDigest(ctx, plan.Mark); err != nil {
		t.Fatalf("ApplyDigest: %v", err)
	}
	state, err = model.Query[models.ImageScanNotificationState]().
		WhereEq("resource_type", `App\Models\Application`).
		WhereEq("resource_id", application.ID).
		First(ctx)
	if err != nil {
		t.Fatalf("read the notification state again: %v", err)
	}
	if state.IsBaseline {
		t.Fatal("the digest must end the baseline")
	}

	second := e21cSeedCompletedScan(t, ctx, server, application, 0, "sha256:"+strings.Repeat("e", 64), []map[string]any{
		{"id": "CVE-2024-1", "severity": "high", "package": "openssl", "version": "3.0.1", "type": "deb", "kev": true, "epss": 0.02},
		{"id": "CVE-2024-2", "severity": "critical", "package": "lodash", "version": "4.17.20", "type": "npm", "fixState": "fixed", "fixedIn": "4.17.21", "kev": true, "epss": 0.4},
	})
	second.DeploymentQueueID = nil
	scanned := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	second.ScannedAt = &scanned
	if err := model.Save(ctx, second); err != nil {
		t.Fatalf("save the second scan: %v", err)
	}
	if err := imagescan.E21cAfterScan(ctx, second, nil, false, true, nil); err != nil {
		t.Fatalf("AfterScan again: %v", err)
	}
	state, err = model.Query[models.ImageScanNotificationState]().
		WhereEq("resource_type", `App\Models\Application`).
		WhereEq("resource_id", application.ID).
		First(ctx)
	if err != nil {
		t.Fatalf("read the final notification state: %v", err)
	}
	if ids := e21cJSONStrings(state.NotifiedIDs); !e21cHas(ids, "CVE-2024-2") {
		t.Fatalf("notified ids = %v, want the new CVE-2024-2", ids)
	}
}

func mustOwnerForTest(t *testing.T, ctx context.Context, application *models.Application) imagescan.E21dOwner {
	t.Helper()
	owner, err := imagescan.E21cOwnerOf(ctx, application)
	if err != nil {
		t.Fatalf("owner: %v", err)
	}

	return owner
}

func e21cJSONStrings(value *db.JSON[[]string]) []string {
	if value == nil {
		return nil
	}

	return value.V
}

func e21cHas(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}

	return false
}
