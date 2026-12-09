package canvas

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Connect canvas zones and the shared variables scopes.
const (
	SourcesZone   = "sources"
	ConnectedZone = "connected"
	ResourcesZone = "resources"
)

// SharedVariableScopes are the owners a shared variable canvas can show.
var SharedVariableScopes = []string{"team", "project", "environment", "server"}

// BuiltInServerKeys are the variables a server has on every resource; the
// canvas leaves them out, like the server variables page does.
var BuiltInServerKeys = []string{"COOLIFY_SERVER_UUID", "COOLIFY_SERVER_NAME"}

// A20TagsCanvasPayload is TagCanvas::payload.
func (s A20Services) A20TagsCanvasPayload(teamID int64, canEdit bool) (map[string]any, error) {
	tags, err := models.TagsOfTeam(teamID).Get(s.Context)
	if err != nil {
		return nil, fmt.Errorf("load the tags of team %d: %w", teamID, err)
	}
	resources, err := s.A20ConnectResources("team", teamID, 0)
	if err != nil {
		return nil, err
	}
	if err := s.A20LoadTags(resources); err != nil {
		return nil, err
	}
	tagsByResource, err := a20TagsOfResources(s.Context, resources)
	if err != nil {
		return nil, err
	}

	teamTags := map[int64]models.Tag{}
	for _, tag := range tags {
		teamTags[tag.ID] = tag
	}

	nodes := make([]map[string]any, 0, len(tags)+len(resources))
	for _, tag := range tags {
		nodes = append(nodes, map[string]any{
			"id":          a20TagNodeID(tag),
			"type":        "tag",
			"name":        tag.Name,
			"link":        A20URL(s.BaseURL, "/tags/"+tag.Name),
			"missing":     false,
			"zone":        SourcesZone,
			"extra_zones": []string{},
			"status":      nil,
		})
	}

	resourceNodes, err := s.A20ResourceNodes(resources, nil)
	if err != nil {
		return nil, err
	}
	nodes = append(nodes, resourceNodes...)

	links := make([]map[string]any, 0, 4)
	for _, resource := range resources {
		for _, tag := range tagsByResource[resource.UUID] {
			if _, ok := teamTags[tag.ID]; !ok {
				continue
			}
			links = append(links, a20TagLink(tag, resource))
		}
	}

	return map[string]any{
		"title":      "Tags",
		"title_link": A20URL(s.BaseURL, "/tags"),
		"can_edit":   canEdit,
		"can_move":   false,
		"layout":     "connect",
		"zones": []map[string]any{
			{"id": SourcesZone, "name": "Tags", "icon": "tag"},
			{"id": ConnectedZone, "name": "Tagged resources", "icon": "link"},
			{"id": ResourcesZone, "name": "Other resources", "icon": "service"},
		},
		"nodes":     nodes,
		"links":     links,
		"positions": []any{},
	}, nil
}

// a20TaggableRow is one row of the taggables table.
type a20TaggableRow struct {
	TagID      int64 `db:"tag_id"`
	TaggableID int64 `db:"taggable_id"`
}

func a20TagNodeID(tag models.Tag) string {
	return "tag:" + tag.UUID
}

func a20TagLink(tag models.Tag, resource Resource) map[string]any {
	source := a20TagNodeID(tag)

	return map[string]any{
		"id":        source + "|" + resource.UUID,
		"source":    source,
		"target":    resource.UUID,
		"key":       tag.Name,
		"keys":      []string{},
		"label":     nil,
		"removable": true,
		"missing":   false,
	}
}

// A20TagNodeID is the node id of a tag on the tags canvas.
func A20TagNodeID(uuid string) string {
	return "tag:" + uuid
}

// A20ConnectResources loads the resources of a connect canvas: every top-level
// resource of a team, project, environment, or server, sorted by name.
func (s A20Services) A20ConnectResources(scope string, ownerID int64, ownerTeamID int64) ([]Resource, error) {
	environmentIDs, err := a20ScopeEnvironmentIDs(s.Context, scope, ownerID, ownerTeamID)
	if err != nil {
		return nil, err
	}
	resources, err := A20LoadResources(s.Context, environmentIDs, s)
	if err != nil {
		return nil, err
	}
	if scope == "server" {
		filtered := make([]Resource, 0, len(resources))
		for _, resource := range resources {
			if resource.ServerID == ownerID {
				filtered = append(filtered, resource)
			}
		}
		resources = filtered
	}
	A20SortResourcesByName(resources)

	return resources, nil
}

func a20ScopeEnvironmentIDs(ctx context.Context, scope string, ownerID, ownerTeamID int64) ([]int64, error) {
	var environments []models.Environment
	var err error
	switch scope {
	case "team":
		environments, err = model.Query[models.Environment]().
			WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", ownerID).Select("id")).
			Get(ctx)
	case "project":
		environments, err = model.Query[models.Environment]().WhereEq("project_id", ownerID).Get(ctx)
	case "environment":
		return []int64{ownerID}, nil
	case "server":
		environments, err = model.Query[models.Environment]().
			WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", ownerTeamID).Select("id")).
			Get(ctx)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the environments of the %s scope: %w", scope, err)
	}

	return a20EnvironmentIDs(environments), nil
}

// A20LoadTags fills each resource with the tags attached to it.
func (s A20Services) A20LoadTags(resources []Resource) error {
	tags, err := a20TagsOfResources(s.Context, resources)
	if err != nil {
		return err
	}
	for index := range resources {
		for _, tag := range tags[resources[index].UUID] {
			resources[index].TagIDs = append(resources[index].TagIDs, tag.ID)
		}
	}

	return nil
}

// a20TagsOfResources reads the tags of each resource from taggables.
func a20TagsOfResources(ctx context.Context, resources []Resource) (map[string][]models.Tag, error) {
	tagsByResource := map[string][]models.Tag{}
	byMorph := map[string][]Resource{}
	for _, resource := range resources {
		morph := A20MorphTypeOf(resource)
		byMorph[morph] = append(byMorph[morph], resource)
	}
	allTags, err := model.Query[models.Tag]().Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load tags: %w", err)
	}
	tagByID := map[int64]models.Tag{}
	for _, tag := range allTags {
		tagByID[tag.ID] = tag
	}
	for morph, group := range byMorph {
		ids := make([]int64, 0, len(group))
		byID := map[int64]Resource{}
		for _, resource := range group {
			ids = append(ids, resource.ID)
			byID[resource.ID] = resource
		}
		rows, err := db.Table("taggables").
			WhereEq("taggable_type", morph).
			WhereIn("taggable_id", ids).
			Get[a20TaggableRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("load the tags of %s: %w", morph, err)
		}
		for _, row := range rows {
			tagID := row.TagID
			taggableID := row.TaggableID
			tag, ok := tagByID[tagID]
			if !ok {
				continue
			}
			uuid := byID[taggableID].UUID
			tagsByResource[uuid] = append(tagsByResource[uuid], tag)
		}
	}

	return tagsByResource, nil
}

// A20SharedVariablesCanvasPayload is SharedVariableCanvas::payload.
func (s A20Services) A20SharedVariablesCanvasPayload(scope string, owner SharedVariableOwner, ownerUUID string, canEdit bool) (map[string]any, error) {
	hidden := []string{}
	if scope == "server" {
		hidden = BuiltInServerKeys
	}

	variables, err := a20SharedVariables(s.Context, scope, owner)
	if err != nil {
		return nil, err
	}
	kept := make([]models.SharedEnvironmentVariable, 0, len(variables))
	for _, variable := range variables {
		if a20Contains(hidden, variable.Key) {
			continue
		}
		kept = append(kept, variable)
	}
	variables = kept

	resources, err := s.A20ConnectResources(scope, owner.RowID, owner.TeamID)
	if err != nil {
		return nil, err
	}
	if err := s.A20LoadTags(resources); err != nil {
		return nil, err
	}

	links, err := a20SharedVariableLinks(s.Context, scope, variables, resources)
	if err != nil {
		return nil, err
	}
	keptLinks := make([]map[string]any, 0, len(links))
	for _, link := range links {
		if a20Contains(hidden, a20String(link["key"])) {
			continue
		}
		keptLinks = append(keptLinks, link)
	}
	links = keptLinks

	missing := make([]map[string]any, 0, 2)
	seenSource := map[string]bool{}
	for _, link := range links {
		if link["missing"] != true {
			continue
		}
		source := a20String(link["source"])
		if seenSource[source] {
			continue
		}
		seenSource[source] = true
		missing = append(missing, map[string]any{
			"id":          source,
			"type":        "variable",
			"name":        a20String(link["key"]),
			"subtitle":    "Deleted shared variable",
			"reference":   A20VariableReference(scope, a20String(link["key"])),
			"missing":     true,
			"zone":        SourcesZone,
			"extra_zones": []string{},
			"status":      nil,
		})
	}

	nodes := make([]map[string]any, 0, len(variables)+len(missing)+len(resources))
	for _, variable := range variables {
		subtitle := a20Headline(scope) + " variable"
		if variable.Comment != nil && *variable.Comment != "" {
			subtitle = *variable.Comment
		}
		nodes = append(nodes, map[string]any{
			"id":          a20VariableNodeID(variable.ID),
			"type":        "variable",
			"name":        variable.Key,
			"subtitle":    subtitle,
			"reference":   A20VariableReference(scope, variable.Key),
			"missing":     false,
			"zone":        SourcesZone,
			"extra_zones": []string{},
			"status":      nil,
		})
	}
	nodes = append(nodes, missing...)

	resourceNodes, err := s.A20ResourceNodes(resources, nil)
	if err != nil {
		return nil, err
	}
	nodes = append(nodes, resourceNodes...)

	return map[string]any{
		"title":      a20SharedVariablesTitle(scope, owner),
		"title_link": a20SharedVariablesPageLink(s.BaseURL, scope, owner, ownerUUID),
		"can_edit":   canEdit,
		"can_move":   false,
		"layout":     "connect",
		"scope":      scope,
		"zones": []map[string]any{
			{"id": SourcesZone, "name": a20Headline(scope) + " variables", "icon": "variable"},
			{"id": ConnectedZone, "name": "Using these variables", "icon": "link"},
			{"id": ResourcesZone, "name": "Other resources", "icon": "service"},
		},
		"nodes":     nodes,
		"links":     links,
		"positions": []any{},
	}, nil
}

// SharedVariableOwner is a team, project, environment, or server whose shared
// variables a canvas shows.
type SharedVariableOwner struct {
	RowID       int64 // the row id for project, environment, server; the team id for team
	TeamID      int64 // the team id
	Name        string
	ProjectName string
	ProjectUUID string
	UUID        string
}

func a20SharedVariables(ctx context.Context, scope string, owner SharedVariableOwner) ([]models.SharedEnvironmentVariable, error) {
	query := model.Query[models.SharedEnvironmentVariable]().WhereEq("type", scope).OrderBy("key")
	switch scope {
	case "team":
		query = query.WhereEq("team_id", owner.RowID)
	case "project":
		query = query.WhereEq("project_id", owner.RowID)
	case "environment":
		query = query.WhereEq("environment_id", owner.RowID)
	case "server":
		query = query.WhereEq("server_id", owner.RowID)
	}
	variables, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the %s shared variables: %w", scope, err)
	}

	return variables, nil
}

// A20ResourceNodes is SharedVariableCanvas::resourceNodes: the resource cards
// of a connect canvas, in the given zone.
func (s A20Services) A20ResourceNodes(resources []Resource, zone *string) ([]map[string]any, error) {
	environmentIDs := make([]int64, 0, len(resources))
	seen := map[int64]bool{}
	for _, resource := range resources {
		if seen[resource.EnvironmentID] {
			continue
		}
		seen[resource.EnvironmentID] = true
		environmentIDs = append(environmentIDs, resource.EnvironmentID)
	}
	positions, err := A20EnvironmentPositions(s.Context, environmentIDs)
	if err != nil {
		return nil, err
	}
	graph, err := s.A20BuildGraph(s.Context, resources, nil, positions, false)
	if err != nil {
		return nil, err
	}
	target := ResourcesZone
	if zone != nil {
		target = *zone
	}

	nodes := make([]map[string]any, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		resource := a20ResourceOf(resources, a20String(node["id"]))
		node["zone"] = target
		node["extra_zones"] = []string{}
		node["context"] = resource.ProjectName + " / " + resource.EnvironmentName
		node["context_link"] = s.ProjectResourceLink(resource.ProjectUUID, resource.EnvironmentUUID)
		node["project"] = map[string]any{"uuid": resource.ProjectUUID, "name": resource.ProjectName}
		node["environment"] = map[string]any{"uuid": resource.EnvironmentUUID, "name": resource.EnvironmentName}
		nodes = append(nodes, node)
	}

	return nodes, nil
}

// a20SharedVariableLinks is SharedVariableCanvas::links.
func a20SharedVariableLinks(ctx context.Context, scope string, variables []models.SharedEnvironmentVariable, resources []Resource) ([]map[string]any, error) {
	nodeIDByKey := map[string]string{}
	for _, variable := range variables {
		nodeIDByKey[variable.Key] = a20VariableNodeID(variable.ID)
	}
	resourceByMorph := map[string]Resource{}
	for _, resource := range resources {
		resourceByMorph[a20MorphKey(A20MorphTypeOf(resource), resource.ID)] = resource
	}

	environmentVariables, err := a20ResourceVariables(ctx, resources)
	if err != nil {
		return nil, err
	}

	links := make([]map[string]any, 0, 4)
	linkIndex := map[string]int{}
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
		for _, key := range A20ReferencedKeys(scope, value) {
			source, ok := nodeIDByKey[key]
			missing := !ok
			if !ok {
				source = "missing:" + key
			}
			id := source + "|" + resource.UUID
			existing, seen := linkIndex[id]
			if !seen {
				linkIndex[id] = len(links)
				links = append(links, map[string]any{
					"id":        id,
					"source":    source,
					"target":    resource.UUID,
					"key":       key,
					"keys":      []string{},
					"label":     nil,
					"removable": true,
					"missing":   missing,
				})
				existing = len(links) - 1
			}
			keys := append(a20Strings(links[existing]["keys"]), environmentVariable.Key)
			links[existing]["keys"] = keys
			removable, _ := links[existing]["removable"].(bool)
			links[existing]["removable"] = removable && A20IsExactReference(scope, key, value)
		}
	}

	for position := range links {
		keys := a20UniqueStrings(a20Strings(links[position]["keys"]))
		label := any(nil)
		if len(keys) != 1 || keys[0] != a20String(links[position]["key"]) {
			label = strings.Join(keys, ", ")
		}
		links[position]["keys"] = keys
		links[position]["label"] = label
	}

	return links, nil
}

func a20ResourceVariables(ctx context.Context, resources []Resource) ([]models.EnvironmentVariable, error) {
	if len(resources) == 0 {
		return nil, nil
	}

	rows := make([]models.EnvironmentVariable, 0, 4)
	byMorph := map[string][]int64{}
	for _, resource := range resources {
		morph := A20MorphTypeOf(resource)
		byMorph[morph] = append(byMorph[morph], resource.ID)
	}
	for morph, ids := range byMorph {
		variables, err := model.Query[models.EnvironmentVariable]().
			WhereEq("resourceable_type", morph).
			WhereIn("resourceable_id", ids).
			WhereEq("is_preview", false).
			OrderBy("key").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the variables of %s resources: %w", morph, err)
		}
		rows = append(rows, variables...)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Key != rows[j].Key {
			return rows[i].Key < rows[j].Key
		}

		return rows[i].ID < rows[j].ID
	})

	return rows, nil
}

// A20ReferencedKeys returns the keys of the scope that the value references.
func A20ReferencedKeys(scope string, value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	expression := regexp.MustCompile(`\{\{\s*` + regexp.QuoteMeta(scope) + `\.(.+?)\s*\}\}`)
	matches := expression.FindAllStringSubmatch(value, -1)
	keys := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, match := range matches {
		if seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		keys = append(keys, match[1])
	}

	return keys
}

// a20IsExactReference reports whether the value is only the reference.
// A20IsExactReference reports whether the value is only the reference.
func A20IsExactReference(scope, key, value string) bool {
	pattern := `^\{\{\s*` + regexp.QuoteMeta(scope) + `\.` + regexp.QuoteMeta(key) + `\s*\}\}$`

	return regexp.MustCompile(pattern).MatchString(strings.TrimSpace(value))
}

// A20VariableReference is the {{scope.KEY}} reference of a shared variable.
func A20VariableReference(scope, key string) string {
	return "{{" + scope + "." + key + "}}"
}

func a20VariableNodeID(id int64) string {
	return "variable:" + strconv.FormatInt(id, 10)
}

// A20VariableNodeID is the node id of a shared variable.
func A20VariableNodeID(id int64) string {
	return a20VariableNodeID(id)
}

// A20VariableID parses a "variable:123" node id.
func A20VariableID(nodeID string) (int64, bool) {
	value, ok := strings.CutPrefix(nodeID, "variable:")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(value, 10, 64)

	return id, err == nil
}

// A20MissingKey parses a "missing:KEY" node id.
func A20MissingKey(nodeID string) (string, bool) {
	value, ok := strings.CutPrefix(nodeID, "missing:")

	return value, ok
}

func a20SharedVariablesTitle(scope string, owner SharedVariableOwner) string {
	switch scope {
	case "project":
		return owner.Name + " variables"
	case "environment":
		return owner.ProjectName + " / " + owner.Name + " variables"
	case "server":
		return owner.Name + " variables"
	}

	return "Team variables"
}

func a20SharedVariablesPageLink(baseURL, scope string, owner SharedVariableOwner, ownerUUID string) string {
	switch scope {
	case "project":
		return A20URL(baseURL, "/shared-variables/project/"+ownerUUID)
	case "environment":
		return A20URL(baseURL, "/shared-variables/environments/project/"+owner.ProjectUUID+"/environment/"+owner.UUID)
	case "server":
		return A20URL(baseURL, "/shared-variables/server/"+ownerUUID)
	}

	return A20URL(baseURL, "/shared-variables/team")
}

// A20SharedVariablesConnectLink is SharedVariableCanvas::connectLink.
func A20SharedVariablesConnectLink(baseURL, scope string, variable models.SharedEnvironmentVariable, owner SharedVariableOwner) *string {
	query := "?select=" + url.QueryEscape(a20VariableNodeID(variable.ID))
	var link string
	switch scope {
	case "project":
		link = A20URL(baseURL, "/shared-variables/project/"+owner.UUID+"/canvas") + query
	case "environment":
		link = A20URL(baseURL, "/shared-variables/environments/project/"+owner.ProjectUUID+"/environment/"+owner.UUID+"/canvas") + query
	case "server":
		link = A20URL(baseURL, "/shared-variables/server/"+owner.UUID+"/canvas") + query
	default:
		link = A20URL(baseURL, "/shared-variables/team/canvas") + query
	}

	return &link
}

func a20UniqueStrings(values []string) []string {
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if !a20Contains(unique, value) {
			unique = append(unique, value)
		}
	}

	return unique
}
