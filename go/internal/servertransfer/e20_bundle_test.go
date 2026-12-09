package servertransfer_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"app/internal/servertransfer"
)

// e20BundleFixture is the shape that testdata/e20/record.php writes.
type e20BundleFixture struct {
	InstanceVersion      string          `json:"instance_version"`
	SettingsURL          string          `json:"settings_url"`
	AllowPrivateNetworks bool            `json:"allow_private_networks"`
	Cases                []e20BundleCase `json:"cases"`
}

type e20BundleCase struct {
	Name     string   `json:"name"`
	Bundle   any      `json:"bundle"`
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// TestE20BundleValidationMatchesPHP replays every bundle recorded by the real
// PHP implementation. Regenerate with:
//
//	APP_KEY=base64:... php internal/servertransfer/testdata/e20/record.php
func TestE20BundleValidationMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20/bundles.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20BundleFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	options := servertransfer.BundleOptions{
		InstanceVersion:      fixture.InstanceVersion,
		SettingsURL:          fixture.SettingsURL,
		AllowPrivateNetworks: fixture.AllowPrivateNetworks,
	}

	for _, testCase := range fixture.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			bundle, _ := testCase.Bundle.(map[string]any)
			result := servertransfer.ValidateBundle(bundle, options)

			if result.Valid != testCase.Valid {
				t.Fatalf("valid = %v, want %v (errors: %v)", result.Valid, testCase.Valid, result.Errors)
			}
			if !e20SameStrings(result.Errors, testCase.Errors) {
				t.Fatalf("errors = %#v, want %#v", result.Errors, testCase.Errors)
			}
			if !e20SameStrings(result.Warnings, testCase.Warnings) {
				t.Fatalf("warnings = %#v, want %#v", result.Warnings, testCase.Warnings)
			}
		})
	}
}

func TestE20WrapBundleKeepsPayload(t *testing.T) {
	exportedAt := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	bundle := servertransfer.WrapBundle(
		map[string]any{"server": map[string]any{"uuid": "srv-1"}, "export_id": "kept"},
		"4.7.10",
		exportedAt,
		"generated",
	)

	if bundle["schema_version"] != servertransfer.BundleSchemaVersion {
		t.Fatalf("schema_version = %v", bundle["schema_version"])
	}
	if bundle["coolify_version"] != "4.7.10" {
		t.Fatalf("coolify_version = %v", bundle["coolify_version"])
	}
	if bundle["exported_at"] != "2026-12-09T10:30:00+00:00" {
		t.Fatalf("exported_at = %v", bundle["exported_at"])
	}
	if bundle["export_id"] != "kept" {
		t.Fatalf("export_id = %v", bundle["export_id"])
	}
	server, ok := bundle["server"].(map[string]any)
	if !ok || server["uuid"] != "srv-1" {
		t.Fatalf("server = %#v", bundle["server"])
	}
}

func e20SameStrings(actual, expected []string) bool {
	if len(actual) == 0 && len(expected) == 0 {
		return true
	}

	return reflect.DeepEqual(actual, expected)
}
