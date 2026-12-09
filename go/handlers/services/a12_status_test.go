package services

import "testing"

// TestA12AggregateStatus proves the state machine of the aggregate service
// status that Service::containerStatus() uses.
func TestA12AggregateStatus(t *testing.T) {
	cases := []struct {
		statuses []string
		want     string
	}{
		{[]string{"running:healthy", "running:healthy"}, "running:healthy"},
		{[]string{"running:healthy", "running:unhealthy"}, "running:unhealthy"},
		{[]string{"running:unknown", "running:healthy"}, "running:unknown"},
		{[]string{"running:starting", "running:healthy"}, "running:starting"},
		{[]string{"running:healthy", "exited"}, "degraded:unhealthy"},
		{[]string{"exited"}, "exited"},
		{[]string{"restarting:unknown"}, "degraded:unhealthy"},
		{[]string{"degraded:unhealthy"}, "degraded:unhealthy"},
		{[]string{"paused:unknown"}, "paused:unknown"},
		{[]string{"created"}, "starting:unknown"},
		{[]string{"running:healthy", "starting:unknown"}, "starting:unknown"},
		{nil, "exited"},
	}

	for _, testCase := range cases {
		if got := a12AggregateStatus(testCase.statuses); got != testCase.want {
			t.Errorf("a12AggregateStatus(%v) = %q, want %q", testCase.statuses, got, testCase.want)
		}
	}
}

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
