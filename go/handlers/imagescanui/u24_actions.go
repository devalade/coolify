package imagescanui

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/imagescan"
	"app/internal/teamscope"
	"app/jobs"
	"app/models"
)

func sessionTeamID(r *web.Request) (int64, bool) {
	return teamscope.U006SessionTeamID(r)
}

func toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// SettingRequest is one change of the scan settings. Every field saves on its
// own, as the Livewire selects do.
type SettingRequest struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// U24SaveSetting answers PATCH /image-scan/settings/{scope_type}/{scope_uuid}.
func U24SaveSetting(r *web.Request) *web.Response {
	scope, failure := LoadScope(r, r.PathValue("scope_type"), scopeUUIDOf(r))
	if failure != nil {
		return failure
	}
	form, err := r.Bind[SettingRequest]()
	if err != nil {
		return web.Fail(err)
	}

	switch form.Field {
	case "gate_mode", "on_scan_error", "count_medium":
		return saveRule(r, scope, form)
	case "app_scan_enabled", "builds_by_team":
		return saveApplicationSetting(r, scope, form)
	case "scan_new_servers":
		return saveScanNewServers(r, scope, form)
	}

	return web.Abort(http.StatusNotFound)
}

func scopeUUIDOf(r *web.Request) string {
	value := r.PathValue("scope_uuid")
	if r.PathValue("scope_type") == ScopeInstance {
		return ""
	}

	return value
}

// saveRule is ScanSettings::saveRule.
func saveRule(r *web.Request, scope *Scope, form SettingRequest) *web.Response {
	if scope.IgnoreOnly() {
		return web.Abort(http.StatusNotFound)
	}
	if failure := scope.RequireEdit(r.Context()); failure != nil {
		return failure
	}

	value := strings.TrimSpace(form.Value)
	if scope.Type == ScopeInstance && value == "" {
		return web.Invalid(form.Field, "The "+strings.ReplaceAll(form.Field, "_", " ")+" field is required.")
	}
	values := db.Values{}
	switch form.Field {
	case "gate_mode":
		if value != "" && value != "off" && value != "on" && value != "strict" {
			return web.Invalid("gate_mode", "The selected gate mode is invalid.")
		}
		values["gate_mode"] = nullable(value)
	case "on_scan_error":
		if value != "" && value != "deploy" && value != "block" {
			return web.Invalid("on_scan_error", "The selected on scan error is invalid.")
		}
		values["on_scan_error"] = nullable(value)
	case "count_medium":
		if value != "" && value != "1" && value != "0" {
			return web.Invalid("count_medium", "The count medium field must be true or false.")
		}
		values["count_medium"] = nil
		if flag := optionBool(value); flag != nil {
			values["count_medium"] = *flag
		}
	}

	if form.Field == "gate_mode" && scope.Application != nil && (scope.Application.Settings == nil || !scope.Application.Settings.IsImageScanEnabled) {
		toast(r, "error", "Turn on the scan for this app first.")

		return web.Back()
	}

	if err := writePolicy(r.Context(), scope, values); err != nil {
		return web.Fail(err)
	}
	if form.Field == "count_medium" {
		if err := refreshStatuses(r.Context(), scope); err != nil {
			return web.Fail(err)
		}
	}
	auditSettings(r, scope, form.Field)
	toast(r, "success", "Saved.")

	return web.Back()
}

func nullable(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// writePolicy is firstOrNew + save of the rule row of a level.
func writePolicy(ctx context.Context, scope *Scope, values db.Values) error {
	row, err := policyRowOf(ctx, scope)
	if err != nil {
		return err
	}
	if row != nil {
		return models.F14Update(ctx, row, values)
	}

	created := models.ImageScanPolicy{}
	if scope.Type != ScopeInstance {
		morph, key := scope.MorphType(), scope.ScopeKey()
		created.ScopeType, created.ScopeID = &morph, &key
	}
	if value, ok := values["gate_mode"].(string); ok {
		mode := models.ImageScanGateMode(value)
		created.GateMode = &mode
	}
	if value, ok := values["on_scan_error"].(string); ok {
		onError := models.ImageScanOnError(value)
		created.OnScanError = &onError
	}
	if value, ok := values["count_medium"].(bool); ok {
		created.CountMedium = &value
	}
	if err := model.Create(ctx, &created); err != nil {
		return fmt.Errorf("create the image scan rules of %s: %w", scope.Type, err)
	}

	return nil
}

// refreshStatuses writes the stored statuses again after "Count medium
// problems" changed: of the app now, of the team of a team or server in a job,
// and of every team with scans for the instance.
func refreshStatuses(ctx context.Context, scope *Scope) error {
	if scope.Application != nil {
		owner, err := scope.OwnerOf(ctx)
		if err != nil {
			return err
		}
		scans, err := imagescan.E21cCurrentFor(ctx, owner)
		if err != nil {
			return err
		}

		return imagescan.E21cRefreshSummaries(ctx, scans)
	}

	teamIDs := []int64{scope.TeamID}
	if scope.Type == ScopeInstance {
		var err error
		teamIDs, err = db.Table("servers").
			WhereRaw("id in (select server_id from image_scans)").
			Distinct().
			Pluck[int64](ctx, "team_id")
		if err != nil {
			return fmt.Errorf("list the teams with image scans: %w", err)
		}
	}
	for _, teamID := range teamIDs {
		if _, err := queue.Dispatch(ctx, jobs.RefreshImageScanSummaries{TeamID: teamID}); err != nil {
			return fmt.Errorf("queue the status refresh of team %d: %w", teamID, err)
		}
	}

	return nil
}

func saveApplicationSetting(r *web.Request, scope *Scope, form SettingRequest) *web.Response {
	if scope.Application == nil {
		return web.Abort(http.StatusNotFound)
	}
	if failure := scope.RequireEdit(r.Context()); failure != nil {
		return failure
	}
	settings := scope.Application.Settings
	if settings == nil {
		return web.Abort(http.StatusNotFound)
	}
	value := strings.TrimSpace(form.Value)
	values := db.Values{}
	switch form.Field {
	case "app_scan_enabled":
		if value != "1" && value != "0" {
			return web.Invalid("app_scan_enabled", "The app scan enabled field is required.")
		}
		values["is_image_scan_enabled"] = value == "1"
	case "builds_by_team":
		if value != "" && value != "1" && value != "0" {
			return web.Invalid("builds_by_team", "The selected builds by team is invalid.")
		}
		values["image_builds_by_team"] = nil
		if flag := optionBool(value); flag != nil {
			values["image_builds_by_team"] = *flag
		}
	}
	if err := models.F14Update(r.Context(), settings, values); err != nil {
		return web.Fail(err)
	}
	auditSettings(r, scope, strings.NewReplacer("app_scan_enabled", "is_image_scan_enabled", "builds_by_team", "image_builds_by_team").Replace(form.Field))
	toast(r, "success", "Saved.")

	return web.Back()
}

func saveScanNewServers(r *web.Request, scope *Scope, form SettingRequest) *web.Response {
	if scope.Team == nil {
		return web.Abort(http.StatusNotFound)
	}
	if failure := scope.RequireEdit(r.Context()); failure != nil {
		return failure
	}
	value := strings.TrimSpace(form.Value)
	if value != "1" && value != "0" {
		return web.Invalid("scan_new_servers", "The scan new servers field is required.")
	}
	if err := models.F14Update(r.Context(), scope.Team, db.Values{"scan_images_on_new_servers": value == "1"}); err != nil {
		return web.Fail(err)
	}
	auditSettings(r, scope, "scan_images_on_new_servers")
	toast(r, "success", "Saved.")

	return web.Back()
}

func auditSettings(r *web.Request, scope *Scope, field string) {
	var teamID any
	if scope.Type != ScopeInstance {
		teamID = scope.TeamID
	}
	audit.LogRequest(r, "ui.image_scan.settings_updated", map[string]any{
		"team_id":        teamID,
		"scope":          scope.Type,
		"scope_uuid":     nullable(scope.UUID),
		"changed_fields": []string{field},
	}, "")
}

// U24RemoveIgnore answers DELETE
// /image-scan/settings/{scope_type}/{scope_uuid}/ignores/{ignore_uuid}. On a
// resource page it removes only the ignores of that resource (for a service: of
// its applications and databases); team-wide ignores are removed on the team
// settings.
func U24RemoveIgnore(r *web.Request) *web.Response {
	scope, failure := LoadScope(r, r.PathValue("scope_type"), scopeUUIDOf(r))
	if failure != nil {
		return failure
	}
	if scope.Type != ScopeTeam && !scope.IsResource() {
		return web.Abort(http.StatusNotFound)
	}
	ctx := r.Context()

	var owners []imagescan.E21dOwner
	if scope.IsResource() {
		var err error
		if owners, err = resourceOwners(ctx, scope); err != nil {
			return web.Fail(err)
		}
	}
	rows, err := ignoreRows(ctx, scope, owners)
	if err != nil {
		return web.Fail(err)
	}
	var found *models.ImageScanIgnore
	for index := range rows {
		if rows[index].UUID != r.PathValue("ignore_uuid") {
			continue
		}
		// A resource page does not remove team-wide ignores.
		if scope.IsResource() && rows[index].ResourceID == nil {
			continue
		}
		found = &rows[index]
	}
	if found == nil {
		return web.Abort(http.StatusNotFound)
	}
	if failure := scope.RequireEdit(ctx); failure != nil {
		return failure
	}

	if err := model.Delete(ctx, found); err != nil {
		return web.Fail(fmt.Errorf("remove the ignore %s: %w", found.UUID, err))
	}
	if found.ResourceID == nil {
		if _, err := queue.Dispatch(ctx, jobs.RefreshImageScanSummaries{TeamID: found.TeamID}); err != nil {
			return web.Fail(err)
		}
	} else if scope.IsResource() {
		if err := refreshResourceSummaries(ctx, scope); err != nil {
			return web.Fail(err)
		}
	}
	audit.LogRequest(r, "ui.image_scan.ignore_removed", map[string]any{
		"team_id":          found.TeamID,
		"scope":            scope.Type,
		"scope_uuid":       nullable(scope.UUID),
		"vulnerability_id": found.VulnerabilityID,
		"package":          found.Package,
	}, "")
	toast(r, "success", "Removed.")

	return web.Back()
}

// RefreshResourceSummaries is ResourceScans::refreshSummaries(current scans) of
// a resource, for a page that changed its ignores.
func RefreshResourceSummaries(ctx context.Context, resource any) error {
	owners, err := imagescan.E21cOwnersOf(ctx, resource)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		scans, err := imagescan.E21cCurrentFor(ctx, owner)
		if err != nil {
			return err
		}
		if err := imagescan.E21cRefreshSummaries(ctx, scans); err != nil {
			return err
		}
	}

	return nil
}

func refreshResourceSummaries(ctx context.Context, scope *Scope) error {
	return RefreshResourceSummaries(ctx, scope.Model())
}
