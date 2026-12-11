package canvas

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

// a20Level is an access level, as App\Enums\AccessLevel stores it.
type a20Level string

const (
	a20LevelRead          a20Level = "read"
	a20LevelReadSensitive a20Level = "read:sensitive"
	a20LevelDeploy        a20Level = "deploy"
	a20LevelWrite         a20Level = "write"
	a20LevelDelete        a20Level = "delete"
	a20LevelRoot          a20Level = "root"
)

// includes returns the levels this level also gives, as AccessLevel::includes does.
func (l a20Level) includes() []a20Level {
	switch l {
	case a20LevelRoot:
		return []a20Level{a20LevelRead, a20LevelReadSensitive, a20LevelDeploy, a20LevelWrite, a20LevelDelete, a20LevelRoot}
	case a20LevelWrite:
		return []a20Level{a20LevelWrite, a20LevelDeploy, a20LevelReadSensitive, a20LevelRead}
	case a20LevelDelete:
		return []a20Level{a20LevelDelete, a20LevelRead}
	case a20LevelDeploy:
		return []a20Level{a20LevelDeploy, a20LevelRead}
	case a20LevelReadSensitive:
		return []a20Level{a20LevelReadSensitive, a20LevelRead}
	case a20LevelRead:
		return []a20Level{a20LevelRead}
	}

	return nil
}

// a20StoredGrant is one grant as team_user.access stores it.
type a20StoredGrant struct {
	Scope  string   `json:"scope"`
	UUID   *string  `json:"uuid"`
	Levels []string `json:"levels"`
}

type a20Membership struct {
	Role   models.Role                `db:"role"`
	Access *db.JSON[[]a20StoredGrant] `db:"access"`
}

// a20Grants are the access grants of one member in one team, or an
// unrestricted admin or owner.
type a20Grants struct {
	unrestricted bool
	team         map[a20Level]bool
	projects     map[string]map[a20Level]bool
	environments map[string]map[a20Level]bool
	resources    map[string]map[a20Level]bool
}

// a20GrantsFor reads the member's grants in the team. A member without stored
// grants keeps the old behavior: read on the whole team.
func a20GrantsFor(ctx context.Context, user *models.User, teamID int64) (a20Grants, bool, error) {
	membership, err := db.Table("team_user").
		Where("user_id", "=", user.ID).
		Where("team_id", "=", teamID).
		First[a20Membership](ctx)
	if db.IsNotFound(err) {
		return a20Grants{}, false, nil
	}
	if err != nil {
		return a20Grants{}, false, fmt.Errorf("load the membership of user %d in team %d: %w", user.ID, teamID, err)
	}

	if membership.Role.IsAdmin() {
		return a20Grants{unrestricted: true}, true, nil
	}

	grants := a20Grants{
		team:         map[a20Level]bool{},
		projects:     map[string]map[a20Level]bool{},
		environments: map[string]map[a20Level]bool{},
		resources:    map[string]map[a20Level]bool{},
	}
	if membership.Access == nil {
		grants.team = a20ExpandLevels([]string{string(a20LevelRead)})

		return grants, true, nil
	}

	for _, stored := range membership.Access.V {
		levels := a20ExpandLevels(stored.Levels)
		if len(levels) == 0 {
			continue
		}
		switch stored.Scope {
		case "team":
			for level := range levels {
				grants.team[level] = true
			}
		case "project", "environment", "resource":
			if stored.UUID == nil || *stored.UUID == "" {
				continue
			}
			target := grants.projects
			switch stored.Scope {
			case "environment":
				target = grants.environments
			case "resource":
				target = grants.resources
			}
			if target[*stored.UUID] == nil {
				target[*stored.UUID] = map[a20Level]bool{}
			}
			for level := range levels {
				target[*stored.UUID][level] = true
			}
		}
	}

	return grants, true, nil
}

func (g a20Grants) allowsTeamWide(level a20Level) bool {
	return g.unrestricted || g.team[level]
}

// a20CanAccessProject reports whether the user holds level on the project.
func a20CanAccessProject(ctx context.Context, user *models.User, project models.Project, level a20Level) (bool, error) {
	grants, member, err := a20GrantsFor(ctx, user, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted {
		return true, nil
	}

	return grants.allowsProject(project.UUID, level), nil
}

// a20CanAccessEnvironment reports whether the user holds level on the
// environment, directly or through its project or the team.
func a20CanAccessEnvironment(ctx context.Context, user *models.User, project models.Project, environment models.Environment, level a20Level) (bool, error) {
	grants, member, err := a20GrantsFor(ctx, user, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted {
		return true, nil
	}
	if grants.allowsProject(project.UUID, level) {
		return true, nil
	}

	return grants.environments[environment.UUID][level], nil
}

// a20CanAccessResource reports whether the user holds level on a resource
// inside an environment.
func a20CanAccessResource(ctx context.Context, user *models.User, project models.Project, environment models.Environment, resourceUUID string, level a20Level) (bool, error) {
	grants, member, err := a20GrantsFor(ctx, user, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted {
		return true, nil
	}
	if grants.allowsProject(project.UUID, level) || grants.environments[environment.UUID][level] {
		return true, nil
	}

	return grants.resources[resourceUUID][level], nil
}

// a20CanOpenProject reports whether the user may open the project: the whole
// team is granted, or the project, or an environment inside it.
func a20CanOpenProject(ctx context.Context, user *models.User, project models.Project) (bool, error) {
	grants, member, err := a20GrantsFor(ctx, user, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted || len(grants.team) > 0 {
		return true, nil
	}
	if _, granted := grants.projects[project.UUID]; granted {
		return true, nil
	}

	environments, err := db.Table("environments").WhereEq("project_id", project.ID).Pluck[string](ctx, "uuid")
	if err != nil {
		return false, fmt.Errorf("list the environments of project %d: %w", project.ID, err)
	}
	for _, uuid := range environments {
		if _, granted := grants.environments[uuid]; granted {
			return true, nil
		}
	}

	return false, nil
}

func (g a20Grants) allowsProject(uuid string, level a20Level) bool {
	return g.team[level] || g.projects[uuid][level]
}

func a20ExpandLevels(levels []string) map[a20Level]bool {
	expanded := map[a20Level]bool{}
	for _, name := range levels {
		for _, included := range a20Level(name).includes() {
			expanded[included] = true
		}
	}

	return expanded
}

// currentToken returns the in-memory canvas token the bridge built.
func currentToken(r *web.Request) *models.PersonalAccessToken {
	return middleware.CurrentAPIToken(r.Context())
}

func parseTeamID(value string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
}

// a20TeamID returns the team of the canvas token the bridge built.
func a20TeamID(r *web.Request) (int64, bool) {
	token := currentToken(r)
	if token == nil {
		return 0, false
	}
	id, err := parseTeamID(token.TeamID)

	return id, err == nil
}

// a20Unauthorized is the 403 of a failed $this->authorize call.
func a20Unauthorized() *web.Response {
	return a20Message(403, "This action is unauthorized.")
}

const (
	// a20UpdateDatabaseDenied is DatabasePolicy::update's text, for the tag links.
	a20UpdateDatabaseDenied = "You need at least admin or owner permissions to update this database."
	// a20GenericDenied is what the exception handler says for a policy that
	// returns false, as manageEnvironment does for the shared variable links.
	a20GenericDenied = "You are not authorized to perform this action."
)

// a20ResourceUnauthorized is the 403 of authorize() on a resource. The
// exception handler returns a policy text with the Unauthorized error to a JSON
// caller; the instance database is the denial the canvas checks beyond the
// grants.
func a20ResourceUnauthorized(resource a20IndexedResource, message string) *web.Response {
	if !a20IsInstanceDatabase(resource) {
		return a20Unauthorized()
	}

	return web.JSON(map[string]any{"message": message, "error": "Unauthorized"}).WithStatus(403)
}
