package imagescan_test

import (
	"testing"
	"time"

	"go.laravel.com/db"

	"app/internal/imagescan"
	"app/models"
)

func TestE21dSortsSearchMatches(t *testing.T) {
	matches := []imagescan.E21dFindingMatch{
		{ID: "OSV-ignored", Severity: "high", State: "ignored"},
		{ID: "CVE-fixed-medium", Severity: "medium", State: "fixed"},
		{ID: "CVE-nofix-high", Severity: "high", State: "no_fix"},
		{ID: "CVE-fixed-critical", Severity: "critical", State: "fixed"},
	}
	imagescan.E21dSortMatches(matches)

	want := []string{"CVE-fixed-critical", "CVE-fixed-medium", "CVE-nofix-high", "OSV-ignored"}
	for index, id := range want {
		if matches[index].ID != id {
			t.Fatalf("match %d = %s, want %s", index, matches[index].ID, id)
		}
	}
}

func TestE21dTeamActionOfANoFixBuilderImage(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	action := imagescan.E21dTeamAction(imagescan.ResourceSecurity{
		Status:       imagescan.SecurityStatusNoFix,
		BuilderImage: true,
		Facts:        imagescan.ResourceFacts{Counts: imagescan.E21dEmptyCounts()},
	}, now)
	if action == nil || action["text"] != "Needs a builder update in a Coolify release." || action["muted"] != true {
		t.Fatalf("action = %#v", action)
	}

	if imagescan.E21dTeamAction(imagescan.ResourceSecurity{Status: imagescan.SecurityStatusOk}, now) != nil {
		t.Fatal("an ok resource has no action")
	}
}

func TestE21dReadsTheStoredStatusOfAScan(t *testing.T) {
	scan := &models.ImageScan{
		UUID:   "scan-1",
		Status: models.ImageScanCompleted,
		Summary: &db.JSON[map[string]any]{V: map[string]any{"security": map[string]any{
			"status": "update_now",
			"facts": map[string]any{
				"action_status": "update_now",
				"counts":        map[string]any{"signal_fixed": float64(2), "relevant_fixed": float64(3)},
			},
		}}},
	}

	stored, ok := imagescan.E21dSecurityStatusFromStored(scan)
	if !ok {
		t.Fatal("the scan stores a status")
	}
	if stored.Status != imagescan.SecurityStatusUpdateNow || stored.Facts.Counts["signal_fixed"] != 2 {
		t.Fatalf("status = %#v", stored)
	}
	if imagescan.E21dStoredFixedCount(scan) != 3 {
		t.Fatalf("stored fixed count = %d", imagescan.E21dStoredFixedCount(scan))
	}

	if _, ok := imagescan.E21dSecurityStatusFromStored(&models.ImageScan{UUID: "scan-2"}); ok {
		t.Fatal("a scan without a stored status reports none")
	}
}
