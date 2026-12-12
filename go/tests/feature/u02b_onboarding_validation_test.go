package feature_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/internal/serverops"
	"app/jobs"
	"app/models"
)

// These tests are the U-02b gate for the Go side: "Start validation" queues
// the E-15 job for the onboarding server and its team, the page hands the
// activity to the monitor, and the end of the job decides where the wizard goes
// next. The server answers from a script, never over SSH.

const (
	u02bServerID      = 10
	u02bOtherServerID = 11
)

// u02bScript is a server that answers the commands of the validation.
type u02bScript struct {
	// unreachable makes every call fail, as a host that refuses the key does.
	unreachable bool
	// docker is what `docker version --format json` prints.
	docker string
	calls  []string
}

func (s *u02bScript) Execute(_ context.Context, commands []string, _ serverops.ExecOptions) (string, error) {
	command := strings.Join(commands, "\n")
	s.calls = append(s.calls, command)
	if s.unreachable {
		return "", errors.New("ssh: connect to host 192.0.2.10 port 22: Permission denied (publickey)")
	}
	switch {
	case command == "cat /etc/os-release":
		return "ID=ubuntu\nID_LIKE=debian\n", nil
	case strings.HasPrefix(command, "command -v "):
		return "/usr/bin/" + strings.TrimPrefix(command, "command -v "), nil
	case command == "docker version --format json":
		return s.docker, nil
	case command == "docker compose version --short":
		return "2.30.3", nil
	}

	return "", nil
}

// u02bSeed adds a remote server to the root team and one to another team, with
// an owner who works in that other team.
func u02bSeed(t *testing.T, client *laraveltest.Client) {
	t.Helper()

	ctx := client.Context()
	now := time.Now().UTC()
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 1, "name": "Other Team", "personal_team": true, "show_boarding": true, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the other team: %v", err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 3, "name": "Other Owner", "email": "other@example.com", "password": "unused", "current_team_id": 1,
		"email_verified_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the other owner: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 1, "user_id": 3, "role": "owner", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the membership: %v", err)
	}
	for _, server := range []db.Values{
		{"id": u02bServerID, "uuid": "u02b-server-0010", "name": "e2e-onboarding-box", "ip": "192.0.2.10", "team_id": 0},
		{"id": u02bOtherServerID, "uuid": "u02b-server-0011", "name": "other-team-box", "ip": "192.0.2.11", "team_id": 1},
	} {
		server["port"] = 22
		server["user"] = "root"
		server["private_key_id"] = 1
		if err := db.Table("servers").Insert(ctx, server); err != nil {
			t.Fatalf("seed server %v: %v", server["id"], err)
		}
		if err := db.Table("server_settings").Insert(ctx, db.Values{
			"server_id": server["id"], "is_reachable": false, "is_usable": false,
		}); err != nil {
			t.Fatalf("seed the settings of server %v: %v", server["id"], err)
		}
	}
	u02ResetSequences(t, ctx)
}

func u02bServer(t *testing.T, client *laraveltest.Client, id int64) models.Server {
	t.Helper()

	server, err := model.Find[models.Server](client.Context(), id)
	if err != nil {
		t.Fatalf("load server %d: %v", id, err)
	}

	return server
}

// u02bLatestActivity is the newest validation activity row.
func u02bLatestActivity(t *testing.T, client *laraveltest.Client) (int64, map[string]any) {
	t.Helper()

	row, err := db.Table("activity_log").OrderByDesc("id").First[struct {
		ID         int64                    `db:"id"`
		Properties *db.JSON[map[string]any] `db:"properties"`
	}](client.Context())
	if err != nil {
		t.Fatalf("load the activity: %v", err)
	}

	return row.ID, row.Properties.V
}

func u02bRunJob(t *testing.T, client *laraveltest.Client, activityID int64, script *u02bScript) {
	t.Helper()

	server := u02bServer(t, client, u02bServerID)
	job := jobs.ValidateAndInstallServer{Server: server, ActivityID: activityID, Exec: script}
	if err := job.Handle(client.Context()); err != nil {
		t.Fatalf("run the validation job: %v", err)
	}
}

func u02bValidateURL(serverID int64, activityID int64) string {
	address := "/onboarding?step=validate-server&selectedServerType=remote&selectedExistingServer=" + u02Int(serverID)
	if activityID != 0 {
		address += "&activity=" + u02Int(activityID)
	}

	return address
}

func TestStartValidationQueuesTheInstallForTheOnboardingServer(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queue := queuetest.New(client)

	client.ActingAs(user).
		Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}}).
		AssertRedirectContains("step=validate-server").
		AssertRedirectContains("selectedExistingServer=10")

	activityID, properties := u02bLatestActivity(t, client)
	queue.AssertPushedTimes[jobs.ValidateAndInstallServer](1)
	queue.AssertPushed(func(job queuetest.Job[jobs.ValidateAndInstallServer]) bool {
		return job.Job.Server.ID == u02bServerID && job.Job.Server.TeamID == models.RootTeamID && job.Job.ActivityID == activityID
	})
	if properties["server_uuid"] != "u02b-server-0010" || properties["operation"] != jobs.ServerValidationOperation {
		t.Fatalf("activity properties = %v, want the validation of the onboarding server", properties)
	}
	client.AssertDatabaseHas("activity_log", db.Values{"id": activityID, "subject_id": u02bServerID})

	client.ActingAs(user).
		Get(u02bValidateURL(u02bServerID, activityID)).
		AssertOK().
		AssertInertia("Onboarding").
		AssertProp("step", "validate-server").
		AssertProp("validation.status", "running")
}

func TestStartValidationRefusesAServerOfAnotherTeam(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queue := queuetest.New(client)

	client.ActingAs(user).
		Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bOtherServerID)}}).
		AssertRedirect("/onboarding")

	other, err := model.Find[models.User](client.Context(), 3)
	if err != nil {
		t.Fatalf("load the other owner: %v", err)
	}
	client.ActingAs(&other).
		Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}}).
		AssertRedirect("/onboarding")

	queue.AssertNothingPushed()
	client.AssertDatabaseCount("activity_log", 0)
}

func TestAMemberCannotStartAValidation(t *testing.T) {
	client, _ := u02Client(t)
	u02bSeed(t, client)
	queue := queuetest.New(client)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).
		Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}}).
		AssertRedirect("/")

	queue.AssertNothingPushed()
}

func TestASecondClickJoinsTheValidationThatIsRunning(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queue := queuetest.New(client)

	form := url.Values{"server": {u02Int(u02bServerID)}}
	client.ActingAs(user).Post("/onboarding/server/install", form)
	first, _ := u02bLatestActivity(t, client)
	client.ActingAs(user).
		Post("/onboarding/server/install", form).
		AssertRedirectContains("activity=" + u02Int(first))

	queue.AssertPushedTimes[jobs.ValidateAndInstallServer](1)
	client.AssertDatabaseCount("activity_log", 1)
}

func TestTheMonitorIsOnlyHandedTheValidationOfThisServer(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queuetest.New(client)

	client.ActingAs(user).Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}})
	activityID, _ := u02bLatestActivity(t, client)

	client.ActingAs(user).
		Get(u02bValidateURL(u02bServerID, activityID)).
		AssertProp("validation.activityId", float64(activityID))
	client.ActingAs(user).
		Get(u02bValidateURL(0, activityID)).
		AssertProp("validation.status", "idle")
	client.ActingAs(user).
		Get(u02bValidateURL(u02bServerID, 0)).
		AssertProp("validation.status", "idle").
		AssertProp("validation.activityId", nil)
}

func TestAValidatedServerContinuesToTheProjectStep(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queuetest.New(client)

	// An earlier failed run left its log on the server.
	if _, err := db.Table("servers").WhereEq("id", u02bServerID).Update(client.Context(), db.Values{"validation_logs": "Server is not reachable."}); err != nil {
		t.Fatalf("seed the log of the failed run: %v", err)
	}
	client.ActingAs(user).Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}})
	activityID, _ := u02bLatestActivity(t, client)
	script := &u02bScript{docker: `{"Server":{"Version":"27.3.1"}}`}
	u02bRunJob(t, client, activityID, script)

	page := client.ActingAs(user).Get(u02bValidateURL(u02bServerID, activityID))
	page.AssertProp("validation.status", "finished")
	page.AssertProp("validation.message", "")

	client.ActingAs(user).
		Post("/onboarding/server/continue", url.Values{"server": {u02Int(u02bServerID)}}).
		AssertRedirectContains("step=create-project").
		AssertRedirectContains("selectedExistingServer=10")

	server := u02bServer(t, client, u02bServerID)
	if server.ProxyType() != models.ProxyTraefik {
		t.Fatalf("proxy = %q, want Traefik after the validation", server.ProxyType())
	}
	_, properties := u02bLatestActivity(t, client)
	if properties["exitCode"] != float64(0) {
		t.Fatalf("exitCode = %v, want 0", properties["exitCode"])
	}
	client.AssertDatabaseHas("server_settings", db.Values{"server_id": u02bServerID, "is_reachable": true, "is_usable": true})
}

func TestTheMonitorShowsTheCommandsThatTheJobRan(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queuetest.New(client)

	client.ActingAs(user).Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}})
	activityID, _ := u02bLatestActivity(t, client)
	u02bRunJob(t, client, activityID, &u02bScript{docker: `{"Server":{"Version":"27.3.1"}}`})

	payload := client.ActingAs(user).Get("/activity/" + u02Int(activityID)).AssertOK().
		JSON[struct {
		Status   string `json:"status"`
		Output   string `json:"output"`
		ExitCode *int   `json:"exitCode"`
	}]()
	if payload.Status != "finished" || payload.ExitCode == nil || *payload.ExitCode != 0 {
		t.Fatalf("activity = %+v, want a finished process", payload)
	}
	for _, want := range []string{"$ ls /", "$ cat /etc/os-release", "ID=ubuntu", "Server validated."} {
		if !strings.Contains(payload.Output, want) {
			t.Errorf("the output does not contain %q:\n%s", want, payload.Output)
		}
	}
}

func TestAFailedValidationStaysOnTheStepWithItsMessage(t *testing.T) {
	client, user := u02Client(t)
	u02bSeed(t, client)
	queuetest.New(client)

	client.ActingAs(user).Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}})
	activityID, _ := u02bLatestActivity(t, client)
	u02bRunJob(t, client, activityID, &u02bScript{unreachable: true})

	page := client.ActingAs(user).Get(u02bValidateURL(u02bServerID, activityID))
	page.AssertProp("step", "validate-server")
	page.AssertProp("validation.status", "failed")
	message := page.Prop[string]("validation.message")
	if !strings.Contains(message, "Server is not reachable") || !strings.Contains(message, "Permission denied (publickey)") || strings.Contains(message, "<") {
		t.Fatalf("message = %q, want the plain reachability error", message)
	}

	response := client.ActingAs(user).
		Post("/onboarding/server/continue", url.Values{"server": {u02Int(u02bServerID)}})
	response.AssertRedirectContains("step=validate-server")
	if toast := response.Flash[map[string]any]("toast"); toast["type"] != "error" {
		t.Fatalf("toast = %v, want an error", toast)
	}
	if server := u02bServer(t, client, u02bServerID); server.ProxyType() == models.ProxyTraefik {
		t.Fatal("a server that failed validation got the proxy of the project step")
	}

	again := client.ActingAs(user).Post("/onboarding/server/install", url.Values{"server": {u02Int(u02bServerID)}})
	again.AssertRedirectContains("step=validate-server")
	if second, _ := u02bLatestActivity(t, client); second == activityID {
		t.Fatal("Try again reused the activity that failed")
	}
}

func TestTheServerTypeStepLinksTheCloudProviders(t *testing.T) {
	client, user := u02Client(t)

	page := client.ActingAs(user).Get("/onboarding?step=select-server-type")
	page.AssertOK().AssertInertia("Onboarding")
	for index, want := range []struct{ kind, label string }{
		{"hetzner", "Hetzner Cloud"},
		{"vultr", "Vultr Cloud"},
		{"digital-ocean", "DigitalOcean"},
		{"hostinger", "Hostinger"},
	} {
		prefix := "cloudProviders." + u02Int(int64(index))
		page.AssertProp(prefix+".type", want.kind)
		page.AssertProp(prefix+".label", want.label)
		page.AssertProp(prefix+".href", "/servers/new/"+want.kind+"?from_onboarding=1")
	}

	client.ActingAs(user).Get("/onboarding?step=welcome").AssertProp("cloudProviders", []any{})
}
