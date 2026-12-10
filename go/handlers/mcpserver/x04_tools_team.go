package mcpserver

import (
	"context"
	"fmt"
	"sort"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/models"
)

func x04Schema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}

	return schema
}

func x04String(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func x04Integer(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func x04Boolean(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func x04PaginationProperties() map[string]any {
	return map[string]any{
		"page":     x04Integer("Page number (default 1)."),
		"per_page": x04Integer("Items per page (default 50, max 100)."),
	}
}

// x04GetCurrentTeam answers get_current_team: the team of the token, without
// its numeric id, which is never returned.
func x04GetCurrentTeam(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	team, err := model.Query[models.Team]().WhereEq("id", teamID).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Team not found.")
	}
	if err != nil {
		return nil, fmt.Errorf("load team %d: %w", teamID, err)
	}

	members, err := db.Table("team_user").WhereEq("team_id", teamID).Count(ctx)
	if err != nil {
		return nil, fmt.Errorf("count the members of team %d: %w", teamID, err)
	}

	return &mcp.Result{Data: mcp.ScrubSensitive(map[string]any{
		"name":                  team.Name,
		"description":           team.Description,
		"personal_team":         team.PersonalTeam,
		"member_count":          members,
		"is_mcp_server_enabled": team.IsMcpServerEnabled,
	})}, nil
}

// x04ListTeamMembers answers list_team_members: names, emails, and roles of the
// team. A user has no public UUID, so the email is the stable identifier.
func x04ListTeamMembers(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	team, err := model.Query[models.Team]().WhereEq("id", teamID).With("members").First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Team not found.")
	}
	if err != nil {
		return nil, fmt.Errorf("load team %d: %w", teamID, err)
	}

	members := append([]models.TeamMember(nil), team.Members...)
	sort.SliceStable(members, func(i, j int) bool { return members[i].Name < members[j].Name })

	total := len(members)
	page := make([]map[string]any, 0, paged.PerPage)
	for _, member := range members {
		if len(page) >= paged.PerPage {
			break
		}
		page = append(page, map[string]any{
			"name":  member.Name,
			"email": member.Email,
			"role":  member.Join.Role,
		})
	}

	return &mcp.Result{
		Data:       mcp.ScrubSensitive(page),
		Pagination: paged.Meta("list_team_members", total, nil),
	}, nil
}

// x04ListTags answers list_tags: the tags of the team by name.
func x04ListTags(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	tags, err := models.TagsOfTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the tags of team %d: %w", teamID, err)
	}

	start, end := x04PageStart(paged, len(tags)), x04PageEnd(paged, len(tags))
	total := len(tags)
	summaries := make([]map[string]any, 0, paged.PerPage)
	for _, tag := range tags[start:end] {
		summaries = append(summaries, map[string]any{"uuid": tag.UUID, "name": tag.Name})
	}

	return &mcp.Result{
		Data:       summaries,
		Pagination: paged.Meta("list_tags", total, nil),
	}, nil
}

// x04ListProjects answers list_projects: the projects of the team by name.
func x04ListProjects(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	projects, err := models.ProjectsOfTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}

	start, end := x04PageStart(paged, len(projects)), x04PageEnd(paged, len(projects))
	total := len(projects)
	summaries := make([]map[string]any, 0, paged.PerPage)
	for _, project := range projects[start:end] {
		summaries = append(summaries, map[string]any{
			"uuid":        project.UUID,
			"name":        project.Name,
			"description": project.Description,
		})
	}

	return &mcp.Result{
		Data:       summaries,
		Pagination: paged.Meta("list_projects", total, nil),
	}, nil
}

// x04GetProject answers get_project: one project with its environments and its
// resource counts.
func x04GetProject(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Project [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load project %q: %w", uuid, err)
	}

	environments, err := models.EnvironmentsOfProject(project.ID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the environments of project %q: %w", uuid, err)
	}
	environmentList := make([]map[string]any, 0, len(environments))
	environmentIDs := make([]int64, 0, len(environments))
	for _, environment := range environments {
		environmentList = append(environmentList, map[string]any{"uuid": environment.UUID, "name": environment.Name})
		environmentIDs = append(environmentIDs, environment.ID)
	}

	applications, err := x04CountRows[models.Application](ctx, environmentIDs)
	if err != nil {
		return nil, fmt.Errorf("count the applications of project %q: %w", uuid, err)
	}
	services, err := x04CountRows[models.Service](ctx, environmentIDs)
	if err != nil {
		return nil, fmt.Errorf("count the services of project %q: %w", uuid, err)
	}
	databases, err := x04CountStandaloneDatabases(ctx, environmentIDs)
	if err != nil {
		return nil, fmt.Errorf("count the databases of project %q: %w", uuid, err)
	}

	return &mcp.Result{
		Data: map[string]any{
			"uuid":         project.UUID,
			"name":         project.Name,
			"description":  project.Description,
			"environments": environmentList,
			"counts": map[string]any{
				"applications": applications,
				"services":     services,
				"databases":    databases,
			},
		},
		Actions: x04ActionsForProject(uuid),
	}, nil
}
