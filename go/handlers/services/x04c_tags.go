package services

// X-04c: the tag endpoints of a service, which the MCP tool table calls through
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

var x04cTagMarkup = regexp.MustCompile(`<[^>]*>`)

// X04cTagIndex answers GET /api/v1/services/{uuid}/tags.
func X04cTagIndex(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewService(service)); err != nil {
		return x04cAuthFailure(err)
	}
	_ = teamID

	tags, err := x04cServiceTags(r, service)
	if err != nil {
		return web.Fail(err)
	}
	body := make([]any, 0, len(tags))
	for index := range tags {
		body = append(body, x04cTagArray(&tags[index]))
	}

	return web.JSON(body)
}

// X04cTagCreate answers POST /api/v1/services/{uuid}/tags.
func X04cTagCreate(r *web.Request) *web.Response {
	input, failure := x04cServiceBody(r)
	if failure != nil {
		return failure
	}
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return x04cAuthFailure(err)
	}

	names, failure := x04cTagNames(input)
	if failure != nil {
		return failure
	}
	for _, name := range names {
		tag, err := x04cCreateTag(r, teamID, name)
		if err != nil {
			return web.Fail(err)
		}
		exists, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_type", models.ServiceMorphName).
			WhereEq("taggable_id", service.ID).
			Exists(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("check tag %s of service %s: %w", tag.UUID, service.UUID, err))
		}
		if !exists {
			if err := db.Table("taggables").Insert(r.Context(), db.Values{
				"tag_id":        tag.ID,
				"taggable_type": models.ServiceMorphName,
				"taggable_id":   service.ID,
			}); err != nil {
				return web.Fail(fmt.Errorf("attach tag %s to service %s: %w", tag.UUID, service.UUID, err))
			}
		}
	}

	tags, err := x04cServiceTags(r, service)
	if err != nil {
		return web.Fail(err)
	}
	body := make([]any, 0, len(tags))
	for index := range tags {
		body = append(body, x04cTagArray(&tags[index]))
	}

	return web.JSON(body).WithStatus(http.StatusCreated)
}

// X04cTagDestroy answers DELETE /api/v1/services/{uuid}/tags/{tag_uuid}.
func X04cTagDestroy(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return x04cAuthFailure(err)
	}

	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("tag_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return x04cServiceMessage(http.StatusNotFound, "Tag not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load tag %s: %w", r.PathValue("tag_uuid"), err))
	}

	attached, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_type", models.ServiceMorphName).
		WhereEq("taggable_id", service.ID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check tag %s of service %s: %w", tag.UUID, service.UUID, err))
	}
	if !attached {
		return x04cServiceMessage(http.StatusNotFound, "Tag not found on resource.")
	}

	if _, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_type", models.ServiceMorphName).
		WhereEq("taggable_id", service.ID).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("detach tag %s from service %s: %w", tag.UUID, service.UUID, err))
	}

	return web.JSON(map[string]any{"message": "Tag removed."})
}

// x04cServiceTags lists the tags of a service by name.
func x04cServiceTags(r *web.Request, service *models.Service) ([]models.Tag, error) {
	tagIDs, err := db.Table("taggables").
		WhereEq("taggable_type", models.ServiceMorphName).
		WhereEq("taggable_id", service.ID).
		Pluck[int64](r.Context(), "tag_id")
	if err != nil {
		return nil, fmt.Errorf("list the tags of service %s: %w", service.UUID, err)
	}
	if len(tagIDs) == 0 {
		return nil, nil
	}

	tags, err := model.Query[models.Tag]().
		WhereIn("id", tagIDs).
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the tags of service %s: %w", service.UUID, err)
	}

	return tags, nil
}

// x04cTagNames validates the tag body and normalizes the names.
func x04cTagNames(input map[string]any) ([]string, *web.Response) {
	hasName := false
	hasNames := false
	if _, present := input["tag_name"]; present {
		hasName = true
	}
	if _, present := input["tag_names"]; present {
		hasNames = true
	}
	if hasName && hasNames {
		return nil, x04cServiceValidation(map[string][]string{"tag_name": {"Provide either tag_name or tag_names, not both."}})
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
		return nil, x04cServiceValidation(errors)
	}

	normalized := []string{}
	for _, name := range names {
		clean := x04cNormalizeTag(name)
		if clean != "" && !x04cStringIn(normalized, clean) {
			normalized = append(normalized, clean)
		}
	}
	for _, name := range normalized {
		if utf8.RuneCountInString(name) < 2 {
			return nil, x04cServiceValidation(map[string][]string{"tag_name": {"Each tag name must be at least 2 characters after sanitization."}})
		}
	}

	return normalized, nil
}

// x04cCreateTag creates the team tag, or returns the existing one.
func x04cCreateTag(r *web.Request, teamID int64, name string) (*models.Tag, error) {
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
		// A concurrent create may have won the unique name.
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

// x04cTagArray is the tag body of TagsController::serializeTag().
func x04cTagArray(tag *models.Tag) map[string]any {
	return map[string]any{
		"uuid":       tag.UUID,
		"name":       tag.Name,
		"created_at": tag.CreatedAt,
		"updated_at": tag.UpdatedAt,
	}
}

// x04cNormalizeTag is strtolower(trim(strip_tags(name))).
func x04cNormalizeTag(value string) string {
	return strings.ToLower(strings.TrimSpace(x04cTagMarkup.ReplaceAllString(value, "")))
}

func x04cStringIn(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

// authFailure keeps the authorization error of a policy.
func x04cAuthFailure(err error) *web.Response {
	return web.Fail(err)
}
