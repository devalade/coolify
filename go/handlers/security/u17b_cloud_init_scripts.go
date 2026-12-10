package security

import (
	"fmt"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.yaml.in/yaml/v3"

	"app/internal/audit"
	"app/models"
	"app/policies"
)

// U17BCloudInitScript is one row of the cloud-init script list and its editor.
type U17BCloudInitScript struct {
	UUID         string  `json:"uuid"`
	Name         string  `json:"name"`
	Script       string  `json:"script"`
	UpdatedAt    *string `json:"updatedAt"`
	UpdatedHuman string  `json:"updatedHuman"`
	CanView      bool    `json:"canView"`
	CanUpdate    bool    `json:"canUpdate"`
	CanDelete    bool    `json:"canDelete"`
}

// U17BCloudInitScriptRequest is the New script and editor form.
type U17BCloudInitScriptRequest struct {
	Name   string `json:"name"`
	Script string `json:"script"`
}

func (f *U17BCloudInitScriptRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Script, rule.Required),
	)
}

// U17BCloudInitScripts answers GET /security/cloud-init-scripts and the old
// show URL.
func U17BCloudInitScripts(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewAnyCloudInitScript(teamID)); failure != nil {
		return failure
	}

	openUUID := r.PathValue("uuid")
	if openUUID != "" {
		if _, failure := u17bFindCloudInitScript(r, teamID, openUUID); failure != nil {
			return failure
		}
	}

	if err := u17bRefreshScriptUUIDs(r, teamID); err != nil {
		return web.Fail(err)
	}

	scripts, err := model.Query[models.CloudInitScript]().
		WhereEq("team_id", teamID).
		OrderByDesc("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the cloud-init scripts of team %d: %w", teamID, err))
	}

	rows := make([]U17BCloudInitScript, 0, len(scripts))
	for index := range scripts {
		row, err := u17bCloudInitScriptRow(r, &scripts[index])
		if err != nil {
			return web.Fail(err)
		}
		rows = append(rows, row)
	}

	canCreate, err := auth.Can(r, policies.CreateCloudInitScript(teamID))
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Security/CloudInitScripts", inertia.Props{
		"scripts":   rows,
		"canCreate": canCreate,
		"openUuid":  openUUID,
	})
}

// U17BStoreCloudInitScript answers POST /security/cloud-init-scripts.
func U17BStoreCloudInitScript(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreateCloudInitScript(teamID)); failure != nil {
		return failure
	}

	form, failure := u17bValidateCloudInitScript(r)
	if failure != nil {
		return failure
	}

	script := models.CloudInitScript{
		TeamID: teamID,
		Name:   form.Name,
		Script: integrationSecret(form.Script),
	}
	if err := model.Create(r, &script); err != nil {
		return web.Fail(fmt.Errorf("create a cloud-init script in team %d: %w", teamID, err))
	}

	audit.LogRequest(r, "ui.cloud_init_script.created", u17bCloudInitScriptAudit(script), "")

	u17FlashToast(r, u17ToastSuccess, "Cloud-init script created successfully.")

	return web.RedirectRoute("security.cloud-init-scripts")
}

// U17BUpdateCloudInitScript answers PATCH /security/cloud-init-scripts/{uuid}.
func U17BUpdateCloudInitScript(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	script, failure := u17bFindCloudInitScript(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateCloudInitScript(script)); failure != nil {
		return failure
	}

	form, failure := u17bValidateCloudInitScript(r)
	if failure != nil {
		return failure
	}

	values := db.Values{
		"name":   form.Name,
		"script": integrationSecret(form.Script),
	}
	if err := model.Update(r, script, values); err != nil {
		return web.Fail(fmt.Errorf("update cloud-init script %d: %w", script.ID, err))
	}

	audit.LogRequest(r, "ui.cloud_init_script.updated", u17bCloudInitScriptAudit(*script), "")

	u17FlashToast(r, u17ToastSuccess, "Cloud-init script updated successfully.")

	return web.Back()
}

// U17BDestroyCloudInitScript answers DELETE /security/cloud-init-scripts/{uuid}.
func U17BDestroyCloudInitScript(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	script, failure := u17bFindCloudInitScript(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.DeleteCloudInitScript(script)); failure != nil {
		return failure
	}

	context := u17bCloudInitScriptAudit(*script)
	if err := model.Delete(r, script); err != nil {
		return web.Fail(fmt.Errorf("delete cloud-init script %d: %w", script.ID, err))
	}

	audit.LogRequest(r, "ui.cloud_init_script.deleted", context, "")

	u17FlashToast(r, u17ToastSuccess, "Cloud-init script deleted successfully.")

	return web.RedirectRoute("security.cloud-init-scripts")
}

// u17bValidateCloudInitScript binds the form and applies the ValidCloudInitYaml
// rule the PHP form adds to the script field.
func u17bValidateCloudInitScript(r *web.Request) (U17BCloudInitScriptRequest, *web.Response) {
	form, err := r.Validate[U17BCloudInitScriptRequest]()
	if err != nil {
		return form, web.Fail(err)
	}
	if message := u17bCloudInitMessage(form.Script); message != "" {
		return form, web.Invalid("script", message)
	}

	return form, nil
}

// u17bCloudInitMessage applies the ValidCloudInitYaml rule: a bash script that
// starts with "#!" is accepted as is, and every other script must parse as
// YAML. An empty script passes the rule; the required rule reports it.
func u17bCloudInitMessage(value string) string {
	script := strings.TrimSpace(value)
	if script == "" {
		return ""
	}
	if strings.HasPrefix(script, "#!") {
		return ""
	}
	document := script
	cloudConfig := strings.HasPrefix(script, "#cloud-config")
	if cloudConfig {
		document = strings.TrimPrefix(script, "#cloud-config")
	}
	if _, err := u17bParseYAML(document); err != nil {
		if cloudConfig {
			return "The script must be valid YAML format. Error: " + err.Error()
		}

		return "The script must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: " + err.Error()
	}

	return ""
}

func u17bParseYAML(document string) (any, error) {
	var value any
	if err := yaml.Unmarshal([]byte(document), &value); err != nil {
		return nil, err
	}

	return value, nil
}

// u17bFindCloudInitScript loads one script of the team, or answers like the PHP
// page: a foreign row is a 404, a row the user cannot see is a 403.
func u17bFindCloudInitScript(r *web.Request, teamID int64, uuid string) (*models.CloudInitScript, *web.Response) {
	script, err := model.Query[models.CloudInitScript]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, u17NotFound("Cloud-init script not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find cloud-init script %q: %w", uuid, err))
	}
	if failure := u17Authorize(r, policies.ViewCloudInitScript(&script)); failure != nil {
		return nil, failure
	}

	return &script, nil
}

func u17bCloudInitScriptRow(r *web.Request, script *models.CloudInitScript) (U17BCloudInitScript, error) {
	canView, err := auth.Can(r, policies.ViewCloudInitScript(script))
	if err != nil {
		return U17BCloudInitScript{}, err
	}
	canUpdate, err := auth.Can(r, policies.UpdateCloudInitScript(script))
	if err != nil {
		return U17BCloudInitScript{}, err
	}
	canDelete, err := auth.Can(r, policies.DeleteCloudInitScript(script))
	if err != nil {
		return U17BCloudInitScript{}, err
	}

	row := U17BCloudInitScript{
		UUID:      script.UUID,
		Name:      script.Name,
		CanView:   canView,
		CanUpdate: canUpdate,
		CanDelete: canDelete,
	}
	if canView {
		row.Script = script.Script.Value
	}
	if script.UpdatedAt != nil {
		formatted := script.UpdatedAt.Format("2006-01-02 15:04")
		row.UpdatedAt = &formatted
		row.UpdatedHuman = u17bScriptUpdatedForHumans(r, script.UpdatedAt)
	}

	return row, nil
}

func u17bCloudInitScriptAudit(script models.CloudInitScript) map[string]any {
	return map[string]any{
		"team_id":                script.TeamID,
		"cloud_init_script_id":   script.ID,
		"cloud_init_script_name": script.Name,
	}
}

// u17bRefreshScriptUUIDs gives a public id to the cloud-init rows the migration
// added the column to, as CloudInitScripts::loadScripts does.
func u17bRefreshScriptUUIDs(r *web.Request, teamID int64) error {
	type scriptRow struct {
		ID int64 `db:"id"`
	}
	rows, err := db.Table("cloud_init_scripts").
		WhereEq("team_id", teamID).
		WhereNull("uuid").
		Get[scriptRow](r)
	if err != nil {
		return fmt.Errorf("list the cloud-init scripts without a public id: %w", err)
	}
	for _, row := range rows {
		if _, err := db.Table("cloud_init_scripts").
			WhereEq("id", row.ID).
			Update(r, db.Values{"uuid": strings.ToLower(str.Random(24))}); err != nil {
			return fmt.Errorf("set the public id of cloud-init script %d: %w", row.ID, err)
		}
	}

	return nil
}

// u17bScriptUpdatedForHumans is the "Updated 2 hours ago" label of a row.
func u17bScriptUpdatedForHumans(r *web.Request, updated *time.Time) string {
	if updated == nil {
		return ""
	}

	return date.ForHumans(r.Context(), *updated)
}
