// Package tags serves the tags of the REST API: the labels a team puts on its
// applications and services, as App\Http\Controllers\Api\TagsController does.
package tags

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/middleware"
	"app/models"
)

var a13Tags = regexp.MustCompile(`<[^>]*>`)

// Index answers GET /api/v1/tags with the tags of the token team, by name.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	tags, err := models.TagsOfTeam(teamID).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the tags of team %d: %w", teamID, err))
	}

	rows := make([]map[string]any, 0, len(tags))
	for index := range tags {
		rows = append(rows, a13TagBody(&tags[index]))
	}

	return web.JSON(rows)
}

// Create answers POST /api/v1/tags with the new tag of the token team.
func Create(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	allowed, err := a13AllowsTeamWideWrite(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return apiresponse.A19Forbidden("")
	}

	input, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}
	name, failure := a13TagName(input, []string{"name"})
	if failure != nil {
		return failure
	}

	exists, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("name", name).
		Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("check the tags of team %d: %w", teamID, err))
	}
	if exists {
		return a13Message(http.StatusConflict, "Tag with this name already exists.")
	}

	tag := models.Tag{Name: name, TeamID: &teamID}
	if err := model.Create(r, &tag); err != nil {
		return web.Fail(fmt.Errorf("create the tag %q: %w", name, err))
	}

	audit.LogRequest(r, "api.tag.created", map[string]any{
		"team_id":  teamID,
		"tag_uuid": tag.UUID,
		"tag_name": tag.Name,
	}, "info")

	return web.JSON(a13TagBody(&tag)).WithStatus(http.StatusCreated)
}

// Update answers PATCH /api/v1/tags/{uuid} with the renamed tag.
func Update(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	input, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}
	name, failure := a13TagName(input, []string{"name"})
	if failure != nil {
		return failure
	}

	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return a13Message(http.StatusNotFound, "Tag not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load tag %q: %w", r.PathValue("uuid"), err))
	}

	allowed, err := a13AllowsTeamWideWrite(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return apiresponse.A19Forbidden("")
	}

	if name != tag.Name {
		conflict, err := model.Query[models.Tag]().
			WhereEq("team_id", teamID).
			WhereEq("name", name).
			WhereNe("id", tag.ID).
			Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("check the tag name %q: %w", name, err))
		}
		if conflict {
			return a13Message(http.StatusConflict, "Tag with this name already exists.")
		}
	}

	if err := model.Update(r, &tag, db.Values{"name": name}); err != nil {
		return web.Fail(fmt.Errorf("update tag %q: %w", tag.UUID, err))
	}

	audit.LogRequest(r, "api.tag.updated", map[string]any{
		"team_id":        teamID,
		"tag_uuid":       tag.UUID,
		"tag_name":       tag.Name,
		"changed_fields": []string{"name"},
	}, "info")

	return web.JSON(a13TagBody(&tag))
}

// Destroy answers DELETE /api/v1/tags/{uuid}. The taggable rows cascade.
func Destroy(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return a13Message(http.StatusNotFound, "Tag not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load tag %q: %w", r.PathValue("uuid"), err))
	}

	allowed, err := a13AllowsTeamWideWrite(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return apiresponse.A19Forbidden("")
	}

	uuid, name := tag.UUID, tag.Name
	if err := model.Delete(r, &tag); err != nil {
		return web.Fail(fmt.Errorf("delete tag %q: %w", uuid, err))
	}

	audit.LogRequest(r, "api.tag.deleted", map[string]any{
		"team_id":  teamID,
		"tag_uuid": uuid,
		"tag_name": name,
	}, "info")

	return web.JSON(map[string]any{"message": "Tag deleted."})
}

// a13TagBody is the array form of a tag, as serializeTag() builds it.
func a13TagBody(tag *models.Tag) map[string]any {
	return map[string]any{
		"uuid":       tag.UUID,
		"name":       tag.Name,
		"created_at": tag.CreatedAt,
		"updated_at": tag.UpdatedAt,
	}
}

// a13TagName validates the name of a tag write request and returns it cleaned,
// as validateTagWriteRequest() and normalizeTagName() do.
func a13TagName(input map[string]any, allowed []string) (string, *web.Response) {
	errors := map[string][]string{}
	value, present := input["name"]
	if !present || value == nil {
		errors["name"] = []string{"The name field is required."}
	} else {
		text, ok := value.(string)
		if !ok {
			errors["name"] = []string{"The name field must be a string."}
		} else {
			if utf8.RuneCountInString(text) < 2 {
				errors["name"] = append(errors["name"], "The name field must be at least 2 characters.")
			}
			if utf8.RuneCountInString(text) > 255 {
				errors["name"] = append(errors["name"], "The name field must not be greater than 255 characters.")
			}
		}
	}
	for key := range input {
		if !a13Contains(allowed, key) {
			errors[key] = append(errors[key], "This field is not allowed.")
		}
	}
	if len(errors) > 0 {
		return "", apiresponse.A19ValidationFailed(errors)
	}

	name := strings.ToLower(strings.TrimSpace(a13Tags.ReplaceAllString(input["name"].(string), "")))
	if utf8.RuneCountInString(name) < 2 {
		return "", apiresponse.A19ValidationFailed(map[string][]string{
			"name": {"The tag name must be at least 2 characters after sanitization."},
		})
	}

	return name, nil
}

// a13AllowsTeamWideWrite reports whether the user may change team-wide rows,
// as TagPolicy::allowsTeamWideWrite() asks AccessResolver for the write level.
func a13AllowsTeamWideWrite(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return false, fmt.Errorf("load the role of user %d in team %d: %w", user.ID, teamID, err)
	}
	if role == "" {
		return false, nil
	}
	if role.IsAdmin() {
		return true, nil
	}

	grants, err := a13TeamWriteGrants(r, user.ID, teamID)
	if err != nil {
		return false, err
	}
	if !grants {
		return false, nil
	}

	token := middleware.CurrentAPIToken(r.Context())
	if token == nil || token.Scopes == nil {
		return true, nil
	}

	return a13ScopesGrantTeamWrite(*token), nil
}

// a13TeamWriteGrants reports whether every member grant allows a write on the
// whole team. A member without stored grants keeps the read default.
func a13TeamWriteGrants(r *web.Request, userID int64, teamID int64) (bool, error) {
	membership, err := db.Table("team_user").
		WhereEq("user_id", userID).
		WhereEq("team_id", teamID).
		First[a13Membership](r)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the membership of user %d in team %d: %w", userID, teamID, err)
	}

	if membership.Access == nil {
		return false, nil
	}
	for _, grant := range membership.Access.V {
		if grant.Scope != "team" || !a13IncludesWrite(grant.Levels) {
			return false, nil
		}
	}

	return true, nil
}

// a13ScopesGrantTeamWrite reports whether every token scope allows a write on
// the whole team, with the levels of the token abilities.
func a13ScopesGrantTeamWrite(token models.PersonalAccessToken) bool {
	levels := make([]string, 0, 1)
	if token.Abilities != nil {
		levels = token.Abilities.V
	}
	for _, scope := range token.Scopes.V {
		if scope.Scope != "team" || !a13IncludesWrite(levels) {
			return false
		}
	}

	return true
}

// a13IncludesWrite reports whether one of the access levels includes write.
func a13IncludesWrite(levels []string) bool {
	for _, level := range levels {
		switch level {
		case "write", "root":
			return true
		}
	}

	return false
}

type a13Membership struct {
	Access *db.JSON[[]a13Grant] `db:"access"`
}

type a13Grant struct {
	Scope  string   `json:"scope"`
	UUID   *string  `json:"uuid"`
	Levels []string `json:"levels"`
}

func a13Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func a13Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a13InvalidToken answers invalidTokenResponse().
func a13InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}
