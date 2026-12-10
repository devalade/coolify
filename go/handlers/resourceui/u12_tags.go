package resourceui

// U-12: the tags screen, ported from App\Livewire\Project\Shared\Tags.

import (
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

var u12HTMLTag = regexp.MustCompile(`<[^>]*>?`)

type u12Tag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type u12TagsProps struct {
	Assigned  []u12Tag `json:"assigned"`
	Available []u12Tag `json:"available"`
	CanUpdate bool     `json:"canUpdate"`
}

// U12Tags answers GET of the tags screen.
func U12Tags(r *web.Request) *web.Response {
	return u12Show(r, u12AnyKind, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		assigned, available, err := u12TagLists(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		frame, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}

		return "Project/Shared/Resource/Tags", inertia.Props{
			"tags": u12TagsProps{Assigned: assigned, Available: available, CanUpdate: frame},
		}, nil
	})
}

func u12TagLists(r *web.Request, page *u12Page) ([]u12Tag, []u12Tag, error) {
	resource := page.Resource
	assignedIDs, err := db.Table("taggables").
		WhereEq("taggable_type", resource.Morph).
		WhereEq("taggable_id", resource.ID).
		Pluck[int64](r.Context(), "tag_id")
	if err != nil {
		return nil, nil, fmt.Errorf("list the tags of %s %s: %w", resource.Type, resource.UUID, err)
	}
	assignedSet := map[int64]bool{}
	for _, id := range assignedIDs {
		assignedSet[id] = true
	}

	tags, err := models.TagsOfTeam(page.TeamID).Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the tags of team %d: %w", page.TeamID, err)
	}
	assigned := []u12Tag{}
	available := []u12Tag{}
	for index := range tags {
		item := u12Tag{ID: tags[index].ID, Name: tags[index].Name}
		if assignedSet[tags[index].ID] {
			assigned = append(assigned, item)
		} else {
			available = append(available, item)
		}
	}

	return assigned, available, nil
}

func u12TagAttached(r *web.Request, resource *u12Resource, tagID int64) (bool, error) {
	exists, err := db.Table("taggables").
		WhereEq("taggable_type", resource.Morph).
		WhereEq("taggable_id", resource.ID).
		WhereEq("tag_id", tagID).
		Exists(r.Context())
	if err != nil {
		return false, fmt.Errorf("check tag %d of %s %s: %w", tagID, resource.Type, resource.UUID, err)
	}

	return exists, nil
}

func u12AttachTag(r *web.Request, resource *u12Resource, tagID int64) error {
	if err := db.Table("taggables").Insert(r.Context(), db.Values{
		"tag_id":        tagID,
		"taggable_type": resource.Morph,
		"taggable_id":   resource.ID,
	}); err != nil {
		return fmt.Errorf("attach tag %d to %s %s: %w", tagID, resource.Type, resource.UUID, err)
	}

	return nil
}

// U12TagsAdd answers the form that adds the tags of a space separated list.
func U12TagsAdd(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12AnyKind)
	if failure != nil {
		return failure
	}
	var form struct {
		Names string `json:"new_tags"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if len([]rune(strings.TrimSpace(form.Names))) < 2 {
		return web.Invalid("new_tags", "The new tags field must be at least 2 characters.")
	}

	added := 0
	problem := ""
	for _, raw := range strings.Fields(strings.TrimSpace(form.Names)) {
		name := strings.ToLower(u12HTMLTag.ReplaceAllString(raw, ""))
		if len([]rune(name)) < 2 {
			problem = fmt.Sprintf("Tag %q is invalid. The minimum length is 2.", name)

			continue
		}
		tag, err := model.Query[models.Tag]().WhereEq("team_id", page.TeamID).WhereEq("name", name).First(r)
		if db.IsNotFound(err) {
			teamID := page.TeamID
			tag = models.Tag{TeamID: &teamID, Name: name}
			if err := model.Create(r.Context(), &tag); err != nil {
				return web.Fail(fmt.Errorf("create tag %q: %w", name, err))
			}
		} else if err != nil {
			return web.Fail(fmt.Errorf("load tag %q: %w", name, err))
		}
		attached, err := u12TagAttached(r, page.Resource, tag.ID)
		if err != nil {
			return web.Fail(err)
		}
		if attached {
			problem = fmt.Sprintf("Tag %q is already added.", name)

			continue
		}
		if err := u12AttachTag(r, page.Resource, tag.ID); err != nil {
			return web.Fail(err)
		}
		added++
	}
	if problem != "" {
		u12Toast(r, "error", problem)
	} else if added > 0 {
		u12Toast(r, "success", "Tags added.")
	}

	return u12Back(page, "tags")
}

// U12TagsAttach answers the one-click add of an existing team tag.
func U12TagsAttach(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12AnyKind)
	if failure != nil {
		return failure
	}
	tag, failure := u12FindTag(r, page)
	if failure != nil {
		return failure
	}
	attached, err := u12TagAttached(r, page.Resource, tag.ID)
	if err != nil {
		return web.Fail(err)
	}
	if attached {
		u12Toast(r, "error", fmt.Sprintf("Tag %q is already added.", tag.Name))

		return u12Back(page, "tags")
	}
	if err := u12AttachTag(r, page.Resource, tag.ID); err != nil {
		return web.Fail(err)
	}
	u12Toast(r, "success", "Tag added.")

	return u12Back(page, "tags")
}

// U12TagsDetach answers the remove button. The tag stays in the team.
func U12TagsDetach(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12AnyKind)
	if failure != nil {
		return failure
	}
	tag, failure := u12FindTag(r, page)
	if failure != nil {
		return failure
	}
	if _, err := db.Table("taggables").
		WhereEq("taggable_type", page.Resource.Morph).
		WhereEq("taggable_id", page.Resource.ID).
		WhereEq("tag_id", tag.ID).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("detach tag %d from %s %s: %w", tag.ID, page.Resource.Type, page.Resource.UUID, err))
	}
	u12Toast(r, "success", "Tag removed.")

	return u12Back(page, "tags")
}

func u12FindTag(r *web.Request, page *u12Page) (*models.Tag, *web.Response) {
	var form struct {
		ID int64 `json:"tag_id"`
	}
	if err := r.BindInto(&form); err != nil {
		return nil, web.Fail(err)
	}
	tag, err := model.Query[models.Tag]().WhereEq("team_id", page.TeamID).WhereEq("id", form.ID).First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load tag %d: %w", form.ID, err))
	}

	return &tag, nil
}

func u12Audit(r *web.Request, page *u12Page, event string, extra map[string]any) {
	attrs := map[string]any{
		"team_id":       page.TeamID,
		"resource_type": page.Resource.Type,
		"resource_uuid": page.Resource.UUID,
		"resource_name": page.Resource.Name,
	}
	for key, value := range extra {
		attrs[key] = value
	}
	audit.LogRequest(r, event, attrs, "")
}
