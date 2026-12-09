package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/schedule"
)

// j01ScenarioFiles are recorded from PHP: App\Console\Kernel::schedule() with
// the settings in each file's scenario, dumped by
// testdata/j01/record_scenarios.sh.
var j01ScenarioFiles = []string{
	"self-hosted-production.json",
	"self-hosted-auto-update.json",
	"cloud-production.json",
	"cloud-sequential.json",
	"local-dev.json",
}

type j01RecordedSchedule struct {
	Scenario struct {
		AppEnv                    string  `json:"app_env"`
		SelfHosted                bool    `json:"self_hosted"`
		ScheduledJobsDispatchMode *string `json:"scheduled_jobs_dispatch_mode"`
		UpdateCheckFrequency      string  `json:"update_check_frequency"`
		IsAutoUpdateEnabled       bool    `json:"is_auto_update_enabled"`
		AutoUpdateFrequency       string  `json:"auto_update_frequency"`
		InstanceTimezone          string  `json:"instance_timezone"`
	} `json:"scenario"`
	Events []struct {
		Name               string `json:"name"`
		Expression         string `json:"expression"`
		Timezone           string `json:"timezone"`
		OnOneServer        bool   `json:"on_one_server"`
		WithoutOverlapping bool   `json:"without_overlapping"`
		OverlapMinutes     *int   `json:"overlap_minutes"`
		RunInBackground    bool   `json:"run_in_background"`
	} `json:"events"`
}

func j01Record(t *testing.T, file string) j01RecordedSchedule {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "j01", file))
	if err != nil {
		t.Fatalf("read the recorded PHP schedule: %v", err)
	}

	var recorded j01RecordedSchedule
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatalf("decode the recorded PHP schedule %s: %v", file, err)
	}

	return recorded
}

// TestJ01ScheduleMatchesPHP is the gate of J-01: every entry of the Go
// schedule, with its expression, timezone and locks, equals the PHP list.
func TestJ01ScheduleMatchesPHP(t *testing.T) {
	for _, file := range j01ScenarioFiles {
		t.Run(file, func(t *testing.T) {
			recorded := j01Record(t, file)
			mode := ""
			if recorded.Scenario.ScheduledJobsDispatchMode != nil {
				mode = *recorded.Scenario.ScheduledJobsDispatchMode
			}

			got := j01Tasks(j01Options{
				env:              recorded.Scenario.AppEnv,
				selfHosted:       recorded.Scenario.SelfHosted,
				dispatchMode:     mode,
				autoUpdate:       recorded.Scenario.IsAutoUpdateEnabled,
				autoUpdateCron:   recorded.Scenario.AutoUpdateFrequency,
				updateCheckCron:  recorded.Scenario.UpdateCheckFrequency,
				instanceTimezone: recorded.Scenario.InstanceTimezone,
			})

			if len(got) != len(recorded.Events) {
				t.Fatalf("the schedule has %d tasks, PHP has %d", len(got), len(recorded.Events))
			}

			for i, want := range recorded.Events {
				task := got[i]
				if task.name != want.Name {
					t.Fatalf("task %d is %q, PHP has %q", i, task.name, want.Name)
				}
				if task.expression != want.Expression {
					t.Fatalf("%s runs on %q, PHP runs it on %q", task.name, task.expression, want.Expression)
				}
				if timezone := j01ValidTimezone(task.timezone, "UTC"); timezone != want.Timezone {
					t.Fatalf("%s runs in %q, PHP runs it in %q", task.name, timezone, want.Timezone)
				}
				if task.onOneRunner != want.OnOneServer {
					t.Fatalf("%s onOneServer is %t, PHP has %t", task.name, task.onOneRunner, want.OnOneServer)
				}
				minutes := int(task.overlapFor / time.Minute)
				wantMinutes := 0
				if want.OverlapMinutes != nil {
					wantMinutes = *want.OverlapMinutes
				}
				if minutes != wantMinutes {
					t.Fatalf("%s holds its lock for %d minutes, PHP holds it for %d", task.name, minutes, wantMinutes)
				}
				if task.background != want.RunInBackground {
					t.Fatalf("%s runInBackground is %t, PHP has %t", task.name, task.background, want.RunInBackground)
				}
			}
		})
	}
}

// TestJ01RegistrationKeepsNamesAndTimes proves that the table is also what the
// scheduler receives, except that a timezone task runs every minute and gates
// on the local clock.
func TestJ01RegistrationKeepsNamesAndTimes(t *testing.T) {
	options := j01Options{
		env:              "production",
		selfHosted:       true,
		autoUpdate:       true,
		autoUpdateCron:   "0 3 * * *",
		updateCheckCron:  "*/30 * * * *",
		instanceTimezone: "Europe/Paris",
	}.normalize()

	entries := j01Tasks(options)
	s := schedule.New(schedule.Config{})
	for _, entry := range entries {
		j01Register(s, entry, options)
	}

	scheduled := s.Tasks()
	if err := s.Check(); err != nil {
		t.Fatalf("the schedule is invalid: %v", err)
	}
	if len(scheduled) != len(entries) {
		t.Fatalf("registered %d tasks, the table has %d", len(scheduled), len(entries))
	}

	seen := map[string]bool{}
	for i, entry := range entries {
		if seen[entry.name] {
			t.Fatalf("%s is scheduled twice", entry.name)
		}
		seen[entry.name] = true

		task := scheduled[i]
		if task.Name != entry.name {
			t.Fatalf("task %d is named %q, the table names it %q", i, task.Name, entry.name)
		}
		if task.OnOneRunner != entry.onOneRunner {
			t.Fatalf("%s onOneRunner is %t, the table has %t", entry.name, task.OnOneRunner, entry.onOneRunner)
		}
		if j01ValidTimezone(entry.timezone, "UTC") != "UTC" {
			if task.Expression != "* * * * *" {
				t.Fatalf("%s runs in %q, so it must gate every minute, not on %q", entry.name, entry.timezone, task.Expression)
			}

			continue
		}
		if task.Expression != entry.expression {
			t.Fatalf("%s runs on %q, the table has %q", entry.name, task.Expression, entry.expression)
		}
	}
}

func TestJ01TimezoneGateUsesTheLocalClock(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}

	// The update check is 0 3 * * * in Europe/Paris: local 03:00, not UTC 03:00.
	at := func(hour int) time.Time { return time.Date(2027, time.January, 15, hour, 0, 0, 0, paris) }

	due, err := j01CronDue(j01NumericExpression("0 3 * * *"), at(3))
	if err != nil {
		t.Fatal(err)
	}
	if !due {
		t.Fatal("the task is not due at 03:00 in the instance timezone")
	}

	due, err = j01CronDue(j01NumericExpression("0 3 * * *"), at(4))
	if err != nil {
		t.Fatal(err)
	}
	if due {
		t.Fatal("the task is due at 04:00 in the instance timezone")
	}

	if got := j01NumericExpression("0 3 * * MON-FRI"); got != "0 3 * * 1-5" {
		t.Fatalf("the cron names are not numeric: %q", got)
	}
	due, err = j01CronDue(j01NumericExpression("0 3 * * MON-FRI"), time.Date(2027, time.January, 15, 3, 0, 0, 0, paris))
	if err != nil {
		t.Fatal(err)
	}
	if !due {
		t.Fatal("a weekday name does not match the same weekday number")
	}
}

func TestJ01SettingsDefaults(t *testing.T) {
	if mode := j01DispatchMode("", false); mode != "concurrent" {
		t.Fatalf("a cloud instance must dispatch concurrently, got %q", mode)
	}
	if mode := j01DispatchMode(" SEQUENTIAL ", false); mode != "sequential" {
		t.Fatalf("an explicit mode must win, got %q", mode)
	}
	if zone := j01ValidTimezone("Not/AZone", "UTC"); zone != "UTC" {
		t.Fatalf("an invalid timezone must fall back to UTC, got %q", zone)
	}
	if zone := j01ValidTimezone("", "Europe/Paris"); zone != "Europe/Paris" {
		t.Fatalf("an empty timezone must fall back to the app timezone, got %q", zone)
	}
}
