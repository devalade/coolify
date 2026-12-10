package servers

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/docker"
	"app/internal/serveractions"
	"app/models"
)

// U15b's resources page: App\Livewire\Server\Resources, managed resources and
// the Docker containers that Coolify does not manage.

// U15bResourceRow is one managed resource of the server.
type U15bResourceRow struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Href        string `json:"href"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	StatusType  string `json:"statusType"`
}

// U15bContainerRow is one unmanaged Docker container of the server.
type U15bContainerRow struct {
	ID    string `json:"id"`
	Names string `json:"names"`
	Image string `json:"image"`
	State string `json:"state"`
}

// u15bResourceOwner is the environment of a resource row.
type u15bResourceOwner struct {
	UUID          string `db:"uuid"`
	EnvironmentID int64  `db:"environment_id"`
}

// u15bEnvironmentRow is the project and uuid of an environment.
type u15bEnvironmentRow struct {
	ID        int64  `db:"id"`
	UUID      string `db:"uuid"`
	Name      string `db:"name"`
	ProjectID int64  `db:"project_id"`
}

// u15bProjectRow is the uuid and name of a project.
type u15bProjectRow struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
	Name string `db:"name"`
}

// U15Resources answers GET /server/{server_uuid}/resources.
func U15Resources(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	tab := r.URL.Query().Get("tab")
	if tab != "unmanaged" {
		tab = "managed"
	}
	perPage := u15bIntQuery(r, "perPage", 10)
	if perPage < 1 {
		perPage = 1
	}
	if perPage > 100 {
		perPage = 100
	}
	sortKey := u15bSortQuery(r.URL.Query().Get("sort"), tab)
	search := strings.TrimSpace(r.URL.Query().Get("search"))

	var managed []U15bResourceRow
	containers := []U15bContainerRow{}
	if tab == "managed" {
		managed, err = u15bManagedRows(r.Context(), server)
		if err != nil {
			return web.Fail(err)
		}
		managed = u15bSearchAndSortResources(managed, search, sortKey)
	} else {
		containers, err = u15bUnmanagedContainers(r.Context(), server)
		if err != nil {
			return web.Fail(err)
		}
		containers = u15bSearchAndSortContainers(containers, search, sortKey)
	}

	total := len(managed)
	if tab == "unmanaged" {
		total = len(containers)
	}
	lastPage := (total + perPage - 1) / perPage
	if lastPage < 1 {
		lastPage = 1
	}
	page := u15bIntQuery(r, "page", 1)
	if page < 1 {
		page = 1
	}
	if page > lastPage {
		page = lastPage
	}
	from := (page - 1) * perPage
	to := min(from+perPage, total)

	pageManaged := []U15bResourceRow{}
	pageContainers := []U15bContainerRow{}
	if tab == "managed" && from < total {
		pageManaged = managed[from:to]
	}
	if tab == "unmanaged" && from < total {
		pageContainers = containers[from:to]
	}

	return inertia.Render("Server/Resources", inertia.Props{
		"server":     u13Summary(server),
		"canManage":  canManage,
		"tab":        tab,
		"search":     search,
		"sort":       sortKey,
		"perPage":    perPage,
		"page":       page,
		"lastPage":   lastPage,
		"total":      total,
		"from":       from + 1,
		"to":         to,
		"resources":  pageManaged,
		"containers": pageContainers,
	})
}

// u15bIntQuery reads an integer query parameter.
func u15bIntQuery(r *web.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}

	return value
}

// u15bSortQuery keeps a sort key of the columns of the active tab.
func u15bSortQuery(value, tab string) string {
	allowed := map[string]bool{"name": true, "status": true}
	if tab == "managed" {
		allowed["project"] = true
		allowed["environment"] = true
		allowed["type"] = true
	} else {
		allowed["image"] = true
	}
	parts := strings.SplitN(value, "_", 2)
	if len(parts) != 2 || !allowed[parts[0]] || (parts[1] != "asc" && parts[1] != "desc") {
		return "name_asc"
	}

	return value
}

// u15bManagedRows lists the resources of the server with their project and
// environment, as Server::definedResources() and the sort callbacks do.
func u15bManagedRows(ctx context.Context, server *models.Server) ([]U15bResourceRow, error) {
	resources, err := a03DefinedResources(ctx, server)
	if err != nil {
		return nil, err
	}

	owners := map[string]u15bResourceOwner{}
	var environmentIDs []int64
	for _, resource := range resources {
		table := u15bResourceTable(resource.Resource)
		if table == "" {
			continue
		}
		rows, err := db.Table(table).WhereEq("uuid", resource.UUID).Get[u15bResourceOwner](ctx)
		if err != nil {
			return nil, fmt.Errorf("read the environment of %s %s: %w", resource.Resource, resource.UUID, err)
		}
		if len(rows) == 0 {
			continue
		}
		owners[resource.UUID] = rows[0]
		environmentIDs = append(environmentIDs, rows[0].EnvironmentID)
	}

	environments := map[int64]u15bEnvironmentRow{}
	projects := map[int64]u15bProjectRow{}
	if len(environmentIDs) > 0 {
		rows, err := db.Table("environments").WhereIn("id", environmentIDs).Get[u15bEnvironmentRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the environments of server %d: %w", server.ID, err)
		}
		projectIDs := make([]int64, 0, len(rows))
		for _, row := range rows {
			environments[row.ID] = row
			projectIDs = append(projectIDs, row.ProjectID)
		}
		if len(projectIDs) > 0 {
			projectRows, err := db.Table("projects").WhereIn("id", projectIDs).Get[u15bProjectRow](ctx)
			if err != nil {
				return nil, fmt.Errorf("list the projects of server %d: %w", server.ID, err)
			}
			for _, row := range projectRows {
				projects[row.ID] = row
			}
		}
	}

	rows := make([]U15bResourceRow, 0, len(resources))
	for _, resource := range resources {
		row := U15bResourceRow{
			UUID:       resource.UUID,
			Name:       resource.Name,
			Type:       u15bHeadline(resource.Resource),
			Status:     u15bResourceStatusLabel(resource.Status),
			StatusType: u15bResourceStatusType(resource.Status),
		}
		owner, ok := owners[resource.UUID]
		if !ok {
			rows = append(rows, row)
			continue
		}
		environment, ok := environments[owner.EnvironmentID]
		if !ok {
			rows = append(rows, row)
			continue
		}
		project := projects[environment.ProjectID]
		row.Environment = environment.Name
		row.Project = project.Name
		row.Href = u15bResourceHref(resource.Resource, project.UUID, environment.UUID, resource.UUID)
		rows = append(rows, row)
	}

	return rows, nil
}

// u15bResourceTable is the table that stores the environment of a resource.
func u15bResourceTable(resource string) string {
	switch resource {
	case "application":
		return "applications"
	case "service":
		return "services"
	case "standalone-postgresql":
		return "standalone_postgresqls"
	case "standalone-redis":
		return "standalone_redis"
	case "standalone-mongodb":
		return "standalone_mongodbs"
	case "standalone-mysql":
		return "standalone_mysqls"
	case "standalone-mariadb":
		return "standalone_mariadbs"
	case "standalone-keydb":
		return "standalone_keydbs"
	case "standalone-dragonfly":
		return "standalone_dragonflies"
	case "standalone-clickhouse":
		return "standalone_clickhouses"
	case "standalone-sqlite":
		return "standalone_sqlites"
	}

	return ""
}

// u15bResourceHref is Resource::link() for a server resource.
func u15bResourceHref(resource, projectUUID, environmentUUID, uuid string) string {
	base := "/project/" + projectUUID + "/environment/" + environmentUUID
	if resource == "application" || resource == "service" {
		return base + "/" + resource + "/" + uuid
	}

	return base + "/database/" + uuid
}

// u15bResourceStatusLabel is str($status)->headline().
func u15bResourceStatusLabel(status string) string {
	if status == "" {
		return "Unknown"
	}

	return u15bHeadline(status)
}

// u15bResourceStatusType is the badge type of the resources table.
func u15bResourceStatusType(status string) string {
	lower := strings.ToLower(status)
	switch {
	case strings.Contains(lower, "running"):
		return "success"
	case strings.Contains(lower, "failed"), strings.Contains(lower, "exited"):
		return "error"
	default:
		return "warning"
	}
}

// u15bSearchAndSortResources filters by name and sorts with SORT_NATURAL and
// SORT_FLAG_CASE, as the Livewire component does.
func u15bSearchAndSortResources(rows []U15bResourceRow, search, sortKey string) []U15bResourceRow {
	field, direction := u15bSplitSort(sortKey)
	filtered := make([]U15bResourceRow, 0, len(rows))
	for _, row := range rows {
		if search != "" && !u15bContainsFold(row.Name, search) {
			continue
		}
		filtered = append(filtered, row)
	}
	sort.SliceStable(filtered, func(left, right int) bool {
		return u15bNaturalCompare(filtered[left].Name, filtered[right].Name) < 0
	})
	sort.SliceStable(filtered, func(left, right int) bool {
		comparison := u15bNaturalCompare(u15bResourceSortValue(filtered[left], field), u15bResourceSortValue(filtered[right], field))
		if direction == "desc" {
			return comparison > 0
		}

		return comparison < 0
	})

	return filtered
}

// u15bResourceSortValue is the sort callback of one column.
func u15bResourceSortValue(row U15bResourceRow, field string) string {
	switch field {
	case "project":
		return row.Project
	case "environment":
		return row.Environment
	case "type":
		return row.Type
	case "status":
		return row.Status
	default:
		return row.Name
	}
}

// u15bSearchAndSortContainers filters unmanaged containers by name.
func u15bSearchAndSortContainers(rows []U15bContainerRow, search, sortKey string) []U15bContainerRow {
	field, direction := u15bSplitSort(sortKey)
	filtered := make([]U15bContainerRow, 0, len(rows))
	for _, row := range rows {
		if search != "" && !u15bContainsFold(row.Names, search) {
			continue
		}
		filtered = append(filtered, row)
	}
	sort.SliceStable(filtered, func(left, right int) bool {
		comparison := u15bNaturalCompare(u15bContainerSortValue(filtered[left], field), u15bContainerSortValue(filtered[right], field))
		if direction == "desc" {
			return comparison > 0
		}

		return comparison < 0
	})
	sort.SliceStable(filtered, func(left, right int) bool {
		return u15bNaturalCompare(filtered[left].Names, filtered[right].Names) < 0
	})

	return filtered
}

// u15bContainerSortValue is the sort callback of one container column.
func u15bContainerSortValue(row U15bContainerRow, field string) string {
	switch field {
	case "image":
		return row.Image
	case "status":
		return row.State
	default:
		return row.Names
	}
}

// u15bSplitSort splits name_asc into its column and direction.
func u15bSplitSort(sortKey string) (string, string) {
	parts := strings.SplitN(sortKey, "_", 2)
	if len(parts) != 2 {
		return "name", "asc"
	}

	return parts[0], parts[1]
}

// u15bContainsFold is str()->contains($search, ignoreCase: true).
func u15bContainsFold(value, search string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(search))
}

// u15bNaturalCompare compares SORT_NATURAL|SORT_FLAG_CASE style: numbers in a
// string compare by value, letters by lower-case rune.
func u15bNaturalCompare(left, right string) int {
	left = strings.ToLower(left)
	right = strings.ToLower(right)
	leftIndex, rightIndex := 0, 0
	for leftIndex < len(left) && rightIndex < len(right) {
		leftDigit := left[leftIndex] >= '0' && left[leftIndex] <= '9'
		rightDigit := right[rightIndex] >= '0' && right[rightIndex] <= '9'
		if leftDigit && rightDigit {
			leftStart, rightStart := leftIndex, rightIndex
			for leftIndex < len(left) && left[leftIndex] >= '0' && left[leftIndex] <= '9' {
				leftIndex++
			}
			for rightIndex < len(right) && right[rightIndex] >= '0' && right[rightIndex] <= '9' {
				rightIndex++
			}
			leftNumber, _ := strconv.ParseUint(strings.TrimLeft(left[leftStart:leftIndex], "0"), 10, 64)
			rightNumber, _ := strconv.ParseUint(strings.TrimLeft(right[rightStart:rightIndex], "0"), 10, 64)
			if leftNumber != rightNumber {
				if leftNumber < rightNumber {
					return -1
				}

				return 1
			}

			continue
		}
		if left[leftIndex] != right[rightIndex] {
			if left[leftIndex] < right[rightIndex] {
				return -1
			}

			return 1
		}
		leftIndex++
		rightIndex++
	}
	switch {
	case leftIndex < len(left):
		return 1
	case rightIndex < len(right):
		return -1
	default:
		return 0
	}
}

// u15bUnmanagedContainers is Server::loadUnmanagedContainers().
func u15bUnmanagedContainers(ctx context.Context, server *models.Server) ([]U15bContainerRow, error) {
	if !server.IsFunctional() {
		return []U15bContainerRow{}, nil
	}
	exec, err := u15bExecutor(ctx, server)
	if err != nil {
		return nil, err
	}
	output, err := exec.Execute(ctx, []string{"docker ps -a --format '{{json .}}'"}, serveractions.ExecOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the containers of server %d: %w", server.ID, err)
	}

	rows := make([]U15bContainerRow, 0)
	for _, container := range docker.ParseContainerJSONLines(output) {
		labels, _ := container["Labels"].(string)
		if strings.Contains(labels, "coolify.managed") {
			continue
		}
		rows = append(rows, U15bContainerRow{
			ID:    u15bStringValue(container["ID"]),
			Names: u15bStringValue(container["Names"]),
			Image: u15bStringValue(container["Image"]),
			State: u15bStringValue(container["State"]),
		})
	}

	return rows, nil
}

// U15ResourcesContainerAction answers POST
// /server/{server_uuid}/resources/unmanaged/{container}/{action}: start, stop
// or restart one unmanaged container.
func U15ResourcesContainerAction(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	container := r.PathValue("container")
	action := r.PathValue("action")
	command := ""
	switch action {
	case "start":
		command = "docker start " + u15bShellArg(container)
	case "stop":
		command = "docker stop " + u15bShellArg(container)
	case "restart":
		command = "docker restart " + u15bShellArg(container)
	default:
		return web.Abort(404)
	}
	if !u15bContainerNamePattern.MatchString(container) {
		u13FlashToast(r, "error", "Invalid container identifier.")

		return web.Back()
	}
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if _, err := exec.Execute(r.Context(), []string{command}, serveractions.ExecOptions{}); err != nil {
		return web.Fail(fmt.Errorf("run %s on server %d: %w", action, server.ID, err))
	}
	u13FlashToast(r, "success", "Container "+map[string]string{"start": "started.", "stop": "stopped.", "restart": "restarted."}[action])

	return web.Back()
}

// u15bStringValue reads a parsed JSON string field.
func u15bStringValue(value any) string {
	text, _ := value.(string)

	return text
}

// u15bShellArg quotes a value for the remote shell.
func u15bShellArg(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
