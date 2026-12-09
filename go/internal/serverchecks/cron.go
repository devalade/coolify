package serverchecks

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ValidCronStrings translate the frequency names that the settings store.
var ValidCronStrings = map[string]string{
	"every_minute": "* * * * *",
	"hourly":       "0 * * * *",
	"daily":        "0 0 * * *",
	"weekly":       "0 0 * * 0",
	"monthly":      "0 0 1 * *",
	"yearly":       "0 0 1 1 *",
	"@hourly":      "0 * * * *",
	"@daily":       "0 0 * * *",
	"@weekly":      "0 0 * * 0",
	"@monthly":     "0 0 1 * *",
	"@yearly":      "0 0 1 1 *",
}

// TranslateCron resolves a stored frequency name to its cron expression.
func TranslateCron(frequency string) string {
	if expression, ok := ValidCronStrings[frequency]; ok {
		return expression
	}

	return frequency
}

// CloudProviderStatusCheckCron runs the provider state checks every five
// minutes: each check is one API call for every server of a token.
const CloudProviderStatusCheckCron = "*/5 * * * *"

// Cron is a five-field cron expression (minute, hour, day of month, month,
// day of week).
type Cron struct {
	minute, hour, dayOfMonth, month, dayOfWeek cronField
}

type cronField struct {
	any    bool
	values map[int]bool
	// restricted marks a field other than "*", for the day-of-month OR
	// day-of-week rule of cron.
	restricted bool
}

// ParseCron parses minute, hour, day of month, month and day of week. It
// supports the wildcard, lists, ranges and steps that the stored frequencies
// use.
func ParseCron(expression string) (Cron, error) {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return Cron{}, fmt.Errorf("cron expression %q must have five fields", expression)
	}
	minute, err := parseCronField(fields[0], 0, 59)
	if err != nil {
		return Cron{}, err
	}
	hour, err := parseCronField(fields[1], 0, 23)
	if err != nil {
		return Cron{}, err
	}
	dayOfMonth, err := parseCronField(fields[2], 1, 31)
	if err != nil {
		return Cron{}, err
	}
	month, err := parseCronField(fields[3], 1, 12)
	if err != nil {
		return Cron{}, err
	}
	dayOfWeek, err := parseCronField(fields[4], 0, 7)
	if err != nil {
		return Cron{}, err
	}
	if dayOfWeek.values[7] {
		dayOfWeek.values[0] = true
	}

	return Cron{minute: minute, hour: hour, dayOfMonth: dayOfMonth, month: month, dayOfWeek: dayOfWeek}, nil
}

func parseCronField(expression string, minimum, maximum int) (cronField, error) {
	field := cronField{any: expression == "*", values: map[int]bool{}}
	if expression == "*" {
		return field, nil
	}
	field.restricted = true
	for _, part := range strings.Split(expression, ",") {
		step := 1
		if base, stepText, ok := strings.Cut(part, "/"); ok {
			parsedStep, err := strconv.Atoi(stepText)
			if err != nil || parsedStep <= 0 {
				return cronField{}, fmt.Errorf("invalid cron step %q", part)
			}
			step = parsedStep
			part = base
		}
		start, end := 0, 0
		switch {
		case part == "*":
			start, end = minimum, maximum
		case strings.Contains(part, "-"):
			left, right, _ := strings.Cut(part, "-")
			parsedStart, err := strconv.Atoi(left)
			if err != nil {
				return cronField{}, fmt.Errorf("invalid cron value %q", part)
			}
			parsedEnd, err := strconv.Atoi(right)
			if err != nil {
				return cronField{}, fmt.Errorf("invalid cron value %q", part)
			}
			start, end = parsedStart, parsedEnd
		default:
			value, err := strconv.Atoi(part)
			if err != nil {
				return cronField{}, fmt.Errorf("invalid cron value %q", part)
			}
			start, end = value, value
		}
		if start < minimum || end > maximum || start > end {
			return cronField{}, fmt.Errorf("cron value %q is outside %d-%d", part, minimum, maximum)
		}
		for value := start; value <= end; value += step {
			field.values[value] = true
		}
	}

	return field, nil
}

// Due reports whether the wall clock time matches the expression.
func (c Cron) Due(at time.Time) bool {
	if !c.minute.matches(at.Minute()) || !c.hour.matches(at.Hour()) || !c.month.matches(int(at.Month())) {
		return false
	}
	dayOfMonthMatch := c.dayOfMonth.matches(at.Day())
	dayOfWeekMatch := c.dayOfWeek.matches(int(at.Weekday()))
	if c.dayOfMonth.any || c.dayOfWeek.any {
		return dayOfMonthMatch && dayOfWeekMatch
	}

	return dayOfMonthMatch || dayOfWeekMatch
}

func (f cronField) matches(value int) bool {
	return f.any || f.values[value]
}

// Previous is the last minute at or before the time that matches the
// expression. A schedule that never matches within two years returns the zero
// time.
func (c Cron) Previous(at time.Time) time.Time {
	at = at.Truncate(time.Minute)
	limit := at.AddDate(-2, 0, 0)
	for current := at; !current.Before(limit); current = current.Add(-time.Minute) {
		if c.Due(current) {
			return current
		}
	}

	return time.Time{}
}

// ServerTimezone returns the stored timezone of the server, or the instance
// timezone when it is empty or invalid.
func ServerTimezone(serverTimezone, instanceTimezone string) string {
	if serverTimezone != "" {
		if _, err := time.LoadLocation(serverTimezone); err == nil {
			return serverTimezone
		}
	}
	if _, err := time.LoadLocation(instanceTimezone); err == nil {
		return instanceTimezone
	}

	return "UTC"
}

// WaitBeforeDoingSSHCheck is the Sentinel push interval times three, at least
// two minutes.
func WaitBeforeDoingSSHCheck(sentinelPushIntervalSeconds int32) int {
	wait := int(sentinelPushIntervalSeconds) * 3
	if wait < 120 {
		wait = 120
	}

	return wait
}

// SentinelOutOfSync reports whether the last Sentinel push is older than the
// wait time.
func SentinelOutOfSync(lastUpdate time.Time, now time.Time, waitSeconds int) bool {
	return lastUpdate.Before(now.Add(-time.Duration(waitSeconds) * time.Second))
}

// BackoffInterval is the number of check cycles to skip for a server that
// failed this many times.
func BackoffInterval(unreachableCount int) int {
	switch {
	case unreachableCount <= 2:
		return 1
	case unreachableCount <= 5:
		return 3
	case unreachableCount <= 11:
		return 6
	default:
		return 12
	}
}

// CyclePeriodMinutes is how often the manager runs: every five minutes on
// cloud, every minute when self-hosted.
func CyclePeriodMinutes(cloud bool) int {
	if cloud {
		return 5
	}

	return 1
}

// ShouldSkipDueToBackoff spreads the checks of unreachable servers over the
// cycles, so a long outage does not probe them every cycle.
func ShouldSkipDueToBackoff(unreachableCount int, serverID int64, minute int, cloud bool) bool {
	interval := BackoffInterval(unreachableCount)
	if interval <= 1 {
		return false
	}
	cyclePeriod := CyclePeriodMinutes(cloud)
	cycleIndex := minute / cyclePeriod
	serverHash := crc32Value(strconv.FormatInt(serverID, 10))

	return (cycleIndex+serverHash)%interval != 0
}

// ServerCheckFrequency is how often the container check runs.
func ServerCheckFrequency(cloud bool) string {
	if cloud {
		return "*/5 * * * *"
	}

	return "* * * * *"
}

// SentinelVersionCheckCron checks the Sentinel version hourly at a stable
// per-server minute.
func SentinelVersionCheckCron(serverID int64) string {
	return fmt.Sprintf("%d * * * *", positiveMod(serverID, 60))
}

// PatchCheckCron is the patch check frequency of a server. The default is
// weekly on Sunday between 04:00 and 23:59 at a stable per-server slot.
func PatchCheckCron(serverID int64, frequency *string) string {
	if frequency != nil && strings.TrimSpace(*frequency) != "" {
		return TranslateCron(strings.TrimSpace(*frequency))
	}
	slot := positiveMod(serverID, 20*60)

	return fmt.Sprintf("%d %d * * 0", slot%60, 4+slot/60)
}

// ImageRescanCron is the daily image rescan time of a server, between 02:00
// and 04:59.
func ImageRescanCron(serverID int64) string {
	return fmt.Sprintf("%d %d * * *", positiveMod(serverID, 60), 2+positiveMod(positiveMod(serverID, 180), 60))
}

// ImageScanDigestCron is the daily vulnerability digest time of a team,
// between 06:00 and 07:59.
func ImageScanDigestCron(teamID int64) string {
	slot := positiveMod(teamID, 120)

	return fmt.Sprintf("%d %d * * *", slot%60, 6+slot/60)
}

func positiveMod(value, modulus int64) int64 {
	result := value % modulus
	if result < 0 {
		return -result
	}

	return result
}

// crc32Value is the CRC-32 of the server ID string that the backoff uses.
func crc32Value(value string) int {
	checksum := uint32(0xFFFFFFFF)
	for _, char := range []byte(value) {
		checksum ^= uint32(char)
		for bit := 0; bit < 8; bit++ {
			if checksum&1 == 1 {
				checksum = (checksum >> 1) ^ 0xEDB88320
			} else {
				checksum >>= 1
			}
		}
	}

	return int(checksum ^ 0xFFFFFFFF)
}
