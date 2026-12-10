package applications

// X-04c: the tag endpoints of an application, which the MCP table calls through
// manage_tags.

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

var x04cAppTagMarkup = regexp.MustCompile(`<[^>]*>`)

// X04cTagIndex answers GET /api/v1/applications/{uuid}/tags.
func X04cTagIndex(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	tags, err := x04cAppTags(r, application)
	if err != nil {
		return web.Fail(err)
	}
	body := make([]any, 0, len(tags))
	for index := range tags {
		body = append(body, x04cAppTagArray(&tags[index]))
	}

	return web.JSON(body)
}

// X04cTagCreate answers POST /api/v1/applications/{uuid}/tags.
func X04cTagCreate(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}
	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	names, failure := x04cAppTagNames(input)
	if failure != nil {
		return failure
	}

	for _, name := range names {
		tag, err := x04cAppCreateTag(r, teamID, name)
		if err != nil {
			return web.Fail(err)
		}
		exists, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_type", models.ApplicationMorphName).
			WhereEq("taggable_id", application.ID).
			Exists(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("check tag %s of application %s: %w", tag.UUID, application.UUID, err))
		}
		if !exists {
			if err := db.Table("taggables").Insert(r.Context(), db.Values{
				"tag_id":        tag.ID,
				"taggable_type": models.ApplicationMorphName,
				"taggable_id":   application.ID,
			}); err != nil {
				return web.Fail(fmt.Errorf("attach tag %s to application %s: %w", tag.UUID, application.UUID, err))
			}
		}
	}

	tags, err := x04cAppTags(r, application)
	if err != nil {
		return web.Fail(err)
	}
	body := make([]any, 0, len(tags))
	for index := range tags {
		body = append(body, x04cAppTagArray(&tags[index]))
	}

	return web.JSON(body).WithStatus(http.StatusCreated)
}

// X04cTagDestroy answers DELETE /api/v1/applications/{uuid}/tags/{tag_uuid}.
func X04cTagDestroy(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}
	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("tag_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return x04cMessage(http.StatusNotFound, "Tag not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load tag %s: %w", r.PathValue("tag_uuid"), err))
	}
	attached, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereEq("taggable_id", application.ID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check tag %s of application %s: %w", tag.UUID, application.UUID, err))
	}
	if !attached {
		return x04cMessage(http.StatusNotFound, "Tag not found on resource.")
	}
	if _, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereEq("taggable_id", application.ID).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("detach tag %s from application %s: %w", tag.UUID, application.UUID, err))
	}

	return web.JSON(map[string]any{"message": "Tag removed."})
}

func x04cAppTags(r *web.Request, application *models.Application) ([]models.Tag, error) {
	tagIDs, err := db.Table("taggables").
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereEq("taggable_id", application.ID).
		Pluck[int64](r.Context(), "tag_id")
	if err != nil {
		return nil, fmt.Errorf("list the tags of application %s: %w", application.UUID, err)
	}
	if len(tagIDs) == 0 {
		return nil, nil
	}
	tags, err := model.Query[models.Tag]().
		WhereIn("id", tagIDs).
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the tags of application %s: %w", application.UUID, err)
	}

	return tags, nil
}

func x04cAppTagNames(input map[string]any) ([]string, *web.Response) {
	hasName := false
	hasNames := false
	if _, present := input["tag_name"]; present {
		hasName = true
	}
	if _, present := input["tag_names"]; present {
		hasNames = true
	}
	if hasName && hasNames {
		return nil, x04cValidation(map[string][]string{"tag_name": {"Provide either tag_name or tag_names, not both."}})
	}
	errors := map[string][]string{}
	for field := range input {
		if field != "tag_name" && field != "tag_names" {
			errors[field] = []string{"This field is not allowed."}
		}
	}
	names := []string{}
	if hasNames {
		list, ok := input["tag_names"].([]any)
		if !ok || len(list) == 0 {
			errors["tag_names"] = []string{"The tag names field must be an array with at least 1 item."}
		} else {
			for _, item := range list {
				text, ok := item.(string)
				if !ok {
					errors["tag_names.0"] = []string{"The tag names field must contain strings."}
					break
				}
				names = append(names, text)
			}
		}
	} else if hasName {
		text, ok := input["tag_name"].(string)
		if !ok {
			errors["tag_name"] = []string{"The tag name field must be a string."}
		} else {
			names = append(names, text)
		}
	} else {
		errors["tag_name"] = []string{"The tag name field is required when tag names is not present."}
	}
	if len(errors) > 0 {
		return nil, x04cValidation(errors)
	}

	normalized := []string{}
	for _, name := range names {
		clean := strings.ToLower(strings.TrimSpace(x04cAppTagMarkup.ReplaceAllString(name, "")))
		if clean != "" && !x04cContains(normalized, clean) {
			normalized = append(normalized, clean)
		}
	}
	for _, name := range normalized {
		if utf8.RuneCountInString(name) < 2 {
			return nil, x04cValidation(map[string][]string{"tag_name": {"Each tag name must be at least 2 characters after sanitization."}})
		}
	}

	return normalized, nil
}

func x04cAppCreateTag(r *web.Request, teamID int64, name string) (*models.Tag, error) {
	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("name", name).
		First(r)
	if err == nil {
		return &tag, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load tag %s: %w", name, err)
	}
	tag = models.Tag{Name: name, TeamID: &teamID}
	if err := model.Create(r, &tag); err != nil {
		existing, queryErr := model.Query[models.Tag]().
			WhereEq("team_id", teamID).
			WhereEq("name", name).
			First(r)
		if queryErr == nil {
			return &existing, nil
		}

		return nil, fmt.Errorf("create tag %s: %w", name, err)
	}

	return &tag, nil
}

func x04cAppTagArray(tag *models.Tag) map[string]any {
	return map[string]any{
		"uuid":       tag.UUID,
		"name":       tag.Name,
		"created_at": tag.CreatedAt,
		"updated_at": tag.UpdatedAt,
	}
}
