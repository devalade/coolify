package security

import (
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// u17ScopeCatalog is everything the scope picker and the token list need about
// the projects, environments, and resources of the team.
type u17ScopeCatalog struct {
	Labels  map[string]string
	Options []U17ScopeOption
}

type u17ScopeEnvironment struct {
	ID        int64  `db:"id"`
	UUID      string `db:"uuid"`
	Name      string `db:"name"`
	ProjectID int64  `db:"project_id"`
}

type u17ScopeResource struct {
	UUID          string `db:"uuid"`
	Name          string `db:"name"`
	EnvironmentID int64  `db:"environment_id"`
}

// u17BuildScopeCatalog lists the scopes the signed-in member may hand to a
// token. A project or environment is selectable only when the member has read
// access to all of it, because a token cannot have more access than its owner.
func u17BuildScopeCatalog(r *web.Request, user *models.User, teamID int64) (*u17ScopeCatalog, error) {
	catalog := &u17ScopeCatalog{
		Labels:  map[string]string{},
		Options: []U17ScopeOption{},
	}

	projects, err := models.ProjectsOfTeam(teamID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}
	projectNames := make(map[int64]string, len(projects))
	projectUUIDs := make(map[int64]string, len(projects))
	projectIDs := make([]int64, 0, len(projects))
	for _, project := range projects {
		projectNames[project.ID] = project.Name
		projectUUIDs[project.ID] = project.UUID
		projectIDs = append(projectIDs, project.ID)
		catalog.Labels["project:"+project.UUID] = project.Name
	}

	environments := []u17ScopeEnvironment{}
	if len(projectIDs) > 0 {
		rows, err := db.Table("environments").
			WhereIn("project_id", projectIDs).
			OrderBy("name").
			Get[u17ScopeEnvironment](r)
		if err != nil {
			return nil, fmt.Errorf("list the environments of team %d: %w", teamID, err)
		}
		environments = rows
	}
	environmentPaths := make(map[int64]string, len(environments))
	environmentProjects := make(map[int64]int64, len(environments))
	for _, environment := range environments {
		path := projectNames[environment.ProjectID] + " / " + environment.Name
		environmentPaths[environment.ID] = path
		environmentProjects[environment.ID] = environment.ProjectID
		catalog.Labels["environment:"+environment.UUID] = path
	}

	resources := []u17ScopeResource{}
	if len(environments) > 0 {
		environmentIDs := make([]int64, 0, len(environments))
		for _, environment := range environments {
			environmentIDs = append(environmentIDs, environment.ID)
		}
		for _, table := range policies.ResourceTables() {
			rows, err := db.Table(table.Table).
				WhereIn("environment_id", environmentIDs).
				Get[u17ScopeResource](r)
			if err != nil {
				return nil, fmt.Errorf("list the %s of team %d: %w", table.Table, teamID, err)
			}
			resources = append(resources, rows...)
		}
	}
	resourceLabels := make(map[int64]map[string]string, len(environments))
	for _, resource := range resources {
		label := environmentPaths[resource.EnvironmentID] + " / " + resource.Name
		catalog.Labels["resource:"+resource.UUID] = label
		if resourceLabels[resource.EnvironmentID] == nil {
			resourceLabels[resource.EnvironmentID] = map[string]string{}
		}
		resourceLabels[resource.EnvironmentID][resource.UUID] = resource.Name
	}

	var layer *policies.AccessGrants
	resolver := policies.NewResolver(r)
	grants, unrestricted, member, err := resolver.MemberGrants(r, user, teamID)
	if err != nil {
		return nil, fmt.Errorf("read the grants of user %d in team %d: %w", user.ID, teamID, err)
	}
	if !member {
		return catalog, nil
	}
	if !unrestricted {
		resolved, err := resolver.Resolve(r, teamID, grants)
		if err != nil {
			return nil, fmt.Errorf("resolve the grants of user %d: %w", user.ID, err)
		}
		layer = &resolved
	}

	options := []U17ScopeOption{}
	for _, project := range projects {
		projectID := project.ID
		if layer != nil && !layer.Allows(policies.LevelRead, &projectID, nil, nil) {
			continue
		}
		options = append(options, U17ScopeOption{Value: "project:" + project.UUID, Label: project.Name})
	}
	for _, environment := range environments {
		projectID := environment.ProjectID
		environmentID := environment.ID
		if layer != nil && !layer.Allows(policies.LevelRead, &projectID, &environmentID, nil) {
			continue
		}
		options = append(options, U17ScopeOption{
			Value:   "environment:" + environment.UUID,
			Label:   environmentPaths[environment.ID],
			Parents: []string{"project:" + projectUUIDs[environment.ProjectID]},
		})
	}
	for _, resource := range resources {
		projectID := environmentProjects[resource.EnvironmentID]
		environmentID := resource.EnvironmentID
		if layer != nil && !layer.Allows(policies.LevelRead, &projectID, &environmentID, nil) {
			continue
		}
		projectUUID := projectUUIDs[projectID]
		var environmentUUID string
		for _, environment := range environments {
			if environment.ID == resource.EnvironmentID {
				environmentUUID = environment.UUID

				break
			}
		}
		options = append(options, U17ScopeOption{
			Value: "resource:" + resource.UUID,
			Label: environmentPaths[resource.EnvironmentID] + " / " + resource.Name,
			Parents: []string{
				"project:" + projectUUID,
				"environment:" + environmentUUID,
			},
		})
	}
	sort.SliceStable(options, func(i, j int) bool {
		return strings.ToLower(options[i].Label) < strings.ToLower(options[j].Label)
	})
	catalog.Options = options

	return catalog, nil
}

// u17WithoutCoveredScopes drops the scopes that a selected parent already
// includes, so a project and one of its environments are stored once.
func u17WithoutCoveredScopes(selected []string, options []U17ScopeOption) []string {
	parents := make(map[string][]string, len(options))
	for _, option := range options {
		parents[option.Value] = option.Parents
	}

	kept := make([]string, 0, len(selected))
	for _, value := range selected {
		covered := false
		for _, parent := range parents[value] {
			if containsString(selected, parent) {
				covered = true

				break
			}
		}
		if !covered {
			kept = append(kept, value)
		}
	}

	return kept
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
