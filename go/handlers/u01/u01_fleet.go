package u01

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/sentinel"
	"app/jobs"
	"app/models"
)

// U01FleetServerOption is one entry of the server filter.
type U01FleetServerOption struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U01FleetRow is one server row of the fleet table.
type U01FleetRow struct {
	UUID        string   `json:"uuid"`
	Name        string   `json:"name"`
	Online      bool     `json:"online"`
	Reporting   bool     `json:"reporting"`
	CPU         *float64 `json:"cpu"`
	MemUsed     *int64   `json:"memUsed"`
	MemTotal    *int64   `json:"memTotal"`
	DiskUsed    *int64   `json:"diskUsed"`
	DiskTotal   *int64   `json:"diskTotal"`
	DiskPercent *float64 `json:"diskPercent"`
	Load1       *float64 `json:"load1"`
	NetRx       *float64 `json:"netRx"`
	NetTx       *float64 `json:"netTx"`
	Containers  *int64   `json:"containers"`
}

// U01FleetContainer is one row of the busiest containers table.
type U01FleetContainer struct {
	ID         string   `json:"id"`
	Server     string   `json:"server"`
	ServerUUID string   `json:"serverUuid"`
	CPU        *float64 `json:"cpu"`
	MemUsed    *int64   `json:"memUsed"`
	MemPercent *float64 `json:"memPercent"`
	DiskBytes  *int64   `json:"diskBytes"`
	Net        *float64 `json:"net"`
	Name       string   `json:"name"`
	Image      *string  `json:"image"`
	Link       *string  `json:"link"`
}

// U01FleetChart is the trend payload of the fleet charts.
type U01FleetChart struct {
	Range     string                 `json:"range"`
	CPU       []sentinel.SeriesPoint `json:"cpu"`
	Memory    []sentinel.SeriesPoint `json:"memory"`
	Disk      []sentinel.SeriesPoint `json:"disk"`
	Load      []sentinel.SeriesPoint `json:"load"`
	NetworkRX []sentinel.SeriesPoint `json:"networkRx"`
	NetworkTX []sentinel.SeriesPoint `json:"networkTx"`
}

// U01FleetData is the data half of the metrics page, also returned by the
// live poll endpoint.
type U01FleetData struct {
	Servers         []U01FleetServerOption `json:"servers"`
	ServerOptions   []U01FleetServerOption `json:"serverOptions"`
	Enableable      []string               `json:"enableableServers"`
	Range           string                 `json:"range"`
	Server          string                 `json:"server"`
	ContainerMetric string                 `json:"containerMetric"`
	KPIs            sentinel.FleetKPI      `json:"kpis"`
	Rows            []U01FleetRow          `json:"serverRows"`
	TopContainers   []U01FleetContainer    `json:"topContainers"`
	Chart           U01FleetChart          `json:"chartData"`
}

// U01FleetProps is the full page.
type U01FleetProps struct {
	U01FleetData
}

func (u01FleetPage) Component() string { return "Metrics" }

type u01FleetPage struct{ U01FleetProps }

// U01Metrics answers GET /metrics, the fleet metrics page.
func U01Metrics(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return inertia.RenderPage(u01FleetPage{U01FleetProps{}})
	}

	data, err := u01FleetDataFor(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.RenderPage(u01FleetPage{U01FleetProps{data}})
}

// U01MetricsData answers GET /metrics/data for the live poll.
func U01MetricsData(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.JSON(U01FleetData{})
	}

	// The PHP poll target refuses a faster rate than once a minute.
	key := "metrics-poll:" + fmt.Sprint(user.ID)
	allowed, err := cache.Add(r.Context(), key, "1", 59*time.Second)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.JSON(U01FleetData{})
	}

	data, err := u01FleetDataFor(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(data)
}

// u01FleetDataFor loads the servers, the filters and the metrics of the page.
func u01FleetDataFor(r *web.Request, user *models.User, teamID int64) (U01FleetData, error) {
	ctx := r.Context()
	data := U01FleetData{
		Servers:         []U01FleetServerOption{},
		ServerOptions:   []U01FleetServerOption{},
		Enableable:      []string{},
		Range:           u01Range(r.URL.Query().Get("range")),
		Server:          r.URL.Query().Get("server"),
		ContainerMetric: u01ContainerMetric(r.URL.Query().Get("cmetric")),
		Rows:            []U01FleetRow{},
		TopContainers:   []U01FleetContainer{},
		Chart:           U01FleetChart{Range: u01Range(r.URL.Query().Get("range"))},
	}

	teamServers, err := u01TeamServers(ctx, teamID)
	if err != nil {
		return data, err
	}

	enabled := make([]models.Server, 0, len(teamServers))
	for index := range teamServers {
		server := &teamServers[index]
		if !server.IsMetricsEnabled() {
			continue
		}
		view, err := u01ServerVisible(ctx, user, server)
		if err != nil {
			return data, err
		}
		if !view {
			return data, &u01HTTPError{status: 403, message: "This action is unauthorized."}
		}
		enabled = append(enabled, *server)
	}

	options := make([]U01FleetServerOption, 0, len(enabled))
	for _, server := range enabled {
		options = append(options, U01FleetServerOption{UUID: server.UUID, Name: server.Name})
	}
	data.Servers = options
	data.ServerOptions = options

	if data.Server != "" {
		found := false
		for _, option := range options {
			if option.UUID == data.Server {
				found = true
				break
			}
		}
		if !found {
			data.Server = ""
		}
	}

	if len(enabled) == 0 {
		for index := range teamServers {
			server := &teamServers[index]
			if server.IsMetricsEnabled() || !server.IsSentinelEnabled() || !server.IsFunctional() {
				continue
			}
			update, err := u01CanUpdateServer(ctx, user, server)
			if err != nil {
				return data, err
			}
			if update {
				data.Enableable = append(data.Enableable, server.Name)
			}
		}

		return data, nil
	}

	targets := enabled
	if data.Server != "" {
		targets = make([]models.Server, 0, 1)
		for _, server := range enabled {
			if server.UUID == data.Server {
				targets = append(targets, server)
				break
			}
		}
	}

	clients := map[string]*sentinel.MetricsClient{}
	list := make([]*sentinel.MetricsClient, 0, len(targets))
	for index := range targets {
		server := &targets[index]
		if !server.IsFunctional() {
			continue
		}
		client := u01MetricsClient(ctx, server)
		clients[server.UUID] = client
		list = append(list, client)
	}
	sentinel.PrefetchConcurrently(ctx, list, data.Range)

	cpuSeries := make([][]sentinel.SeriesPoint, 0, len(targets))
	memorySeries := make([][]sentinel.SeriesPoint, 0, len(targets))
	diskSeries := make([][]sentinel.SeriesPoint, 0, len(targets))
	loadSeries := make([][]sentinel.SeriesPoint, 0, len(targets))
	networkRX := make([][]sentinel.SeriesPoint, 0, len(targets))
	networkTX := make([][]sentinel.SeriesPoint, 0, len(targets))
	containers := make([]sentinel.ContainerUsage, 0)
	containerServer := map[string]models.Server{}
	rows := make([]sentinel.FleetRow, 0, len(targets))

	for index := range targets {
		server := &targets[index]
		client := clients[server.UUID]
		var summary *sentinel.MetricsSummary
		if client != nil {
			summary = client.Summary(ctx)
		}

		for _, metric := range []string{"cpu", "memory", "disk", "load"} {
			read := client != nil && (summary != nil || metric == "cpu" || metric == "memory")
			var series []sentinel.SeriesPoint
			if read {
				series = client.History(ctx, metric, data.Range)
			}
			switch metric {
			case "cpu":
				cpuSeries = append(cpuSeries, series)
			case "memory":
				memorySeries = append(memorySeries, series)
			case "disk":
				diskSeries = append(diskSeries, series)
			case "load":
				loadSeries = append(loadSeries, series)
			}
		}

		if summary == nil {
			rows = append(rows, u01RowWithoutMetrics(server))
			networkRX = append(networkRX, []sentinel.SeriesPoint{})
			networkTX = append(networkTX, []sentinel.SeriesPoint{})

			continue
		}

		liveContainers := client.ContainersCurrent(ctx)
		count := int64(len(liveContainers))
		rows = append(rows, sentinel.FleetRow{
			Name:        server.Name,
			Online:      true,
			Reporting:   true,
			CPU:         summary.CPU,
			MemUsed:     summary.MemUsed,
			MemTotal:    summary.MemTotal,
			DiskUsed:    summary.DiskUsed,
			DiskTotal:   summary.DiskTotal,
			DiskPercent: summary.DiskPercent,
			NetRx:       summary.NetRx,
			NetTx:       summary.NetTx,
			Load1:       summary.Load1,
			Containers:  count,
		})
		for containerIndex := range liveContainers {
			containers = append(containers, liveContainers[containerIndex])
			containerServer[liveContainers[containerIndex].ID] = *server
		}

		network := client.NetworkHistory(ctx, data.Range)
		networkRX = append(networkRX, network.RX)
		networkTX = append(networkTX, network.TX)
	}

	data.KPIs = sentinel.FleetKPIs(rows)
	data.Rows = make([]U01FleetRow, 0, len(rows))
	for index, row := range rows {
		server := targets[index]
		data.Rows = append(data.Rows, U01FleetRow{
			UUID:        server.UUID,
			Name:        server.Name,
			Online:      row.Online,
			Reporting:   row.Reporting,
			CPU:         row.CPU,
			MemUsed:     row.MemUsed,
			MemTotal:    row.MemTotal,
			DiskUsed:    row.DiskUsed,
			DiskTotal:   row.DiskTotal,
			DiskPercent: row.DiskPercent,
			Load1:       row.Load1,
			NetRx:       row.NetRx,
			NetTx:       row.NetTx,
			Containers:  u01Int64Pointer(row.Containers),
		})
	}

	ranked := sentinel.RankContainers(containers, data.ContainerMetric, 20)
	meta, err := u01ContainerMeta(ctx, teamID, ranked)
	if err != nil {
		return data, err
	}
	data.TopContainers = make([]U01FleetContainer, 0, len(ranked))
	seen := map[string]bool{}
	for _, container := range ranked {
		info := meta[container.ID]
		server, hasServer := containerServer[container.ID]
		if !hasServer {
			server = models.Server{}
		}
		row := U01FleetContainer{
			ID: container.ID, Server: server.Name, ServerUUID: server.UUID,
			CPU: container.CPU, MemUsed: container.MemUsed, MemPercent: container.MemPercent,
			DiskBytes: container.DiskBytes, Net: container.Net,
			Name: container.ID, Image: info.Image, Link: info.Link,
		}
		if info.Name != "" {
			row.Name = info.Name
		}
		if seen[container.ID+server.UUID] {
			continue
		}
		seen[container.ID+server.UUID] = true
		data.TopContainers = append(data.TopContainers, row)
	}

	data.Chart = U01FleetChart{
		Range:     data.Range,
		CPU:       sentinel.SumSeriesByBucket(cpuSeries, "avg"),
		Memory:    sentinel.SumSeriesByBucket(memorySeries, "sum"),
		Disk:      sentinel.SumSeriesByBucket(diskSeries, "avg"),
		Load:      sentinel.SumSeriesByBucket(loadSeries, "avg"),
		NetworkRX: sentinel.SumSeriesByBucket(networkRX, "sum"),
		NetworkTX: sentinel.SumSeriesByBucket(networkTX, "sum"),
	}

	return data, nil
}

// U01MetricsEnable answers POST /metrics/enable: it turns metrics on for every
// server that can report them and starts Sentinel.
func U01MetricsEnable(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	ctx := r.Context()
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.Abort(403)
	}

	teamServers, err := u01TeamServers(ctx, teamID)
	if err != nil {
		return web.Fail(err)
	}

	candidates := make([]*models.Server, 0)
	for index := range teamServers {
		server := &teamServers[index]
		if server.IsMetricsEnabled() || !server.IsSentinelEnabled() || !server.IsFunctional() {
			continue
		}
		update, err := u01CanUpdateServer(ctx, user, server)
		if err != nil {
			return web.Fail(err)
		}
		if update {
			candidates = append(candidates, server)
		}
	}
	if len(candidates) == 0 {
		return web.Redirect("/metrics")
	}

	enabled := 0
	failed := make([]string, 0)
	for _, server := range candidates {
		if server.Settings == nil {
			failed = append(failed, server.Name)
			continue
		}
		if err := models.F14Update(ctx, server.Settings, map[string]any{"is_metrics_enabled": true}); err != nil {
			failed = append(failed, server.Name)
			continue
		}
		audit.Log(ctx, "ui.server.sentinel.updated", map[string]any{
			"team_id":        server.TeamID,
			"server_uuid":    server.UUID,
			"server_name":    server.Name,
			"changed_fields": []string{"is_metrics_enabled"},
		}, models.AuditLevelInfo)
		if _, err := queue.Dispatch(ctx, jobs.E20eRestartSentinel{Server: *server}); err != nil {
			failed = append(failed, server.Name)
			continue
		}
		enabled++
	}

	if enabled > 0 {
		message := "Metrics enabled on 1 server. Sentinel is starting, data shows in about one minute."
		if enabled > 1 {
			message = fmt.Sprintf("Metrics enabled on %d servers. Sentinel is starting, data shows in about one minute.", enabled)
		}
		inertia.Flash(r, "toast", map[string]string{"type": "success", "message": message})
	}
	if len(failed) > 0 {
		message := "Could not enable metrics on "
		for index, name := range failed {
			if index > 0 {
				message += ", "
			}
			message += name
		}
		inertia.Flash(r, "toast", map[string]string{
			"type": "error", "message": message + ". Check the server settings and try again.",
		})
	}

	return web.Redirect("/metrics")
}

// u01ContainerMetric normalizes the container ranking metric.
func u01ContainerMetric(value string) string {
	switch value {
	case "memory", "disk", "network":
		return value
	}

	return "cpu"
}

// u01RowWithoutMetrics is the row of a server whose Sentinel returned no
// current metrics.
func u01RowWithoutMetrics(server *models.Server) sentinel.FleetRow {
	return sentinel.FleetRow{Name: server.Name, Online: server.IsFunctional(), Reporting: false}
}

// u01Int64Pointer returns nil for zero, so JSON stays null when the row never
// had a container count.
func u01Int64Pointer(value int64) *int64 {
	return &value
}

// U01FleetContainerMeta is the display metadata of one Sentinel container id.
type U01FleetContainerMeta struct {
	Name  string
	Image *string
	Link  *string
}

// u01ContainerMeta resolves Sentinel container ids to team-owned resources.
func u01ContainerMeta(ctx context.Context, teamID int64, containers []sentinel.ContainerUsage) (map[string]U01FleetContainerMeta, error) {
	meta := map[string]U01FleetContainerMeta{}
	ids := make([]string, 0, len(containers))
	seen := map[string]bool{}
	for _, container := range containers {
		if container.ID == "" || seen[container.ID] {
			continue
		}
		seen[container.ID] = true
		ids = append(ids, container.ID)
	}
	if len(ids) == 0 {
		return meta, nil
	}

	applications, err := model.Query[models.Application]().
		WhereIn("uuid", ids).
		WhereRelationEq("environment.project.team", "id", teamID).
		With("environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of the containers: %w", err)
	}
	for _, application := range applications {
		image := applicationImage(&application)
		var link *string
		if application.Environment != nil && application.Environment.Project != nil {
			value := "/project/" + application.Environment.Project.UUID +
				"/environment/" + application.Environment.UUID + "/application/" + application.UUID + "/metrics"
			link = &value
		}
		meta[application.UUID] = U01FleetContainerMeta{Name: application.Name, Image: u01DerefString(image), Link: link}
	}

	services, err := model.Query[models.Service]().
		WhereIn("uuid", ids).
		WhereRelationEq("environment.project.team", "id", teamID).
		With("environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of the containers: %w", err)
	}
	for _, service := range services {
		meta[service.UUID] = U01FleetContainerMeta{Name: service.Name}
	}

	for _, load := range []func(context.Context, int64, []string) ([]models.Resource, error){
		u01PostgresResources, u01MysqlResources, u01MariadbResources, u01MongodbResources,
		u01RedisResources, u01KeydbResources, u01DragonflyResources, u01ClickhouseResources,
		u01SqliteResources,
	} {
		resources, err := load(ctx, teamID, ids)
		if err != nil {
			return nil, err
		}
		for _, resource := range resources {
			meta[resource.ResourceUUID()] = U01FleetContainerMeta{Name: resource.ResourceName()}
		}
	}

	return meta, nil
}

// u01ResourcesByUUID loads the rows of one model by uuid, in the team.
func u01ResourcesByUUID[T any, PT interface {
	*T
	models.Resource
}](ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	rows, err := model.Query[T]().
		WhereIn("uuid", ids).
		WhereRelationEq("environment.project.team", "id", teamID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load resources by uuid: %w", err)
	}
	resources := make([]models.Resource, 0, len(rows))
	for index := range rows {
		resources = append(resources, PT(&rows[index]))
	}

	return resources, nil
}

func u01PostgresResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandalonePostgresql](ctx, teamID, ids)
}

func u01MysqlResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneMysql](ctx, teamID, ids)
}

func u01MariadbResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneMariadb](ctx, teamID, ids)
}

func u01MongodbResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneMongodb](ctx, teamID, ids)
}

func u01RedisResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneRedis](ctx, teamID, ids)
}

func u01KeydbResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneKeydb](ctx, teamID, ids)
}

func u01DragonflyResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneDragonfly](ctx, teamID, ids)
}

func u01ClickhouseResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneClickhouse](ctx, teamID, ids)
}

func u01SqliteResources(ctx context.Context, teamID int64, ids []string) ([]models.Resource, error) {
	return u01ResourcesByUUID[models.StandaloneSqlite](ctx, teamID, ids)
}

// u01DerefString returns nil for an empty string.
func u01DerefString(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}

	return value
}

// applicationImage is the image an application runs, for the table.
func applicationImage(application *models.Application) *string {
	if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
		tag := ""
		if application.DockerRegistryImageTag != nil {
			tag = ":" + *application.DockerRegistryImageTag
		}
		value := *application.DockerRegistryImageName + tag

		return &value
	}

	return nil
}
