package teampages

import (
	"errors"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamadmin"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U18DeleteTeamRequest confirms the deletion with the name of the team.
type U18DeleteTeamRequest struct {
	Confirmation string `json:"confirmation"`
}

type u18OwnedResource struct {
	UUID string `db:"uuid"`
	Name string `db:"name"`
}

// U18Danger answers GET /team/danger.
func U18Danger(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.DeleteTeam(page.team)); failure != nil {
		return failure
	}

	state, err := u18DeletionState(r, page)
	if err != nil {
		return web.Fail(err)
	}

	return page.render(r, "Team/Danger", inertia.Props{
		"team": map[string]any{
			"id":       page.team.ID,
			"name":     page.team.Name,
			"personal": page.team.PersonalTeam,
		},
		"reason":    state.reason,
		"blockers":  state.blockers,
		"resources": state.resources,
		"canDelete": state.reason == "ok",
	})
}

type u18Deletion struct {
	reason    string
	blockers  teamadmin.U18Blockers
	resources []map[string]string
}

// u18DeletionState says whether the team can be deleted now, and when not,
// why. It follows the order of the PHP view.
func u18DeletionState(r *web.Request, page *u18Page) (u18Deletion, error) {
	state := u18Deletion{reason: "ok", resources: []map[string]string{}}

	count, err := db.Table("team_user").WhereEq("user_id", page.user.ID).Count(r)
	if err != nil {
		return state, fmt.Errorf("count the teams of user %d: %w", page.user.ID, err)
	}
	subscribed, err := teamadmin.U18HasSubscription(r, page.team.ID)
	if err != nil {
		return state, err
	}
	state.blockers, err = teamadmin.U18TeamBlockers(r, page.team.ID)
	if err != nil {
		return state, err
	}

	switch {
	case !page.role.IsOwner():
		state.reason = "not-owner"
	case page.team.ID == models.RootTeamID:
		state.reason = "default"
	case count < 2 || page.team.PersonalTeam:
		state.reason = "last"
	case subscribed:
		state.reason = "subscription"
	case !state.blockers.Empty():
		state.reason = "blockers"
	}

	if page.team.ID != models.RootTeamID && !subscribed {
		for _, table := range []struct{ name, kind, href string }{
			{"projects", "Project", "/project/"},
			{"servers", "Server", "/server/"},
		} {
			rows, err := db.Table(table.name).
				Select("uuid", "name").
				WhereEq("team_id", page.team.ID).
				OrderBy("id").
				Get[u18OwnedResource](r)
			if err != nil {
				return state, fmt.Errorf("list the %s of team %d: %w", table.name, page.team.ID, err)
			}
			for _, row := range rows {
				state.resources = append(state.resources, map[string]string{
					"kind": table.kind,
					"name": row.Name,
					"href": table.href + row.UUID,
				})
			}
		}
	}

	return state, nil
}

// U18DestroyTeam answers DELETE /team: the owner deletes the active team and
// moves to the next team.
func U18DestroyTeam(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.DeleteTeam(page.team)); failure != nil {
		return failure
	}

	form, err := r.Validate[U18DeleteTeamRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if form.Confirmation != page.team.Name {
		return web.Invalid("confirmation", "Enter the team name to confirm the deletion.")
	}

	next, err := teamadmin.U18DeleteTeam(r, page.team, page.user)
	if err != nil {
		var refusal teamadmin.U18UserError
		if errors.As(err, &refusal) {
			u18Toast(r, u18ToastError, string(refusal))

			return web.Back()
		}

		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.team.deleted", map[string]any{
		"team_id":   page.team.ID,
		"team_name": page.team.Name,
	}, "")

	if next == nil {
		if err := teamscope.U006Forget(r, page.user); err != nil {
			return web.Fail(err)
		}
		u18Toast(r, u18ToastSuccess, "Team deleted.")

		return web.RedirectRoute("team.select")
	}
	if err := teamscope.U006Remember(r, page.user, next); err != nil {
		return web.Fail(err)
	}
	u18Toast(r, u18ToastSuccess, "Team deleted.")

	return web.RedirectRoute("team.index")
}
