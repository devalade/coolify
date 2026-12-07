package versions

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Upgrade status files live under the Coolify base path on the server.
const (
	UpgradeStatusFile     = "/data/coolify/source/.upgrade-status"
	UpgradeStatusLockFile = "/data/coolify/source/.upgrade-status.lock"
)

// StaleAfter is how old a status line may be before it no longer describes an
// upgrade. RunningLockExpiresAfter also stops a crashed upgrade from blocking
// new ones forever.
const (
	StaleAfter                   = 10 * time.Minute
	RunningLockExpiresAfter      = 15 * time.Minute
	upgradeCompleteStep          = 6
	upgradeStatusTimestampLayout = "2006-01-02T15:04:05-07:00"
)

// Status values of an upgrade. None means no upgrade is known.
const (
	UpgradeNone       = "none"
	UpgradeError      = "error"
	UpgradeInProgress = "in_progress"
	UpgradeComplete   = "complete"
)

// UpgradeStatus is what the upgrade modal shows. Its JSON shape is the array
// the API returns; step is absent when no upgrade is known.
type UpgradeStatus struct {
	Status         string `json:"status"`
	Step           *int   `json:"step,omitempty"`
	Message        string `json:"message,omitempty"`
	RunningVersion string `json:"running_version"`
	TargetVersion  string `json:"target_version"`
}

// UpgradeStatusFromFile reads the status line upgrade.sh writes:
// "<step>|<message>|<timestamp>". An empty, malformed or stale line means no
// upgrade. A step of 6 waits for the target version to answer.
func UpgradeStatusFromFile(content, runningVersion, targetVersion string, now time.Time, staleAfter time.Duration) UpgradeStatus {
	status := UpgradeStatus{
		Status:         UpgradeNone,
		RunningVersion: runningVersion,
		TargetVersion:  targetVersion,
	}

	content = strings.TrimSpace(content)
	if content == "" {
		return status
	}

	parts := strings.Split(content, "|")
	if len(parts) < 3 {
		return status
	}

	step, message, timestamp := parts[0], parts[1], parts[2]

	statusTime, err := parseStatusTime(timestamp)
	if err != nil || now.Sub(statusTime) > staleAfter {
		return status
	}

	if step == "error" {
		zero := 0
		status.Status = UpgradeError
		status.Step = &zero
		status.Message = message
		return status
	}

	stepInt := atoiPrefix(step)
	status.Step = &stepInt

	if stepInt >= upgradeCompleteStep && !HasReachedTargetVersion(runningVersion, targetVersion) {
		status.Status = UpgradeInProgress
		status.Message = "Waiting for Coolify " + targetVersion + " to come online..."
		return status
	}

	if stepInt >= upgradeCompleteStep {
		status.Status = UpgradeComplete
	} else {
		status.Status = UpgradeInProgress
	}
	status.Message = message

	return status
}

// IsUpgradeRunning reports whether a status line was written by an upgrade
// script that is still within its running window. An error line is not running.
func IsUpgradeRunning(content string, now time.Time) bool {
	parts := strings.Split(strings.TrimSpace(content), "|")
	if len(parts) < 3 {
		return false
	}

	step := parts[0]
	timestamp := strings.TrimSpace(parts[2])
	if !isRunningStep(step) || timestamp == "" {
		return false
	}

	statusTime, err := parseStatusTime(timestamp)
	if err != nil {
		return false
	}

	return now.Sub(statusTime) <= RunningLockExpiresAfter
}

func isRunningStep(step string) bool {
	switch step {
	case "1", "2", "3", "4", "5":
		return true
	default:
		return false
	}
}

// HasReachedTargetVersion reports whether the running instance is the target
// or newer. A target that is not a numeric version cannot be checked and counts
// as reached.
func HasReachedTargetVersion(runningVersion, targetVersion string) bool {
	if runningVersion == "" || targetVersion == "" {
		return false
	}

	if !numericVersionPattern.MatchString(targetVersion) {
		return true
	}

	return AtLeast(runningVersion, targetVersion)
}

var numericVersionPattern = regexp.MustCompile(`^\d+\.\d+`)

// UpgradeErrorLine formats the error an upgrade writes before its script
// starts: "error|<message>|<timestamp>".
func UpgradeErrorLine(message string, now time.Time) string {
	return "error|" + sanitizeStatusMessage(message) + "|" + now.Format(upgradeStatusTimestampLayout)
}

func sanitizeStatusMessage(message string) string {
	return strings.TrimSpace(statusMessagePattern.ReplaceAllString(message, " "))
}

var statusMessagePattern = regexp.MustCompile(`[|\r\n]+`)

// CompareAndWriteCommand writes line to the status file only if the file still
// holds expected, holding the lock upgrade.sh uses for its status writes.
func CompareAndWriteCommand(expected, line string) string {
	script := `if command -v flock >/dev/null 2>&1; then exec 9>"$2"; flock -w 10 9 || exit 1; fi; ` +
		`if [ "$(cat "$1" 2>/dev/null)" = "$(printf %s "$3" | base64 -d)" ]; then printf %s "$4" | base64 -d > "$1"; echo >> "$1"; fi`

	return "sh -c " + shellQuote(script) + " _ " +
		shellQuote(UpgradeStatusFile) + " " +
		shellQuote(UpgradeStatusLockFile) + " " +
		shellQuote(base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(expected)))) + " " +
		shellQuote(base64.StdEncoding.EncodeToString([]byte(line)))
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// atoiPrefix reads an integer the way PHP casts a string: leading whitespace and
// sign are kept, the digits that follow become the value.
func atoiPrefix(value string) int {
	value = strings.TrimLeft(value, " \t\n\r\v\f")

	sign := 1
	if strings.HasPrefix(value, "-") {
		sign = -1
		value = value[1:]
	} else if strings.HasPrefix(value, "+") {
		value = value[1:]
	}

	end := 0
	for end < len(value) && isDigit(value[end]) {
		end++
	}

	number, err := strconv.Atoi(value[:end])
	if err != nil {
		return 0
	}

	return sign * number
}

func parseStatusTime(value string) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}

	var lastErr error
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, nil
		}
		lastErr = err
	}

	return time.Time{}, lastErr
}
