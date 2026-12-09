package commands

// J-04b: the J-01 runners for the update and template jobs of J-04, including
// the CDN delay of App\Console\Kernel::withCdnDelay(). The four jobs that fetch
// from the CDN wait a per-instance offset inside the cron interval; the other
// two run on the tick, as in PHP.
//
// This file joins j01Runners from init() instead of editing their declaration,
// which parallel port tasks also add to.

import (
	"context"
	"hash/crc32"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/queue"

	"app/internal/serverchecks"
	"app/jobs"
)

// j04bNow is the clock the CDN delay reads, so a test can fix the minute.
var j04bNow = date.Now

func init() {
	j04bCDNRunners[`App\Jobs\CheckForUpdatesJob`] = j04bCDNRunner(jobs.CheckForUpdates{})
	j04bCDNRunners[`App\Jobs\UpdateCoolifyJob`] = j04bCDNRunner(jobs.UpdateCoolify{})
	j04bCDNRunners[`App\Jobs\PullChangelog`] = j04bCDNRunner(jobs.PullChangelog{})
	j04bCDNRunners[`App\Jobs\PullTemplatesFromCDN`] = j04bCDNRunner(jobs.PullTemplatesFromCDN{})

	j01Runners[`App\Jobs\CheckHelperImageJob`] = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.CheckHelperImage{})

		return err
	}
	j01Runners[`App\Jobs\RegenerateSslCertJob`] = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.RegenerateSslCert{})

		return err
	}
}

// j04bCDNRunner dispatches one CDN job after the delay the schedule gives it.
func j04bCDNRunner(job any) func(ctx context.Context, delay time.Duration) error {
	return func(ctx context.Context, delay time.Duration) error {
		_, err := queue.Delay(delay).Dispatch(ctx, job)

		return err
	}
}

// j04bCDNRunners are the scheduled jobs that PHP dispatches with
// Kernel::withCdnDelay(). Each receives the delay it should wait, so the
// instances do not request the CDN in the same second.
var j04bCDNRunners = map[string]func(ctx context.Context, delay time.Duration) error{}

// j04bMaxCDNDelaySeconds is Kernel::MAX_CDN_DELAY_SECONDS: the widest offset an
// instance waits inside a cron interval.
const j04bMaxCDNDelaySeconds = 3600

// j04bCDNDelay is Kernel::cdnDelaySeconds(): a stable offset for the instance
// inside the interval of the expression.
func j04bCDNDelay(instanceID, expression string, at time.Time) time.Duration {
	window := j04bCDNWindow(expression, at)

	return time.Duration(crc32.ChecksumIEEE([]byte("cdn-delay:"+instanceID))%uint32(window)) * time.Second
}

// j04bCDNWindow is max(1, min(interval, MAX)). An expression that does not parse
// gets the cap, as the kernel's catch block does.
func j04bCDNWindow(expression string, at time.Time) int {
	interval := j04bCronIntervalSeconds(expression, at)
	if interval < 1 {
		return 1
	}
	if interval > j04bMaxCDNDelaySeconds {
		return j04bMaxCDNDelaySeconds
	}

	return interval
}

// j04bCronIntervalSeconds is the seconds between the next two runs of the
// expression after at. It scans no further than the delay cap, because a longer
// interval cannot change the window.
func j04bCronIntervalSeconds(expression string, at time.Time) int {
	cron, err := serverchecks.ParseCron(j01NumericExpression(expression))
	if err != nil {
		return j04bMaxCDNDelaySeconds
	}

	start := at.Truncate(time.Minute)
	first := time.Time{}
	minutes := j04bMaxCDNDelaySeconds/60 + 1
	for offset := 1; offset <= minutes; offset++ {
		moment := start.Add(time.Duration(offset) * time.Minute)
		if !cron.Due(moment) {
			continue
		}
		if first.IsZero() {
			first = moment

			continue
		}

		return int(moment.Sub(first) / time.Second)
	}

	return j04bMaxCDNDelaySeconds
}
