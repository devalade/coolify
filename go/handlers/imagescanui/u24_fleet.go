package imagescanui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/databases"
	"app/internal/imagescan"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// FleetQuery is the state of the team Security page. It lives in the URL, so a
// reload or a shared link shows the same list.
type FleetQuery struct {
	Search         string   `json:"search" query:"search"`
	Servers        []string `json:"servers" query:"servers"`
	Projects       []string `json:"projects" query:"projects"`
	Statuses       []string `json:"statuses" query:"statuses"`
	ShowNotChecked bool     `json:"showNotChecked" query:"showNotChecked"`
	Page           int      `json:"page" query:"page"`
	PerPage        int      `json:"perPage" query:"perPage"`
}

// FleetEntry is one resource of the team Security page.
type FleetEntry struct {
	imagescan.E21cTeamEntry
	Name        string
	Type        string
	Server      *models.Server
	Project     *models.Project
	Environment *models.Environment
	Link        string
	Images      imagescan.E21dImageCounts
	Match       *imagescan.E21dFleetMatch
}

// FleetRow is the JSON of one row.
type FleetRow struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	Link        string         `json:"link"`
	Project     string         `json:"project"`
	Environment string         `json:"environment"`
	Server      string         `json:"server"`
	Status      string         `json:"status"`
	StatusLabel string         `json:"statusLabel"`
	ImagesLine  string         `json:"imagesLine"`
	Action      map[string]any `json:"action"`
	CheckedAt   string         `json:"checkedAt"`
	Match       *FleetMatch    `json:"match"`
}

// FleetMatch is the best match of a resource while the page searches.
type FleetMatch struct {
	ID         string `json:"id"`
	Severity   string `json:"severity"`
	Package    string `json:"package"`
	Version    string `json:"version"`
	State      string `json:"state"`
	StateLabel string `json:"stateLabel"`
	FixedIn    string `json:"fixedIn"`
	More       int    `json:"more"`
}

// FleetOption is one entry of a filter list.
type FleetOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// LoadFleet is TeamVulnerabilities::load: the resources of a team the user can
// see, with their stored status. Resources the user cannot view stay out, as the
// scoped resource models hide them in PHP.
func LoadFleet(ctx context.Context, user *models.User, teamID int64) ([]FleetEntry, error) {
	entries, err := imagescan.E21cTeamVulnerabilities(ctx, teamID)
	if err != nil {
		return nil, err
	}
	environments := map[int64]*models.Environment{}
	projects := map[int64]*models.Project{}
	result := make([]FleetEntry, 0, len(entries))
	for _, entry := range entries {
		resource, kind, err := resourceOfOwner(ctx, entry.Owner, teamID)
		if err != nil {
			return nil, err
		}
		if resource == nil {
			continue
		}
		allowed, err := canViewResource(ctx, user, kind, resource)
		if err != nil {
			return nil, err
		}
		if !allowed {
			continue
		}

		item := FleetEntry{E21cTeamEntry: entry, Name: entry.Owner.Name, Type: typeSlug(entry.Owner)}
		typed, _ := resource.(models.Resource)
		if environmentID := typed.ResourceEnvironmentID(); environmentID != 0 {
			environment, ok := environments[environmentID]
			if !ok {
				row, err := model.Query[models.Environment]().WhereEq("id", environmentID).First(ctx)
				if err != nil && !db.IsNotFound(err) {
					return nil, fmt.Errorf("load environment %d: %w", environmentID, err)
				}
				if err == nil {
					environment = &row
				}
				environments[environmentID] = environment
			}
			item.Environment = environment
			if environment != nil {
				project, ok := projects[environment.ProjectID]
				if !ok {
					row, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
					if err != nil && !db.IsNotFound(err) {
						return nil, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
					}
					if err == nil {
						project = &row
					}
					projects[environment.ProjectID] = project
				}
				item.Project = project
			}
		}
		if server, err := imagescan.E21cMainServerOf(ctx, resource); err == nil {
			item.Server = server
		}
		if item.Project != nil && item.Environment != nil {
			item.Link = ResourcePath(kind, item.Project.UUID, item.Environment.UUID, typed.ResourceUUID())
		}
		item.Images = imageCounts(ctx, resource, kind, entry)
		result = append(result, item)
	}

	return result, nil
}

// ResourcePath is the Security page of a resource.
func ResourcePath(kind, projectUUID, environmentUUID, uuid string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID + "/" + kind + "/" + uuid + "/vulnerabilities"
}

func typeSlug(owner imagescan.E21dOwner) string {
	switch {
	case owner.IsApplication():
		return "application"
	case owner.IsService():
		return "service"
	}

	return "standalone_" + owner.DatabaseType
}

// resourceOfOwner loads the model of the resource an entry stands for.
func resourceOfOwner(ctx context.Context, owner imagescan.E21dOwner, teamID int64) (any, string, error) {
	switch {
	case owner.IsApplication():
		application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", owner.UUID).With("settings").First(ctx)
		if db.IsNotFound(err) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", fmt.Errorf("load application %s: %w", owner.UUID, err)
		}

		return &application, ScopeApplication, nil
	case owner.IsService():
		service, err := model.Query[models.Service]().WhereEq("uuid", owner.UUID).WhereNull("deleted_at").First(ctx)
		if db.IsNotFound(err) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", fmt.Errorf("load service %s: %w", owner.UUID, err)
		}

		return &service, ScopeService, nil
	}
	resource, found, err := databases.A14FindDatabase(ctx, owner.UUID, teamID)
	if err != nil {
		return nil, "", fmt.Errorf("load database %s: %w", owner.UUID, err)
	}
	if !found {
		return nil, "", nil
	}

	return resource, ScopeDatabase, nil
}

func canViewResource(ctx context.Context, user *models.User, kind string, resource any) (bool, error) {
	switch kind {
	case ScopeApplication:
		return auth.Allows(ctx, user, policies.ViewApplication(resource.(*models.Application)))
	case ScopeService:
		return auth.Allows(ctx, user, policies.ViewService(resource.(*models.Service)))
	}

	return auth.Allows(ctx, user, policies.ViewDatabase(resource.(models.Resource)))
}

// imageCounts is TeamVulnerabilities::imageCounts.
func imageCounts(ctx context.Context, resource any, kind string, entry imagescan.E21cTeamEntry) imagescan.E21dImageCounts {
	owners, err := imagescan.E21cOwnersOf(ctx, resource)
	if err != nil {
		return imagescan.E21dImageCounts{}
	}
	counts := imagescan.E21dImageCounts{}
	for _, owner := range owners {
		scans := scansOf(entry.Scans, owner)
		if kind == ScopeService && !imagescan.E21cIsScanTarget(owner) {
			continue
		}
		counts.Total += max(1, len(scans))
		for _, scan := range scans {
			if scan.Summary == nil {
				continue
			}
			security, _ := scan.Summary.V["security"].(map[string]any)
			if status, _ := security["status"].(string); status == "update_now" || status == "update_available" {
				counts.Update++
			}
		}
	}
	if total, ok := entry.Security.CheckContext["total"].(float64); ok && int(total) > counts.Total {
		counts.Total = int(total)
	}

	return counts
}

func scansOf(scans []models.ImageScan, owner imagescan.E21dOwner) []models.ImageScan {
	result := []models.ImageScan{}
	for _, scan := range scans {
		if scan.ResourceType == owner.MorphType && fmt.Sprint(owner.ID) == fmt.Sprint(scan.ResourceID) {
			result = append(result, scan)
		}
	}

	return result
}

func checkedAtOf(entry FleetEntry) *time.Time {
	if entry.Security.CheckedAt != nil {
		return entry.Security.CheckedAt
	}
	var latest *time.Time
	for _, scan := range entry.Scans {
		if scan.ScannedAt != nil && (latest == nil || scan.ScannedAt.After(*latest)) {
			latest = scan.ScannedAt
		}
	}

	return latest
}

var statusRank = func() map[string]int {
	ranks := map[string]int{}
	for index, status := range imagescan.E21dStatusOrder {
		ranks[status] = index
	}

	return ranks
}()

// byStatus is FleetVulnerabilities::byStatus.
func byStatus(entries []FleetEntry) []FleetEntry {
	sorted := slices.Clone(entries)
	sort.SliceStable(sorted, func(i, j int) bool {
		left, right := statusRank[string(sorted[i].Security.Status)], statusRank[string(sorted[j].Security.Status)]
		if left != right {
			return left < right
		}

		return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
	})

	return sorted
}

// Listing is FleetVulnerabilities::listing.
type Listing struct {
	Entries       []FleetEntry
	InScope       []FleetEntry
	NotScanned    []FleetEntry
	Rows          []FleetEntry
	Searching     bool
	SearchCapped  bool
	ServerOptions []FleetOption
	ProjectOpts   []FleetOption
	Query         FleetQuery
}

// BuildListing applies the filters and the search of the query.
func BuildListing(ctx context.Context, entries []FleetEntry, query FleetQuery) (Listing, error) {
	listing := Listing{Entries: entries}
	servers, projects := map[string]string{}, map[string]string{}
	for _, entry := range entries {
		if entry.Server != nil {
			servers[entry.Server.UUID] = entry.Server.Name
		}
		if entry.Project != nil {
			projects[entry.Project.UUID] = entry.Project.Name
		}
	}
	listing.ServerOptions, listing.ProjectOpts = optionsOf(servers), optionsOf(projects)

	query.Statuses = keepKnown(query.Statuses, imagescan.E21dStatusOrder)
	query.Servers = keepKnown(query.Servers, keys(servers))
	query.Projects = keepKnown(query.Projects, keys(projects))
	listing.Query = query

	for _, entry := range entries {
		if len(query.Servers) > 0 && (entry.Server == nil || !slices.Contains(query.Servers, entry.Server.UUID)) {
			continue
		}
		if len(query.Projects) > 0 && (entry.Project == nil || !slices.Contains(query.Projects, entry.Project.UUID)) {
			continue
		}
		listing.InScope = append(listing.InScope, entry)
	}
	filtered := []FleetEntry{}
	for _, entry := range listing.InScope {
		status := string(entry.Security.Status)
		if status == string(imagescan.SecurityStatusNotChecked) {
			listing.NotScanned = append(listing.NotScanned, entry)
		}
		keep := false
		if len(query.Statuses) == 0 {
			keep = query.ShowNotChecked || status != string(imagescan.SecurityStatusNotChecked)
		} else {
			keep = slices.Contains(query.Statuses, status)
		}
		if keep {
			filtered = append(filtered, entry)
		}
	}

	listing.Searching = strings.TrimSpace(query.Search) != ""
	if listing.Searching {
		scanned := []FleetEntry{}
		for _, entry := range filtered {
			if entry.Scanned {
				scanned = append(scanned, entry)
			}
		}
		rows, capped, err := searchFleet(ctx, scanned, query.Search)
		if err != nil {
			return listing, err
		}
		listing.Rows, listing.SearchCapped = rows, capped
	} else {
		listing.Rows = byStatus(filtered)
	}

	return listing, nil
}

func keys(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		result = append(result, key)
	}

	return result
}

func keepKnown(values, known []string) []string {
	result := []string{}
	for _, value := range values {
		if slices.Contains(known, value) && !slices.Contains(result, value) {
			result = append(result, value)
		}
	}

	return result
}

func optionsOf(values map[string]string) []FleetOption {
	options := make([]FleetOption, 0, len(values))
	for value, label := range values {
		options = append(options, FleetOption{Value: value, Label: label})
	}
	sort.Slice(options, func(i, j int) bool {
		return strings.ToLower(options[i].Label) < strings.ToLower(options[j].Label)
	})

	return options
}

var matchStateRank = map[string]int{"fixed": 0, "no_fix": 1, "ignored": 2}

var matchSeverityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "unknown": 0}

// searchFleet is TeamVulnerabilities::search: the resources that have a finding
// with this ID, alias, or package, with the match of the most actionable state.
func searchFleet(ctx context.Context, entries []FleetEntry, search string) ([]FleetEntry, bool, error) {
	term := imagescan.E21dSearchTerm(search)
	if term == "" {
		return nil, false, nil
	}
	capped := false
	decoded := 0
	result := []FleetEntry{}
	for _, entry := range entries {
		matches := []imagescan.E21dFindingMatch{}
		for index := range entry.Scans {
			scan := &entry.Scans[index]
			if scan.Findings == nil {
				continue
			}
			if decoded >= imagescan.E21dMaxDecodedScans {
				capped = true
				break
			}
			findings := imagescan.E21dFindings(scan)
			hits := []imagescan.Finding{}
			for _, finding := range findings {
				if imagescan.E21dFindingMatchesSearch(finding, term) {
					hits = append(hits, finding)
				}
			}
			if len(hits) == 0 {
				continue
			}
			decoded++
			owner, err := imagescan.E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
			if err != nil {
				continue
			}
			rules, err := imagescan.E21cRulesFor(ctx, owner)
			if err != nil {
				return nil, false, err
			}
			actions := imagescan.E21dActionsForScan(scan, owner, rules)
			for _, finding := range hits {
				matches = append(matches, imagescan.E21dFindingMatch{
					ID: finding.ID, Package: finding.Package, Version: finding.Version, FixedIn: finding.FixedIn,
					Severity: imagescan.E21dSeverityOf(finding), State: ClassifyFinding(finding, rules, actions),
				})
			}
		}
		if len(matches) == 0 {
			continue
		}
		imagescan.E21dSortMatches(matches)
		best := matches[0]
		entry.Match = &imagescan.E21dFleetMatch{
			ID: best.ID, Severity: best.Severity, Package: best.Package, Version: best.Version,
			State: best.State, FixedIn: best.FixedIn, More: len(matches) - 1,
		}
		result = append(result, entry)
	}
	sort.SliceStable(result, func(i, j int) bool {
		left, right := result[i].Match, result[j].Match
		if matchStateRank[left.State] != matchStateRank[right.State] {
			return matchStateRank[left.State] < matchStateRank[right.State]
		}
		if matchSeverityRank[left.Severity] != matchSeverityRank[right.Severity] {
			return matchSeverityRank[left.Severity] > matchSeverityRank[right.Severity]
		}

		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})

	return result, capped, nil
}

// ClassifyFinding is the fix state of a finding: ignored, fixed by an action or
// an upstream fix, or no fix yet.
func ClassifyFinding(finding imagescan.Finding, rules imagescan.RelevanceRules, actions imagescan.E21dActionsResult) string {
	if rules.Ignores.Matches(finding) != nil {
		return "ignored"
	}
	if _, fixed := actions.ByFinding[finding.ID]; fixed || (finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != "") {
		return "fixed"
	}

	return "no_fix"
}

func (listing Listing) rowOf(entry FleetEntry, now time.Time) FleetRow {
	row := FleetRow{
		Key: entry.Owner.Key(), Name: entry.Name, Type: entry.Type, Link: entry.Link,
		Status: string(entry.Security.Status), StatusLabel: imagescan.E21dStatusLabel(entry.Security.Status),
	}
	if entry.Project != nil {
		row.Project = entry.Project.Name
	}
	if entry.Environment != nil {
		row.Environment = entry.Environment.Name
	}
	if entry.Server != nil {
		row.Server = entry.Server.Name
	}
	if checked := checkedAtOf(entry); checked != nil {
		row.CheckedAt = checked.UTC().Format(time.RFC3339)
	}
	if entry.Match != nil {
		row.Match = &FleetMatch{
			ID: entry.Match.ID, Severity: entry.Match.Severity, Package: entry.Match.Package,
			Version: entry.Match.Version, State: entry.Match.State, StateLabel: imagescan.E21dStateLabels[entry.Match.State],
			More: entry.Match.More,
		}
		if entry.Match.FixedIn != nil {
			row.Match.FixedIn = *entry.Match.FixedIn
		}

		return row
	}
	if line := imagescan.E21dImagesLine(entry.Security, entry.Images); line != nil {
		row.ImagesLine = *line
	}
	row.Action = imagescan.E21dTeamAction(entry.Security, now)

	return row
}

func fleetExportEntry(entry FleetEntry) imagescan.E21dFleetEntry {
	value := imagescan.E21dFleetEntry{
		ResourceName: entry.Name, ResourceType: entry.Type, Security: entry.Security,
		ScansCheckedAt: nil, Images: entry.Images, Match: entry.Match,
	}
	if entry.Project != nil {
		value.Project = &entry.Project.Name
	}
	if entry.Environment != nil {
		value.Environment = &entry.Environment.Name
	}
	if entry.Server != nil {
		value.Server = &entry.Server.Name
	}
	if entry.Link != "" {
		link := entry.Link
		value.Link = &link
	}
	value.ScansCheckedAt = checkedAtOf(entry)

	return value
}

func plural(count int, noun string) string {
	if count == 1 {
		return noun
	}

	return noun + "s"
}

// NotScannedSentence is FleetVulnerabilities::notScannedSentence.
func NotScannedSentence(resources, servers int) string {
	subject := fmt.Sprintf("%d %s", resources, plural(resources, "resource"))
	if servers > 0 {
		subject += fmt.Sprintf(" on %d %s", servers, plural(servers, "server"))
	}
	verb := " were"
	if resources == 1 {
		verb = " was"
	}

	return subject + verb + " not scanned, so Coolify cannot tell."
}

// serversNotScanning counts the servers of the team that do not scan images. A
// transferred server is an archive and is not counted.
func serversNotScanning(ctx context.Context, teamID int64) (int, error) {
	servers, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereNull("deleted_at").With("settings").Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}
	count := 0
	for index := range servers {
		server := &servers[index]
		if server.IsTransferredAway() {
			continue
		}
		if server.Settings == nil || !server.Settings.IsImageScanEnabled {
			count++
		}
	}

	return count, nil
}

// fleetPage loads what both the page and the export need.
func fleetPage(r *web.Request) (*models.User, *models.Team, FleetQuery, Listing, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, nil, FleetQuery{}, Listing{}, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, nil, FleetQuery{}, Listing{}, web.RedirectRoute("team.select")
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return nil, nil, FleetQuery{}, Listing{}, web.Fail(err)
	}
	if role == "" {
		return nil, nil, FleetQuery{}, Listing{}, web.Abort(http.StatusForbidden)
	}
	team, err := teamscope.U006Team(r, teamID)
	if err != nil {
		return nil, nil, FleetQuery{}, Listing{}, web.Fail(err)
	}
	query, err := r.Query[FleetQuery]()
	if err != nil {
		return nil, nil, FleetQuery{}, Listing{}, web.Fail(err)
	}
	entries, err := LoadFleet(r.Context(), user, teamID)
	if err != nil {
		return nil, nil, FleetQuery{}, Listing{}, web.Fail(err)
	}
	listing, err := BuildListing(r.Context(), entries, query)
	if err != nil {
		return nil, nil, FleetQuery{}, Listing{}, web.Fail(err)
	}

	return user, team, listing.Query, listing, nil
}

// U24FleetPage answers GET /vulnerabilities: the team Security page.
func U24FleetPage(r *web.Request) *web.Response {
	user, team, query, listing, failure := fleetPage(r)
	if failure != nil {
		return failure
	}
	ctx := r.Context()
	now := time.Now()

	query.PerPage = min(100, max(1, orDefault(query.PerPage, 25)))
	total := len(listing.Rows)
	lastPage := max(1, (total+query.PerPage-1)/query.PerPage)
	page := min(max(1, query.Page), lastPage)
	from, to := (page-1)*query.PerPage, min(total, page*query.PerPage)
	rows := make([]FleetRow, 0, to-from)
	for _, entry := range listing.Rows[from:to] {
		rows = append(rows, listing.rowOf(entry, now))
	}

	counts := map[string]int{}
	for _, entry := range listing.InScope {
		counts[string(entry.Security.Status)]++
	}
	statusOptions := make([]FleetOption, 0, len(imagescan.E21dStatusOrder))
	for _, status := range imagescan.E21dStatusOrder {
		statusOptions = append(statusOptions, FleetOption{
			Value: status,
			Label: fmt.Sprintf("%s (%d)", imagescan.E21dStatusLabel(imagescan.SecurityStatusType(status)), counts[status]),
		})
	}

	notScannedServers := map[string]bool{}
	for _, entry := range listing.NotScanned {
		if entry.Server != nil {
			notScannedServers[entry.Server.UUID] = true
		}
	}
	notScannedLine := ""
	if len(listing.NotScanned) > 0 {
		notScannedLine = NotScannedSentence(len(listing.NotScanned), len(notScannedServers))
	}
	toggle := ""
	if len(listing.NotScanned) > 0 && len(query.Statuses) == 0 && !listing.Searching {
		toggle = "Show them"
		if query.ShowNotChecked {
			toggle = "Hide them"
		}
	}
	admin, err := user.IsAdminOfTeam(ctx, team.ID)
	if err != nil {
		return web.Fail(err)
	}
	notScanning := 0
	if admin {
		if notScanning, err = serversNotScanning(ctx, team.ID); err != nil {
			return web.Fail(err)
		}
	}

	return inertia.Render("ImageScan/Fleet", inertia.Props{
		"rows":      rows,
		"searching": listing.Searching,
		"filters": map[string]any{
			"search": query.Search, "servers": query.Servers, "projects": query.Projects,
			"statuses": query.Statuses, "showNotChecked": query.ShowNotChecked,
		},
		"options": map[string]any{
			"statuses": statusOptions, "servers": listing.ServerOptions, "projects": listing.ProjectOpts,
		},
		"pagination": map[string]int{
			"page": page, "lastPage": lastPage, "perPage": query.PerPage, "total": total,
			"from": min(total, from+1), "to": to,
		},
		"notScannedLine":     notScannedLine,
		"notCheckedToggle":   toggle,
		"hidesNotChecked":    len(query.Statuses) == 0 && !query.ShowNotChecked && len(listing.NotScanned) > 0,
		"searchCapped":       listing.SearchCapped,
		"maxDecodedScans":    imagescan.E21dMaxDecodedScans,
		"serversNotScanning": notScanning,
		"hasFilters":         len(query.Servers)+len(query.Projects)+len(query.Statuses) > 0,
		"hasResources":       len(listing.Entries) > 0,
		"team":               map[string]any{"id": team.ID, "name": team.Name},
	})
}

func orDefault(value, fallback int) int {
	if value == 0 {
		return fallback
	}

	return value
}

// U24FleetExport answers GET /vulnerabilities/export/{format}: the shown
// resources as Markdown, CSV, or JSON.
func U24FleetExport(r *web.Request) *web.Response {
	format := r.PathValue("format")
	if format != "markdown" && format != "csv" && format != "json" {
		return web.Abort(http.StatusNotFound)
	}
	_, team, query, listing, failure := fleetPage(r)
	if failure != nil {
		return failure
	}
	now := time.Now()
	fleet := make([]imagescan.E21dFleetEntry, 0, len(listing.Rows))
	for _, entry := range listing.Rows {
		fleet = append(fleet, fleetExportEntry(entry))
	}
	entries := imagescan.FleetExportEntries(fleet, listing.Searching, imagescan.E21dStateLabels, now)

	switch format {
	case "markdown":
		count := fmt.Sprintf("%d %s", len(entries), plural(len(entries), "resource"))
		title := "Security of " + team.Name + " (" + count + ")"
		if listing.Searching {
			title = "Resources with " + strings.TrimSpace(query.Search) + " (" + count + ")"
		}

		return web.Text(imagescan.FleetExportMarkdown(title, entries, listing.Searching))
	case "csv":
		return download(fleetFileName(team, "csv"), "text/csv; charset=UTF-8", imagescan.FleetExportCSV(entries, listing.Searching))
	}
	var search any
	if listing.Searching {
		search = strings.TrimSpace(query.Search)
	}
	content, err := imagescan.FleetExportJSON(map[string]any{"team": team.Name, "search": search}, entries, now)
	if err != nil {
		return web.Fail(err)
	}

	return download(fleetFileName(team, "json"), "application/json", content)
}

func fleetFileName(team *models.Team, extension string) string {
	slug := slugOf(team.Name)
	if slug == "" {
		slug = "team"
	}

	return slug + "-security-" + time.Now().UTC().Format("2006-01-02") + "." + extension
}

func download(name, contentType, content string) *web.Response {
	return web.Attachment(name, strings.NewReader(content)).WithHeader("Content-Type", contentType)
}

// slugOf is Str::slug() for a file name.
func slugOf(value string) string {
	var builder strings.Builder
	dash := false
	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			if dash && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			dash = false
			builder.WriteRune(char)
			continue
		}
		dash = true
	}

	return builder.String()
}
