package canvas

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"go.laravel.com/model"

	"app/models"
)

// U23ScopeCount is the variable count and owner count of one scope.
type U23ScopeCount struct {
	Variables int `json:"variables"`
	Owners    int `json:"owners"`
}

// U23OverviewRow is one shared variable of the overview.
type U23OverviewRow struct {
	Key       string     `json:"key"`
	Scope     string     `json:"scope"`
	Owner     string     `json:"owner"`
	Link      string     `json:"link"`
	Resources int        `json:"resources"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

// U23Overview is SharedVariableCanvas::overview: the shared variables of a
// team by scope, the ones that resources use, the ones that nothing uses, and
// the references that point at a variable that does not exist.
type U23Overview struct {
	Scopes  map[string]U23ScopeCount `json:"scopes"`
	Recent  []U23OverviewRow         `json:"recent"`
	Used    []U23OverviewRow         `json:"used"`
	Unused  []U23OverviewRow         `json:"unused"`
	Missing int                      `json:"missing"`
}

// U23Overview builds the overview of the team. It never sends a value: the
// overview needs the keys and the references of resource variables only.
func (s A20Services) U23Overview(teamID int64) (U23Overview, error) {
	overview := U23Overview{Scopes: map[string]U23ScopeCount{}, Recent: []U23OverviewRow{}, Used: []U23OverviewRow{}, Unused: []U23OverviewRow{}}

	all, err := model.Query[models.SharedEnvironmentVariable]().WhereEq("team_id", teamID).Get(s.Context)
	if err != nil {
		return overview, fmt.Errorf("load the shared variables of team %d: %w", teamID, err)
	}
	variables := make([]models.SharedEnvironmentVariable, 0, len(all))
	for index := range all {
		if all[index].Type == "server" && a20Contains(BuiltInServerKeys, all[index].Key) {
			continue
		}
		variables = append(variables, all[index])
	}

	ownerOf := func(variable *models.SharedEnvironmentVariable) int64 {
		switch variable.Type {
		case "project":
			return u23Value(variable.ProjectID)
		case "environment":
			return u23Value(variable.EnvironmentID)
		case "server":
			return u23Value(variable.ServerID)
		}

		return variable.TeamID
	}

	owners := map[string]map[int64]bool{}
	for _, scope := range SharedVariableScopes {
		owners[scope] = map[int64]bool{}
	}
	idByReference := map[string]int64{}
	for index := range variables {
		variable := &variables[index]
		if owners[variable.Type] != nil {
			owners[variable.Type][ownerOf(variable)] = true
		}
		idByReference[variable.Type+"|"+strconv.FormatInt(ownerOf(variable), 10)+"|"+variable.Key] = variable.ID
	}
	for _, scope := range SharedVariableScopes {
		count := 0
		for index := range variables {
			if variables[index].Type == scope {
				count++
			}
		}
		overview.Scopes[scope] = U23ScopeCount{Variables: count, Owners: len(owners[scope])}
	}

	resources, err := s.A20ConnectResources("team", teamID, teamID)
	if err != nil {
		return overview, err
	}
	resourceByMorph := map[string]Resource{}
	for _, resource := range resources {
		resourceByMorph[a20MorphKey(A20MorphTypeOf(resource), resource.ID)] = resource
	}
	environmentVariables, err := a20ResourceVariables(s.Context, resources)
	if err != nil {
		return overview, err
	}

	usedBy := map[int64]map[string]bool{}
	missing := map[string]bool{}
	for index := range environmentVariables {
		environmentVariable := &environmentVariables[index]
		if environmentVariable.ResourceableType == nil || environmentVariable.ResourceableID == nil {
			continue
		}
		resource, ok := resourceByMorph[a20MorphKey(*environmentVariable.ResourceableType, *environmentVariable.ResourceableID)]
		if !ok {
			continue
		}
		value := environmentVariable.PlainValue()
		scopes := map[string]int64{"team": teamID, "project": resource.ProjectID, "environment": resource.EnvironmentID, "server": resource.ServerID}
		for _, scope := range SharedVariableScopes {
			for _, key := range A20ReferencedKeys(scope, value) {
				reference := scope + "|" + strconv.FormatInt(scopes[scope], 10) + "|" + key
				if id, found := idByReference[reference]; found {
					if usedBy[id] == nil {
						usedBy[id] = map[string]bool{}
					}
					usedBy[id][resource.UUID] = true
				} else {
					missing[reference] = true
				}
			}
		}
	}
	overview.Missing = len(missing)

	names, err := u23OwnerNames(s, variables)
	if err != nil {
		return overview, err
	}
	rows := make([]U23OverviewRow, 0, len(variables))
	for index := range variables {
		variable := &variables[index]
		owner := names.owner(variable)
		link := A20SharedVariablesConnectLink(s.BaseURL, variable.Type, *variable, names.sharedOwner(variable))
		row := U23OverviewRow{Key: variable.Key, Scope: variable.Type, Owner: owner, Resources: len(usedBy[variable.ID]), UpdatedAt: variable.UpdatedAt}
		if link != nil {
			row.Link = *link
		}
		rows = append(rows, row)
	}

	recent := append([]U23OverviewRow(nil), rows...)
	sort.SliceStable(recent, func(i, j int) bool {
		left, right := recent[i].UpdatedAt, recent[j].UpdatedAt
		switch {
		case left != nil && right != nil && !left.Equal(*right):
			return left.After(*right)
		case (left == nil) != (right == nil):
			return left != nil
		}

		return recent[i].Key < recent[j].Key
	})
	overview.Recent = u23Take(recent, 6)

	for _, row := range rows {
		if row.Resources > 0 {
			overview.Used = append(overview.Used, row)
		} else {
			overview.Unused = append(overview.Unused, row)
		}
	}
	sort.SliceStable(overview.Used, func(i, j int) bool {
		if overview.Used[i].Resources != overview.Used[j].Resources {
			return overview.Used[i].Resources > overview.Used[j].Resources
		}

		return overview.Used[i].Key < overview.Used[j].Key
	})
	overview.Used = u23Take(overview.Used, 6)
	sort.SliceStable(overview.Unused, func(i, j int) bool { return overview.Unused[i].Key < overview.Unused[j].Key })

	return overview, nil
}

func u23Value(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}

func u23Take(rows []U23OverviewRow, limit int) []U23OverviewRow {
	if len(rows) > limit {
		return rows[:limit]
	}
	if rows == nil {
		return []U23OverviewRow{}
	}

	return rows
}

// u23Owners holds the projects, environments, and servers that own the shared
// variables of the overview, by id.
type u23Owners struct {
	projects     map[int64]models.Project
	environments map[int64]models.Environment
	servers      map[int64]models.Server
}

func u23OwnerNames(s A20Services, variables []models.SharedEnvironmentVariable) (u23Owners, error) {
	owners := u23Owners{projects: map[int64]models.Project{}, environments: map[int64]models.Environment{}, servers: map[int64]models.Server{}}
	var projectIDs, environmentIDs, serverIDs []int64
	for index := range variables {
		variable := &variables[index]
		switch {
		case variable.Type == "project" && variable.ProjectID != nil:
			projectIDs = append(projectIDs, *variable.ProjectID)
		case variable.Type == "environment" && variable.EnvironmentID != nil:
			environmentIDs = append(environmentIDs, *variable.EnvironmentID)
		case variable.Type == "server" && variable.ServerID != nil:
			serverIDs = append(serverIDs, *variable.ServerID)
		}
	}
	if len(environmentIDs) > 0 {
		environments, err := model.Query[models.Environment]().WhereIn("id", environmentIDs).Get(s.Context)
		if err != nil {
			return owners, fmt.Errorf("load the environments of the shared variables: %w", err)
		}
		for index := range environments {
			owners.environments[environments[index].ID] = environments[index]
			projectIDs = append(projectIDs, environments[index].ProjectID)
		}
	}
	if len(projectIDs) > 0 {
		projects, err := model.Query[models.Project]().WhereIn("id", projectIDs).Get(s.Context)
		if err != nil {
			return owners, fmt.Errorf("load the projects of the shared variables: %w", err)
		}
		for index := range projects {
			owners.projects[projects[index].ID] = projects[index]
		}
	}
	if len(serverIDs) > 0 {
		servers, err := model.Query[models.Server]().WhereIn("id", serverIDs).Get(s.Context)
		if err != nil {
			return owners, fmt.Errorf("load the servers of the shared variables: %w", err)
		}
		for index := range servers {
			owners.servers[servers[index].ID] = servers[index]
		}
	}

	return owners, nil
}

func (o u23Owners) owner(variable *models.SharedEnvironmentVariable) string {
	switch variable.Type {
	case "team":
		return "Team"
	case "project":
		return o.projects[u23Value(variable.ProjectID)].Name
	case "environment":
		environment := o.environments[u23Value(variable.EnvironmentID)]

		return o.projects[environment.ProjectID].Name + " / " + environment.Name
	case "server":
		return o.servers[u23Value(variable.ServerID)].Name
	}

	return ""
}

func (o u23Owners) sharedOwner(variable *models.SharedEnvironmentVariable) SharedVariableOwner {
	switch variable.Type {
	case "project":
		project := o.projects[u23Value(variable.ProjectID)]

		return SharedVariableOwner{RowID: project.ID, TeamID: project.TeamID, Name: project.Name, UUID: project.UUID}
	case "environment":
		environment := o.environments[u23Value(variable.EnvironmentID)]
		project := o.projects[environment.ProjectID]

		return SharedVariableOwner{RowID: environment.ID, TeamID: project.TeamID, Name: environment.Name, UUID: environment.UUID, ProjectName: project.Name, ProjectUUID: project.UUID}
	case "server":
		server := o.servers[u23Value(variable.ServerID)]

		return SharedVariableOwner{RowID: server.ID, TeamID: server.TeamID, Name: server.Name, UUID: server.UUID}
	}

	return SharedVariableOwner{RowID: variable.TeamID, TeamID: variable.TeamID, Name: "Team"}
}
