// Package applications serves the create and read endpoints of the Coolify
// applications REST API. Task A-07 ports ApplicationsController::applications,
// application_by_uuid, and the six create_* actions of the PHP controller.
package applications

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

// Index answers GET /api/v1/applications with the applications of the token
// team, optionally only those that carry a tag.
func Index(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	query := models.ApplicationsOwnedByTeam(teamID)
	if tag := strings.TrimSpace(r.URL.Query().Get("tag")); tag != "" {
		ids, err := a07ApplicationIDsWithTag(r.Context(), tag)
		if err != nil {
			return web.Fail(err)
		}
		if len(ids) == 0 {
			return web.JSON([]map[string]any{})
		}
		query = query.WhereIn("id", ids)
	}

	applications, err := query.Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of team %d: %w", teamID, err))
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	payload := make([]map[string]any, 0, len(applications))
	for index := range applications {
		item, err := a07ApplicationPayload(r.Context(), &applications[index], flags, false)
		if err != nil {
			return web.Fail(err)
		}
		payload = append(payload, item)
	}

	return web.JSON(payload)
}

// Show answers GET /api/v1/applications/{uuid} with one application of the
// token team.
func Show(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return web.JSON(map[string]any{"message": "UUID is required."}).WithStatus(400)
	}

	application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Application not found."}).WithStatus(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find application %s: %w", uuid, err))
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	payload, err := a07ApplicationPayload(r.Context(), &application, flags, true)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// a07ApplicationIDsWithTag returns the applications that a tag labels, the
// whereHas('tags') filter of the list endpoint.
func a07ApplicationIDsWithTag(ctx context.Context, name string) ([]int64, error) {
	tagIDs, err := db.Table("tags").WhereEq("name", name).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("find the tags named %s: %w", name, err)
	}
	if len(tagIDs) == 0 {
		return nil, nil
	}

	ids, err := db.Table("taggables").
		WhereEq("taggable_type", a07ApplicationMorph).
		WhereIn("tag_id", tagIDs).
		Pluck[int64](ctx, "taggable_id")
	if err != nil {
		return nil, fmt.Errorf("find the applications tagged %s: %w", name, err)
	}

	return ids, nil
}

// a07TeamID returns the team of the request token, or the invalid token
// response of getTeamIdFromToken().
func a07TeamID(r *web.Request) (int64, *web.Response) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, a07InvalidToken()
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, a07InvalidToken()
	}

	return teamID, nil
}

func a07InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(400)
}

// a07CanWriteTeam reports whether the token owner works on the whole team, the
// check that the PHP policies make for placing and creating resources. The
// access-grant policies of M-17 narrow this further.
func a07CanWriteTeam(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return false, fmt.Errorf("load the role of user %d in team %d: %w", user.ID, teamID, err)
	}

	return role.IsAdmin(), nil
}
