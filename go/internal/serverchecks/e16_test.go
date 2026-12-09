package serverchecks_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"app/internal/serverchecks"
)

// recorder answers remote calls from a table and records them.
type recorder struct {
	calls   []string
	replies map[string]reply
}

type reply struct {
	stdout string
	err    error
}

func (r *recorder) Execute(_ context.Context, commands []string, _ serverchecks.ExecOptions) (string, error) {
	script := strings.Join(commands, "\n")
	r.calls = append(r.calls, script)
	if result, ok := r.replies[script]; ok {
		return result.stdout, result.err
	}

	return "", nil
}

func TestConnectionCheckProbeAndDocker(t *testing.T) {
	exec := &recorder{replies: map[string]reply{
		serverchecks.ProbeCommand():                {},
		serverchecks.DockerVersionCommand():        {stdout: `{"Client":{"Version":"27.3.1"},"Server":{"Version":"27.3.1"}}`},
		serverchecks.DockerComposeVersionCommand(): {stdout: "2.30.3"},
	}}
	outcome, err := serverchecks.CheckConnection(context.Background(), exec, serverchecks.ConnectionOptions{
		WasReachable:     true,
		HostKeyMode:      serverchecks.HostKeyWarn,
		UnreachableCount: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Reachable || !outcome.Usable || !outcome.SetReachability {
		t.Fatalf("outcome = %+v, want reachable and usable", outcome)
	}
	if outcome.DockerVersion == nil || *outcome.DockerVersion != "27.3.1" {
		t.Fatalf("docker version = %v", outcome.DockerVersion)
	}
	if outcome.ComposeVersion == nil || *outcome.ComposeVersion != "2.30.3" {
		t.Fatalf("compose version = %v", outcome.ComposeVersion)
	}
	if outcome.DispatchEvent {
		t.Fatal("a server that was reachable and stayed reachable must not notify")
	}
	want := []string{serverchecks.ProbeCommand(), serverchecks.DockerVersionCommand(), serverchecks.DockerComposeVersionCommand()}
	if len(exec.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", exec.calls, want)
	}
	for index := range want {
		if exec.calls[index] != want[index] {
			t.Fatalf("call %d = %q, want %q", index, exec.calls[index], want[index])
		}
	}
}

func TestConnectionCheckFirstFailureKeepsStoredState(t *testing.T) {
	exec := &recorder{replies: map[string]reply{
		serverchecks.ProbeCommand(): {err: errors.New("ssh: connect: Connection refused")},
	}}
	outcome, err := serverchecks.CheckConnection(context.Background(), exec, serverchecks.ConnectionOptions{
		WasReachable:     true,
		HostKeyMode:      serverchecks.HostKeyWarn,
		UnreachableCount: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.IncrementCount || outcome.SetReachability || outcome.Reachable {
		t.Fatalf("outcome = %+v, want only an increment on the first failure", outcome)
	}
	if outcome.UnreachableCount != 1 {
		t.Fatalf("count = %d, want 1", outcome.UnreachableCount)
	}
	if len(exec.calls) != serverchecks.SSHAttempts {
		t.Fatalf("attempts = %d, want %d", len(exec.calls), serverchecks.SSHAttempts)
	}
}

func TestConnectionCheckThresholdMarksUnreachable(t *testing.T) {
	exec := &recorder{replies: map[string]reply{
		serverchecks.ProbeCommand(): {err: errors.New("timeout")},
	}}
	outcome, err := serverchecks.CheckConnection(context.Background(), exec, serverchecks.ConnectionOptions{
		WasReachable:     true,
		HostKeyMode:      serverchecks.HostKeyWarn,
		UnreachableCount: serverchecks.UnreachableThreshold - 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.SetReachability || outcome.Reachable || outcome.Usable || !outcome.DispatchEvent {
		t.Fatalf("outcome = %+v, want unreachable with an event", outcome)
	}
	if outcome.Reason != "timeout" {
		t.Fatalf("reason = %q", outcome.Reason)
	}
}

func TestConnectionCheckRecoveryDispatches(t *testing.T) {
	exec := &recorder{replies: map[string]reply{
		serverchecks.ProbeCommand():                {},
		serverchecks.DockerVersionCommand():        {stdout: `{"Server":{"Version":"27.3.1"}}`},
		serverchecks.DockerComposeVersionCommand(): {stdout: "2.30.3"},
	}}
	outcome, err := serverchecks.CheckConnection(context.Background(), exec, serverchecks.ConnectionOptions{
		WasReachable:     false,
		HostKeyMode:      serverchecks.HostKeyWarn,
		UnreachableCount: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.DispatchEvent || !outcome.ResetCount {
		t.Fatalf("outcome = %+v, want a recovery event and a reset", outcome)
	}
}

func TestConnectionCheckHostKeyEnforceStopsAtOnce(t *testing.T) {
	exec := &recorder{replies: map[string]reply{
		serverchecks.ProbeCommand(): {err: errors.New("REMOTE HOST IDENTIFICATION HAS CHANGED")},
	}}
	outcome, err := serverchecks.CheckConnection(context.Background(), exec, serverchecks.ConnectionOptions{
		WasReachable: true,
		HostKeyMode:  serverchecks.HostKeyEnforce,
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.IncrementCount || !outcome.SetReachability || outcome.Reason != "ssh_host_key_changed" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("attempts = %d, want 1", len(exec.calls))
	}
}

func TestConnectionCheckForceDisabledAndPlaceholderSkipSSH(t *testing.T) {
	for name, options := range map[string]serverchecks.ConnectionOptions{
		"force disabled": {ForceDisabled: true},
		"placeholder IP": {HasPlaceholderIP: true},
	} {
		t.Run(name, func(t *testing.T) {
			exec := &recorder{}
			outcome, err := serverchecks.CheckConnection(context.Background(), exec, options)
			if err != nil {
				t.Fatal(err)
			}
			if len(exec.calls) != 0 {
				t.Fatalf("calls = %v, want none", exec.calls)
			}
			if options.ForceDisabled && (!outcome.SetReachability || outcome.Reason != "force_disabled") {
				t.Fatalf("outcome = %+v", outcome)
			}
			if options.HasPlaceholderIP && !outcome.Skipped {
				t.Fatalf("outcome = %+v, want skipped", outcome)
			}
		})
	}
}

func TestDockerVersionParsing(t *testing.T) {
	for raw, want := range map[string]string{
		"27.3.1":                         "27.3.1",
		"Docker version 20.10.24, build": "20.10.24",
		"2.30":                           "2.30.0",
		"not a version":                  "",
	} {
		got := serverchecks.ParseDockerEngineVersion(raw)
		if want == "" {
			if got != nil {
				t.Fatalf("%q = %q, want nil", raw, *got)
			}

			continue
		}
		if got == nil || *got != want {
			t.Fatalf("%q = %v, want %q", raw, got, want)
		}
	}

	if version := serverchecks.DockerEngineVersionFromJSON(`{"Server":{"Version":"27.3.1"}}`); version == nil || *version != "27.3.1" {
		t.Fatalf("json version = %v", version)
	}
	if version := serverchecks.DockerEngineVersionFromJSON("not json"); version != nil {
		t.Fatalf("invalid json gave %q", *version)
	}
}

func TestStorageCheck(t *testing.T) {
	commands := serverchecks.StorageCommands()
	if len(commands) != 1 || commands[0] != "df / --output=pcent | tr -cd 0-9" {
		t.Fatalf("commands = %v", commands)
	}

	decision := serverchecks.DecideStorage(" 92%\n", 80)
	if !decision.Notify || decision.Percentage == nil || *decision.Percentage != 92 {
		t.Fatalf("decision = %+v", decision)
	}
	if decision := serverchecks.DecideStorage(" 80%\n", 80); decision.Notify || decision.ReleaseThrottle {
		t.Fatalf("at the threshold = %+v", decision)
	}
	if decision := serverchecks.DecideStorage(" 74%\n", 80); !decision.ReleaseThrottle {
		t.Fatalf("recovered = %+v", decision)
	}
	if decision := serverchecks.DecideStorage("", 80); decision.Percentage != nil {
		t.Fatalf("empty reading = %+v", decision)
	}
	if decision := serverchecks.DecideStorage("0", 80); decision.Percentage != nil {
		t.Fatalf("zero reading = %+v", decision)
	}
}

func TestLimitCheck(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	servers := []serverchecks.LimitServer{
		{ID: 1, CreatedAt: now},
		{ID: 2, CreatedAt: now.Add(time.Hour)},
		{ID: 3, CreatedAt: now.Add(2 * time.Hour)},
	}
	plan := serverchecks.DecideServerLimit(servers, 1)
	if len(plan.Disable) != 2 || plan.Disable[0] != 3 || plan.Disable[1] != 2 {
		t.Fatalf("plan = %+v, want the newest two servers", plan)
	}
	if len(plan.Enable) != 0 {
		t.Fatalf("plan = %+v, want no enable", plan)
	}

	plan = serverchecks.DecideServerLimit([]serverchecks.LimitServer{
		{ID: 4, ForceDisabled: true},
		{ID: 5},
	}, 2)
	if len(plan.Enable) != 1 || plan.Enable[0] != 4 {
		t.Fatalf("plan = %+v, want server 4 enabled", plan)
	}

	if limit := serverchecks.TeamServerLimit(true, 7, nil); limit != 999999999999 {
		t.Fatalf("self-hosted limit = %d", limit)
	}
	custom := int32(7)
	if limit := serverchecks.TeamServerLimit(false, 7, &custom); limit != 7 {
		t.Fatalf("custom limit = %d", limit)
	}
	if limit := serverchecks.TeamServerLimit(false, 7, nil); limit != 2 {
		t.Fatalf("default limit = %d", limit)
	}
}

func TestCronMatchesAndFindsPreviousRun(t *testing.T) {
	at := time.Date(2026, 12, 8, 12, 5, 0, 0, time.UTC)

	cron, err := serverchecks.ParseCron("*/5 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	if !cron.Due(at) || cron.Due(at.Add(time.Minute)) {
		t.Fatal("*/5 must match minute 5 and not minute 6")
	}
	if previous := cron.Previous(at.Add(2 * time.Minute)); !previous.Equal(at) {
		t.Fatalf("previous = %v, want %v", previous, at)
	}

	weekly, err := serverchecks.ParseCron("0 4 * * 0")
	if err != nil {
		t.Fatal(err)
	}
	sunday := time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	if !weekly.Due(sunday) {
		t.Fatalf("%v must match the weekly slot", sunday)
	}
	if weekly.Due(sunday.Add(24 * time.Hour)) {
		t.Fatal("Monday must not match the Sunday slot")
	}

	if _, err := serverchecks.ParseCron("* * * *"); err == nil {
		t.Fatal("four fields must fail")
	}
}

func TestManagerPlan(t *testing.T) {
	now := time.Date(2026, 1, 4, 6, 3, 0, 0, time.UTC) // a Sunday, the digest slot of team 3
	due := func(expression, _, _ string) bool {
		cron, err := serverchecks.ParseCron(expression)
		if err != nil {
			t.Fatalf("cron %q: %v", expression, err)
		}

		return cron.Due(now)
	}

	server := serverchecks.ServerView{
		ID:                   7,
		TeamID:               3,
		IsReachable:          true,
		IsUsable:             true,
		SentinelEnabled:      true,
		SentinelUpdatedAt:    now.Add(-time.Hour),
		SentinelPushInterval: 60,
		ServerTimezone:       "UTC",
		IsImageScanEnabled:   true,
		ImageRescanAllowed:   true,
	}
	options := serverchecks.ManagerOptions{Now: now, InstanceTimezone: "UTC", Due: due}

	run := serverchecks.PlanManager([]serverchecks.ServerView{server}, options)
	if len(run.ConnectionChecks) != 1 || run.ConnectionChecks[0] != 7 {
		t.Fatalf("connection checks = %v", run.ConnectionChecks)
	}
	if len(run.ServerChecks) != 1 {
		t.Fatalf("server checks = %v", run.ServerChecks)
	}
	if len(run.PatchChecks) != 0 {
		t.Fatalf("patch checks at 12:00 = %v, want none", run.PatchChecks)
	}
	if len(run.ImageScanDigests) != 1 || run.ImageScanDigests[0] != 3 {
		t.Fatalf("image digests = %v", run.ImageScanDigests)
	}

	// A live Sentinel heartbeat replaces the connection check only while the
	// stored flags are healthy.
	live := server
	live.SentinelLive = true
	if serverchecks.ShouldDispatchConnectionCheck(live, now, false) {
		t.Fatal("a live Sentinel server must skip the SSH check")
	}
	live.IsReachable = false
	if !serverchecks.ShouldDispatchConnectionCheck(live, now, false) {
		t.Fatal("an unreachable server must be checked even when Sentinel is live")
	}

	if interval := serverchecks.BackoffInterval(12); interval != 12 {
		t.Fatalf("backoff interval = %d", interval)
	}
	if serverchecks.ShouldSkipDueToBackoff(2, 42, 0, false) {
		t.Fatal("a server with two failures is never skipped")
	}
}
