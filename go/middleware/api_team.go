package middleware

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

const (
	// InvalidTokenMessage answers a token whose team is missing, is not a team
	// of its owner, or whose owner no longer exists.
	InvalidTokenMessage = "Invalid token."
	// ExceedsAccessMessage answers a token that grants more than its owner can
	// do in the team.
	ExceedsAccessMessage = "This API token has more access than you have in this team. Revoke it and create a new token."
)

// APITokenTeam rejects a token whose team is not a team of its owner, and a
// token that grants more than its owner can do there, also after the owner
// lost access.
type APITokenTeam struct{}

// Handle answers 401 Invalid token when the token has no team of its owner,
// and 403 when the token outgrows the owner's access.
func (APITokenTeam) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r.Context())
	token := CurrentAPIToken(r.Context())
	if user == nil || token == nil {
		return web.Fail(invalidToken())
	}

	teamID, ok := tokenTeamID(token)
	if !ok {
		return web.Fail(invalidToken())
	}

	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(fmt.Errorf("load the role of user %d in team %d: %w", user.ID, teamID, err))
	}
	if role == "" {
		return web.Fail(invalidToken())
	}

	within, err := tokenWithinCreatorAccess(r.Context(), user, token, teamID, role)
	if err != nil {
		return web.Fail(err)
	}
	if !within {
		return web.Fail(&web.Error{Status: 403, Message: ExceedsAccessMessage})
	}

	return next(r)
}

func invalidToken() *web.Error {
	return &web.Error{Status: 401, Message: InvalidTokenMessage}
}

// tokenTeamID parses the team_id column, which is text. The root team is 0,
// so zero is a valid team and must not read as missing.
func tokenTeamID(token *models.PersonalAccessToken) (int64, bool) {
	value := strings.TrimSpace(token.TeamID)
	if value == "" {
		return 0, false
	}

	id, err := strconv.ParseInt(value, 10, 64)

	return id, err == nil
}

// tokenWithinCreatorAccess reports whether the token stays within what its
// owner may do in teamID. Owners and admins hold every level. A member must
// hold every token ability on every token scope, and may not hand out an
// ability that is not an access level (such as write:sensitive or *).
func tokenWithinCreatorAccess(ctx context.Context, user *models.User, token *models.PersonalAccessToken, teamID int64, role models.Role) (bool, error) {
	if role.IsAdmin() {
		return true, nil
	}

	levels, ok := parseAccessLevels(tokenAbilities(token))
	if !ok {
		return false, nil
	}

	member, unrestricted, err := memberGrants(ctx, user, teamID)
	if err != nil {
		return false, err
	}
	if unrestricted {
		return true, nil
	}

	return userHoldsTokenAccess(member, tokenGrants(token, levels)), nil
}

func tokenAbilities(token *models.PersonalAccessToken) []string {
	if token.Abilities == nil {
		return nil
	}

	return token.Abilities.V
}

// coversWholeTeam reports whether both the member and the token may work on
// the whole team, rather than on selected projects, environments, or
// resources. Endpoints that are not about a resource (servers, keys, settings)
// are team-level, so a limited token may not use them.
func coversWholeTeam(ctx context.Context, user *models.User, token *models.PersonalAccessToken, teamID int64) (bool, error) {
	member, unrestricted, err := memberGrants(ctx, user, teamID)
	if err != nil {
		return false, err
	}
	if !unrestricted && len(teamLevels(member)) == 0 {
		return false, nil
	}

	if token.Scopes == nil {
		return true, nil
	}
	for _, scope := range token.Scopes.V {
		if scope.Scope == "team" {
			return true, nil
		}
	}

	return false, nil
}

// accessLevel mirrors App\Enums\AccessLevel.
type accessLevel string

const (
	levelRead          accessLevel = "read"
	levelReadSensitive accessLevel = "read:sensitive"
	levelDeploy        accessLevel = "deploy"
	levelWrite         accessLevel = "write"
	levelDelete        accessLevel = "delete"
	levelRoot          accessLevel = "root"
)

// includes returns the levels this level also gives, as AccessLevel::includes
// does.
func (l accessLevel) includes() []accessLevel {
	switch l {
	case levelRoot:
		return []accessLevel{levelRead, levelReadSensitive, levelDeploy, levelWrite, levelDelete, levelRoot}
	case levelWrite:
		return []accessLevel{levelWrite, levelDeploy, levelReadSensitive, levelRead}
	case levelDelete:
		return []accessLevel{levelDelete, levelRead}
	case levelDeploy:
		return []accessLevel{levelDeploy, levelRead}
	case levelReadSensitive:
		return []accessLevel{levelReadSensitive, levelRead}
	case levelRead:
		return []accessLevel{levelRead}
	}

	return nil
}

// parseAccessLevels parses token abilities. It reports false when an ability
// is not an access level, which only owners and admins may hand out.
func parseAccessLevels(values []string) ([]accessLevel, bool) {
	levels := make([]accessLevel, 0, len(values))
	seen := make(map[string]bool, len(values))

	for _, value := range values {
		level := accessLevel(value)
		if len(level.includes()) == 0 {
			return nil, false
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		levels = append(levels, level)
	}

	return levels, true
}

// accessGrant is one scope (team, project, environment, or resource) and the
// levels it gives there.
type accessGrant struct {
	scope  string
	uuid   string
	levels []accessLevel
}

// storedGrant is a grant as team_user.access and personal_access_tokens.scopes
// store it.
type storedGrant struct {
	Scope  string   `json:"scope"`
	UUID   *string  `json:"uuid"`
	Levels []string `json:"levels"`
}

type membershipRow struct {
	Role   models.Role             `db:"role"`
	Access *db.JSON[[]storedGrant] `db:"access"`
}

// memberGrants returns the grants of the member, and true when they are
// unrestricted (an owner or an admin). A member without stored grants keeps
// the old behavior: read on the whole team.
func memberGrants(ctx context.Context, user *models.User, teamID int64) ([]accessGrant, bool, error) {
	membership, err := db.Table("team_user").
		Where("user_id", "=", user.ID).
		Where("team_id", "=", teamID).
		First[membershipRow](ctx)
	if db.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("load the membership of user %d in team %d: %w", user.ID, teamID, err)
	}

	if membership.Role.IsAdmin() {
		return nil, true, nil
	}
	if membership.Access == nil {
		return []accessGrant{{scope: "team", levels: []accessLevel{levelRead}}}, false, nil
	}

	return storedGrants(membership.Access.V), false, nil
}

func storedGrants(stored []storedGrant) []accessGrant {
	grants := make([]accessGrant, 0, len(stored))
	for _, grant := range stored {
		switch grant.Scope {
		case "team":
			grants = append(grants, accessGrant{scope: "team", levels: parseStoredLevels(grant.Levels)})
		case "project", "environment", "resource":
			if grant.UUID == nil || *grant.UUID == "" {
				continue
			}
			grants = append(grants, accessGrant{scope: grant.Scope, uuid: *grant.UUID, levels: parseStoredLevels(grant.Levels)})
		}
	}

	return grants
}

// parseStoredLevels ignores unknown levels, as AccessLevel::parseMany does for
// stored grants.
func parseStoredLevels(values []string) []accessLevel {
	levels := make([]accessLevel, 0, len(values))
	seen := make(map[string]bool, len(values))

	for _, value := range values {
		level := accessLevel(value)
		if len(level.includes()) == 0 || seen[value] {
			continue
		}
		seen[value] = true
		levels = append(levels, level)
	}

	return levels
}

// tokenGrants turns the token scopes into grants, or one team grant when the
// token has no scopes, as AccessResolver::tokenGrants does.
func tokenGrants(token *models.PersonalAccessToken, levels []accessLevel) []accessGrant {
	if token.Scopes == nil {
		return []accessGrant{{scope: "team", levels: levels}}
	}

	grants := make([]accessGrant, 0, len(token.Scopes.V))
	for _, scope := range token.Scopes.V {
		switch scope.Scope {
		case "team":
			grants = append(grants, accessGrant{scope: "team", levels: levels})
		case "project", "environment", "resource":
			if scope.UUID == "" {
				continue
			}
			grants = append(grants, accessGrant{scope: scope.Scope, uuid: scope.UUID, levels: levels})
		}
	}

	return grants
}

// userHoldsTokenAccess reports whether the member holds every level of every
// token grant. A grant on the same scope, or a team grant, covers it. The
// parent chain of an environment or resource needs the access resolver, so a
// narrow token is denied here until that port lands, which never grants more
// access than the member has.
func userHoldsTokenAccess(member []accessGrant, wanted []accessGrant) bool {
	team := teamLevels(member)

	for _, grant := range wanted {
		for _, level := range grant.levels {
			if team[level] {
				continue
			}
			if grant.scope == "team" {
				return false
			}
			if !memberGrantCovers(member, grant, level) {
				return false
			}
		}
	}

	return true
}

func memberGrantCovers(member []accessGrant, grant accessGrant, level accessLevel) bool {
	for _, held := range member {
		if held.scope != grant.scope || held.uuid != grant.uuid {
			continue
		}
		for _, included := range held.levels {
			for _, candidate := range included.includes() {
				if candidate == level {
					return true
				}
			}
		}
	}

	return false
}

// teamLevels expands the levels of every team-wide grant.
func teamLevels(grants []accessGrant) map[accessLevel]bool {
	levels := map[accessLevel]bool{}
	for _, grant := range grants {
		if grant.scope != "team" {
			continue
		}
		for _, level := range grant.levels {
			for _, included := range level.includes() {
				levels[included] = true
			}
		}
	}

	return levels
}
