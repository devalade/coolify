package databases

// A-11b: the tag endpoints of a standalone database (HandlesTagsApi).

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// A11bTagIndex answers GET /api/v1/databases/{uuid}/tags.
func A11bTagIndex(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, _ int64) *web.Response {
		tags, err := a11bTagsOf(r, database)
		if err != nil {
			return web.Fail(err)
		}
		body := make([]any, 0, len(tags))
		for index := range tags {
			body = append(body, a11bTagArray(&tags[index]))
		}

		return web.JSON(body)
	})
}

// A11bTagCreate answers POST /api/v1/databases/{uuid}/tags.
func A11bTagCreate(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	names, failure := a11bTagRequestNames(input)
	if failure != nil {
		return failure
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		for _, name := range names {
			tag, err := a11bCreateTag(r, teamID, name)
			if err != nil {
				return web.Fail(err)
			}
			if err := a10LinkTag(r.Context(), database.Row, *tag); err != nil {
				return web.Fail(err)
			}
		}

		tags, err := a11bTagsOf(r, database)
		if err != nil {
			return web.Fail(err)
		}
		body := make([]any, 0, len(tags))
		for index := range tags {
			body = append(body, a11bTagArray(&tags[index]))
		}

		return web.JSON(body).WithStatus(http.StatusCreated)
	})
}

// A11bTagDestroy answers DELETE /api/v1/databases/{uuid}/tags/{tag_uuid}.
func A11bTagDestroy(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		tag, err := model.Query[models.Tag]().
			WhereEq("team_id", teamID).
			WhereEq("uuid", r.PathValue("tag_uuid")).
			First(r)
		if db.IsNotFound(err) {
			return a11Message(http.StatusNotFound, "Tag not found.")
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load tag %s: %w", r.PathValue("tag_uuid"), err))
		}

		linked, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_type", database.Morph).
			WhereEq("taggable_id", database.ID).
			Exists(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("check tag %d of database %s: %w", tag.ID, database.Row.UUID, err))
		}
		if !linked {
			return a11Message(http.StatusNotFound, "Tag not found on resource.")
		}

		if _, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_type", database.Morph).
			WhereEq("taggable_id", database.ID).
			Delete(r.Context()); err != nil {
			return web.Fail(fmt.Errorf("detach tag %d from database %s: %w", tag.ID, database.Row.UUID, err))
		}

		return web.JSON(map[string]any{"message": "Tag removed."})
	})
}

// a11bTagsOf lists the tags of a database in the order the resource was
// tagged.
func a11bTagsOf(r *web.Request, database a11bDatabase) ([]models.Tag, error) {
	tags, err := db.Table("tags").
		Join("taggables", "taggables.tag_id", "=", "tags.id").
		WhereEq("taggables.taggable_type", database.Morph).
		WhereEq("taggables.taggable_id", database.ID).
		OrderBy("tags.id").
		Get[models.Tag](r.Context())
	if err != nil {
		return nil, fmt.Errorf("list the tags of database %s: %w", database.Row.UUID, err)
	}

	return tags, nil
}

// a11bTagRequestNames validates the tag body and returns the normalized names.
func a11bTagRequestNames(input map[string]any) ([]string, *web.Response) {
	_, hasName := input["tag_name"]
	_, hasNames := input["tag_names"]
	if hasName && hasNames {
		return nil, a11Validation(map[string]any{
			"tag_name": []string{"Provide either tag_name or tag_names, not both."},
		})
	}
	for field := range input {
		if field != "tag_name" && field != "tag_names" {
			return nil, a11Validation(map[string]any{field: []string{"This field is not allowed."}})
		}
	}

	errors := map[string]any{}
	raw := make([]any, 0, 4)
	switch {
	case hasNames:
		list, ok := input["tag_names"].([]any)
		if !ok || len(list) == 0 {
			errors["tag_name"] = []string{"The tag name field is required when tag names is not present."}
			errors["tag_names"] = []string{"The tag names field is required when tag name is not present."}
		} else {
			for _, item := range list {
				if _, ok := item.(string); !ok {
					errors["tag_names.0"] = []string{"The tag names.0 field must be a string."}
					break
				}
			}
			raw = list
		}
	case hasName:
		name, ok := input["tag_name"].(string)
		if !ok {
			errors["tag_name"] = []string{"The tag name field must be a string."}
		}
		raw = []any{name}
	default:
		errors["tag_name"] = []string{"The tag name field is required when tag names is not present."}
		errors["tag_names"] = []string{"The tag names field is required when tag name is not present."}
	}
	if len(errors) > 0 {
		return nil, a11Validation(errors)
	}

	names := a11bNormalizeTagNames(raw)
	for _, name := range names {
		if utf8.RuneCountInString(name) < 2 {
			return nil, a11Validation(map[string]any{
				"tag_name": []string{"Each tag name must be at least 2 characters after sanitization."},
			})
		}
	}

	return names, nil
}

// a11bNormalizeTagNames lowercases, trims and strips the HTML of each name, and
// keeps the first of the duplicates.
func a11bNormalizeTagNames(raw []any) []string {
	seen := map[string]bool{}
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		name, ok := item.(string)
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(stripHTML(name)))
		if seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}

	return names
}

// a11bCreateTag finds or creates the tag of the team.
func a11bCreateTag(r *web.Request, teamID int64, name string) (*models.Tag, error) {
	tag, err := model.Query[models.Tag]().
		WhereEq("team_id", teamID).
		WhereEq("name", name).
		First(r)
	if err == nil {
		return &tag, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load tag %q of team %d: %w", name, teamID, err)
	}

	tag = models.Tag{TeamID: &teamID, Name: name}
	if err := model.Create(r.Context(), &tag); err != nil {
		return nil, fmt.Errorf("create tag %q of team %d: %w", name, teamID, err)
	}

	return &tag, nil
}

// a11bTagArray is TagsController::serializeTag().
func a11bTagArray(tag *models.Tag) map[string]any {
	return map[string]any{
		"uuid":       tag.UUID,
		"name":       tag.Name,
		"created_at": tag.CreatedAt,
		"updated_at": tag.UpdatedAt,
	}
}
