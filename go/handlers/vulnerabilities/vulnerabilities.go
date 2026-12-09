// Package vulnerabilities serves the image scan results of the REST API, with
// the data and permissions of the Security pages of the UI.
package vulnerabilities

import (
	"sort"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/imagescan"
	"app/middleware"
	"app/models"
)

var a19StatusOrder = imagescan.E21dStatusOrder

var a19SeverityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "unknown": 0}

var a19FindingStates = []string{"fixed", "no_fix", "ignored"}

// a19Resource is the resource of one security page.
type a19Resource struct {
	Kind        string
	Model       any
	ID          int64
	UUID        string
	Name        string
	Project     *models.Project
	Environment *models.Environment
	Server      *models.Server
}

// a19Entry is one row of the team security page.
type a19Entry struct {
	Resource a19Resource
	Images   imagescan.E21dImageCounts
	Security imagescan.ResourceSecurity
}

// a19LoadedRules are the relevance rules of one owner, with the ignore rows
// they came from so a finding can report the reason of its ignore.
type a19LoadedRules struct {
	rules   imagescan.RelevanceRules
	ignores []models.ImageScanIgnore
}

// Index lists the applications, services, and databases of the token team with
// their stored security status, worst first.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}

	statuses, failure := a19ListParameter(r, "status", a19StatusOrder)
	if failure != nil {
		return failure
	}

	entries, err := a19Entries(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	now := time.Now().UTC()
	rank := make(map[string]int, len(a19StatusOrder))
	for index, status := range a19StatusOrder {
		rank[status] = index
	}

	kept := make([]a19Entry, 0, len(entries))
	for _, entry := range entries {
		if len(statuses) > 0 && !contains(statuses, string(entry.Security.Status)) {
			continue
		}
		kept = append(kept, entry)
	}
	sort.SliceStable(kept, func(i, j int) bool {
		left, right := kept[i], kept[j]
		leftRank, leftFound := rank[string(left.Security.Status)]
		rightRank, rightFound := rank[string(right.Security.Status)]
		if !leftFound {
			leftRank = len(rank)
		}
		if !rightFound {
			rightRank = len(rank)
		}
		if leftRank != rightRank {
			return leftRank < rightRank
		}

		return left.Resource.Name < right.Resource.Name
	})

	resources := make([]map[string]any, 0, len(kept))
	for _, entry := range kept {
		resources = append(resources, map[string]any{
			"uuid":             entry.Resource.UUID,
			"name":             entry.Resource.Name,
			"type":             entry.Resource.Kind,
			"project_uuid":     a19UUID(entry.Resource.Project),
			"environment_uuid": a19EnvironmentUUID(entry.Resource.Environment),
			"server_uuid":      a19ServerUUID(entry.Resource.Server),
			"images": map[string]any{
				"update": entry.Images.Update,
				"total":  entry.Images.Total,
			},
			"security": a19Security(entry.Security, now),
		})
	}

	return web.JSON(map[string]any{"resources": resources})
}

// Application answers GET /api/v1/applications/{uuid}/vulnerabilities.
func Application(r *web.Request) *web.Response {
	return a19Show(r, "application")
}

// Service answers GET /api/v1/services/{uuid}/vulnerabilities.
func Service(r *web.Request) *web.Response {
	return a19Show(r, "service")
}

// Database answers GET /api/v1/databases/{uuid}/vulnerabilities.
func Database(r *web.Request) *web.Response {
	return a19Show(r, "database")
}

func a19Show(r *web.Request, kind string) *web.Response {
	filter, failure := a19ShowFilters(r)
	if failure != nil {
		return failure
	}

	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}

	resource, failure := a19Find(r, teamID, kind)
	if failure != nil {
		return failure
	}

	now := time.Now().UTC()
	off := a19OffState(r, resource)

	owners := a19Owners(r, resource)
	scans := []models.ImageScan{}
	if off == nil {
		var err error
		if scans, err = a19CurrentScansForOwners(r, owners); err != nil {
			return web.Fail(err)
		}
	}

	rules, err := a19RulesFor(r, teamID, resource, owners)
	if err != nil {
		return web.Fail(err)
	}

	imageStatuses := map[string]imagescan.ResourceSecurity{}
	for index := range scans {
		owner, found := a19OwnerOfScan(owners, &scans[index])
		if !found {
			continue
		}
		imageStatuses[scans[index].UUID] = imagescan.E21dSecurityStatusForScan(&scans[index], owner, rules[owner.Key()].rules, now)
	}

	groups := []imagescan.E21dImageGroup{}
	for _, owner := range owners {
		if kind == "service" && !imagescan.E21dIsScanTarget(owner) {
			continue
		}
		ownerScans := scansOfOwner(scans, owner)
		statuses := make([]imagescan.ResourceSecurity, 0, len(ownerScans))
		for _, scan := range ownerScans {
			if status, ok := imageStatuses[scan.UUID]; ok {
				statuses = append(statuses, status)
			}
		}
		groups = append(groups, imagescan.E21dImageGroup{
			Parts:     statuses,
			Unchecked: imagescan.E21dUncheckedComposeImages(owner, a19ScanPointers(ownerScans), nil),
		})
	}

	var security any
	if len(scans) > 0 {
		security = a19Security(imagescan.E21dCombineGroups(groups, kind == "service", now), now)
	}

	rows, err := a19Findings(scans, owners, rules)
	if err != nil {
		return web.Fail(err)
	}
	rows = filterFindings(rows, filter)

	images := make([]map[string]any, 0, len(scans))
	for index := range scans {
		scan := &scans[index]
		owner, _ := a19OwnerOfScan(owners, scan)
		status := imageStatuses[scan.UUID]
		images = append(images, map[string]any{
			"scan_uuid":       scan.UUID,
			"owner_uuid":      owner.UUID,
			"image_ref":       scan.ImageRef,
			"scan_status":     string(scan.Status),
			"error_code":      a19ErrorCode(scan),
			"scanned_at":      a19Time(scan.ScannedAt),
			"truncated":       a19SummaryBool(scan, "truncated"),
			"security_status": string(status.Status),
		})
	}

	total := len(rows)
	from := (filter.page - 1) * filter.perPage
	if from > total {
		from = total
	}
	to := from + filter.perPage
	if to > total {
		to = total
	}

	return web.JSON(map[string]any{
		"uuid":       resource.UUID,
		"type":       kind,
		"off_reason": off,
		"security":   security,
		"images":     images,
		"findings":   rows[from:to],
		"pagination": map[string]any{
			"page":     filter.page,
			"per_page": filter.perPage,
			"total":    total,
		},
	})
}

// a19Entries loads the resources of a team with their stored security status.
func a19Entries(r *web.Request, teamID int64) ([]a19Entry, error) {
	resources, err := a19TeamResources(r, teamID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	entries := make([]a19Entry, 0, len(resources))
	for _, resource := range resources {
		entry, err := a19StoredEntry(r, resource, now)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

// a19StoredEntry combines the stored status of each current scan of a
// resource, as SecurityStatus::storedMany does, and counts its images.
func a19StoredEntry(r *web.Request, resource a19Resource, now time.Time) (a19Entry, error) {
	off := a19OffState(r, resource)
	entry := a19Entry{Resource: resource}
	if off != nil {
		entry.Security = a19NotChecked(*off)

		return entry, nil
	}

	owners := a19Owners(r, resource)
	groups := make([]imagescan.E21dImageGroup, 0, len(owners))
	update, total := 0, 0
	for _, owner := range owners {
		if resource.Kind == "service" && !imagescan.E21dIsScanTarget(owner) {
			continue
		}
		ownerScans, err := a19CurrentScans(r, owner)
		if err != nil {
			return entry, err
		}
		statuses := make([]imagescan.ResourceSecurity, 0, len(ownerScans))
		for index := range ownerScans {
			stored, ok := imagescan.E21dSecurityStatusFromStored(&ownerScans[index])
			if !ok {
				continue
			}
			statuses = append(statuses, stored)
			if stored.Status == imagescan.SecurityStatusUpdateNow || stored.Status == imagescan.SecurityStatusUpdateAvailable {
				update++
			}
		}
		count := len(ownerScans)
		if count < 1 {
			count = 1
		}
		total += count
		groups = append(groups, imagescan.E21dImageGroup{
			Parts:     statuses,
			Unchecked: imagescan.E21dUncheckedComposeImages(owner, a19ScanPointers(ownerScans), nil),
		})
	}
	entry.Security = imagescan.E21dCombineGroups(groups, resource.Kind == "service", now)
	if checked, ok := entry.Security.CheckContext["total"].(int); ok && checked > total {
		total = checked
	}
	entry.Images = imagescan.E21dImageCounts{Update: update, Total: total}

	return entry, nil
}

// a19TeamResources lists the applications, services, and databases of a team.
func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func a19NotChecked(reason string) imagescan.ResourceSecurity {
	text := reason

	return imagescan.ResourceSecurity{
		Status:       imagescan.SecurityStatusNotChecked,
		CheckReason:  &text,
		CheckContext: map[string]any{},
		Facts: imagescan.ResourceFacts{
			Counts:     imagescan.E21dEmptyCounts(),
			Reasons:    []string{},
			UnfixedWhy: []imagescan.SecurityWhy{},
		},
		EmptyFacts: true,
	}
}

// a19Security is the status of a resource without the internal facts and record
// IDs, as VulnerabilitiesController::security returns it.
func a19Security(security imagescan.ResourceSecurity, now time.Time) map[string]any {
	actions := make([]map[string]any, 0, len(security.Actions))
	for _, action := range security.Actions {
		actions = append(actions, map[string]any{
			"type":     string(action.Type),
			"sentence": action.Sentence,
			"target":   action.Target,
			"copy":     action.Copy,
			"image":    action.Image,
			"ref":      action.Ref,
		})
	}

	data := map[string]any{
		"status":          string(security.Status),
		"label":           imagescan.E21dStatusLabel(security.Status),
		"action":          nil,
		"check_reason":    security.CheckReason,
		"problem_count":   security.ProblemCount,
		"exploited_count": security.ExploitedCount,
		"any_exploited":   security.AnyExploited,
		"critical_count":  security.CriticalCount,
		"high_count":      security.HighCount,
		"medium_count":    security.MediumCount,
		"eol":             a19EOLData(security.EOL),
		"checked_at":      a19Time(security.CheckedAt),
		"actions":         actions,
	}
	if action := imagescan.E21dTeamAction(security, now); action != nil {
		if text, ok := action["text"].(string); ok {
			data["action"] = text
		}
	}

	return data
}

type a19EOL struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Fixed   bool   `json:"fixed"`
}

func a19EOLData(eol *imagescan.E21dEOL) any {
	if eol == nil {
		return nil
	}

	return a19EOL{Name: eol.Name, Version: eol.Version, Fixed: eol.Fixed}
}

// a19ListParameter reads a comma-separated query parameter and checks it
// against the allowed values.
func a19ListParameter(r *web.Request, name string, allowed []string) ([]string, *web.Response) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return []string{}, nil
	}

	values := []string{}
	for _, value := range strings.Split(strings.ToLower(raw), ",") {
		value = strings.TrimSpace(value)
		if value == "" || contains(values, value) {
			continue
		}
		values = append(values, value)
	}
	unknown := []string{}
	for _, value := range values {
		if !contains(allowed, value) {
			unknown = append(unknown, value)
		}
	}
	if len(unknown) > 0 {
		return []string{}, apiresponse.A19ValidationFailed(map[string][]string{
			name: {"Allowed values: " + strings.Join(allowed, ", ") + "."},
		})
	}

	return values, nil
}

// a19Find loads the resource of a security page from the token team.
