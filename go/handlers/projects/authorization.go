package projects

import (
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

// a02Level is an access level, as App\Enums\AccessLevel stores it.
type a02Level string

const (
	a02LevelRead          a02Level = "read"
	a02LevelReadSensitive a02Level = "read:sensitive"
	a02LevelDeploy        a02Level = "deploy"
	a02LevelWrite         a02Level = "write"
	a02LevelDelete        a02Level = "delete"
	a02LevelRoot          a02Level = "root"
)

// includes returns the levels this level also gives, as AccessLevel::includes does.
func (l a02Level) includes() []a02Level {
	switch l {
	case a02LevelRoot:
		return []a02Level{a02LevelRead, a02LevelReadSensitive, a02LevelDeploy, a02LevelWrite, a02LevelDelete, a02LevelRoot}
	case a02LevelWrite:
		return []a02Level{a02LevelWrite, a02LevelDeploy, a02LevelReadSensitive, a02LevelRead}
	case a02LevelDelete:
		return []a02Level{a02LevelDelete, a02LevelRead}
	case a02LevelDeploy:
		return []a02Level{a02LevelDeploy, a02LevelRead}
	case a02LevelReadSensitive:
		return []a02Level{a02LevelReadSensitive, a02LevelRead}
	case a02LevelRead:
		return []a02Level{a02LevelRead}
	}

	return nil
}

// a02Grants are the grants of one member in one team, with the levels each
// scope gives. A token without scopes adds no layer, and the ability middleware
// already checked the token's abilities.
type a02Grants struct {
	unrestricted bool
	team         map[a02Level]bool
	projects     map[string]map[a02Level]bool
	environments map[string]map[a02Level]bool
}

// a02StoredGrant is one grant as team_user.access stores it.
type a02StoredGrant struct {
	Scope  string   `json:"scope"`
	UUID   *string  `json:"uuid"`
	Levels []string `json:"levels"`
}

type a02Membership struct {
	Role   models.Role                `db:"role"`
	Access *db.JSON[[]a02StoredGrant] `db:"access"`
}

// a02CanAccessProject reports whether the user holds level on the project.
func a02CanAccessProject(r *web.Request, project *models.Project, level a02Level) (bool, error) {
	grants, member, err := a02GrantsFor(r, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted {
		return true, nil
	}

	return grants.allowsProject(project.UUID, level), nil
}

// a02CanAccessEnvironment reports whether the user holds level on the
// environment, directly or through its project or the team.
func a02CanAccessEnvironment(r *web.Request, project *models.Project, environment *models.Environment, level a02Level) (bool, error) {
	grants, member, err := a02GrantsFor(r, project.TeamID)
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

// a02CanOpenProject reports whether the user may open the project: the whole
// team is granted, or the project, or an environment inside it.
func a02CanOpenProject(r *web.Request, project *models.Project) (bool, error) {
	grants, member, err := a02GrantsFor(r, project.TeamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted || len(grants.team) > 0 {
		return true, nil
	}
	if _, granted := grants.projects[project.UUID]; granted {
		return true, nil
	}

	environments, err := db.Table("environments").WhereEq("project_id", project.ID).Pluck[string](r, "uuid")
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

// a02CanCreateProject reports whether the user may create a project in the
// team, which needs a write grant on the whole team.
func a02CanCreateProject(r *web.Request, teamID int64) (bool, error) {
	grants, member, err := a02GrantsFor(r, teamID)
	if err != nil || !member {
		return false, err
	}
	if grants.unrestricted {
		return true, nil
	}

	return grants.team[a02LevelWrite], nil
}

// a02GrantsFor reads the member's grants in the team. A member without stored
// grants keeps the old behavior: read on the whole team.
func a02GrantsFor(r *web.Request, teamID int64) (a02Grants, bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a02Grants{}, false, nil
	}

	membership, err := db.Table("team_user").
		WhereEq("user_id", user.ID).
		WhereEq("team_id", teamID).
		First[a02Membership](r)
	if db.IsNotFound(err) {
		return a02Grants{}, false, nil
	}
	if err != nil {
		return a02Grants{}, false, fmt.Errorf("load the membership of user %d in team %d: %w", user.ID, teamID, err)
	}

	if membership.Role.IsAdmin() {
		return a02Grants{unrestricted: true}, true, nil
	}

	grants := a02Grants{
		team:         map[a02Level]bool{},
		projects:     map[string]map[a02Level]bool{},
		environments: map[string]map[a02Level]bool{},
	}
	if membership.Access == nil {
		grants.team = a02Expand([]string{string(a02LevelRead)})

		return grants, true, nil
	}

	for _, stored := range membership.Access.V {
		levels := a02Expand(stored.Levels)
		if len(levels) == 0 {
			continue
		}
		switch stored.Scope {
		case "team":
			for level := range levels {
				grants.team[level] = true
			}
		case "project", "environment":
			if stored.UUID == nil || *stored.UUID == "" {
				continue
			}
			target := grants.projects
			if stored.Scope == "environment" {
				target = grants.environments
			}
			if target[*stored.UUID] == nil {
				target[*stored.UUID] = map[a02Level]bool{}
			}
			for level := range levels {
				target[*stored.UUID][level] = true
			}
		}
	}

	return grants, true, nil
}

// allowsProject reports whether the team or the project grants give level.
func (g a02Grants) allowsProject(uuid string, level a02Level) bool {
	return g.team[level] || g.projects[uuid][level]
}

// a02Expand turns stored level names into the levels they include, ignoring
// unknown names as AccessLevel::parseMany does.
func a02Expand(levels []string) map[a02Level]bool {
	expanded := map[a02Level]bool{}
	for _, name := range levels {
		for _, included := range a02Level(name).includes() {
			expanded[included] = true
		}
	}

	return expanded
}
