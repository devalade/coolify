package commands

// J-04b gate: the update and template jobs have J-01 runners, and the four CDN
// jobs dispatch with Kernel::withCdnDelay()'s offset. The delay table is
// recorded from PHP by testdata/j04b/record_cdn_delay.sh.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type j04bRecordedDelay struct {
	Formula string `json:"formula"`
	Cases   []struct {
		Cron          string `json:"cron"`
		InstanceID    string `json:"instance_id"`
		WindowSeconds int    `json:"window_seconds"`
		DelaySeconds  int    `json:"delay_seconds"`
	} `json:"cases"`
}

// TestJ04bCDNDelayMatchesPHP compares the Go port of Kernel::cdnDelaySeconds()
// with the values PHP computed for the same expressions and instance ids.
func TestJ04bCDNDelayMatchesPHP(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "j04b", "cdn-delay.json"))
	if err != nil {
		t.Fatalf("read the recorded PHP delay table: %v", err)
	}

	var recorded j04bRecordedDelay
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatalf("decode the recorded PHP delay table: %v", err)
	}
	if len(recorded.Cases) == 0 {
		t.Fatal("the recorded PHP delay table is empty")
	}

	// The interval of a cron expression does not depend on the minute the
	// schedule is built in, except across a daylight saving shift.
	at := time.Date(2026, time.December, 9, 10, 37, 0, 0, time.UTC)
	for _, want := range recorded.Cases {
		if window := j04bCDNWindow(want.Cron, at); window != want.WindowSeconds {
			t.Fatalf("%q has a %d s window, PHP has %d", want.Cron, window, want.WindowSeconds)
		}
		delay := int(j04bCDNDelay(want.InstanceID, want.Cron, at).Seconds())
		if delay != want.DelaySeconds {
			t.Fatalf("%q for %q waits %d s, PHP waits %d", want.Cron, want.InstanceID, delay, want.DelaySeconds)
		}
	}
}

// TestJ04bScheduleWiresTheUpdateJobs proves that every J-04 job has a runner
// and that the four CDN entries carry the delay.
func TestJ04bScheduleWiresTheUpdateJobs(t *testing.T) {
	options := j01Options{
		env:              "production",
		selfHosted:       true,
		autoUpdate:       true,
		autoUpdateCron:   "0 3 * * *",
		updateCheckCron:  "*/30 * * * *",
		instanceTimezone: "UTC",
		instanceID:       "instance-a",
	}.normalize()

	delayed := map[string]bool{}
	for _, task := range j01Tasks(options) {
		delayed[task.name] = task.cdnDelay
	}

	for _, name := range []string{
		`App\Jobs\CheckForUpdatesJob`,
		`App\Jobs\UpdateCoolifyJob`,
		`App\Jobs\PullChangelog`,
		`App\Jobs\PullTemplatesFromCDN`,
	} {
		if !delayed[name] {
			t.Errorf("%s is not scheduled with the CDN delay", name)
		}
		if _, ok := j04bCDNRunners[name]; !ok {
			t.Errorf("%s has no delayed runner", name)
		}
	}

	for _, name := range []string{`App\Jobs\CheckHelperImageJob`, `App\Jobs\RegenerateSslCertJob`} {
		if delayed[name] {
			t.Errorf("%s is scheduled with the CDN delay, PHP runs it on the tick", name)
		}
		if _, ok := j01Runners[name]; !ok {
			t.Errorf("%s has no runner", name)
		}
	}
}

// TestJ04bCDNRunnerPassesTheDelay runs a CDN task through j04bRunner with a
// fixed clock and reads the delay its runner received.
func TestJ04bCDNRunnerPassesTheDelay(t *testing.T) {
	const name = `App\Jobs\J04bTestJob`

	fixed := time.Date(2026, time.December, 9, 10, 37, 0, 0, time.UTC)
	previous := j04bNow
	j04bNow = func(context.Context) time.Time { return fixed }
	t.Cleanup(func() { j04bNow = previous })

	calls := 0
	var got time.Duration
	j04bCDNRunners[name] = func(_ context.Context, delay time.Duration) error {
		calls++
		got = delay

		return nil
	}
	t.Cleanup(func() { delete(j04bCDNRunners, name) })

	run := j04bRunner(j01Task{name: name, expression: "0 * * * *", cdnDelay: true}, j01Options{instanceID: "instance-a"})
	if err := run(context.Background()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if calls != 1 {
		t.Fatalf("%s ran %d times", name, calls)
	}

	want := j04bCDNDelay("instance-a", "0 * * * *", fixed)
	if got != want {
		t.Fatalf("%s waited %s, the CDN formula gives %s", name, got, want)
	}

	// A CDN entry whose job has no delayed runner reports the gap.
	missing := j01Task{name: `App\Jobs\J04bMissingJob`, expression: "0 * * * *", cdnDelay: true}
	if err := j04bRunner(missing, j01Options{})(context.Background()); err == nil {
		t.Fatalf("%s ran without a runner", missing.name)
	}
}
