package services

import "testing"

// TestA12SplitStatus proves how the aggregate is split into status and health,
// and how the :excluded suffix is stripped before aggregation.
func TestA12SplitStatus(t *testing.T) {
	if status, health, hasHealth := a12SplitStatus("running:healthy"); status != "running" || health != "healthy" || !hasHealth {
		t.Fatalf("split running:healthy = %q %q %v", status, health, hasHealth)
	}
	if status, health, hasHealth := a12SplitStatus("exited"); status != "exited" || health != "" || hasHealth {
		t.Fatalf("split exited = %q %q %v", status, health, hasHealth)
	}
	if status, health, hasHealth := a12SplitStatus(""); status != "" || health != "" || hasHealth {
		t.Fatalf("split empty = %q %q %v", status, health, hasHealth)
	}
	if got := a12StatusWithoutExcluded("running:healthy:excluded"); got != "running:healthy" {
		t.Fatalf("a12StatusWithoutExcluded = %q", got)
	}
}
