package canvas

import (
	"context"
	"fmt"
	"strconv"

	"go.laravel.com/model"
	"time"

	"app/models"
)

// A20EnvironmentPositions loads the canvas_positions of the given environments.
func A20EnvironmentPositions(ctx context.Context, environmentIDs []int64) (map[int64]map[string]map[string]any, error) {
	positions := map[int64]map[string]map[string]any{}
	if len(environmentIDs) == 0 {
		return positions, nil
	}

	environments, err := model.Query[models.Environment]().WhereIn("id", environmentIDs).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load environment positions: %w", err)
	}
	for _, environment := range environments {
		positions[environment.ID] = A20PositionsOf(environment)
	}

	return positions, nil
}

// A20Links loads the canvas links of the given environments, in id order.
func A20Links(ctx context.Context, environmentIDs []int64) ([]models.ResourceLink, error) {
	if len(environmentIDs) == 0 {
		return nil, nil
	}
	links, err := model.Query[models.ResourceLink]().
		WhereIn("environment_id", environmentIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load canvas links: %w", err)
	}

	return links, nil
}

// A20EnvironmentPayload is EnvironmentCanvas::payload.
func (s A20Services) A20EnvironmentPayload(environment models.Environment, project models.Project, canReadSensitive, canEdit bool) (map[string]any, error) {
	resources, err := A20LoadResources(s.Context, []int64{environment.ID}, s)
	if err != nil {
		return nil, err
	}
	links, err := A20Links(s.Context, []int64{environment.ID})
	if err != nil {
		return nil, err
	}
	positions, err := A20EnvironmentPositions(s.Context, []int64{environment.ID})
	if err != nil {
		return nil, err
	}
	graph, err := s.A20BuildGraph(s.Context, resources, links, positions, canReadSensitive)
	if err != nil {
		return nil, err
	}

	uuids := make([]string, 0, len(resources))
	for _, resource := range resources {
		uuids = append(uuids, resource.UUID)
	}

	return map[string]any{
		"project": map[string]any{
			"uuid": project.UUID,
			"name": project.Name,
			"link": s.ProjectLink(project.UUID),
		},
		"environment": map[string]any{
			"uuid": environment.UUID,
			"name": environment.Name,
			"link": s.ProjectResourceLink(project.UUID, environment.UUID),
		},
		"can_edit":  canEdit,
		"zones":     graph.Zones,
		"nodes":     graph.Nodes,
		"links":     graph.Links,
		"positions": A20FilterPositions(positions[environment.ID], uuids),
	}, nil
}

// A20ProjectPayload is ProjectCanvas::payload.
func (s A20Services) A20ProjectPayload(project models.Project, canReadSensitive, canEdit bool) (map[string]any, error) {
	environments, err := model.Query[models.Environment]().WhereEq("project_id", project.ID).OrderBy("id").Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the environments of project %d: %w", project.ID, err)
	}
	environmentIDs := a20EnvironmentIDs(environments)

	resources, err := A20LoadResources(s.Context, environmentIDs, s)
	if err != nil {
		return nil, err
	}
	links, err := A20Links(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	positions, err := A20EnvironmentPositions(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	graph, err := s.A20BuildGraph(s.Context, resources, links, positions, canReadSensitive)
	if err != nil {
		return nil, err
	}

	nodes := make([]map[string]any, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		resource := a20ResourceOf(resources, a20String(node["id"]))
		node["context"] = resource.EnvironmentName
		node["context_link"] = s.ProjectResourceLink(project.UUID, resource.EnvironmentUUID)
		node["project"] = map[string]any{"uuid": resource.ProjectUUID, "name": resource.ProjectName}
		node["environment"] = map[string]any{"uuid": resource.EnvironmentUUID, "name": resource.EnvironmentName}
		nodes = append(nodes, node)
	}

	fallback := EmptyZone
	if len(graph.Zones) > 0 {
		fallback = a20String(graph.Zones[0]["id"])
	}
	zone := a20ProjectZones(nodes, fallback)(project.UUID)
	empty := a20EmptyNodes(s, project, environments, resources, zone, canEdit)

	zones := graph.Zones
	if len(empty) > 0 && zone == EmptyZone {
		zones = append(append([]map[string]any{}, graph.Zones...), EmptyZonePayload())
	}

	return map[string]any{
		"title":           project.Name,
		"title_link":      s.ProjectLink(project.UUID),
		"can_edit":        canEdit,
		"can_move":        false,
		"can_move_groups": canEdit,
		"layout":          "server",
		"zones":           zones,
		"nodes":           append(nodes, empty...),
		"links":           graph.Links,
		"positions":       []any{},
	}, nil
}

// A20ProjectsCanvasPayload is ProjectCanvas::teamPayload.
func (s A20Services) A20ProjectsCanvasPayload(teamID int64, canReadSensitive, canEdit bool) (map[string]any, error) {
	projects, err := models.ProjectsOfTeam(teamID).Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the projects of team %d: %w", teamID, err)
	}
	projectIDs := make([]int64, 0, len(projects))
	for _, project := range projects {
		projectIDs = append(projectIDs, project.ID)
	}

	environments, err := model.Query[models.Environment]().WhereIn("project_id", projectIDs).OrderBy("id").Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the environments of team %d: %w", teamID, err)
	}
	environmentIDs := a20EnvironmentIDs(environments)

	resources, err := A20LoadResources(s.Context, environmentIDs, s)
	if err != nil {
		return nil, err
	}
	links, err := A20Links(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	positions, err := A20EnvironmentPositions(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	graph, err := s.A20BuildGraph(s.Context, resources, links, positions, canReadSensitive)
	if err != nil {
		return nil, err
	}

	nodes := make([]map[string]any, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		resource := a20ResourceOf(resources, a20String(node["id"]))
		node["zone"] = resource.ProjectUUID
		node["extra_zones"] = []string{}
		node["context"] = resource.EnvironmentName
		node["context_link"] = s.ProjectResourceLink(resource.ProjectUUID, resource.EnvironmentUUID)
		node["project"] = map[string]any{"uuid": resource.ProjectUUID, "name": resource.ProjectName}
		node["environment"] = map[string]any{"uuid": resource.EnvironmentUUID, "name": resource.EnvironmentName}
		nodes = append(nodes, node)
	}

	for _, project := range projects {
		nodes = append(nodes, a20EmptyNodes(s, project, a20EnvironmentsOf(environments, project.ID), resources, project.UUID, canEdit)...)
	}

	zones := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		var position any
		if project.CanvasPosition != nil {
			position = A20ZonePosition(project.CanvasPosition.V)
		}
		zones = append(zones, map[string]any{
			"id":       project.UUID,
			"name":     project.Name,
			"icon":     "projects",
			"link":     s.ProjectLink(project.UUID),
			"position": position,
		})
	}

	return map[string]any{
		"title":           "Projects",
		"title_link":      A20URL(s.BaseURL, "/projects"),
		"can_edit":        canEdit,
		"can_move":        false,
		"can_move_groups": canEdit,
		"can_move_zones":  canEdit,
		"layout":          "server",
		"zones":           zones,
		"nodes":           nodes,
		"links":           graph.Links,
		"positions":       []any{},
	}, nil
}

// A20ServerPayload is ServerCanvas::payload for the every-server canvases and
// for one server.
func (s A20Services) A20ServerPayload(teamID int64, servers []models.Server, single *models.Server, canReadSensitive, canEdit bool) (map[string]any, error) {
	projectIDs, err := models.ProjectsOfTeam(teamID).Pluck[int64](s.Context, "id")
	if err != nil {
		return nil, fmt.Errorf("load the project ids of team %d: %w", teamID, err)
	}
	environments, err := model.Query[models.Environment]().
		WhereIn("project_id", projectIDs).
		OrderBy("id").
		Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the environments of team %d: %w", teamID, err)
	}
	environmentIDs := a20EnvironmentIDs(environments)

	resources, err := A20LoadResources(s.Context, environmentIDs, s)
	if err != nil {
		return nil, err
	}
	links, err := A20Links(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	positions, err := A20EnvironmentPositions(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	graph, err := s.A20BuildGraph(s.Context, resources, links, positions, canReadSensitive)
	if err != nil {
		return nil, err
	}

	serverUUIDs := make([]string, 0, len(servers))
	for _, server := range servers {
		serverUUIDs = append(serverUUIDs, server.UUID)
	}

	nodes := make([]map[string]any, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		zones := append([]string{a20String(node["zone"])}, a20Strings(node["extra_zones"])...)
		if !a20Intersects(zones, serverUUIDs) {
			continue
		}
		if !a20Contains(serverUUIDs, a20String(node["zone"])) {
			for _, extra := range a20Strings(node["extra_zones"]) {
				if a20Contains(serverUUIDs, extra) {
					node["zone"] = extra

					break
				}
			}
		}
		resource := a20ResourceOf(resources, a20String(node["id"]))
		node["context"] = resource.ProjectName + " / " + resource.EnvironmentName
		node["context_link"] = s.ProjectResourceLink(resource.ProjectUUID, resource.EnvironmentUUID)
		node["project"] = map[string]any{"uuid": resource.ProjectUUID, "name": resource.ProjectName}
		node["environment"] = map[string]any{"uuid": resource.EnvironmentUUID, "name": resource.EnvironmentName}
		nodes = append(nodes, node)
	}

	shown := map[string]bool{}
	for _, node := range nodes {
		shown[a20String(node["id"])] = true
	}

	empty := []map[string]any{}
	if single == nil {
		used := map[int64]bool{}
		for _, resource := range resources {
			used[resource.EnvironmentID] = true
		}
		fallback := EmptyZone
		if len(serverUUIDs) > 0 {
			fallback = serverUUIDs[0]
		}
		zoneOf := a20ProjectZones(nodes, fallback)
		for _, environment := range environments {
			if used[environment.ID] {
				continue
			}
			project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(s.Context)
			if err != nil {
				return nil, fmt.Errorf("load the project of environment %d: %w", environment.ID, err)
			}
			empty = append(empty, a20EmptyNode(s, project, &environment, zoneOf(project.UUID), project.Name+" / "+environment.Name, canEdit))
		}
	}

	filled := map[string]bool{}
	for _, node := range append(append([]map[string]any{}, nodes...), empty...) {
		filled[a20String(node["zone"])] = true
	}
	bare := make([]map[string]any, 0, len(servers))
	for _, server := range servers {
		if filled[server.UUID] {
			continue
		}
		bare = append(bare, a20BareServerNode(s, server))
	}

	zones := make([]map[string]any, 0, len(servers)+1)
	for _, server := range servers {
		full, err := a20Server(s.Context, server.ID)
		if err != nil {
			return nil, err
		}
		if full == nil {
			full = &Server{Server: server}
		}
		zone := s.a20Zone(*full, canReadSensitive)
		zone["details"] = a20Details(*full)
		if single != nil {
			zone["position"] = nil
		} else {
			var position any
			if server.CanvasPosition != nil {
				position = A20ZonePosition(server.CanvasPosition.V)
			}
			zone["position"] = position
		}
		zones = append(zones, zone)
	}
	for _, node := range empty {
		if a20String(node["zone"]) == EmptyZone {
			zones = append(zones, EmptyZonePayload())

			break
		}
	}

	filteredLinks := make([]map[string]any, 0, len(graph.Links))
	for _, link := range graph.Links {
		if shown[a20String(link["source"])] && shown[a20String(link["target"])] {
			filteredLinks = append(filteredLinks, link)
		}
	}

	payload := map[string]any{
		"title":           "Servers",
		"title_link":      nil,
		"can_edit":        canEdit,
		"can_move":        false,
		"can_move_groups": canEdit,
		"can_move_zones":  canEdit && single == nil,
		"layout":          "server",
		"zones":           zones,
		"nodes":           append(append(nodes, empty...), bare...),
		"links":           filteredLinks,
		"positions":       []any{},
	}
	payload["containers_endpoint"] = nil
	if single != nil {
		payload["title"] = single.Name
		payload["title_link"] = s.ServerLink(single.UUID)
		payload["containers_endpoint"] = "/servers/" + single.UUID + "/canvas/containers"
	}

	return payload, nil
}

// A20DashboardPayload is ServerCanvas::dashboardPayload: the server canvas of
// the team, with the running or queued deployment of each application card and
// the list of active and recent deployments.
func (s A20Services) A20DashboardPayload(teamID int64, servers []models.Server, canReadSensitive, canEdit bool) (map[string]any, error) {
	payload, err := s.A20ServerPayload(teamID, servers, nil, canReadSensitive, canEdit)
	if err != nil {
		return nil, err
	}

	serverIDs := make([]int64, 0, len(servers))
	for _, server := range servers {
		serverIDs = append(serverIDs, server.ID)
	}

	active, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("server_id", serverIDs).
		WhereIn("status", []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)}).
		OrderBy("status").
		OrderBy("id").
		Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the active deployments of team %d: %w", teamID, err)
	}
	recent, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("server_id", serverIDs).
		WhereNotIn("status", []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)}).
		OrderByDesc("id").
		Limit(8).
		Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the recent deployments of team %d: %w", teamID, err)
	}

	applicationIDs := make([]int64, 0, len(active)+len(recent))
	for _, deployment := range append(append([]models.ApplicationDeploymentQueue{}, active...), recent...) {
		if id, err := strconv.ParseInt(deployment.ApplicationID, 10, 64); err == nil {
			applicationIDs = append(applicationIDs, id)
		}
	}
	uuidByApplication := map[int64]string{}
	if len(applicationIDs) > 0 {
		applications, err := model.Query[models.Application]().WhereIn("id", applicationIDs).Get(s.Context)
		if err != nil {
			return nil, fmt.Errorf("load the applications of the deployments: %w", err)
		}
		for _, application := range applications {
			uuidByApplication[application.ID] = application.UUID
		}
	}

	byApplication := map[string]map[string]any{}
	for _, deployment := range active {
		applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
		if err != nil {
			continue
		}
		uuid, ok := uuidByApplication[applicationID]
		if !ok {
			continue
		}
		if _, seen := byApplication[uuid]; seen {
			continue
		}
		byApplication[uuid] = a20DeploymentSummary(deployment)
	}

	nodes := make([]map[string]any, 0, len(payload["nodes"].([]map[string]any)))
	for _, node := range payload["nodes"].([]map[string]any) {
		if a20String(node["type"]) == "application" {
			if summary, ok := byApplication[a20String(node["id"])]; ok {
				node["deployment"] = summary
			}
		}
		nodes = append(nodes, node)
	}

	deployments := make([]map[string]any, 0, len(active)+len(recent))
	for _, deployment := range append(append([]models.ApplicationDeploymentQueue{}, active...), recent...) {
		var application any
		if applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64); err == nil {
			if uuid, ok := uuidByApplication[applicationID]; ok {
				application = uuid
			}
		}
		row := map[string]any{
			"id":          deployment.DeploymentUUID,
			"application": application,
			"name":        deployment.ApplicationName,
			"server":      deployment.ServerName,
			"created_at":  a20ISO8601(deployment.CreatedAt),
			"finished_at": a20ISO8601(deployment.FinishedAt),
		}
		for key, value := range a20DeploymentSummary(deployment) {
			row[key] = value
		}
		deployments = append(deployments, row)
	}

	payload["title"] = "Dashboard"
	payload["title_link"] = s.BaseURL
	payload["nodes"] = nodes
	payload["deployments"] = deployments

	return payload, nil
}

func a20DeploymentSummary(deployment models.ApplicationDeploymentQueue) map[string]any {
	var pullRequest any
	if deployment.PullRequestID != 0 {
		pullRequest = deployment.PullRequestID
	}

	return map[string]any{
		"status":          string(deployment.Status),
		"link":            deployment.DeploymentURL,
		"pull_request_id": pullRequest,
	}
}

func a20ISO8601(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.Format(time.RFC3339)
}

func a20Details(server Server) map[string]any {
	metadata := map[string]any{}
	if server.Server.ServerMetadata != nil {
		metadata = server.Server.ServerMetadata.V
	}

	var osName, arch, uptime any
	if value, ok := metadata["os"]; ok {
		osName = value
	}
	if value, ok := metadata["arch"]; ok {
		arch = value
	}
	if value, ok := metadata["uptime_since"]; ok {
		uptime = value
	}
	var cpus, memory any
	if value, ok := a20Int64(metadata["cpus"]); ok {
		cpus = value
	}
	if value, ok := a20Int64(metadata["memory_bytes"]); ok {
		memory = value
	}

	proxyType := server.Server.ProxyType()
	var proxy any
	if proxyType != "" && proxyType != models.ProxyNone {
		var status any
		if server.Server.Proxy != nil {
			if value, ok := server.Server.Proxy.V["status"]; ok {
				status = value
			}
		}
		proxy = map[string]any{"type": string(proxyType), "status": status}
	}

	live := server.Settings != nil && server.Settings.IsReachable && server.Settings.IsMetricsEnabled
	var usageEndpoint any
	if live {
		usageEndpoint = "/servers/" + server.Server.UUID + "/canvas/usage"
	}

	return map[string]any{
		"os":             osName,
		"arch":           arch,
		"cpus":           cpus,
		"memory_bytes":   memory,
		"uptime_since":   uptime,
		"proxy":          proxy,
		"usage_endpoint": usageEndpoint,
	}
}

// a20EmptyNodes is ProjectCanvas::emptyNodes.
func a20EmptyNodes(s A20Services, project models.Project, environments []models.Environment, resources []Resource, zone string, canAdd bool) []map[string]any {
	if len(environments) == 0 {
		return []map[string]any{a20EmptyNode(s, project, nil, zone, "No environments", canAdd)}
	}

	used := map[int64]bool{}
	for _, resource := range resources {
		used[resource.EnvironmentID] = true
	}
	nodes := make([]map[string]any, 0, len(environments))
	for _, environment := range environments {
		if used[environment.ID] {
			continue
		}
		nodes = append(nodes, a20EmptyNode(s, project, &environment, zone, environment.Name, canAdd))
	}

	return nodes
}

// a20EmptyNode is EnvironmentCanvas::emptyNode: the placeholder card of an
// environment without resources, or of a project without environments.
func a20EmptyNode(s A20Services, project models.Project, environment *models.Environment, zone, context string, canAdd bool) map[string]any {
	page := s.ProjectLink(project.UUID)
	if environment != nil {
		page = s.ProjectResourceLink(project.UUID, environment.UUID)
	}
	add := canAdd && environment != nil

	name := "No environments yet"
	subtitle := "Open to see this project"
	if environment != nil {
		name = "No resources yet"
		subtitle = "Open to see this environment"
	}
	link := page
	if add {
		subtitle = "Click to add a resource"
		link = s.DeployCanvasLink(project.UUID, environment.UUID)
	}

	id := "empty:" + project.UUID
	var environmentValue any
	if environment != nil {
		id = "empty:" + environment.UUID
		environmentValue = map[string]any{"uuid": environment.UUID, "name": environment.Name}
	}

	return map[string]any{
		"id":           id,
		"type":         "empty",
		"name":         name,
		"subtitle":     subtitle,
		"status":       nil,
		"zone":         zone,
		"extra_zones":  []string{},
		"urls":         []string{},
		"children":     []map[string]any{},
		"link":         link,
		"context":      context,
		"context_link": page,
		"project":      map[string]any{"uuid": project.UUID, "name": project.Name},
		"environment":  environmentValue,
	}
}

// a20BareServerNode is the placeholder card of a server without cards.
func a20BareServerNode(s A20Services, server models.Server) map[string]any {
	return map[string]any{
		"id":          "empty-server:" + server.UUID,
		"type":        "empty",
		"name":        "No resources yet",
		"subtitle":    "Open to see this server",
		"status":      nil,
		"zone":        server.UUID,
		"extra_zones": []string{},
		"urls":        []string{},
		"children":    []map[string]any{},
		"link":        s.ServerLink(server.UUID),
		"context":     nil,
		"project":     nil,
		"environment": nil,
	}
}

// a20ProjectZones is EnvironmentCanvas::projectZones: the zone that holds most
// of a project's cards, or the fallback when it has none.
func a20ProjectZones(nodes []map[string]any, fallback string) func(projectUUID string) string {
	zones := map[string]string{}
	counts := map[string]map[string]int{}
	order := map[string][]string{}
	for _, node := range nodes {
		zone := a20String(node["zone"])
		if zone == "" {
			continue
		}
		project, ok := node["project"].(map[string]any)
		if !ok {
			continue
		}
		uuid := a20String(project["uuid"])
		if counts[uuid] == nil {
			counts[uuid] = map[string]int{}
		}
		if _, seen := counts[uuid][zone]; !seen {
			order[uuid] = append(order[uuid], zone)
		}
		counts[uuid][zone]++
	}
	for uuid, byZone := range counts {
		best := ""
		bestCount := -1
		for _, zone := range order[uuid] {
			if byZone[zone] > bestCount {
				best, bestCount = zone, byZone[zone]
			}
		}
		zones[uuid] = best
	}

	return func(projectUUID string) string {
		if zone, ok := zones[projectUUID]; ok && zone != "" {
			return zone
		}

		return fallback
	}
}

func a20ResourceOf(resources []Resource, uuid string) Resource {
	for _, resource := range resources {
		if resource.UUID == uuid {
			return resource
		}
	}

	return Resource{}
}

func a20EnvironmentIDs(environments []models.Environment) []int64 {
	ids := make([]int64, 0, len(environments))
	for _, environment := range environments {
		ids = append(ids, environment.ID)
	}

	return ids
}

func a20EnvironmentsOf(environments []models.Environment, projectID int64) []models.Environment {
	kept := make([]models.Environment, 0, len(environments))
	for _, environment := range environments {
		if environment.ProjectID == projectID {
			kept = append(kept, environment)
		}
	}

	return kept
}

func a20Strings(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				values = append(values, text)
			}
		}

		return values
	}

	return nil
}

func a20Intersects(first, second []string) bool {
	for _, left := range first {
		if a20Contains(second, left) {
			return true
		}
	}

	return false
}

func a20BuildPackName(buildPack string) string {
	if name, ok := a20BuildPackNames[buildPack]; ok {
		return name
	}

	return a20Headline(buildPack)
}
