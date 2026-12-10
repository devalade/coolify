// Package starui serves the star button of a resource page: the user stars an
// application, service, database or server, and starred resources show on the
// dashboard. App\Livewire\StarToggle does the same in the PHP application.
//
// A star is found only inside the session team and only when the user may view
// the resource, so another team's uuid answers 404.
package starui

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/databases"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// Kinds a star request names.
const (
	U26KindServer      = "server"
	U26KindApplication = "application"
	U26KindService     = "service"
	U26KindDatabase    = "database"
)

// U26Target is the resource a star belongs to.
type U26Target struct {
	Kind  string `json:"kind"`
	UUID  string `json:"uuid"`
	Morph string `json:"-"`
	ID    int64  `json:"-"`
}

// U26State is what the page needs to draw the button.
type U26State struct {
	U26Target
	Starred bool `json:"starred"`
}

var (
	u26ResourcePage = regexp.MustCompile(`^/project/[^/]+/environment/[^/]+/(application|service|database)/([^/]+)`)
	u26ServerPage   = regexp.MustCompile(`^/server/([^/]+)`)
)

// U26TargetOfPath reads the resource a page path belongs to, if it is one of
// the resource or server pages.
func U26TargetOfPath(path string) (kind, uuid string, ok bool) {
	if match := u26ResourcePage.FindStringSubmatch(path); match != nil {
		return match[1], match[2], true
	}
	if match := u26ServerPage.FindStringSubmatch(path); match != nil {
		return U26KindServer, match[1], true
	}

	return "", "", false
}

// U26Find loads the resource of the team that the user may view, or nil.
func U26Find(ctx context.Context, user *models.User, teamID int64, kind, uuid string) (*U26Target, error) {
	environments := model.Query[models.Environment]().
		WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", teamID).Select("id")).
		Select("id")

	switch kind {
	case U26KindServer:
		server, err := model.Query[models.Server]().WhereEq("uuid", uuid).WhereEq("team_id", teamID).WhereNull("deleted_at").First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load server %q: %w", uuid, err)
		}
		if allowed, err := auth.Can(ctx, policies.ViewServer(&server)); err != nil || !allowed {
			return nil, err
		}

		return &U26Target{Kind: kind, UUID: uuid, Morph: models.ServerMorphName, ID: server.ID}, nil
	case U26KindApplication:
		application, err := model.Query[models.Application]().WhereEq("uuid", uuid).WhereIn("environment_id", environments).WhereNull("deleted_at").First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load application %q: %w", uuid, err)
		}
		if allowed, err := auth.Can(ctx, policies.ViewApplication(&application)); err != nil || !allowed {
			return nil, err
		}

		return &U26Target{Kind: kind, UUID: uuid, Morph: models.ApplicationMorphName, ID: application.ID}, nil
	case U26KindService:
		service, err := model.Query[models.Service]().WhereEq("uuid", uuid).WhereIn("environment_id", environments).WhereNull("deleted_at").First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load service %q: %w", uuid, err)
		}
		if allowed, err := auth.Can(ctx, policies.ViewService(&service)); err != nil || !allowed {
			return nil, err
		}

		return &U26Target{Kind: kind, UUID: uuid, Morph: models.ServiceMorphName, ID: service.ID}, nil
	case U26KindDatabase:
		database, found, err := databases.A14FindDatabase(ctx, uuid, teamID)
		if err != nil || !found {
			return nil, err
		}
		if allowed, err := auth.Can(ctx, policies.ViewDatabase(database)); err != nil || !allowed {
			return nil, err
		}

		return &U26Target{Kind: kind, UUID: uuid, Morph: database.MorphName(), ID: database.ResourceKey()}, nil
	}

	return nil, nil
}

// U26IsStarred reports whether the user starred the target.
func U26IsStarred(ctx context.Context, userID int64, target *U26Target) (bool, error) {
	starred, err := db.Table("stars").
		WhereEq("user_id", userID).WhereEq("starrable_type", target.Morph).WhereEq("starrable_id", target.ID).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("read the star of %s %q: %w", target.Kind, target.UUID, err)
	}

	return starred, nil
}

// U26Toggle answers POST /stars/toggle with {"kind", "uuid"}: stars the
// resource, or removes the star when it is there.
func U26Toggle(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Abort(401)
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.Abort(403)
	}
	var form struct {
		Kind string `json:"kind"`
		UUID string `json:"uuid"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	target, err := U26Find(r.Context(), user, teamID, form.Kind, form.UUID)
	if err != nil {
		return web.Fail(err)
	}
	if target == nil {
		return web.Abort(404)
	}

	starred, err := db.TransactionValue(r.Context(), func(ctx context.Context) (bool, error) {
		return u26FlipStar(ctx, user.ID, target)
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(U26State{U26Target: *target, Starred: starred})
}

// u26FlipStar removes the star of the target or adds it, and returns whether
// the target is starred afterwards. The stars table has no unique index, so the
// user row is locked to make the check and the write one step: a double click
// waits for the first request and then sees its star.
func u26FlipStar(ctx context.Context, userID int64, target *U26Target) (bool, error) {
	if _, err := db.Table("users").WhereEq("id", userID).LockForUpdate().Pluck[int64](ctx, "id"); err != nil {
		return false, fmt.Errorf("lock user %d: %w", userID, err)
	}

	starred, err := U26IsStarred(ctx, userID, target)
	if err != nil {
		return false, err
	}
	if starred {
		if _, err := db.Table("stars").
			WhereEq("user_id", userID).WhereEq("starrable_type", target.Morph).WhereEq("starrable_id", target.ID).
			Delete(ctx); err != nil {
			return false, fmt.Errorf("remove the star of %s %q: %w", target.Kind, target.UUID, err)
		}

		return false, nil
	}

	top, err := db.Select[int](ctx, "select coalesce(max(position), -1) + 1 from stars where user_id = ?", userID)
	if err != nil || len(top) == 0 {
		return false, fmt.Errorf("read the star position of user %d: %w", userID, err)
	}
	now := time.Now().UTC()
	if err := db.Table("stars").Insert(ctx, db.Values{
		"user_id": userID, "starrable_type": target.Morph, "starrable_id": target.ID, "position": top[0],
		"created_at": now, "updated_at": now,
	}); err != nil {
		return false, fmt.Errorf("star %s %q: %w", target.Kind, target.UUID, err)
	}

	return true, nil
}
