package teampages

import (
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U18GeneralRequest is the settings form of the team.
type U18GeneralRequest struct {
	Name                         string  `json:"name"`
	Description                  *string `json:"description"`
	IsMcpServerEnabled           bool    `json:"isMcpServerEnabled"`
	IsBuildServerFallbackEnabled bool    `json:"isBuildServerFallbackEnabled"`
	IsTwoFactorRequired          bool    `json:"isTwoFactorRequired"`
}

// U18General answers GET /team.
func U18General(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}

	canUpdate, err := auth.Can(r, policies.UpdateTeam(page.team))
	if err != nil {
		return web.Fail(fmt.Errorf("read the update ability of team %d: %w", page.team.ID, err))
	}

	description := ""
	if page.team.Description != nil {
		description = *page.team.Description
	}

	return page.render(r, "Team/General", inertia.Props{
		"team": map[string]any{
			"id":                           page.team.ID,
			"name":                         page.team.Name,
			"description":                  description,
			"isMcpServerEnabled":           page.team.IsMcpServerEnabled,
			"isBuildServerFallbackEnabled": page.team.IsBuildServerFallbackEnabled,
			"isTwoFactorRequired":          page.team.IsTwoFactorRequired,
		},
		"canUpdate":    canUpdate,
		"hasTwoFactor": page.user.TwoFactorConfirmedAt != nil,
	})
}

// U18UpdateGeneral answers PATCH /team.
func U18UpdateGeneral(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}

	form, err := r.Validate[U18GeneralRequest]()
	if err != nil {
		return web.Fail(err)
	}
	form.Name = strings.TrimSpace(form.Name)

	var invalid validation.Errors
	u18ValidateName(&invalid, "name", form.Name)
	u18ValidateDescription(&invalid, "description", form.Description)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if failure := page.authorize(r, policies.UpdateTeam(page.team)); failure != nil {
		return failure
	}

	if form.IsTwoFactorRequired && !page.team.IsTwoFactorRequired && page.user.TwoFactorConfirmedAt == nil {
		u18Toast(r, u18ToastError, "Enable two-factor authentication on your profile before you require it for the team.")

		return web.Back()
	}

	var description any
	if form.Description != nil && *form.Description != "" {
		description = *form.Description
	}
	changed := []string{}
	for field, differs := range map[string]bool{
		"name":                             form.Name != page.team.Name,
		"description":                      u18Text(form.Description) != u18Text(page.team.Description),
		"is_mcp_server_enabled":            form.IsMcpServerEnabled != page.team.IsMcpServerEnabled,
		"is_build_server_fallback_enabled": form.IsBuildServerFallbackEnabled != page.team.IsBuildServerFallbackEnabled,
		"is_two_factor_required":           form.IsTwoFactorRequired != page.team.IsTwoFactorRequired,
	} {
		if differs {
			changed = append(changed, field)
		}
	}

	sort.Strings(changed)

	if err := models.F14Update(r, page.team, db.Values{
		"name":                             form.Name,
		"description":                      description,
		"is_mcp_server_enabled":            form.IsMcpServerEnabled,
		"is_build_server_fallback_enabled": form.IsBuildServerFallbackEnabled,
		"is_two_factor_required":           form.IsTwoFactorRequired,
	}); err != nil {
		return web.Fail(fmt.Errorf("update team %d: %w", page.team.ID, err))
	}
	if err := teamscope.U006Remember(r, page.user, page.team); err != nil {
		return web.Fail(err)
	}

	if len(changed) > 0 {
		audit.LogRequest(r, "ui.team.updated", map[string]any{
			"team_id":        page.team.ID,
			"team_name":      page.team.Name,
			"changed_fields": changed,
		}, "")
	}
	u18Toast(r, u18ToastSuccess, "Team updated.")

	return web.Back()
}

func u18Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
