package deploy

import (
	"testing"
)

// E-01d: the SERVICE_URL_ and SERVICE_FQDN_ variables of a Compose deployment,
// and the configuration diff that decides whether the next deployment builds.

func TestE01DServiceURLVariables(t *testing.T) {
	domains := `{"app":{"domain":"https://app.example.com:3000","port":3000},"worker":"http://worker.example.com"}`
	stored := []string{"SERVICE_URL_APP_3000", "SERVICE_FQDN_WORKER_8080", "UNRELATED"}

	got := e01dServiceURLVariables(domains, stored)
	want := []keyValue{
		{key: "SERVICE_URL_APP", value: "https://app.example.com"},
		{key: "SERVICE_FQDN_APP", value: "app.example.com"},
		{key: "SERVICE_URL_APP_3000", value: "https://app.example.com:3000"},
		{key: "SERVICE_URL_WORKER", value: "http://worker.example.com"},
		{key: "SERVICE_FQDN_WORKER", value: "worker.example.com"},
		{key: "SERVICE_FQDN_WORKER_8080", value: "worker.example.com:8080"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d variables, want %d: %+v", len(got), len(want), got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("variable %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestE01DServiceURLVariablesSkipsBlankAndInvalid(t *testing.T) {
	if got := e01dServiceURLVariables("", nil); got != nil {
		t.Errorf("an empty document gave %+v, want nil", got)
	}
	if got := e01dServiceURLVariables("{not json", nil); got != nil {
		t.Errorf("invalid JSON gave %+v, want nil", got)
	}
	got := e01dServiceURLVariables(`{"app":{"domain":"  "},"web":{"no_domain":true}}`, nil)
	if len(got) != 0 {
		t.Errorf("blank domains gave %+v, want none", got)
	}
}

func TestE01DDiffBuildInputRequiresBuild(t *testing.T) {
	previous := e01dTestSnapshot(map[string][]map[string]any{
		"build":       {{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile"}},
		"runtime":     {{"key": "start_command", "label": "Start command", "impact": "redeploy", "compare_value": "npm start"}},
		"environment": {},
		"storage":     {},
	})
	current := e01dTestSnapshot(map[string][]map[string]any{
		"build":       {{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "railpack"}},
		"runtime":     {{"key": "start_command", "label": "Start command", "impact": "redeploy", "compare_value": "npm start"}},
		"environment": {},
		"storage":     {},
	})

	diff := E01DDiffSnapshots(previous, current)
	if !diff.Changed() || !diff.RequiresBuild() {
		t.Fatalf("a changed build pack must require a build, got %+v", diff.ToArray())
	}
	reasons := diff.ToArray()["build_reasons"].([]string)
	if len(reasons) != 1 || reasons[0] != "Build pack" {
		t.Fatalf("build reasons = %v, want [Build pack]", reasons)
	}
}

func TestE01DDiffRedeployOnlyDoesNotRequireBuild(t *testing.T) {
	previous := e01dTestSnapshot(map[string][]map[string]any{
		"build":       {{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile"}},
		"runtime":     {{"key": "start_command", "label": "Start command", "impact": "redeploy", "compare_value": "npm start"}},
		"environment": {},
		"storage":     {},
	})
	current := e01dTestSnapshot(map[string][]map[string]any{
		"build":       {{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile"}},
		"runtime":     {{"key": "start_command", "label": "Start command", "impact": "redeploy", "compare_value": "node app.js"}},
		"environment": {},
		"storage":     {},
	})

	diff := E01DDiffSnapshots(previous, current)
	if !diff.Changed() {
		t.Fatal("a changed runtime command must count as a change")
	}
	if diff.RequiresBuild() {
		t.Fatal("a runtime-only change must not require a build")
	}
}

func TestE01DLegacyConfigurationDiffBuilds(t *testing.T) {
	diff := E01DLegacyConfigurationDiff()
	if !diff.RequiresBuild() {
		t.Fatalf("the legacy diff must build: %+v", diff.ToArray())
	}
	if diff.Changed() {
		t.Fatal("a legacy diff reports no change, only a required build")
	}
}

func TestE01DDiffSkipsNewStaticSettingsAndReportsNewVariables(t *testing.T) {
	previous := e01dTestSnapshot(map[string][]map[string]any{
		"build":       {{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile"}},
		"runtime":     {},
		"environment": {},
		"storage":     {},
	})
	current := e01dTestSnapshot(map[string][]map[string]any{
		"build": {
			{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile"},
			{"key": "new_static_setting", "label": "New setting", "impact": "build", "compare_value": true},
		},
		"runtime":     {},
		"environment": {{"key": "NEW_VAR", "section": "environment", "label": "NEW_VAR", "impact": "build", "compare_value": "hash"}},
		"storage":     {},
	})

	diff := E01DDiffSnapshots(previous, current)
	changes := diff.ToArray()["changes"].([]map[string]any)
	if len(changes) != 1 {
		t.Fatalf("got %d changes, want only the new variable: %+v", len(changes), changes)
	}
	if changes[0]["key"] != "environment.NEW_VAR" || changes[0]["type"] != "added" {
		t.Fatalf("change = %+v, want the added NEW_VAR", changes[0])
	}
	if !diff.RequiresBuild() {
		t.Fatal("an added build-time variable must require a build")
	}
}

func TestE01DSnapshotHashIgnoresDisplayAndOrder(t *testing.T) {
	first := e01dTestSnapshot(map[string][]map[string]any{
		"build": {
			{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile", "display_value": "Dockerfile"},
			{"key": "is_static", "label": "Static", "impact": "build", "compare_value": false},
		},
		"runtime":     {},
		"environment": {},
		"storage":     {},
	})
	second := e01dTestSnapshot(map[string][]map[string]any{
		"build": {
			{"key": "is_static", "label": "Static site", "impact": "build", "compare_value": false, "display_value": "Disabled"},
			{"key": "build_pack", "label": "Build pack", "impact": "build", "compare_value": "dockerfile", "display_value": "Docker image"},
		},
		"runtime":     {},
		"environment": {},
		"storage":     {},
	})
	if E01DSnapshotHash(first) != E01DSnapshotHash(second) {
		t.Fatal("the hash must not depend on labels, display values, or item order")
	}
}

func e01dTestSnapshot(sections map[string][]map[string]any) map[string]any {
	payload := map[string]any{}
	for key, items := range sections {
		payload[key] = map[string]any{"label": key, "items": items}
	}

	return map[string]any{
		"schema_version": E01DSnapshotSchemaVersion,
		"resource_type":  "App\\Models\\Application",
		"resource_id":    1,
		"sections":       payload,
	}
}
