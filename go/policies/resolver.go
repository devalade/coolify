package policies

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

// Resolver decides what a user, and the API token of the current request, can
// see and do. Owners and admins of a team have full access there. A member has
// the grants on their team_user row; a member without stored grants keeps the
// old behavior (team-wide read). A token with scopes adds a second layer: both
// layers must allow an action.
type Resolver struct {
	token *models.PersonalAccessToken
	// explicitToken is set when WithToken named the token, so the resolver
	// does not read the signed-in user of a context that has no auth guard.
	explicitToken       bool
	environmentProjects map[int64]*environmentLocation
}

// environmentLocation is the team and project of one environment.
type environmentLocation struct {
	teamID    int64
	projectID int64
}

// NewResolver returns a resolver for the token stored in ctx, if any.
func NewResolver(ctx context.Context) *Resolver {
	token, explicit := tokenFrom(ctx)

	return &Resolver{
		token:               token,
		explicitToken:       explicit,
		environmentProjects: map[int64]*environmentLocation{},
	}
}

type tokenContextKey struct{}

// WithToken returns ctx carrying token as the API token the resolver uses as
// its second layer. An HTTP request already carries the token that
// APIAuthenticate accepted, so this is for callers outside a request, such as
// a job or a test.
func WithToken(ctx context.Context, token *models.PersonalAccessToken) context.Context {
	return context.WithValue(ctx, tokenContextKey{}, token)
}

func tokenFrom(ctx context.Context) (*models.PersonalAccessToken, bool) {
	if token, ok := ctx.Value(tokenContextKey{}).(*models.PersonalAccessToken); ok {
		return token, true
	}

	return middleware.CurrentAPIToken(ctx), false
}

// ResourceTable is one table that holds a resource of an environment.
// Additional marks the applications table, which also reaches a server through
// additional_destinations.
type ResourceTable struct {
	Table      string
	Additional bool
}

// DefaultMemberGrants are the levels a member without stored grants has.
func DefaultMemberGrants() []Grant {
	return []Grant{TeamGrant(LevelRead)}
}

// MemberGrants reads the grants of the member's team_user row. unrestricted
// reports whether the member is an admin or owner, who has no limits in the
// team. member reports whether the user belongs to the team at all.
func (r *Resolver) MemberGrants(ctx context.Context, user *models.User, teamID int64) (grants []Grant, unrestricted bool, member bool, err error) {
	row, err := db.Table("team_user").
		Where("user_id", "=", user.ID).
		Where("team_id", "=", teamID).
		First[m17Membership](ctx)
	if db.IsNotFound(err) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, fmt.Errorf("load the membership of user %d in team %d: %w", user.ID, teamID, err)
	}

	if row.Role.IsAdmin() {
		return nil, true, true, nil
	}
	if row.Access == nil {
		return DefaultMemberGrants(), false, true, nil
	}

	return GrantsFromStored(row.Access.V), false, true, nil
}

// TokenGrants turns the token scopes into grants, holding the levels of the
// token abilities. limited reports whether the token is limited to scopes: a
// token without scopes adds no second layer.
func TokenGrants(token *models.PersonalAccessToken) (grants []Grant, limited bool) {
	if token.Scopes == nil {
		return nil, false
	}

	var abilities []string
	if token.Abilities != nil {
		abilities = token.Abilities.V
	}
	levels := ParseLevels(abilities)

	for _, scope := range token.Scopes.V {
		parsed, ok := ParseScope(scope.Scope)
		if !ok || (parsed != ScopeTeam && scope.UUID == "") {
			continue
		}
		grant := Grant{Scope: parsed, Levels: levels}
		if parsed != ScopeTeam {
			uuid := scope.UUID
			grant.UUID = &uuid
		}
		grants = append(grants, grant)
	}

	return grants, true
}

// m17Membership is the part of a team_user row the resolver reads.
type m17Membership struct {
	Role   models.Role             `db:"role"`
	Access *db.JSON[[]StoredGrant] `db:"access"`
}

// LayersFor returns the access layers of the user (and the request's token) in
// the team. An admin or owner has no layer, because nothing limits them.
func (r *Resolver) LayersFor(ctx context.Context, user *models.User, teamID int64) ([]AccessGrants, bool, error) {
	memberGrants, unrestricted, member, err := r.MemberGrants(ctx, user, teamID)
	if err != nil {
		return nil, false, err
	}
	if !member {
		return nil, false, nil
	}

	layers := make([]AccessGrants, 0, 2)
	if !unrestricted {
		layer, err := r.Resolve(ctx, teamID, memberGrants)
		if err != nil {
			return nil, false, err
		}
		layers = append(layers, layer)
	}

	if r.tokenApplies(ctx, user) {
		if tokenTeamID, ok := m17ParseTeamID(r.token.TeamID); ok && tokenTeamID == teamID {
			if grants, limited := TokenGrants(r.token); limited {
				layer, err := r.Resolve(ctx, teamID, grants)
				if err != nil {
					return nil, false, err
				}
				layers = append(layers, layer)
			}
		}
	}

	return layers, true, nil
}

// tokenApplies reports whether the token of the resolver limits user. The
// token of the request belongs to the signed-in user, so a check for another
// user never sees it.
func (r *Resolver) tokenApplies(ctx context.Context, user *models.User) bool {
	if r.token == nil {
		return false
	}
	if r.explicitToken {
		return true
	}
	current := models.CurrentUser(ctx)

	return current == nil || current.ID == user.ID
}

// AllowsProject reports whether the user (and the current token) holds level
// on the project.
func (r *Resolver) AllowsProject(ctx context.Context, user *models.User, level AccessLevel, project *models.Project) (bool, error) {
	projectID := project.ID

	return r.allows(ctx, user, level, project.TeamID, &projectID, nil, nil)
}

// AllowsEnvironment reports whether the user (and the current token) holds
// level on the environment, directly or through its project or the team.
func (r *Resolver) AllowsEnvironment(ctx context.Context, user *models.User, level AccessLevel, environment *models.Environment) (bool, error) {
	environmentID := environment.ID

	return r.allows(ctx, user, level, 0, nil, &environmentID, nil)
}

// AllowsResource reports whether the user (and the current token) holds level
// on a resource of an environment.
func (r *Resolver) AllowsResource(ctx context.Context, user *models.User, level AccessLevel, resource models.Resource) (bool, error) {
	environmentID := resource.ResourceEnvironmentID()
	if environmentID == 0 {
		return false, nil
	}
	uuid := resource.ResourceUUID()

	return r.allows(ctx, user, level, 0, nil, &environmentID, &uuid)
}

func (r *Resolver) allows(ctx context.Context, user *models.User, level AccessLevel, teamID int64, projectID *int64, environmentID *int64, resourceUUID *string) (bool, error) {
	if environmentID != nil {
		location, err := r.locateEnvironment(ctx, *environmentID)
		if err != nil {
			return false, err
		}
		if location == nil {
			return false, nil
		}
		teamID = location.teamID
		projectID = &location.projectID
	}

	layers, member, err := r.LayersFor(ctx, user, teamID)
	if err != nil || !member {
		return false, err
	}

	for _, layer := range layers {
		if !layer.Allows(level, projectID, environmentID, resourceUUID) {
			return false, nil
		}
	}

	return true, nil
}

// CanOpenProject reports whether the user can open the project: it is granted,
// or it contains a granted environment or resource. Opening shows only the
// children the user can see.
func (r *Resolver) CanOpenProject(ctx context.Context, user *models.User, project *models.Project) (bool, error) {
	layers, member, err := r.LayersFor(ctx, user, project.TeamID)
	if err != nil || !member {
		return false, err
	}

	for _, layer := range layers {
		if layer.CoversWholeTeam() {
			continue
		}
		if !slices.Contains(layer.VisibleProjectIDs(), project.ID) {
			return false, nil
		}
	}

	return true, nil
}

// CanOpenEnvironment reports whether the user can open the environment: it is
// granted, or a resource inside it is granted.
func (r *Resolver) CanOpenEnvironment(ctx context.Context, user *models.User, environment *models.Environment) (bool, error) {
	location, err := r.locateEnvironment(ctx, environment.ID)
	if err != nil || location == nil {
		return false, err
	}

	layers, member, err := r.LayersFor(ctx, user, location.teamID)
	if err != nil || !member {
		return false, err
	}

	for _, layer := range layers {
		if layer.CoversWholeTeam() {
			continue
		}
		if !slices.Contains(layer.VisibleEnvironmentIDs(), environment.ID) {
			return false, nil
		}
	}

	return true, nil
}

// CoversWholeTeam reports whether the user (and the current token) can act on
// the whole team, not only on some projects.
func (r *Resolver) CoversWholeTeam(ctx context.Context, user *models.User, teamID int64) (bool, error) {
	layers, _, err := r.LayersFor(ctx, user, teamID)
	if err != nil {
		return false, err
	}

	for _, layer := range layers {
		if !layer.CoversWholeTeam() {
			return false, nil
		}
	}

	return true, nil
}

// AllowsTeamWide reports whether the user (and the current token) has level on
// the whole team, for actions without a target inside the team, such as
// creating a project.
func (r *Resolver) AllowsTeamWide(ctx context.Context, user *models.User, level AccessLevel, teamID int64) (bool, error) {
	layers, member, err := r.LayersFor(ctx, user, teamID)
	if err != nil || !member {
		return false, err
	}

	for _, layer := range layers {
		if !layer.Allows(level, nil, nil, nil) {
			return false, nil
		}
	}

	return true, nil
}

// AllowsOnServer reports whether the user (and the current token) has level on
// at least one resource that runs on the server, as its main destination or as
// an additional server of an application.
func (r *Resolver) AllowsOnServer(ctx context.Context, user *models.User, level AccessLevel, server *models.Server) (bool, error) {
	layers, member, err := r.LayersFor(ctx, user, server.TeamID)
	if err != nil || !member {
		return false, err
	}
	if len(layers) == 0 {
		return true, nil
	}

	environmentProjects, err := r.teamEnvironmentProjects(ctx, server.TeamID)
	if err != nil {
		return false, err
	}
	if len(environmentProjects) == 0 {
		return false, nil
	}

	environmentIDs := make([]int64, 0, len(environmentProjects))
	for id := range environmentProjects {
		environmentIDs = append(environmentIDs, id)
	}

	for _, table := range ResourceTables() {
		resources, err := r.resourcesOnServer(ctx, table, environmentIDs, server.ID)
		if err != nil {
			return false, err
		}
		for _, resource := range resources {
			projectID := environmentProjects[resource.EnvironmentID]
			environmentID := resource.EnvironmentID
			uuid := resource.UUID

			allowed := true
			for _, layer := range layers {
				if !layer.Allows(level, &projectID, &environmentID, &uuid) {
					allowed = false
					break
				}
			}
			if allowed {
				return true, nil
			}
		}
	}

	return false, nil
}

// UserHolds reports whether the user has every level of every grant, at that
// scope or above it. A token can never get more access than the user who owns
// it.
func (r *Resolver) UserHolds(ctx context.Context, user *models.User, teamID int64, grants []Grant) (bool, error) {
	memberGrants, unrestricted, _, err := r.MemberGrants(ctx, user, teamID)
	if err != nil {
		return false, err
	}
	if unrestricted {
		return true, nil
	}

	layer, err := r.Resolve(ctx, teamID, memberGrants)
	if err != nil {
		return false, err
	}

	for _, grant := range grants {
		projectID, environmentID, resourceUUID, located, err := r.locateScope(ctx, teamID, grant)
		if err != nil {
			return false, err
		}
		if !located {
			return false, nil
		}

		for _, level := range grant.Levels {
			if !layer.Allows(level, projectID, environmentID, resourceUUID) {
				return false, nil
			}
		}
	}

	return true, nil
}

// Resolve turns grants into the IDs of the team's projects, environments, and
// resources they cover. Grants that point outside the team are dropped.
func (r *Resolver) Resolve(ctx context.Context, teamID int64, grants []Grant) (AccessGrants, error) {
	teamLevels := map[AccessLevel]bool{}
	byScope := map[AccessScope]map[string]map[AccessLevel]bool{
		ScopeProject:     {},
		ScopeEnvironment: {},
		ScopeResource:    {},
	}

	for _, grant := range grants {
		if len(grant.Levels) == 0 {
			continue
		}
		if grant.Scope == ScopeTeam {
			for level := range expandLevels(grant.Levels) {
				teamLevels[level] = true
			}
			continue
		}
		if grant.UUID == nil {
			continue
		}

		key := *grant.UUID
		if byScope[grant.Scope][key] == nil {
			byScope[grant.Scope][key] = map[AccessLevel]bool{}
		}
		for level := range expandLevels(grant.Levels) {
			byScope[grant.Scope][key][level] = true
		}
	}

	result := AccessGrants{
		teamLevels:           teamLevels,
		projectLevels:        map[int64]map[AccessLevel]bool{},
		environmentLevels:    map[int64]map[AccessLevel]bool{},
		resourceLevels:       map[string]map[AccessLevel]bool{},
		environmentProjects:  map[int64]int64{},
		resourceEnvironments: map[string]int64{},
	}

	if len(byScope[ScopeProject]) > 0 {
		projects, err := r.projectsByUUID(ctx, teamID, mapKeys(byScope[ScopeProject]))
		if err != nil {
			return result, err
		}
		projectIDs := make([]int64, 0, len(projects))
		for _, project := range projects {
			result.projectLevels[project.ID] = byScope[ScopeProject][project.UUID]
			projectIDs = append(projectIDs, project.ID)
		}

		if len(projectIDs) > 0 {
			environmentIDs, err := db.Table("environments").
				WhereIn("project_id", projectIDs).
				Pluck[int64](ctx, "id")
			if err != nil {
				return result, fmt.Errorf("list the environments of granted projects: %w", err)
			}
			result.projectEnvironmentIDs = environmentIDs
		}
	}

	teamEnvironments, err := r.teamEnvironmentProjects(ctx, teamID)
	if err != nil {
		return result, err
	}

	if len(byScope[ScopeEnvironment]) > 0 {
		uuids := mapKeys(byScope[ScopeEnvironment])
		environments, err := db.Table("environments").
			Select("environments.id", "environments.uuid", "environments.project_id").
			Join("projects", "projects.id", "=", "environments.project_id").
			WhereEq("projects.team_id", teamID).
			WhereIn("environments.uuid", uuids).
			Get[m17EnvironmentRow](ctx)
		if err != nil {
			return result, fmt.Errorf("list the granted environments of team %d: %w", teamID, err)
		}
		for _, environment := range environments {
			result.environmentLevels[environment.ID] = byScope[ScopeEnvironment][environment.UUID]
			result.environmentProjects[environment.ID] = environment.ProjectID
		}
	}

	resourceUUIDs := mapKeys(byScope[ScopeResource])
	if len(resourceUUIDs) > 0 {
		environmentIDs := make([]int64, 0, len(teamEnvironments))
		for id := range teamEnvironments {
			environmentIDs = append(environmentIDs, id)
		}

		for _, table := range ResourceTables() {
			rows, err := db.Table(table.Table).
				Select("uuid", "environment_id").
				WhereIn("uuid", resourceUUIDs).
				WhereIn("environment_id", environmentIDs).
				Get[m17ResourceRow](ctx)
			if err != nil {
				return result, fmt.Errorf("list the granted resources of %s: %w", table.Table, err)
			}
			for _, row := range rows {
				result.resourceLevels[row.UUID] = byScope[ScopeResource][row.UUID]
				result.resourceEnvironments[row.UUID] = row.EnvironmentID
				result.environmentProjects[row.EnvironmentID] = teamEnvironments[row.EnvironmentID]
			}
		}
	}

	return result, nil
}

type m17EnvironmentRow struct {
	ID        int64  `db:"id"`
	UUID      string `db:"uuid"`
	ProjectID int64  `db:"project_id"`
}

type m17ResourceRow struct {
	UUID          string `db:"uuid"`
	EnvironmentID int64  `db:"environment_id"`
	ID            int64  `db:"id"`
}

type m17ProjectRow struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
}

// CurrentLayers returns the layers of the authenticated user and token in the
// current team, for list queries. The token team comes first: the canvas API
// runs with the session, but its token is for the canvas team.
func CurrentLayers(r *web.Request) ([]AccessGrants, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, nil
	}

	teamID, ok, err := CurrentTeamID(r, user)
	if err != nil || !ok {
		return nil, err
	}

	resolver := NewResolver(r.Context())
	layers, member, err := resolver.LayersFor(r.Context(), user, teamID)
	if err != nil || !member {
		return nil, err
	}

	return layers, nil
}

// CurrentTeamID returns the team the request works in: the team in the session
// when the user belongs to it, else the team of the API token, as
// User::currentTeam() reads it.
func CurrentTeamID(r *web.Request, user *models.User) (int64, bool, error) {
	if sessionTeam, ok := sessionTeamID(r); ok {
		role, err := user.RoleInTeam(r.Context(), sessionTeam)
		if err != nil {
			return 0, false, err
		}
		if role != "" {
			return sessionTeam, true, nil
		}
	}

	if token := middleware.CurrentAPIToken(r.Context()); token != nil {
		if teamID, ok := m17ParseTeamID(token.TeamID); ok {
			role, err := user.RoleInTeam(r.Context(), teamID)
			if err != nil {
				return 0, false, err
			}
			if role != "" {
				return teamID, true, nil
			}
		}
	}

	return 0, false, nil
}

// sessionTeamID reads the id of the team the PHP application stores under the
// session key currentTeam.
func sessionTeamID(r *web.Request) (int64, bool) {
	team, ok := r.Session().Value[map[string]any]("currentTeam")
	if !ok {
		return 0, false
	}

	switch id := team["id"].(type) {
	case float64:
		return int64(id), true
	case int64:
		return id, true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
		if err == nil {
			return parsed, true
		}
	}

	return 0, false
}

func (r *Resolver) locateEnvironment(ctx context.Context, environmentID int64) (*environmentLocation, error) {
	if location, ok := r.environmentProjects[environmentID]; ok {
		return location, nil
	}

	row, err := db.Table("environments").
		Select("environments.id", "environments.project_id", "projects.team_id").
		Join("projects", "projects.id", "=", "environments.project_id").
		WhereEq("environments.id", environmentID).
		First[m17EnvironmentLocationRow](ctx)
	if db.IsNotFound(err) {
		r.environmentProjects[environmentID] = nil
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the project of environment %d: %w", environmentID, err)
	}

	location := &environmentLocation{teamID: row.TeamID, projectID: row.ProjectID}
	r.environmentProjects[environmentID] = location

	return location, nil
}

type m17EnvironmentLocationRow struct {
	ID        int64 `db:"id"`
	ProjectID int64 `db:"project_id"`
	TeamID    int64 `db:"team_id"`
}

// locateScope resolves the project, environment, and resource a grant points
// at, as AccessResolver::locateScope does for a one-grant layer.
func (r *Resolver) locateScope(ctx context.Context, teamID int64, grant Grant) (*int64, *int64, *string, bool, error) {
	if grant.Scope == ScopeTeam {
		return nil, nil, nil, true, nil
	}

	layer, err := r.Resolve(ctx, teamID, []Grant{{Scope: grant.Scope, UUID: grant.UUID, Levels: []AccessLevel{LevelRead}}})
	if err != nil {
		return nil, nil, nil, false, err
	}

	var projectID *int64
	if ids := layer.VisibleProjectIDs(); len(ids) > 0 {
		projectID = &ids[0]
	}

	switch grant.Scope {
	case ScopeProject:
		return projectID, nil, nil, projectID != nil, nil
	case ScopeEnvironment:
		var environmentID *int64
		if ids := layer.FullEnvironmentIDs(); len(ids) > 0 {
			environmentID = &ids[0]
		}

		return projectID, environmentID, nil, environmentID != nil, nil
	case ScopeResource:
		var environmentID *int64
		if ids := layer.VisibleEnvironmentIDs(); len(ids) > 0 {
			environmentID = &ids[0]
		}
		uuid := grant.UUID

		return projectID, environmentID, uuid, len(layer.ResourceUUIDs()) > 0, nil
	}

	return nil, nil, nil, false, nil
}

// teamEnvironmentProjects maps the ID of every environment of the team to the
// ID of its project.
func (r *Resolver) teamEnvironmentProjects(ctx context.Context, teamID int64) (map[int64]int64, error) {
	rows, err := db.Table("environments").
		Select("environments.id", "environments.project_id").
		Join("projects", "projects.id", "=", "environments.project_id").
		WhereEq("projects.team_id", teamID).
		Get[m17TeamEnvironmentRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the environments of team %d: %w", teamID, err)
	}

	projects := make(map[int64]int64, len(rows))
	for _, row := range rows {
		projects[row.ID] = row.ProjectID
	}

	return projects, nil
}

type m17TeamEnvironmentRow struct {
	ID        int64 `db:"id"`
	ProjectID int64 `db:"project_id"`
}

func (r *Resolver) projectsByUUID(ctx context.Context, teamID int64, uuids []string) ([]m17ProjectRow, error) {
	projects, err := db.Table("projects").
		Select("id", "uuid").
		WhereEq("team_id", teamID).
		WhereIn("uuid", uuids).
		Get[m17ProjectRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the granted projects of team %d: %w", teamID, err)
	}

	return projects, nil
}

// resourcesOnServer lists the resources that run on the server: in one of its
// destinations, or on an additional destination of an application.
func (r *Resolver) resourcesOnServer(ctx context.Context, table ResourceTable, environmentIDs []int64, serverID int64) ([]m17ResourceRow, error) {
	query := db.Table(table.Table).
		Select("uuid", "environment_id").
		WhereIn("environment_id", environmentIDs).
		WhereNull("deleted_at").
		WhereGroup(func(conditions *db.Query) *db.Query {
			conditions = conditions.
				WhereGroup(func(destination *db.Query) *db.Query {
					return destination.
						WhereEq("destination_type", models.StandaloneDockerMorphName).
						WhereIn("destination_id", db.Table("standalone_dockers").Select("id").WhereEq("server_id", serverID))
				}).
				OrWhereGroup(func(destination *db.Query) *db.Query {
					return destination.
						WhereEq("destination_type", models.SwarmDockerMorphName).
						WhereIn("destination_id", db.Table("swarm_dockers").Select("id").WhereEq("server_id", serverID))
				})

			if table.Additional {
				conditions = conditions.OrWhereRaw(
					"id in (select application_id from additional_destinations where server_id = ?)", serverID)
			}

			return conditions
		})

	resources, err := query.Get[m17ResourceRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the resources of %s on server %d: %w", table.Table, serverID, err)
	}

	return resources, nil
}

func m17ParseTeamID(value string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)

	return id, err == nil
}

func mapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	return keys
}
