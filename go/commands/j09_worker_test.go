package commands

// J-09: the worker view reads the process table, so the filtering is tested
// without starting a worker.

import (
	"strings"
	"testing"
)

func TestJ09WorkerRowsKeepOnlyQueueProcesses(t *testing.T) {
	output := strings.Join([]string{
		"  PID ARGS",
		"  101 /srv/app/app queue:work --queue=go-high,go-default",
		"  102 node server.js",
		"  103 /srv/app/app schedule:work",
		"  104 /srv/app/app horizon:manage --action=failed",
		"",
	}, "\n")

	rows := j09WorkerRows(output)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want the queue:work and schedule:work lines", rows)
	}
	if rows[0][0] != "101" || !strings.Contains(rows[1][1], "schedule:work") {
		t.Fatalf("unexpected rows: %v", rows)
	}
}
