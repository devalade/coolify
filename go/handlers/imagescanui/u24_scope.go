// Package imagescanui serves the image scan screens of the UI: the scan rules
// and ignores of the instance, a team, a server, and an application, and the
// team security list. It ports App\Livewire\ImageScan\ScanSettings,
// InstanceImageScanning, TeamImageScanning, and FleetVulnerabilities. The
// security page of one resource lives in handlers/resourceui, which owns the
// frame of the resource.
package imagescanui

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/databases"
	"app/internal/imagescan"
	"app/models"
	"app/policies"
)

// Scope types of ScanSettings.
const (
	ScopeInstance    = "instance"
	ScopeTeam        = "team"
	ScopeServer      = "server"
	ScopeApplication = "application"
	ScopeDatabase    = "database"
	ScopeService     = "service"
)

// u24Scopes lists the scopes a request may name.
var u24Scopes = []string{ScopeInstance, ScopeTeam, ScopeServer, ScopeApplication, ScopeDatabase, ScopeService}

// Scope is what ScanSettings::loadScope returns: the level whose rules and
// ignores a request reads or writes, already restricted to the teams of the
// user.
type Scope struct {
	Type string
	// UUID is the uuid of the server, application, database, or service, the id
	// of a team, and empty for the instance.
	UUID        string
	User        *models.User
	TeamID      int64
	Team        *models.Team
	Server      *models.Server
	Application *models.Application
	// Resource is the model of a database or service scope, as the E-21
	// functions take it.
	Resource any
	// Policy abilities of the resource scopes.
	canUpdate auth.Ability[models.User]
}

// IsResource is true for an application, database, or service: a resource with
// its own Security page.
func (s *Scope) IsResource() bool {
	return s.Type == ScopeApplication || s.IgnoreOnly()
}

// IgnoreOnly is true for the scopes that list only their ignores.
func (s *Scope) IgnoreOnly() bool {
	return s.Type == ScopeDatabase || s.Type == ScopeService
}

// Model is the model value of the scope for the functions of internal/imagescan.
func (s *Scope) Model() any {
	switch s.Type {
	case ScopeTeam:
		return s.Team
	case ScopeServer:
		return s.Server
	case ScopeApplication:
		return s.Application
	}

	return s.Resource
}

// MorphType is the PHP morph name of the scope model, empty for the instance.
func (s *Scope) MorphType() string {
	switch s.Type {
	case ScopeTeam:
		return models.TeamMorphName
	case ScopeServer:
		return models.ServerMorphName
	case ScopeApplication:
		return models.ApplicationMorphName
	case ScopeService:
		return models.ServiceMorphName
	case ScopeDatabase:
		if resource, ok := s.Resource.(models.Resource); ok {
			return resource.MorphName()
		}
	}

	return ""
}

// ScopeKey is the primary key of the scope model.
func (s *Scope) ScopeKey() int64 {
	switch s.Type {
	case ScopeTeam:
		return s.Team.ID
	case ScopeServer:
		return s.Server.ID
	case ScopeApplication:
		return s.Application.ID
	}
	if resource, ok := s.Resource.(models.Resource); ok {
		return resource.ResourceKey()
	}

	return 0
}

// LoadScope loads the scope from the identifiers of the request and checks that
// the user may see it, as ScanSettings::loadScope does on every Livewire
// request. The instance scope needs an instance admin (403). A scope outside the
// teams of the user is a 404. A resource the user cannot view is a 403.
func LoadScope(r *web.Request, scopeType, scopeUUID string) (*Scope, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.Abort(http.StatusForbidden)
	}
	if !contains(u24Scopes, scopeType) {
		return nil, web.Abort(http.StatusNotFound)
	}
	scope := &Scope{Type: scopeType, UUID: scopeUUID, User: user}

	if scopeType == ScopeInstance {
		admin, err := user.IsInstanceAdmin(r.Context())
		if err != nil {
			return nil, web.Fail(err)
		}
		if !admin {
			return nil, web.Abort(http.StatusForbidden)
		}
		scope.UUID = ""

		return scope, nil
	}

	teamIDs, err := userTeamIDs(r.Context(), user)
	if err != nil {
		return nil, web.Fail(err)
	}
	if failure := scope.find(r.Context(), teamIDs); failure != nil {
		return nil, failure
	}
	if !contains64(teamIDs, scope.TeamID) {
		return nil, web.Abort(http.StatusNotFound)
	}

	if scope.IsResource() {
		if err := auth.Authorize(r.Context(), scope.canView()); err != nil {
			return nil, web.Fail(err)
		}
	}

	return scope, nil
}

func (s *Scope) find(ctx context.Context, teamIDs []int64) *web.Response {
	switch s.Type {
	case ScopeTeam:
		id, err := strconv.ParseInt(s.UUID, 10, 64)
		if err != nil || strings.TrimSpace(s.UUID) != strconv.FormatInt(id, 10) || id < 0 {
			return web.Abort(http.StatusNotFound)
		}
		team, err := model.Query[models.Team]().WhereEq("id", id).First(ctx)
		if db.IsNotFound(err) {
			return web.Abort(http.StatusNotFound)
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load team %d: %w", id, err))
		}
		s.Team, s.TeamID = &team, team.ID
	case ScopeServer:
		server, err := model.Query[models.Server]().WhereEq("uuid", s.UUID).WhereNull("deleted_at").With("settings").First(ctx)
		if db.IsNotFound(err) {
			return web.Abort(http.StatusNotFound)
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load server %q: %w", s.UUID, err))
		}
		s.Server, s.TeamID = &server, server.TeamID
	case ScopeApplication:
		for _, teamID := range teamIDs {
			application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", s.UUID).With("settings").First(ctx)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return web.Fail(fmt.Errorf("load application %q: %w", s.UUID, err))
			}
			s.Application, s.TeamID = &application, teamID
			s.canUpdate = policies.UpdateApplication(&application)

			return nil
		}

		return web.Abort(http.StatusNotFound)
	case ScopeService:
		for _, teamID := range teamIDs {
			service, err := model.Query[models.Service]().
				WhereRelationEq("environment.project.team", "id", teamID).
				WhereNull("deleted_at").
				WhereEq("uuid", s.UUID).
				First(ctx)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return web.Fail(fmt.Errorf("load service %q: %w", s.UUID, err))
			}
			s.Resource, s.TeamID = &service, teamID
			s.canUpdate = policies.UpdateService(&service)

			return nil
		}

		return web.Abort(http.StatusNotFound)
	case ScopeDatabase:
		for _, teamID := range teamIDs {
			resource, found, err := databases.A14FindDatabase(ctx, s.UUID, teamID)
			if err != nil {
				return web.Fail(fmt.Errorf("load database %q: %w", s.UUID, err))
			}
			if !found || resource.Trashed() {
				continue
			}
			s.Resource, s.TeamID = resource, teamID
			s.canUpdate = policies.UpdateDatabase(resource)

			return nil
		}

		return web.Abort(http.StatusNotFound)
	}

	return nil
}

func (s *Scope) canView() auth.Ability[models.User] {
	switch s.Type {
	case ScopeApplication:
		return policies.ViewApplication(s.Application)
	case ScopeService:
		return policies.ViewService(s.Resource.(*models.Service))
	}

	return policies.ViewDatabase(s.Resource.(models.Resource))
}

// CanEdit is ScanSettings::canEdit: the instance needs an instance admin, a
// team needs write on the whole team, and every other level needs the update
// ability of the server or resource.
func (s *Scope) CanEdit(ctx context.Context) (bool, error) {
	switch s.Type {
	case ScopeInstance:
		return s.User.IsInstanceAdmin(ctx)
	case ScopeTeam:
		return policies.NewResolver(ctx).AllowsTeamWide(ctx, s.User, policies.LevelWrite, s.Team.ID)
	case ScopeServer:
		return auth.Allows(ctx, s.User, policies.UpdateServer(s.Server))
	}

	return auth.Allows(ctx, s.User, s.canUpdate)
}

// RequireEdit answers 403 when the user may not change the scope.
func (s *Scope) RequireEdit(ctx context.Context) *web.Response {
	allowed, err := s.CanEdit(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(http.StatusForbidden)
	}

	return nil
}

// userTeamIDs lists the teams the user belongs to, as $user->teams does.
func userTeamIDs(ctx context.Context, user *models.User) ([]int64, error) {
	ids, err := db.Table("team_user").WhereEq("user_id", user.ID).Pluck[int64](ctx, "team_id")
	if err != nil {
		return nil, fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}

	return ids, nil
}

// OwnerOf builds the E-21 owner of a resource scope.
func (s *Scope) OwnerOf(ctx context.Context) (imagescan.E21dOwner, error) {
	return imagescan.E21cOwnerOf(ctx, s.Model())
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func contains64(values []int64, wanted int64) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
