package teamadmin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"go.laravel.com/db"

	"app/policies"
)

// U18ScopeOption is one choice of the access editor's scope picker: the whole
// team, or a project, environment, or resource of it. A header names a group
// and cannot be picked.
type U18ScopeOption struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Header bool   `json:"header,omitempty"`
}

// U18AccessRow is one row of the editor: the levels that apply to each of its
// targets (`team`, or `<scope>:<uuid>`).
type U18AccessRow struct {
	Targets []string `json:"targets"`
	Levels  []string `json:"levels"`
}

type u18Named struct {
	ID        int64  `db:"id"`
	UUID      string `db:"uuid"`
	Name      string `db:"name"`
	ProjectID int64  `db:"project_id"`
}

type u18Resource struct {
	UUID          string `db:"uuid"`
	Name          string `db:"name"`
	EnvironmentID int64  `db:"environment_id"`
}

// U18ScopeOptions lists every project, environment, and resource of the team
// for the scope picker, as Access::scopeOptionsFor does. Owners and admins open
// the editor, so no access grant narrows the list.
func U18ScopeOptions(ctx context.Context, teamID int64) ([]U18ScopeOption, error) {
	projects, err := db.Table("projects").
		Select("id", "uuid", "name").
		WhereEq("team_id", teamID).
		OrderBy("name").
		Get[u18Named](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}
	projectNames := make(map[int64]string, len(projects))
	projectIDs := make([]int64, 0, len(projects))
	for _, project := range projects {
		projectNames[project.ID] = project.Name
		projectIDs = append(projectIDs, project.ID)
	}

	environments := []u18Named{}
	if len(projectIDs) > 0 {
		environments, err = db.Table("environments").
			Select("id", "uuid", "name", "project_id").
			WhereIn("project_id", projectIDs).
			Get[u18Named](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the environments of team %d: %w", teamID, err)
		}
	}
	environmentPaths := make(map[int64]string, len(environments))
	environmentIDs := make([]int64, 0, len(environments))
	for _, environment := range environments {
		environmentPaths[environment.ID] = projectNames[environment.ProjectID] + " / " + environment.Name
		environmentIDs = append(environmentIDs, environment.ID)
	}

	var resources []U18ScopeOption
	if len(environmentIDs) > 0 {
		for _, table := range policies.ResourceTables() {
			rows, err := db.Table(table.Table).
				Select("uuid", "name", "environment_id").
				WhereIn("environment_id", environmentIDs).
				Get[u18Resource](ctx)
			if err != nil {
				return nil, fmt.Errorf("list the %s of team %d: %w", table.Table, teamID, err)
			}
			for _, row := range rows {
				resources = append(resources, U18ScopeOption{
					Value: "resource:" + row.UUID,
					Label: environmentPaths[row.EnvironmentID] + " / " + row.Name,
				})
			}
		}
	}

	environmentOptions := make([]U18ScopeOption, 0, len(environments))
	for _, environment := range environments {
		environmentOptions = append(environmentOptions, U18ScopeOption{
			Value: "environment:" + environment.UUID,
			Label: environmentPaths[environment.ID],
		})
	}
	u18SortByLabel(environmentOptions)
	u18SortByLabel(resources)

	options := []U18ScopeOption{
		{Value: "__team", Label: "Team", Header: true},
		{Value: "team", Label: "Whole team"},
	}
	if len(projects) > 0 {
		options = append(options, U18ScopeOption{Value: "__projects", Label: "Projects", Header: true})
		for _, project := range projects {
			options = append(options, U18ScopeOption{Value: "project:" + project.UUID, Label: project.Name})
		}
	}
	if len(environmentOptions) > 0 {
		options = append(options, U18ScopeOption{Value: "__environments", Label: "Environments", Header: true})
		options = append(options, environmentOptions...)
	}
	if len(resources) > 0 {
		options = append(options, U18ScopeOption{Value: "__resources", Label: "Resources", Header: true})
		options = append(options, resources...)
	}

	return options, nil
}

func u18SortByLabel(options []U18ScopeOption) {
	sort.SliceStable(options, func(i, j int) bool {
		return strings.ToLower(options[i].Label) < strings.ToLower(options[j].Label)
	})
}

// U18ValidTargets are the grant targets that exist in the team.
func U18ValidTargets(options []U18ScopeOption) map[string]bool {
	valid := make(map[string]bool, len(options))
	for _, option := range options {
		if !option.Header {
			valid[option.Value] = true
		}
	}

	return valid
}

// U18Target is how a grant names its scope in a row: `team`, or
// `<scope>:<uuid>`.
func U18Target(grant policies.Grant) string {
	if grant.Scope == policies.ScopeTeam || grant.UUID == nil {
		return "team"
	}

	return string(grant.Scope) + ":" + *grant.UUID
}

// U18Rows groups grants with the same levels into one editor row, in the order
// the levels first appear.
func U18Rows(grants []policies.Grant) []U18AccessRow {
	rows := []U18AccessRow{}
	index := map[string]int{}
	for _, grant := range grants {
		levels := make([]string, len(grant.Levels))
		for position, level := range grant.Levels {
			levels[position] = string(level)
		}
		key := strings.Join(levels, ",")
		position, found := index[key]
		if !found {
			position = len(rows)
			index[key] = position
			rows = append(rows, U18AccessRow{Targets: []string{}, Levels: levels})
		}
		target := U18Target(grant)
		if !contains(rows[position].Targets, target) {
			rows[position].Targets = append(rows[position].Targets, target)
		}
	}

	return rows
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

// U18GrantsFromRows turns the editor rows into grants, one for each target. A
// row without a target in the team, or without a level, is an error keyed by
// its position (`grants.0.targets`).
func U18GrantsFromRows(rows []U18AccessRow, valid map[string]bool) ([]policies.Grant, map[string]string) {
	errs := map[string]string{}
	var grants []policies.Grant

	for index, row := range rows {
		var targets []string
		for _, target := range row.Targets {
			if !contains(targets, target) {
				targets = append(targets, target)
			}
		}
		levels := u18OrderedLevels(policies.ParseLevels(row.Levels))

		bad := len(targets) == 0
		for _, target := range targets {
			if !valid[target] {
				bad = true
			}
		}
		if bad {
			errs[fmt.Sprintf("grants.%d.targets", index)] = "Choose at least one scope in this team."
		}
		if len(levels) == 0 {
			errs[fmt.Sprintf("grants.%d.levels", index)] = "Choose at least one level."
		}
		if bad || len(levels) == 0 {
			continue
		}

		for _, target := range targets {
			if target == "team" {
				grants = append(grants, policies.Grant{Scope: policies.ScopeTeam, Levels: levels})

				continue
			}
			scope, uuid, _ := strings.Cut(target, ":")
			parsed, _ := policies.ParseScope(scope)
			grants = append(grants, policies.Grant{Scope: parsed, UUID: &uuid, Levels: levels})
		}
	}

	return grants, errs
}

// u18OrderedLevels sorts levels into the order of policies.Levels().
func u18OrderedLevels(levels []policies.AccessLevel) []policies.AccessLevel {
	var ordered []policies.AccessLevel
	for _, level := range policies.Levels() {
		if slices.Contains(levels, level) {
			ordered = append(ordered, level)
		}
	}

	return ordered
}

// U18GrantsFromStored reads the stored JSON of team_user.access or
// team_invitations.access. The second value is false for a missing value,
// which means the default team-wide read.
func U18GrantsFromStored(stored any) ([]policies.Grant, bool) {
	if stored == nil {
		return nil, false
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return nil, true
	}

	return policies.ParseGrantsJSON(string(raw)), true
}

// U18AccessSummary is Access::summary(): a short description of a member's
// access for the members list.
func U18AccessSummary(stored any) string {
	grants, present := U18GrantsFromStored(stored)
	if !present {
		return "Team-wide read (default)"
	}

	return U18SummarizeGrants(grants)
}

// U18SummarizeGrants describes a list of grants.
func U18SummarizeGrants(all []policies.Grant) string {
	var grants []policies.Grant
	for _, grant := range all {
		if len(grant.Levels) > 0 {
			grants = append(grants, grant)
		}
	}
	if len(grants) == 0 {
		return "No access"
	}

	var parts []string
	counts := map[policies.AccessScope]int{}
	for _, grant := range grants {
		counts[grant.Scope]++
		if grant.Scope != policies.ScopeTeam {
			continue
		}
		labels := make([]string, len(grant.Levels))
		for index, level := range grant.Levels {
			labels[index] = strings.ToLower(level.Label())
		}
		parts = append(parts, "Team: "+strings.Join(labels, ", "))
	}
	for _, scope := range []policies.AccessScope{policies.ScopeProject, policies.ScopeEnvironment, policies.ScopeResource} {
		count := counts[scope]
		if count == 0 {
			continue
		}
		noun := string(scope)
		if count != 1 {
			noun += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", count, noun))
	}

	return strings.Join(parts, " + ")
}

// U18DefaultRows is the access a member without stored grants has.
func U18DefaultRows() []U18AccessRow {
	return U18Rows(policies.DefaultMemberGrants())
}
