package jobs

import (
	"testing"

	"app/internal/serveractions"
)

func TestE17NeedsCleanup(t *testing.T) {
	cases := []struct {
		name      string
		manual    bool
		forced    bool
		usage     string
		threshold int32
		want      bool
	}{
		{name: "manual always runs", manual: true, usage: "10", threshold: 80, want: true},
		{name: "forced always runs", forced: true, usage: "10", threshold: 80, want: true},
		{name: "unknown usage runs", usage: "", threshold: 80, want: true},
		{name: "zero usage runs", usage: "0", threshold: 80, want: true},
		{name: "below threshold stays", usage: "10", threshold: 80, want: false},
		{name: "at threshold runs", usage: "80", threshold: 80, want: true},
		{name: "above threshold runs", usage: "95", threshold: 80, want: true},
		{name: "unreadable usage runs", usage: "unknown", threshold: 80, want: true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := e17NeedsCleanup(test.manual, test.forced, test.usage, test.threshold); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestE17WithBuildCacheReason(t *testing.T) {
	kept := []serveractions.CleanupLogEntry{{
		Command: serveractions.BuildCacheKeptLogCommand,
		Output:  "Skipped: a deployment is running.",
	}}
	if got := e17WithBuildCacheReason("Saved 10% disk space.", kept); got != "Saved 10% disk space. Skipped: a deployment is running." {
		t.Fatalf("message = %q", got)
	}
	if got := e17WithBuildCacheReason("No cleanup needed.", nil); got != "No cleanup needed." {
		t.Fatalf("message = %q", got)
	}
}

func TestE17CleanupLogJSON(t *testing.T) {
	entries := []serveractions.CleanupLogEntry{{Command: "docker image prune -f", Output: "ok"}}
	if got := e17CleanupLogJSON(entries); got != `[{"command":"docker image prune -f","output":"ok"}]` {
		t.Fatalf("log = %q", got)
	}
	if got := e17CleanupLogJSON(nil); got != "null" && got != "[]" {
		t.Fatalf("empty log = %q", got)
	}
}
