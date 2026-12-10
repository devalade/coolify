// Package teams serves the team endpoints of the REST API.
package teams

import (
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/api/shared"
	"app/models"
)

// Index answers GET /api/v1/teams with the team of the token.
func Index(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	teams, err := model.Query[models.Team]().WhereEq("id", teamID).Get(r)
	if err != nil {
		return web.Fail(err)
	}

	payload := make([]map[string]any, 0, len(teams))
	for index := range teams {
		payload = append(payload, a01TeamPayload(&teams[index]))
	}

	return web.JSON(payload)
}

// Show answers GET /api/v1/teams/{id}.
func Show(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	requested, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || requested != teamID {
		return shared.A01Message(404, "Team not found.")
	}

	team, failure := a01Team(r, teamID)
	if failure != nil {
		return failure
	}

	return web.JSON(a01TeamPayload(team))
}

// Members answers GET /api/v1/teams/{id}/members.
func Members(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	requested, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || requested != teamID {
		return shared.A01Message(404, "Team not found.")
	}
	if _, failure := a01Team(r, teamID); failure != nil {
		return failure
	}

	return a01MembersResponse(r, teamID)
}

// Current answers GET /api/v1/team and its deprecated alias GET
// /api/v1/teams/current.
func Current(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	team, failure := a01Team(r, teamID)
	if failure != nil {
		return failure
	}

	return web.JSON(a01TeamPayload(team))
}

// UpdateCurrent answers PATCH /api/v1/team.
func UpdateCurrent(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	team, failure := a01Team(r, teamID)
	if failure != nil {
		return failure
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return shared.A01Unauthorized()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return shared.A01Unauthorized()
	}

	body := map[string]any{}
	if err := r.JSONInto(&body); err != nil {
		// An empty body carries no field; the validation below reports the
		// fields a team update requires.
		body = map[string]any{}
	}

	errors := a01TeamUpdateErrors(body)
	if len(errors) > 0 {
		return shared.A01ValidationFailed(errors)
	}

	values := db.Values{}
	for _, field := range a01TeamUpdateFields {
		if value, present := body[field]; present {
			values[field] = value
		}
	}
	if err := models.F14Update(r, team, values); err != nil {
		return web.Fail(err)
	}

	return web.JSON(a01TeamPayload(team))
}

// CurrentMembers answers GET /api/v1/team/members and its deprecated alias
// GET /api/v1/teams/current/members.
func CurrentMembers(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}
	if _, failure := a01Team(r, teamID); failure != nil {
		return failure
	}

	return a01MembersResponse(r, teamID)
}

var a01TeamUpdateFields = []string{
	"is_build_server_fallback_enabled",
	"scan_images_on_new_servers",
}

// a01Team loads the team of the token, or answers 404 when it is gone.
func a01Team(r *web.Request, teamID int64) (*models.Team, *web.Response) {
	team, err := model.Find[models.Team](r, teamID)
	if db.IsNotFound(err) {
		return nil, shared.A01Message(404, "Team not found.")
	}
	if err != nil {
		return nil, web.Fail(err)
	}

	return &team, nil
}

// a01MembersResponse lists a team's members in join-row order, without the
// pivot columns and the email change code the PHP controller hides.
func a01MembersResponse(r *web.Request, teamID int64) *web.Response {
	ids, err := db.Table("team_user").
		Where("team_id", "=", teamID).
		OrderBy("id").
		Pluck[int64](r, "user_id")
	if err != nil {
		return web.Fail(err)
	}

	members := make([]map[string]any, 0, len(ids))
	if len(ids) > 0 {
		users, err := db.Table("users").WhereIn("id", ids).OrderBy("id").Get[models.User](r)
		if err != nil {
			return web.Fail(err)
		}
		for index := range users {
			members = append(members, a01MemberPayload(&users[index]))
		}
	}

	return web.JSON(members)
}

// a01TeamUpdateErrors applies the rules of TeamController::update_current_team:
// at least one of the two switches, each one a boolean, and no other field.
func a01TeamUpdateErrors(body map[string]any) map[string][]string {
	errors := map[string][]string{}
	for _, field := range a01TeamUpdateFields {
		other := a01TeamUpdateFields[0]
		if field == a01TeamUpdateFields[0] {
			other = a01TeamUpdateFields[1]
		}

		value, present := body[field]
		if !present {
			if _, otherPresent := body[other]; !otherPresent {
				errors[field] = append(errors[field],
					"The "+shared.A01FieldWords(field)+" field is required when "+
						shared.A01FieldWords(other)+" is not present.")
			}

			continue
		}
		if _, ok := value.(bool); !ok {
			errors[field] = append(errors[field],
				"The "+shared.A01FieldWords(field)+" field must be true or false.")
		}
	}

	allowed := map[string]bool{}
	for _, field := range a01TeamUpdateFields {
		allowed[field] = true
	}
	for field := range body {
		if !allowed[field] {
			errors[field] = append(errors[field], "This field is not allowed.")
		}
	}

	return errors
}

// a01TeamPayload is the team as the API sends it: every attribute except the
// custom server limit and the pivot columns the PHP controller hides.
func a01TeamPayload(team *models.Team) map[string]any {
	return map[string]any{
		"id":                               team.ID,
		"name":                             team.Name,
		"description":                      team.Description,
		"personal_team":                    team.PersonalTeam,
		"created_at":                       a01Timestamp(team.CreatedAt),
		"updated_at":                       a01Timestamp(team.UpdatedAt),
		"show_boarding":                    team.ShowBoarding,
		"is_mcp_server_enabled":            team.IsMcpServerEnabled,
		"is_build_server_fallback_enabled": team.IsBuildServerFallbackEnabled,
		"avatar_path":                      team.AvatarPath,
		"avatar_storage_type":              team.AvatarStorageType,
		"avatar_s3_storage_id":             team.AvatarS3StorageID,
		"is_two_factor_required":           team.IsTwoFactorRequired,
		"scan_images_on_new_servers":       team.ScanImagesOnNewServers,
	}
}

// a01MemberPayload is a team member without the pivot columns, the email
// change code, and the secrets the PHP User model hides.
func a01MemberPayload(user *models.User) map[string]any {
	return map[string]any{
		"id":                      user.ID,
		"name":                    user.Name,
		"email":                   user.Email,
		"email_verified_at":       a01Timestamp(user.EmailVerifiedAt),
		"created_at":              a01Timestamp(user.CreatedAt),
		"updated_at":              a01Timestamp(user.UpdatedAt),
		"two_factor_confirmed_at": a01Timestamp(user.TwoFactorConfirmedAt),
		"force_password_reset":    user.ForcePasswordReset,
		"marketing_emails":        user.MarketingEmails,
		"pending_email":           user.PendingEmail,
		"avatar_path":             user.AvatarPath,
		"avatar_storage_type":     user.AvatarStorageType,
		"avatar_s3_storage_id":    user.AvatarS3StorageID,
		"current_team_id":         user.CurrentTeamID,
	}
}

func a01Timestamp(value *time.Time) any {
	if value == nil {
		return nil
	}

	return *value
}
