package boarding

import (
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/serverops"
	"app/jobs"
	"app/models"
	"app/policies"
)

// States of the validation of the onboarding server, as the validate-server
// step shows them.
const (
	u02ValidationIdle     = "idle"
	u02ValidationRunning  = "running"
	u02ValidationFinished = "finished"
	u02ValidationFailed   = "failed"
)

// u02ValidationStale is how long a validation that never finished still
// blocks a new one. The job gives up after 10 minutes.
const u02ValidationStale = 15 * time.Minute

// U02Validation is the validation that the "Start validation" button queued:
// the activity the monitor follows and how it ended.
type U02Validation struct {
	ActivityID *int64 `json:"activityId"`
	Status     string `json:"status"`
	// Message is why a validation failed, as plain text.
	Message string `json:"message"`
}

// U02Provider is a cloud provider card of the server type step.
type U02Provider struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Href        string `json:"href"`
}

// u02Providers are the cards of the "Provision a server" section, in the order
// of the PHP view. Each one opens the order page of task U-13b or U-13c with
// from_onboarding set, which the order reads when it finishes.
var u02Providers = []U02Provider{
	{Type: "hetzner", Label: "Hetzner Cloud", Description: "Deploy servers directly from your Hetzner Cloud account."},
	{Type: "vultr", Label: "Vultr Cloud", Description: "Deploy servers directly from your Vultr account."},
	{Type: "digital-ocean", Label: "DigitalOcean", Description: "Deploy servers directly from your DigitalOcean account."},
	{Type: "hostinger", Label: "Hostinger", Description: "Deploy servers directly from your Hostinger account."},
}

// u02LoadProviders lists the provider cards to a user who may list cloud
// tokens, as @can('viewAny', CloudProviderToken) does.
func u02LoadProviders(r *web.Request, teamID int64) ([]U02Provider, error) {
	providers := []U02Provider{}
	allowed, err := auth.Can(r.Context(), policies.ViewAnyCloudProviderToken(teamID))
	if err != nil {
		return nil, fmt.Errorf("check whether the user may list cloud tokens of team %d: %w", teamID, err)
	}
	if !allowed {
		return providers, nil
	}
	for _, provider := range u02Providers {
		provider.Href = "/servers/new/" + provider.Type + "?from_onboarding=1"
		providers = append(providers, provider)
	}

	return providers, nil
}

type u02InstallRequest struct {
	Server int64 `json:"server"`
}

func (f *u02InstallRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Server, rule.Min(int64(0))))
}

// u02ActivityRow is the part of an activity_log row that the validation reads.
type u02ActivityRow struct {
	ID         int64                    `db:"id"`
	Properties *db.JSON[map[string]any] `db:"properties"`
}

// exitCode is the exit code the job stored, or nil while it runs.
func (a u02ActivityRow) exitCode() *int {
	if a.Properties == nil {
		return nil
	}
	switch value := a.Properties.V["exitCode"].(type) {
	case float64:
		code := int(value)

		return &code
	case string:
		if code, err := strconv.Atoi(value); err == nil {
			return &code
		}
	}

	return nil
}

// U02ServerInstall answers "Start validation": it queues the validation and
// install job of task E-15 for the onboarding server and returns to the step
// with the activity the monitor follows. installServer() of the PHP component
// authorizes the update of the server and opens the same process.
func U02ServerInstall(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02InstallRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, err := u02TeamServer(r, teamID, form.Server)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.Redirect("/onboarding")
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return u02Refusal(err)
	}

	state := u02State{Step: u02ValidateServer, Server: server.ID, ServerType: u02ServerTypeFor(r, server)}
	if !server.CanBeValidated() {
		u02FlashError(r, serverops.TransferredServerMessage)

		return u02Redirect(state)
	}

	running, err := u02RunningValidation(r, server)
	if err != nil {
		return web.Fail(err)
	}
	if running != nil {
		state.Activity = running.ID

		return u02Redirect(state)
	}

	properties := map[string]any{
		"operation":   jobs.ServerValidationOperation,
		"status":      "in_progress",
		"server_uuid": server.UUID,
		"team_id":     teamID,
	}
	activityID, err := db.Table("activity_log").InsertGetID(r.Context(), db.Values{
		"log_name":     "default",
		"description":  "[]",
		"subject_type": models.ServerMorphName,
		"subject_id":   server.ID,
		"properties":   &db.JSON[map[string]any]{V: properties},
		"created_at":   date.Now(r.Context()),
		"updated_at":   date.Now(r.Context()),
	})
	if err != nil {
		return web.Fail(fmt.Errorf("record the validation of server %d: %w", server.ID, err))
	}
	if _, err := queue.Dispatch(r, jobs.ValidateAndInstallServer{Server: *server, ActivityID: activityID}); err != nil {
		return web.Fail(fmt.Errorf("queue the validation of server %d: %w", server.ID, err))
	}
	state.Activity = activityID

	return u02Redirect(state)
}

// u02RunningValidation is the latest validation of the server that has no exit
// code yet and was written recently, or nil. It keeps a second click from
// starting a second install on the same server.
func u02RunningValidation(r *web.Request, server *models.Server) (*u02ActivityRow, error) {
	row, err := db.Table("activity_log").
		Select("id", "properties").
		WhereRaw(`"properties"->>'operation' = ?`, jobs.ServerValidationOperation).
		WhereRaw(`"properties"->>'server_uuid' = ?`, server.UUID).
		WhereRaw(`"properties"->'exitCode' is null`).
		Where("updated_at", ">", date.Now(r.Context()).Add(-u02ValidationStale)).
		OrderByDesc("id").
		First[u02ActivityRow](r.Context())
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the running validation of server %d: %w", server.ID, err)
	}

	return &row, nil
}

// u02LoadValidation reads the validation that the URL names, when it belongs
// to the server of the step. A failed one carries the message the job stored.
func u02LoadValidation(r *web.Request, teamID, serverID, activityID int64) (U02Validation, error) {
	validation := U02Validation{Status: u02ValidationIdle}
	if activityID == 0 {
		return validation, nil
	}
	server, err := u02TeamServer(r, teamID, serverID)
	if err != nil {
		return validation, err
	}
	if server == nil {
		return validation, nil
	}

	row, err := db.Table("activity_log").
		Select("id", "properties").
		WhereEq("id", activityID).
		WhereRaw(`"properties"->>'operation' = ?`, jobs.ServerValidationOperation).
		WhereRaw(`"properties"->>'server_uuid' = ?`, server.UUID).
		First[u02ActivityRow](r.Context())
	if db.IsNotFound(err) {
		return validation, nil
	}
	if err != nil {
		return validation, fmt.Errorf("load validation %d of server %d: %w", activityID, serverID, err)
	}

	validation.ActivityID = &row.ID
	code := row.exitCode()
	switch {
	case code == nil:
		validation.Status = u02ValidationRunning
	case *code == 0:
		validation.Status = u02ValidationFinished
	default:
		validation.Status = u02ValidationFailed
		if server.ValidationLogs != nil {
			validation.Message = serverops.PlainMessage(*server.ValidationLogs)
		}
	}

	return validation, nil
}

// U02ServerContinue moves on after the validation passed, as the
// refreshBoardingIndex event of the PHP component does: it selects the Traefik
// proxy and opens the project step. A server that the job did not mark as
// reachable and usable stays on the validation step.
func U02ServerContinue(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02InstallRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, err := u02TeamServer(r, teamID, form.Server)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.Redirect("/onboarding")
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return u02Refusal(err)
	}

	state := u02State{Step: u02ValidateServer, Server: server.ID, ServerType: u02ServerTypeFor(r, server)}
	// The job leaves the log of an earlier failure in place after a later run passes, so the flags decide.
	validated := !server.IsValidating && server.Settings != nil && server.Settings.IsReachable && server.Settings.IsUsable
	if !validated {
		u02FlashError(r, "Docker not found or old version is installed.")

		return u02Redirect(state)
	}
	if err := u02SelectProxy(r, server); err != nil {
		return web.Fail(err)
	}

	return u02Redirect(u02State{Step: u02CreateProject, Server: server.ID, ServerType: state.ServerType})
}
