package models_test

import (
	"slices"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestGithubRunnerConfigMatchesLabels(t *testing.T) {
	config := models.GithubRunnerConfig{Labels: db.NewJSON([]string{"Ubuntu-Latest", "coolify"})}

	cases := []struct {
		requested []string
		want      bool
	}{
		{[]string{"ubuntu-latest"}, true},
		{[]string{"ubuntu-latest", "self-hosted", "linux"}, true},
		{[]string{"self-hosted", "linux"}, false},
		{[]string{"ubuntu-latest", "gpu"}, false},
		{[]string{"gpu"}, false},
		{nil, false},
	}

	for _, test := range cases {
		if got := config.MatchesLabels(test.requested); got != test.want {
			t.Errorf("MatchesLabels(%v) = %v, want %v", test.requested, got, test.want)
		}
	}
}

func TestGithubRunnerConfigRegisteredLabelsKeepTheDefaults(t *testing.T) {
	config := models.GithubRunnerConfig{Labels: db.NewJSON([]string{"Ubuntu-Latest", "linux", "Coolify"})}

	want := []string{"self-hosted", "linux", "ubuntu-latest", "coolify"}
	if got := config.RegisteredLabels(); !slices.Equal(got, want) {
		t.Fatalf("RegisteredLabels() = %v, want %v", got, want)
	}

	if got := config.RunnerImageOrDefault(); got != models.DefaultGithubRunnerImage {
		t.Fatalf("RunnerImageOrDefault() = %q", got)
	}
	image := "ghcr.io/actions/actions-runner:2.320.0"
	config.RunnerImage = &image
	if got := config.RunnerImageOrDefault(); got != image {
		t.Fatalf("RunnerImageOrDefault() = %q, want the pinned image", got)
	}
}

func TestGithubAppRunnerRequirements(t *testing.T) {
	app := models.GithubApp{}
	if missing := app.MissingRunnerRequirements(); len(missing) != 4 {
		t.Fatalf("an empty App is missing %d runner requirements, want 4: %v", len(missing), missing)
	}
	if app.CanSyncDeployments() {
		t.Fatal("an App without Deployments write can sync deployments")
	}

	organization := "Analytical-Engines"
	write := "write"
	read := "read"
	events := db.NewJSON([]string{"workflow_job"})
	app = models.GithubApp{
		Organization:                  &organization,
		OrganizationSelfHostedRunners: &write,
		Actions:                       &read,
		WebhookEvents:                 &events,
		Deployments:                   &write,
	}
	if missing := app.MissingRunnerRequirements(); len(missing) != 0 {
		t.Fatalf("the configured App is missing %v", missing)
	}
	if !app.CanSyncDeployments() || len(app.MissingDeploymentRequirements()) != 0 {
		t.Fatal("an App with Deployments write cannot sync deployments")
	}

	public := models.GithubApp{IsPublic: true}
	if !public.IsConnected() {
		t.Fatal("a public source is not connected")
	}
	if public.CanSyncDeployments() {
		t.Fatal("a public source can sync deployments")
	}
}

func TestGiteaAppAllowsRepositoryOwner(t *testing.T) {
	organization := " Analytical-Engines , Example-Org "
	app := models.GiteaApp{Organization: &organization}
	owner := func(value string) *string { return &value }

	for _, allowed := range []string{"analytical-engines", "EXAMPLE-ORG"} {
		if !app.AllowsRepositoryOwner(owner(allowed)) {
			t.Errorf("the source does not allow %q", allowed)
		}
	}
	for _, refused := range []string{"other-org", ""} {
		if app.AllowsRepositoryOwner(owner(refused)) {
			t.Errorf("the source allows %q", refused)
		}
	}

	app = models.GiteaApp{}
	if !app.AllowsRepositoryOwner(owner("anyone")) {
		t.Fatal("a source without organizations refuses every owner")
	}

	app = models.GiteaApp{APIURL: "https://gitea.example.com/api/v1/"}
	if got := app.APIURLBase(); got != "https://gitea.example.com/api/v1" {
		t.Fatalf("APIURLBase() = %q", got)
	}
}

func TestGitlabAppAPIURLBase(t *testing.T) {
	app := models.GitlabApp{APIURL: "https://gitlab.example.com/"}
	if got := app.APIURLBase(); got != "https://gitlab.example.com/api/v4" {
		t.Fatalf("APIURLBase() = %q", got)
	}
	if app.IsConnected() {
		t.Fatal("a source without tokens is connected")
	}
}

func TestGithubRunnerStatusLabels(t *testing.T) {
	cases := map[models.GithubRunnerStatus]string{
		models.RunnerQueued:       "Queued",
		models.RunnerProvisioning: "Provisioning",
		models.RunnerIdle:         "Waiting for job",
		models.RunnerRunning:      "Running",
		models.RunnerTimedOut:     "Timed out",
	}

	for status, want := range cases {
		if got := status.Label(); got != want {
			t.Errorf("%q.Label() = %q, want %q", status, got, want)
		}
	}

	for _, status := range models.ActiveRunnerStatuses() {
		if !status.IsActive() {
			t.Errorf("an active status %q reports inactive", status)
		}
	}
	for _, status := range []models.GithubRunnerStatus{models.RunnerCompleted, models.RunnerFailed, models.RunnerCancelled, models.RunnerTimedOut} {
		if status.IsActive() {
			t.Errorf("an inactive status %q reports active", status)
		}
	}
}
