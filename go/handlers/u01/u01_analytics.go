package u01

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/sentinel"
	"app/models"
)

// u01BreakdownLimits are the row limits of the traffic shapes.
const (
	u01TrafficLimit        = 50
	u01LeaderboardAppLimit = 200
)

// u01Breakdowns are the dimensions of the analytics page.
var u01Breakdowns = []string{
	"country", "city", "referer", "browser", "os", "device", "protocol",
	"cache", "status", "agent", "ip", "useragent",
}

// U01TrafficServerOption is one server filter entry.
type U01TrafficServerOption struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U01TrafficAppOption is one application or service filter entry.
type U01TrafficAppOption struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Header bool   `json:"header,omitempty"`
}

// U01TrafficAppRow is one row of the application leaderboard.
type U01TrafficAppRow struct {
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	Domain    *string `json:"domain"`
	Link      *string `json:"link"`
	IsService bool    `json:"isService"`
	Requests  int64   `json:"requests"`
	Bandwidth int64   `json:"bandwidth"`
}

// U01TrafficHostRow is one row of the host leaderboard.
type U01TrafficHostRow struct {
	Host      string `json:"host"`
	Requests  int64  `json:"requests"`
	Bandwidth int64  `json:"bandwidth"`
}

// U01AnalyticsProps are the props of the Analytics page.
type U01AnalyticsProps struct {
	Servers            []U01TrafficServerOption                  `json:"servers"`
	ServerOptions      []U01TrafficServerOption                  `json:"serverOptions"`
	AppOptions         []U01TrafficAppOption                     `json:"appOptions"`
	GroupedOptions     []U01TrafficAppOption                     `json:"appGroupedOptions"`
	Range              string                                    `json:"range"`
	ServerUuid         string                                    `json:"serverUuid"`
	AppUuid            string                                    `json:"appUuid"`
	Live               bool                                      `json:"live"`
	Overview           *sentinel.Overview                        `json:"overview"`
	LatencyApproximate bool                                      `json:"latencyApproximate"`
	UniquesApproximate bool                                      `json:"uniquesApproximate"`
	TopApps            []U01TrafficAppRow                        `json:"topApps"`
	TopHosts           []U01TrafficHostRow                       `json:"topHosts"`
	TopPaths           []sentinel.Path                           `json:"topPaths"`
	Breakdowns         map[string][]sentinel.AggregatedBreakdown `json:"breakdowns"`
	Attribution        *string                                   `json:"attribution"`
	IPMode             string                                    `json:"ipMode"`
	Series             []sentinel.SeriesBucket                   `json:"series"`
	EligibleDisabled   []U01TrafficServerOption                  `json:"eligibleDisabledServers"`
	NudgeKey           string                                    `json:"nudgeKey"`
	ChartID            string                                    `json:"chartId"`
	Scoped             bool                                      `json:"scoped"`
}

func (u01AnalyticsPage) Component() string { return "Analytics" }

type u01AnalyticsPage struct{ U01AnalyticsProps }

// U01Analytics answers GET /analytics and GET /server/{server_uuid}/analytics.
func U01Analytics(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return inertia.RenderPage(u01AnalyticsPage{})
	}

	scoped := strings.TrimSpace(r.PathValue("server_uuid"))
	props, status := u01AnalyticsFor(r, user, teamID, scoped)
	if status != nil {
		return status
	}

	return inertia.RenderPage(u01AnalyticsPage{props})
}

// u01AnalyticsFor builds the analytics props, for one server or the team.
func u01AnalyticsFor(r *web.Request, user *models.User, teamID int64, scoped string) (U01AnalyticsProps, *web.Response) {
	ctx := r.Context()
	props := U01AnalyticsProps{
		Servers:          []U01TrafficServerOption{},
		ServerOptions:    []U01TrafficServerOption{},
		AppOptions:       []U01TrafficAppOption{},
		GroupedOptions:   []U01TrafficAppOption{},
		Range:            u01Range(r.URL.Query().Get("range")),
		ServerUuid:       r.URL.Query().Get("server"),
		AppUuid:          r.URL.Query().Get("app"),
		TopApps:          []U01TrafficAppRow{},
		TopHosts:         []U01TrafficHostRow{},
		TopPaths:         []sentinel.Path{},
		Breakdowns:       map[string][]sentinel.AggregatedBreakdown{},
		Series:           []sentinel.SeriesBucket{},
		EligibleDisabled: []U01TrafficServerOption{},
		IPMode:           string(models.TrafficIPModeFull),
		ChartID:          "global-analytics",
	}
	props.Live = r.URL.Query().Get("live") == "1"

	servers, err := u01TeamServers(ctx, teamID)
	if err != nil {
		return props, web.Fail(err)
	}

	resources, err := u01TeamTrafficResources(ctx, teamID, servers)
	if err != nil {
		return props, web.Fail(err)
	}

	if scoped != "" {
		var server *models.Server
		for index := range servers {
			if servers[index].UUID == scoped {
				server = &servers[index]
				break
			}
		}
		if server == nil {
			return props, u01NotFound("Server not found.")
		}
		props.Scoped = true
		props.ServerUuid = server.UUID
		props.ChartID = "server-analytics-" + server.UUID
		props.ServerOptions = []U01TrafficServerOption{{UUID: server.UUID, Name: server.Name}}
		if server.IsTrafficAnalyticsEnabled() {
			props.Servers = []U01TrafficServerOption{{UUID: server.UUID, Name: server.Name}}
		}
	} else {
		for _, server := range servers {
			if !server.IsTrafficAnalyticsEnabled() {
				continue
			}
			option := U01TrafficServerOption{UUID: server.UUID, Name: server.Name}
			props.Servers = append(props.Servers, option)
			props.ServerOptions = append(props.ServerOptions, option)
		}
		if props.ServerUuid != "" && !u01HasServerOption(props.ServerOptions, props.ServerUuid) {
			props.ServerUuid = ""
		}
		for _, server := range servers {
			if server.IsTrafficAnalyticsEnabled() || server.IsSwarm() || server.IsBuildServer() {
				continue
			}
			props.EligibleDisabled = append(props.EligibleDisabled, U01TrafficServerOption{UUID: server.UUID, Name: server.Name})
		}
		uuids := make([]string, 0, len(props.EligibleDisabled))
		for _, option := range props.EligibleDisabled {
			uuids = append(uuids, option.UUID)
		}
		sort.Strings(uuids)
		sum := md5.Sum([]byte(strings.Join(uuids, ",")))
		props.NudgeKey = hex.EncodeToString(sum[:])[:12]
	}

	enabled := make(map[string]bool, len(props.Servers))
	for _, option := range props.Servers {
		enabled[option.UUID] = true
	}

	// The application filter lists the resources that live on an enabled
	// server, grouped under their project.
	options := make([]U01TrafficAppOption, 0, len(resources))
	groups := map[string][]*u01TrafficResource{}
	for index := range resources {
		resource := &resources[index]
		if !enabled[resource.ServerUUID] {
			continue
		}
		if props.ServerUuid != "" && resource.ServerUUID != props.ServerUuid {
			continue
		}
		options = append(options, U01TrafficAppOption{Value: resource.UUID, Label: resource.Name})
		groups[resource.ProjectName] = append(groups[resource.ProjectName], resource)
	}
	sort.SliceStable(options, func(i, j int) bool {
		return strings.ToLower(options[i].Label) < strings.ToLower(options[j].Label)
	})
	props.AppOptions = options
	if props.AppUuid != "" && !u01HasAppOption(options, props.AppUuid) {
		props.AppUuid = ""
	}

	groupNames := make([]string, 0, len(groups))
	for name := range groups {
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	for _, name := range groupNames {
		props.GroupedOptions = append(props.GroupedOptions, U01TrafficAppOption{
			Value: "__group_" + u01ShortMD5(name), Label: name, Header: true,
		})
		sort.SliceStable(groups[name], func(i, j int) bool {
			return strings.ToLower(groups[name][i].Name) < strings.ToLower(groups[name][j].Name)
		})
		for _, resource := range groups[name] {
			label := resource.Name
			if resource.IsService {
				label += " (Service)"
			}
			props.GroupedOptions = append(props.GroupedOptions, U01TrafficAppOption{Value: resource.UUID, Label: label})
		}
	}

	if len(props.Servers) == 0 {
		return props, nil
	}

	targets := make([]models.Server, 0, len(servers))
	enabledSet := map[string]bool{}
	for _, option := range props.Servers {
		enabledSet[option.UUID] = true
	}
	var selected *u01TrafficResource
	if props.AppUuid != "" {
		for index := range resources {
			if resources[index].UUID == props.AppUuid {
				selected = &resources[index]
				break
			}
		}
		if selected == nil || !enabledSet[selected.ServerUUID] {
			return props, nil
		}
		targets = append(targets, u01ServerByUUID(servers, selected.ServerUUID))
	} else if props.ServerUuid != "" {
		if enabledSet[props.ServerUuid] {
			targets = append(targets, u01ServerByUUID(servers, props.ServerUuid))
		}
	} else {
		for _, server := range servers {
			if enabledSet[server.UUID] {
				targets = append(targets, server)
			}
		}
	}

	for _, server := range targets {
		view, err := u01ServerVisible(ctx, user, &server)
		if err != nil {
			return props, web.Fail(err)
		}
		if !view {
			return props, web.Fail(&u01HTTPError{status: 403, message: "This action is unauthorized."})
		}
	}

	mode := u01TrafficMode(targets)
	props.IPMode = string(mode)
	dimensions := u01BreakdownDimensions(mode, u01Breakdowns)
	from, to := sentinel.RangeWindowAt(time.Now(), props.Range)

	clients := make(map[string]*sentinel.TrafficClient, len(targets))
	list := make([]*sentinel.TrafficClient, 0, len(targets))
	for index := range targets {
		client := u01TrafficClient(ctx, &targets[index])
		clients[targets[index].UUID] = client
		list = append(list, client)
	}
	if selected == nil {
		sentinel.PrefetchServerWideConcurrently(ctx, list, from, to, props.Range, u01TrafficLimit, u01TrafficLimit, u01LeaderboardAppLimit)
	}

	aggregator := sentinel.NewTrafficAggregator(dimensions)
	domainForKey := func(key string) *string {
		return u01DomainForKey(resources, key)
	}
	appRows := map[string]*U01TrafficAppRow{}
	hostTotals := map[string]*U01TrafficHostRow{}

	for index := range targets {
		server := targets[index]
		client := clients[server.UUID]
		if client == nil {
			continue
		}
		if selected != nil {
			if err := aggregator.CollectResource(ctx, client, selected.UUID, from, to, props.Range, domainForKey, u01TrafficLimit); err == nil {
				continue
			}
			continue
		}

		keys := client.PrefetchServerWide(ctx, nil, from, to, dimensions, props.Range, u01TrafficLimit, u01TrafficLimit, u01LeaderboardAppLimit)
		if len(keys) > u01LeaderboardAppLimit {
			keys = keys[:u01LeaderboardAppLimit]
		}
		if err := aggregator.Collect(ctx, client, nil, from, to, props.Range, domainForKey, u01TrafficLimit); err != nil {
			continue
		}
		for _, key := range keys {
			overview, err := client.Overview(ctx, &key, from, to)
			if err != nil {
				continue
			}
			meta := u01ResolveAppMeta(resources, key)
			row, ok := appRows[meta.UUID]
			if !ok {
				row = &U01TrafficAppRow{
					UUID: meta.UUID, Name: meta.Name, Domain: meta.RowDomain,
					Link: meta.Link, IsService: meta.IsService,
				}
				appRows[meta.UUID] = row
			}
			row.Requests += overview.Requests
			row.Bandwidth += overview.BytesIn + overview.BytesOut

			hostKey := ""
			if meta.Domain != nil {
				hostKey = *meta.Domain
			}
			host, ok := hostTotals[hostKey]
			if !ok {
				host = &U01TrafficHostRow{Host: hostKey}
				hostTotals[hostKey] = host
			}
			host.Requests += overview.Requests
			host.Bandwidth += overview.BytesIn + overview.BytesOut
		}
	}

	if !aggregator.HasOverview() {
		return props, nil
	}

	merged := aggregator.Overview()
	props.Overview = &merged.Overview
	props.LatencyApproximate = merged.LatencyApproximate
	props.UniquesApproximate = merged.UniquesApproximate

	for _, row := range appRows {
		props.TopApps = append(props.TopApps, *row)
	}
	sort.SliceStable(props.TopApps, func(i, j int) bool { return props.TopApps[i].Requests > props.TopApps[j].Requests })
	if len(props.TopApps) > u01TrafficLimit {
		props.TopApps = props.TopApps[:u01TrafficLimit]
	}

	for _, row := range hostTotals {
		props.TopHosts = append(props.TopHosts, *row)
	}
	sort.SliceStable(props.TopHosts, func(i, j int) bool { return props.TopHosts[i].Requests > props.TopHosts[j].Requests })
	if len(props.TopHosts) > u01TrafficLimit {
		props.TopHosts = props.TopHosts[:u01TrafficLimit]
	}

	props.TopPaths = aggregator.TopPaths(u01TrafficLimit)
	props.Breakdowns = aggregator.Breakdowns(u01TrafficLimit)
	props.Attribution = aggregator.Attribution()
	props.Series = aggregator.Series()

	return props, nil
}

// U01AnalyticsData answers the live poll of the analytics page.
func U01AnalyticsData(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.JSON(U01AnalyticsProps{})
	}
	props, status := u01AnalyticsFor(r, user, teamID, "")
	if status != nil {
		return status
	}

	return web.JSON(props)
}

// u01TrafficResource is one team resource that Sentinel records traffic for.
type u01TrafficResource struct {
	UUID            string
	Name            string
	IsService       bool
	ProjectName     string
	ProjectUUID     string
	EnvironmentUUID string
	ServerUUID      string
	PrimaryDomain   *string
	serviceApps     map[string]*string
	composeDomains  map[string]string
}

// u01TeamTrafficResources loads the team applications and services with the
// server each one runs on.
func u01TeamTrafficResources(ctx context.Context, teamID int64, servers []models.Server) ([]u01TrafficResource, error) {
	serverByID := make(map[int64]string, len(servers))
	for _, server := range servers {
		serverByID[server.ID] = server.UUID
	}
	standalone, err := model.Query[models.StandaloneDocker]().WhereIn("server_id", u01ServerIDs(servers)).Get(ctx)
	if err != nil && !u01ErrMissingTable(err) {
		return nil, fmt.Errorf("load the destinations: %w", err)
	}
	standaloneByID := make(map[int64]int64, len(standalone))
	for _, destination := range standalone {
		standaloneByID[destination.ID] = destination.ServerID
	}
	swarm, err := model.Query[models.SwarmDocker]().WhereIn("server_id", u01ServerIDs(servers)).Get(ctx)
	if err != nil && !u01ErrMissingTable(err) {
		return nil, fmt.Errorf("load the swarm destinations: %w", err)
	}
	swarmByID := make(map[int64]int64, len(swarm))
	for _, destination := range swarm {
		swarmByID[destination.ID] = destination.ServerID
	}
	destinationServer := func(destinationType *string, destinationID *int64) string {
		if destinationID == nil {
			return ""
		}
		if destinationType != nil && *destinationType == models.SwarmDockerMorphName {
			return serverByID[swarmByID[*destinationID]]
		}
		return serverByID[standaloneByID[*destinationID]]
	}

	result := []u01TrafficResource{}

	applications, err := model.Query[models.Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		With("environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the team applications: %w", err)
	}
	for index := range applications {
		application := &applications[index]
		if application.Environment == nil || application.Environment.Project == nil {
			continue
		}
		result = append(result, u01TrafficResource{
			UUID:            application.UUID,
			Name:            application.Name,
			ProjectName:     application.Environment.Project.Name,
			ProjectUUID:     application.Environment.Project.UUID,
			EnvironmentUUID: application.Environment.UUID,
			ServerUUID:      destinationServer(application.DestinationType, application.DestinationID),
			PrimaryDomain:   u01FirstHost(u01String(application.FQDN)),
			composeDomains:  u01ComposeDomains(u01String(application.DockerComposeDomains)),
		})
	}

	services, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		With("environment.project", "server", "applications").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the team services: %w", err)
	}
	for index := range services {
		service := &services[index]
		if service.Environment == nil || service.Environment.Project == nil {
			continue
		}
		serverUUID := ""
		if service.Server != nil {
			serverUUID = service.Server.UUID
		} else {
			serverUUID = destinationServer(service.DestinationType, service.DestinationID)
		}
		apps := map[string]*string{}
		var primary *string
		for appIndex := range service.Applications {
			application := &service.Applications[appIndex]
			host := u01FirstHost(u01String(application.FQDN))
			apps[application.Name] = host
			if primary == nil && host != nil {
				primary = host
			}
		}
		result = append(result, u01TrafficResource{
			UUID:            service.UUID,
			Name:            service.Name,
			IsService:       true,
			ProjectName:     service.Environment.Project.Name,
			ProjectUUID:     service.Environment.Project.UUID,
			EnvironmentUUID: service.Environment.UUID,
			ServerUUID:      serverUUID,
			PrimaryDomain:   primary,
			serviceApps:     apps,
		})
	}

	return result, nil
}

// u01ServerIDs returns the ids of the servers.
func u01ServerIDs(servers []models.Server) []int64 {
	ids := make([]int64, 0, len(servers))
	for _, server := range servers {
		ids = append(ids, server.ID)
	}

	return ids
}

// u01ServerByUUID returns the server with that uuid, or a zero server.
func u01ServerByUUID(servers []models.Server, uuid string) models.Server {
	for _, server := range servers {
		if server.UUID == uuid {
			return server
		}
	}

	return models.Server{}
}

// u01HasServerOption reports whether the option list holds the uuid.
func u01HasServerOption(options []U01TrafficServerOption, uuid string) bool {
	for _, option := range options {
		if option.UUID == uuid {
			return true
		}
	}

	return false
}

// u01HasAppOption reports whether the option list holds the uuid.
func u01HasAppOption(options []U01TrafficAppOption, uuid string) bool {
	for _, option := range options {
		if option.Value == uuid {
			return true
		}
	}

	return false
}

// u01ShortMD5 is the 12-character id of a group header.
func u01ShortMD5(value string) string {
	sum := md5.Sum([]byte(value))

	return hex.EncodeToString(sum[:])[:12]
}

// u01FirstHost returns the host of the first domain of a comma list.
func u01FirstHost(domains string) *string {
	first := strings.TrimSpace(strings.Split(domains, ",")[0])
	if first == "" {
		return nil
	}
	parsed, err := url.Parse(first)
	if err != nil || parsed.Hostname() == "" {
		return nil
	}
	host := parsed.Hostname()

	return &host
}

// u01ComposeDomains reads docker_compose_domains as service name => domain.
func u01ComposeDomains(value string) map[string]string {
	domains := map[string]string{}
	if strings.TrimSpace(value) == "" {
		return domains
	}
	var decoded map[string]struct {
		Domain string `json:"domain"`
	}
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return domains
	}
	for service, config := range decoded {
		if strings.TrimSpace(config.Domain) == "" {
			continue
		}
		domains[service] = config.Domain
	}

	return domains
}

// u01DomainForKey resolves the domain served under a Sentinel key: the compose
// service of the key, then its preview, then the primary domain.
func u01DomainForKey(resources []u01TrafficResource, key string) *string {
	for index := range resources {
		resource := &resources[index]
		if !sentinel.KeyBelongsTo(key, resource.UUID) {
			continue
		}
		if key == resource.UUID {
			return resource.PrimaryDomain
		}
		suffix := strings.TrimPrefix(key, resource.UUID+"-")
		if host, ok := resource.serviceApps[suffix]; ok && host != nil {
			return host
		}
		if domain, ok := resource.composeDomains[suffix]; ok {
			if host := u01FirstHost(domain); host != nil {
				return host
			}
		}

		return resource.PrimaryDomain
	}

	return nil
}

// u01AppMeta is the team resource that owns a Sentinel key.
type u01AppMeta struct {
	UUID      string
	Name      string
	Domain    *string
	RowDomain *string
	Link      *string
	IsService bool
}

// u01ResolveAppMeta resolves a key to its team resource, or keeps the raw key.
func u01ResolveAppMeta(resources []u01TrafficResource, key string) u01AppMeta {
	for _, candidate := range sentinel.CandidateOwnerUUIDs(key) {
		for index := range resources {
			resource := &resources[index]
			if resource.UUID != candidate {
				continue
			}
			link := ""
			if resource.ProjectUUID != "" && resource.EnvironmentUUID != "" {
				if resource.IsService {
					link = "/project/" + resource.ProjectUUID + "/environment/" + resource.EnvironmentUUID +
						"/service/" + resource.UUID + "/analytics"
				} else {
					link = "/project/" + resource.ProjectUUID + "/environment/" + resource.EnvironmentUUID +
						"/application/" + resource.UUID + "/analytics"
				}
			}
			return u01AppMeta{
				UUID: resource.UUID, Name: resource.Name, Domain: resource.PrimaryDomain,
				RowDomain: resource.PrimaryDomain, Link: u01StringPointer(link), IsService: resource.IsService,
			}
		}
	}

	return u01AppMeta{UUID: key, Name: key}
}
