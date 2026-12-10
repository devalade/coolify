package jobs

import (
	"testing"
	"time"
)

// TestE20eJobsMatchPHPOptions proves the queue and retry settings of the two
// jobs that E-20e ports: the checklist check runs once for 120 seconds, and the
// final migration step runs on the high queue.
func TestE20eJobsMatchPHPOptions(t *testing.T) {
	check := CheckTransferFinishSteps{}.JobOptions()
	if check.Queue != "go-default" || check.Tries != 1 || check.Timeout != 120*time.Second {
		t.Fatalf("checklist job options = %+v", check)
	}

	finalize := FinalizeResourceMigration{}.JobOptions()
	if finalize.Queue != "go-high" || finalize.Tries != 1 {
		t.Fatalf("finalize job options = %+v", finalize)
	}

	restart := E20eRestartSentinel{}.JobOptions()
	if restart.Queue != "go-default" || restart.Tries != 1 || restart.Timeout != 300*time.Second {
		t.Fatalf("sentinel restart job options = %+v", restart)
	}
}
