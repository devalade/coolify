package serverchecks

import (
	"context"
	"strconv"
)

// StorageCommands read the used percentage of the root filesystem. The remote
// call runs without sudo, as Server::storageCheck() does.
func StorageCommands() []string {
	return []string{"df / --output=pcent | tr -cd 0-9"}
}

// HighDiskUsageRecoveryMargin is the percentage points below the threshold that
// disk usage must fall to before a new spike alerts again.
const HighDiskUsageRecoveryMargin = 5

// StorageDecision is what ServerStorageCheckJob does with one reading.
type StorageDecision struct {
	// Percentage is nil when the check read nothing usable.
	Percentage *int
	// Notify sends HighDiskUsage.
	Notify bool
	// ReleaseThrottle lets the next spike alert again after usage recovered.
	ReleaseThrottle bool
}

// ReadStorage runs the disk usage command and decides what to do with it. A
// failed command keeps its output, as instant_remote_process with throwError
// false does.
func ReadStorage(ctx context.Context, exec Executor, threshold int32) (StorageDecision, error) {
	output, _ := exec.Execute(ctx, StorageCommands(), ExecOptions{})

	return DecideStorage(output, threshold), nil
}

// DecideStorage compares a reading with the server threshold. A reading of
// zero counts as no reading, as `if (! $this->percentage)` does in PHP.
func DecideStorage(raw string, threshold int32) StorageDecision {
	percentage, ok := parsePercentage(raw)
	if !ok || percentage == 0 {
		return StorageDecision{}
	}
	decision := StorageDecision{Percentage: &percentage}
	if percentage > int(threshold) {
		decision.Notify = true
	} else if percentage <= int(threshold)-HighDiskUsageRecoveryMargin {
		decision.ReleaseThrottle = true
	}

	return decision
}

// parsePercentage keeps the digits of the reading, as `tr -cd 0-9` does on the
// server. Anything else means the command printed no number.
func parsePercentage(raw string) (int, bool) {
	digits := ""
	for _, char := range raw {
		if char >= '0' && char <= '9' {
			digits += string(char)
		}
	}
	if digits == "" {
		return 0, false
	}
	value, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}

	return value, true
}
