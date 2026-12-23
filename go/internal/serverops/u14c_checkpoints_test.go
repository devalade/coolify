package serverops_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"app/internal/serverops"
)

type u14cStep struct {
	step   int
	status string
}

type u14cFailingExecutor struct{ recordedExecutor }

func (e *u14cFailingExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	if commands[0] == "ls /" {
		return "", errors.New("ssh: connect to host 10.0.0.9 port 22: Connection refused")
	}

	return e.recordedExecutor.Execute(ctx, commands, options)
}

func u14cHealthyExecutor() *recordedExecutor {
	return &recordedExecutor{outputs: map[string]string{
		"cat /etc/os-release":            "ID=debian\n",
		"command -v git":                 "/usr/bin/git",
		"command -v curl":                "/usr/bin/curl",
		"command -v jq":                  "/usr/bin/jq",
		"command -v docker":              "/usr/bin/docker",
		"docker version":                 "Client",
		"docker compose version":         "Docker Compose",
		"docker version --format json":   `{"Server":{"Version":"27.3.1"}}`,
		"docker compose version --short": "2.30.3",
	}}
}

func u14cInstall(t *testing.T, exec serverops.Executor) ([]u14cStep, serverops.InstallOutcome) {
	t.Helper()

	var steps []u14cStep
	outcome, err := serverops.Install(context.Background(), exec, serverops.InstallServer{
		User: "root", CanBeValidated: true, MaxAttempts: 3,
		Progress: func(step int, status string) { steps = append(steps, u14cStep{step, status}) },
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	return steps, outcome
}

func TestU14CInstallReportsEveryStepOfTheDialog(t *testing.T) {
	steps, outcome := u14cInstall(t, u14cHealthyExecutor())

	if !outcome.Succeeded {
		t.Fatalf("outcome = %+v", outcome)
	}
	want := []u14cStep{
		{serverops.StepReachable, serverops.CheckpointRunning}, {serverops.StepReachable, serverops.CheckpointSuccess},
		{serverops.StepOS, serverops.CheckpointRunning}, {serverops.StepOS, serverops.CheckpointSuccess},
		{serverops.StepPrerequisites, serverops.CheckpointRunning}, {serverops.StepPrerequisites, serverops.CheckpointSuccess},
		{serverops.StepDocker, serverops.CheckpointRunning}, {serverops.StepCompose, serverops.CheckpointRunning},
		{serverops.StepDocker, serverops.CheckpointSuccess}, {serverops.StepCompose, serverops.CheckpointSuccess},
		{serverops.StepVersion, serverops.CheckpointRunning}, {serverops.StepVersion, serverops.CheckpointSuccess},
	}
	if !reflect.DeepEqual(steps, want) {
		t.Fatalf("steps = %v\nwant    %v", steps, want)
	}
}

func TestU14CInstallMarksTheUnreachableHostAsTheFailedStep(t *testing.T) {
	steps, outcome := u14cInstall(t, &u14cFailingExecutor{*u14cHealthyExecutor()})

	if outcome.Succeeded || outcome.Message == "" {
		t.Fatalf("outcome = %+v", outcome)
	}
	want := []u14cStep{{serverops.StepReachable, serverops.CheckpointRunning}, {serverops.StepReachable, serverops.CheckpointError}}
	if !reflect.DeepEqual(steps, want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
}

func TestU14CProgressIsRunningUntilAStepFailsOrAllPass(t *testing.T) {
	now := time.Now()
	progress := serverops.Progress{Checkpoints: serverops.NewCheckpoints(), UpdatedAt: now}
	progress.Checkpoints[0].Status = serverops.CheckpointRunning
	if !progress.Running(now) || progress.Complete() {
		t.Fatal("a started validation must be running and incomplete")
	}
	if progress.Running(now.Add(16 * time.Minute)) {
		t.Fatal("a validation that went quiet for 16 minutes must not stay running")
	}
	progress.Checkpoints[2].Status = serverops.CheckpointError
	if progress.Running(now) {
		t.Fatal("a failed step ends the run")
	}
	for index := range progress.Checkpoints {
		progress.Checkpoints[index].Status = serverops.CheckpointSuccess
	}
	if progress.Running(now) || !progress.Complete() {
		t.Fatal("every step passed: complete, not running")
	}
}

func TestU14CCheckpointTitlesAreThoseOfTheDialog(t *testing.T) {
	var titles []string
	for _, checkpoint := range serverops.NewCheckpoints() {
		titles = append(titles, checkpoint.Title)
	}
	want := []string{"Server is reachable", "Supported OS type", "Prerequisites are installed", "Docker is installed", "Docker Compose is installed", "Minimum Docker version"}
	if fmt.Sprint(titles) != fmt.Sprint(want) {
		t.Fatalf("titles = %v", titles)
	}
}
