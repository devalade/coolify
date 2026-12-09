package commands

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"

	"app/internal/serverchecks"
	"app/jobs"
	"app/models"
)

// This file is the port of App\Console\Kernel::schedule(). j01Tasks holds the
// same entries in the same order, with the same five-field expressions, the
// same timezone and the same locks. The fixture files under
// testdata/j01 are recorded from PHP and prove the table.

const j01UpdateCheckDefault = "0 * * * *"

// j01Options are the settings that Kernel::schedule() reads while it builds
// the schedule. A change in one of them changes the list of tasks.
type j01Options struct {
	// env is APP_ENV. "local" is the isDev() branch of the kernel.
	env        string
	selfHosted bool
	// dispatchMode is SCHEDULED_JOBS_DISPATCH_MODE: "", "sequential" or
	// "concurrent".
	dispatchMode     string
	autoUpdate       bool
	autoUpdateCron   string
	updateCheckCron  string
	instanceTimezone string
	// muxEnabled is constants.ssh.mux_enabled, which gates cleanup:ssh-mux.
	muxEnabled bool
	// appTimezone is config/app.php's app.timezone. PHP hardcodes UTC, so it
	// does not follow APP_TIMEZONE.
	appTimezone string
	// instanceID is config('app.id') ?: config('app.key'). It picks the CDN
	// delay of the instance.
	instanceID string
}

// j01Condition is the `when` predicate of a PHP schedule event.
type j01Condition int

const (
	j01Always j01Condition = iota
	j01Cloud
	j01SSHMux
)

// j01Task is one entry of the PHP schedule.
type j01Task struct {
	// name is the PHP schedule name: the command line of a command event, or
	// the class name of a job event.
	name       string
	expression string
	// timezone is the IANA zone the expression is evaluated in. It is the
	// instance timezone for the events the kernel gives ->timezone(), and UTC
	// for all others, as config/app.php sets app.timezone.
	timezone    string
	onOneRunner bool
	overlapFor  time.Duration
	// background is PHP's runInBackground. Laravel Go starts every due task at
	// the same time, so the Go task needs no equivalent; the flag stays in the
	// table so the port can be compared with PHP.
	background bool
	condition  j01Condition
	// cdnDelay is Kernel::withCdnDelay(): the job waits a per-instance offset
	// inside the cron interval before it runs.
	cdnDelay bool
}

// j01Schedule registers the PHP schedule. It is called by Schedule in
// schedule.go.
func j01Schedule(ctx context.Context, s *schedule.Schedule) {
	options, err := j01OptionsFrom(ctx)
	if err != nil {
		// PHP's findOrFail(0) would stop the scheduler. Keep schedule:list and
		// schedule:run usable during a fresh install instead, with the
		// defaults of a missing settings row.
		slog.WarnContext(ctx, "load the instance settings for the schedule", "error", err)
	}

	for _, task := range j01Tasks(options) {
		j01Register(s, task, options)
	}
}

// j01OptionsFrom reads the same settings as Kernel::schedule().
func j01OptionsFrom(ctx context.Context) (j01Options, error) {
	// The app config object is not attached to a job or command context yet
	// (F-02 follow-up), so the two constants come from the same environment
	// the container starts with.
	env := laravelconfig.ReadEnv(laravelconfig.Root())
	options := j01Options{
		env:          string(laravelconfig.From(ctx).App.Env),
		selfHosted:   env.Bool("SELF_HOSTED", true),
		dispatchMode: env.String("SCHEDULED_JOBS_DISPATCH_MODE", ""),
		muxEnabled:   env.Bool("MUX_ENABLED", env.Bool("SSH_MUX_ENABLED", true)),
		appTimezone:  "UTC",
	}
	// config('app.id') ?: config('app.key'). It picks the per-instance CDN
	// delay.
	options.instanceID = env.String("APP_ID", "")
	if options.instanceID == "" {
		options.instanceID = laravelconfig.From(ctx).App.Key
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return options.normalize(), fmt.Errorf("load the instance settings: %w", err)
	}

	options.autoUpdate = settings.IsAutoUpdateEnabled
	options.autoUpdateCron = settings.AutoUpdateFrequency
	options.updateCheckCron = settings.UpdateCheckFrequency
	options.instanceTimezone = settings.InstanceTimezone

	return options.normalize(), nil
}

// normalize applies the defaults the kernel applies before it builds a task.
func (o j01Options) normalize() j01Options {
	if strings.TrimSpace(o.updateCheckCron) == "" {
		o.updateCheckCron = j01UpdateCheckDefault
	}
	o.instanceTimezone = j01ValidTimezone(o.instanceTimezone, o.appTimezone)
	o.dispatchMode = j01DispatchMode(o.dispatchMode, o.selfHosted)

	return o
}

func (o j01Options) dev() bool {
	return o.env == "local"
}

// j01ValidTimezone is validate_timezone() with the kernel's fallback to
// config('app.timezone').
func j01ValidTimezone(timezone, fallback string) string {
	if timezone != "" {
		if _, err := time.LoadLocation(timezone); err == nil {
			return timezone
		}
	}
	if fallback != "" {
		if _, err := time.LoadLocation(fallback); err == nil {
			return fallback
		}
	}

	return "UTC"
}

// j01DispatchMode mirrors Kernel::scheduledJobsDispatchMode(): an explicit
// mode wins, else concurrent on Cloud and sequential on a self-hosted
// instance.
func j01DispatchMode(mode string, selfHosted bool) string {
	switch mode = strings.ToLower(strings.TrimSpace(mode)); mode {
	case "sequential", "concurrent":
		return mode
	}
	if !selfHosted {
		return "concurrent"
	}

	return "sequential"
}

// j01Tasks is App\Console\Kernel::schedule() as a table.
func j01Tasks(options j01Options) []j01Task {
	options = options.normalize()

	tasks := []j01Task{
		{name: "cleanup:ssh-keys", expression: "0 * * * *"},
		{name: "cleanup:livewire-tmp", expression: "*/15 * * * *"},
		{name: "cleanup:ssh-mux", expression: "0 * * * *", condition: j01SSHMux},
		{name: "versions:refresh-local", expression: "0 * * * *", condition: j01Cloud},
		{name: "cleanup:redis --clear-locks", expression: "0 0 * * *"},
		{name: "cleanup:scheduled-job-occurrences", expression: "0 4 * * *", onOneRunner: true},
		{name: "cleanup:stucked-resources", expression: "17 3 * * *", onOneRunner: true, overlapFor: 60 * time.Minute, background: true},
		{name: "sanctum:prune-expired --hours=1", expression: "0 * * * *", onOneRunner: true},
		{name: "cleanup:database-import-uploads", expression: "0 * * * *", onOneRunner: true},
		{name: "uploads:clear", expression: "0 * * * *"},
		{name: "dns:release-orphaned-records", expression: "0 * * * *", onOneRunner: true, overlapFor: 60 * time.Minute, background: true},
		{name: `App\Jobs\ApiTokenExpirationWarningJob`, expression: "0 * * * *", onOneRunner: true},
		{name: `App\Jobs\CheckMissingDatabaseBackupsJob`, expression: "0 * * * *", onOneRunner: true},
		{name: `App\Jobs\CheckMissingVolumeBackupsJob`, expression: "0 * * * *", onOneRunner: true},
		{name: `App\Jobs\RevalidateUnusableS3StoragesJob`, expression: "0 * * * *", onOneRunner: true},
		{name: `App\Jobs\ReconcileGithubRunnersJob`, expression: "* * * * *", onOneRunner: true},
	}

	if options.dev() {
		tasks = append(tasks,
			j01Task{name: "horizon:snapshot", expression: "* * * * *"},
			j01Task{name: `App\Jobs\CleanupInstanceStuffsJob`, expression: "* * * * *", onOneRunner: true},
			j01Task{name: `App\Jobs\CheckHelperImageJob`, expression: "*/10 * * * *", onOneRunner: true},
			j01Task{name: `App\Jobs\ServerManagerJob`, expression: "* * * * *", onOneRunner: true},
		)
	} else {
		tasks = append(tasks,
			j01Task{name: "horizon:snapshot", expression: "*/5 * * * *"},
			j01Task{name: "cleanup:unreachable-servers", expression: "0 0 * * *", onOneRunner: true},
			j01Task{name: `App\Jobs\PullTemplatesFromCDN`, expression: options.updateCheckCron, timezone: options.instanceTimezone, onOneRunner: true, cdnDelay: true},
			j01Task{name: `App\Jobs\PullChangelog`, expression: options.updateCheckCron, timezone: options.instanceTimezone, onOneRunner: true, cdnDelay: true},
			j01Task{name: `App\Jobs\CleanupInstanceStuffsJob`, expression: "*/2 * * * *", onOneRunner: true},
			j01Task{name: `App\Jobs\CheckForUpdatesJob`, expression: options.updateCheckCron, timezone: options.instanceTimezone, onOneRunner: true, cdnDelay: true},
		)
		if options.autoUpdate {
			tasks = append(tasks, j01Task{name: `App\Jobs\UpdateCoolifyJob`, expression: options.autoUpdateCron, timezone: options.instanceTimezone, onOneRunner: true, cdnDelay: true})
		}
		tasks = append(tasks,
			j01Task{name: `App\Jobs\ServerManagerJob`, expression: "* * * * *", onOneRunner: true},
			j01Task{name: `App\Jobs\RegenerateSslCertJob`, expression: "0 1,13 * * *", onOneRunner: true},
			j01Task{name: "cleanup:database --yes", expression: "0 0 * * *"},
			j01Task{name: `App\Jobs\CleanupOrphanedPreviewContainersJob`, expression: "0 0 * * *", onOneRunner: true},
		)
	}

	return append(tasks, j01ScheduledJobManagerTasks(options)...)
}

// j01ScheduledJobManagerTasks is Kernel::scheduleScheduledJobManager(): one
// every-minute scheduler in sequential mode, one per schedule type in
// concurrent mode.
func j01ScheduledJobManagerTasks(options j01Options) []j01Task {
	if options.dispatchMode != "concurrent" {
		return []j01Task{{name: "scheduled:dispatch", expression: "* * * * *", onOneRunner: true, overlapFor: 5 * time.Minute}}
	}

	tasks := make([]j01Task, 0, 4)
	for _, scheduleType := range j01ScheduledJobTypes {
		tasks = append(tasks, j01Task{
			name:        "scheduled:dispatch --type=" + scheduleType,
			expression:  "* * * * *",
			onOneRunner: true,
			overlapFor:  5 * time.Minute,
			background:  true,
		})
	}

	return tasks
}

// j01ScheduledJobTypes is the order of the keys of ScheduledJobManager::TYPES.
var j01ScheduledJobTypes = []string{"backups", "tasks", "volume-backups", "docker-cleanups"}

// j01Register adds one task to the schedule. Every entry becomes a Call so an
// entry whose job or command is not ported yet still exists, with its name and
// its time, and fails visibly instead of silently skipping.
func j01Register(s *schedule.Schedule, task j01Task, options j01Options) {
	scheduled := s.Call(task.name, j04bRunner(task, options))
	j01Cron(scheduled, task)

	if task.onOneRunner {
		scheduled.OnOneRunner()
	}
	if task.overlapFor > 0 {
		scheduled.WithoutOverlappingFor(task.overlapFor)
	}
	if when := j01ConditionFor(task.condition, options); when != nil {
		scheduled.When(when)
	}
}

// j01Cron sets the expression. Laravel Go evaluates its schedule in UTC and
// has no per-task timezone, so an event that PHP evaluates in the instance
// timezone runs every minute and checks the local wall clock instead.
func j01Cron(task *schedule.Task, entry j01Task) {
	if entry.timezone == "" {
		task.Cron(entry.expression)

		return
	}

	location, err := time.LoadLocation(entry.timezone)
	if err != nil || location == time.UTC {
		task.Cron(entry.expression)

		return
	}

	expression := j01NumericExpression(entry.expression)
	if _, err := serverchecks.ParseCron(expression); err != nil {
		// Running the expression in UTC would be the wrong time, so fail the
		// task with the reason instead.
		task.EveryMinute().When(func(context.Context) (bool, error) {
			return false, fmt.Errorf("schedule: cannot evaluate the timezone %s for %q: %w", entry.timezone, entry.expression, err)
		})

		return
	}

	task.EveryMinute().When(func(ctx context.Context) (bool, error) {
		return j01CronDue(expression, date.Now(ctx).In(location))
	})
}

// j01CronDue reports whether an instant matches a five-field expression, so a
// task PHP evaluates in the instance timezone can check the local wall clock.
func j01CronDue(expression string, at time.Time) (bool, error) {
	cron, err := serverchecks.ParseCron(expression)
	if err != nil {
		return false, fmt.Errorf("check the schedule expression %q: %w", expression, err)
	}

	return cron.Due(at), nil
}

// j01CronNames are the three-letter cron names, which the cron matcher of
// serverchecks reads as numbers only.
var j01CronNames = map[string]string{
	"JAN": "1", "FEB": "2", "MAR": "3", "APR": "4", "MAY": "5", "JUN": "6",
	"JUL": "7", "AUG": "8", "SEP": "9", "OCT": "10", "NOV": "11", "DEC": "12",
	"SUN": "0", "MON": "1", "TUE": "2", "WED": "3", "THU": "4", "FRI": "5", "SAT": "6",
}

// j01NumericExpression replaces the month and weekday names of an expression
// with their numbers.
func j01NumericExpression(expression string) string {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return expression
	}

	for _, index := range []int{3, 4} {
		field := strings.ToUpper(fields[index])
		for name, number := range j01CronNames {
			field = strings.ReplaceAll(field, name, number)
		}
		fields[index] = field
	}

	return strings.Join(fields, " ")
}

// j01ConditionFor turns the `when` predicate of an event into a Go check. The
// kernel reads both constants while it builds the schedule, and schedule:run
// builds it again every minute, so the values are captured here.
func j01ConditionFor(condition j01Condition, options j01Options) func(ctx context.Context) (bool, error) {
	switch condition {
	case j01Cloud:
		cloud := !options.selfHosted

		return func(context.Context) (bool, error) {
			return cloud, nil
		}
	case j01SSHMux:
		enabled := options.muxEnabled

		return func(context.Context) (bool, error) {
			return enabled, nil
		}
	case j01Always:
		return nil
	}

	return nil
}

// j04bRunner returns the function a task runs, adding the per-instance CDN
// delay to the four jobs that PHP schedules with Kernel::withCdnDelay().
func j04bRunner(task j01Task, options j01Options) func(ctx context.Context) error {
	if run, ok := j01Runners[task.name]; ok && !task.cdnDelay {
		return run
	}
	if task.cdnDelay {
		if delayed, ok := j04bCDNRunners[task.name]; ok {
			instanceID, expression := options.instanceID, task.expression

			return func(ctx context.Context) error {
				return delayed(ctx, j04bCDNDelay(instanceID, expression, j04bNow(ctx)))
			}
		}
	}

	return j01NotPorted(task.name)
}

// j01Runners are the scheduled targets that Go runs today. A job target
// dispatches the job, as PHP's ->job() does. Every other entry reports that it
// is not ported, until the task that owns it adds its runner here.
var j01Runners = map[string]func(ctx context.Context) error{
	`App\Jobs\CheckMissingVolumeBackupsJob`: func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.CheckMissingVolumeBackups{})

		return err
	},
	`App\Jobs\ReconcileGithubRunnersJob`: func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.ReconcileGithubRunners{})

		return err
	},
	`App\Jobs\ServerManagerJob`: func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.ServerManager{})

		return err
	},
}

// j01NotPorted is the runner of a scheduled entry whose Go implementation does
// not exist yet. It returns an error so schedule:run reports the gap instead of
// pretending the work ran.
func j01NotPorted(name string) func(ctx context.Context) error {
	return func(context.Context) error {
		return fmt.Errorf("schedule: %s has no Go implementation yet", name)
	}
}
