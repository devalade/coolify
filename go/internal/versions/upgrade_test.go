package versions_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/internal/versions"
)

type upgradeFixture struct {
	Status []struct {
		Name           string            `json:"name"`
		Content        string            `json:"content"`
		RunningVersion string            `json:"running_version"`
		TargetVersion  string            `json:"target_version"`
		Now            string            `json:"now"`
		StaleMinutes   int               `json:"stale_minutes"`
		Expected       upgradeStatusJSON `json:"expected"`
	} `json:"status"`
	Running []struct {
		Content  string `json:"content"`
		Now      string `json:"now"`
		Expected bool   `json:"expected"`
	} `json:"running"`
	Commands []struct {
		Expected string `json:"expected"`
		Line     string `json:"line"`
		Command  string `json:"command"`
	} `json:"commands"`
}

type upgradeStatusJSON struct {
	Status         string `json:"status"`
	Step           *int   `json:"step"`
	Message        string `json:"message"`
	RunningVersion string `json:"running_version"`
	TargetVersion  string `json:"target_version"`
}

func loadUpgradeFixture(t *testing.T) upgradeFixture {
	t.Helper()

	content, err := os.ReadFile(filepath.Join("testdata", "upgrade_status.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var fixture upgradeFixture
	if err := json.Unmarshal(content, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	return fixture
}

func TestUpgradeStatusFromFileMatchesPHP(t *testing.T) {
	fixture := loadUpgradeFixture(t)

	for _, c := range fixture.Status {
		now, err := time.Parse(time.RFC3339, c.Now)
		if err != nil {
			t.Fatalf("%s: parse now: %v", c.Name, err)
		}

		got := versions.UpgradeStatusFromFile(c.Content, c.RunningVersion, c.TargetVersion, now, time.Duration(c.StaleMinutes)*time.Minute)

		if got.Status != c.Expected.Status || got.Message != c.Expected.Message ||
			got.RunningVersion != c.Expected.RunningVersion || got.TargetVersion != c.Expected.TargetVersion {
			t.Errorf("%s: got %+v, want %+v", c.Name, got, c.Expected)
			continue
		}
		if !equalStep(got.Step, c.Expected.Step) {
			t.Errorf("%s: step %v, want %v", c.Name, deref(got.Step), deref(c.Expected.Step))
		}
	}
}

func TestIsUpgradeRunningMatchesPHP(t *testing.T) {
	fixture := loadUpgradeFixture(t)

	for _, c := range fixture.Running {
		now, err := time.Parse(time.RFC3339, c.Now)
		if err != nil {
			t.Fatalf("parse now: %v", err)
		}

		if got := versions.IsUpgradeRunning(c.Content, now); got != c.Expected {
			t.Errorf("IsUpgradeRunning(%q) = %v, want %v", c.Content, got, c.Expected)
		}
	}
}

func TestCompareAndWriteCommandMatchesPHP(t *testing.T) {
	fixture := loadUpgradeFixture(t)

	for _, c := range fixture.Commands {
		if got := versions.CompareAndWriteCommand(c.Expected, c.Line); got != c.Command {
			t.Errorf("CompareAndWriteCommand(%q, %q):\ngot  %s\nwant %s", c.Expected, c.Line, got, c.Command)
		}
	}
}

func TestHasReachedTargetVersion(t *testing.T) {
	tests := []struct {
		running string
		target  string
		want    bool
	}{
		{running: "4.6.0", target: "4.6.0", want: true},
		{running: "4.7.0", target: "4.6.0", want: true},
		{running: "4.5.9", target: "4.6.0", want: false},
		{running: "4.5.0", target: "latest", want: true},
		{running: "4.5.0", target: "4", want: true},
		{running: "", target: "4.6.0", want: false},
		{running: "4.6.0", target: "", want: false},
	}

	for _, test := range tests {
		if got := versions.HasReachedTargetVersion(test.running, test.target); got != test.want {
			t.Errorf("HasReachedTargetVersion(%q, %q) = %v, want %v", test.running, test.target, got, test.want)
		}
	}
}

func TestUpgradeErrorLine(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	got := versions.UpgradeErrorLine("Pull\nfailed|now", now)
	want := "error|Pull failed now|2026-12-07T12:00:00+00:00"

	if got != want {
		t.Fatalf("UpgradeErrorLine = %q, want %q", got, want)
	}
}

func equalStep(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

func deref(value *int) any {
	if value == nil {
		return nil
	}

	return *value
}
