// Package policies holds the authorization rules of Coolify: who may read,
// change, deploy, or delete a team, a project, a server, or a resource.
//
// The rules mirror App\Policies and App\Services\Access of the PHP application.
// A member of a team holds the access grants stored on the team_user row, and
// the API token of a request may narrow that access further. Owners and admins
// have every level in their team.
package policies

import "encoding/json"

// AccessLevel is the level a grant gives at a scope, as App\Enums\AccessLevel
// stores it.
type AccessLevel string

const (
	LevelRead          AccessLevel = "read"
	LevelReadSensitive AccessLevel = "read:sensitive"
	LevelDeploy        AccessLevel = "deploy"
	LevelWrite         AccessLevel = "write"
	LevelDelete        AccessLevel = "delete"
	LevelRoot          AccessLevel = "root"
)

// Levels lists every level from the least to the most powerful, as
// AccessLevel::cases does.
func Levels() []AccessLevel {
	return []AccessLevel{LevelRead, LevelReadSensitive, LevelDeploy, LevelWrite, LevelDelete, LevelRoot}
}

// Includes returns the levels this level also gives. Write includes
// ReadSensitive because a user who can change a resource can always read its
// secrets back through the compose file or a deploy.
func (l AccessLevel) Includes() []AccessLevel {
	switch l {
	case LevelRoot:
		return Levels()
	case LevelWrite:
		return []AccessLevel{LevelWrite, LevelDeploy, LevelReadSensitive, LevelRead}
	case LevelDelete:
		return []AccessLevel{LevelDelete, LevelRead}
	case LevelDeploy:
		return []AccessLevel{LevelDeploy, LevelRead}
	case LevelReadSensitive:
		return []AccessLevel{LevelReadSensitive, LevelRead}
	case LevelRead:
		return []AccessLevel{LevelRead}
	}

	return nil
}

// Label is the name the access pages show for the level.
func (l AccessLevel) Label() string {
	switch l {
	case LevelRead:
		return "Read"
	case LevelReadSensitive:
		return "Read secrets"
	case LevelDeploy:
		return "Deploy"
	case LevelWrite:
		return "Write"
	case LevelDelete:
		return "Delete"
	case LevelRoot:
		return "Full access"
	}

	return ""
}

// Description explains what the level allows on the access pages.
func (l AccessLevel) Description() string {
	switch l {
	case LevelRead:
		return "See resources, logs, and settings. Secrets stay hidden."
	case LevelReadSensitive:
		return "Also see environment variables and other secrets."
	case LevelDeploy:
		return "Deploy, start, stop, and restart."
	case LevelWrite:
		return "Change settings and create resources."
	case LevelDelete:
		return "Delete resources."
	case LevelRoot:
		return "Every level, with no limits."
	}

	return ""
}

// ParseLevels parses stored level or token ability strings, ignoring unknown
// values and repeats, as AccessLevel::parseMany does.
func ParseLevels(values []string) []AccessLevel {
	levels := make([]AccessLevel, 0, len(values))
	seen := make(map[AccessLevel]bool, len(values))

	for _, value := range values {
		level := AccessLevel(value)
		if len(level.Includes()) == 0 || seen[level] {
			continue
		}
		seen[level] = true
		levels = append(levels, level)
	}

	return levels
}

// AccessScope is what a grant points at: the whole team, a project, an
// environment, or one resource.
type AccessScope string

const (
	ScopeTeam        AccessScope = "team"
	ScopeProject     AccessScope = "project"
	ScopeEnvironment AccessScope = "environment"
	ScopeResource    AccessScope = "resource"
)

// ParseScope parses a stored scope name.
func ParseScope(value string) (AccessScope, bool) {
	switch scope := AccessScope(value); scope {
	case ScopeTeam, ScopeProject, ScopeEnvironment, ScopeResource:
		return scope, true
	}

	return "", false
}

// Grant is one access grant: a scope and the levels it gives there. Scopes
// point at records by UUID, so a grant never stores a raw foreign key. Members
// store grants as JSON on team_user.access and API tokens on
// personal_access_tokens.scopes.
type Grant struct {
	Scope  AccessScope
	UUID   *string
	Levels []AccessLevel
}

// TeamGrant is a grant on the whole team.
func TeamGrant(levels ...AccessLevel) Grant {
	return Grant{Scope: ScopeTeam, Levels: levels}
}

// StoredGrant is one grant as team_user.access stores it.
type StoredGrant struct {
	Scope  string   `json:"scope"`
	UUID   *string  `json:"uuid"`
	Levels []string `json:"levels"`
}

// GrantsFromStored turns stored grants into grants, dropping the entries that
// name no known scope or a scope without a UUID, as Grant::listFrom does.
func GrantsFromStored(stored []StoredGrant) []Grant {
	grants := make([]Grant, 0, len(stored))

	for _, item := range stored {
		scope, ok := ParseScope(item.Scope)
		if !ok {
			continue
		}

		var uuid *string
		if scope != ScopeTeam {
			if item.UUID == nil || *item.UUID == "" {
				continue
			}
			uuid = item.UUID
		}

		grants = append(grants, Grant{Scope: scope, UUID: uuid, Levels: ParseLevels(item.Levels)})
	}

	return grants
}

// ParseGrantsJSON parses the JSON text of a stored grant list.
func ParseGrantsJSON(raw string) []Grant {
	var stored []StoredGrant
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return nil
	}

	return GrantsFromStored(stored)
}

// Stored returns the grant as team_user.access stores it.
func (g Grant) Stored() StoredGrant {
	levels := make([]string, len(g.Levels))
	for index, level := range g.Levels {
		levels[index] = string(level)
	}

	return StoredGrant{Scope: string(g.Scope), UUID: g.UUID, Levels: levels}
}

// GrantsToStored turns grants back into their stored form.
func GrantsToStored(grants []Grant) []StoredGrant {
	stored := make([]StoredGrant, len(grants))
	for index, grant := range grants {
		stored[index] = grant.Stored()
	}

	return stored
}
