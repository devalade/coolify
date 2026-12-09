package imagescan

import (
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/models"
)

// Security check reasons of a status (spec 15.6).
const (
	SecurityReasonImagesUnchecked   = "images_unchecked"
	SecurityReasonStale             = "stale"
	SecurityReasonDBOutdated        = "db_outdated"
	SecurityReasonImageChanged      = "image_changed"
	SecurityReasonVersionsUnchecked = "versions_unchecked"
	SecurityReasonTruncated         = "truncated"
	SecurityNotScanned              = "not_scanned"
	SecurityReasonServer            = "server"
	SecurityReasonApplication       = "application"
)

const (
	E21dStaleAfterDays     = 2
	E21dDatabaseMaxAgeDays = 5
	E21dWhyLimit           = 3
)

// e21dReasonOrder is the order the check_needed reasons are shown in.
var e21dReasonOrder = []string{
	SecurityReasonImagesUnchecked,
	SecurityReasonTruncated,
	SecurityReasonStale,
	SecurityReasonDBOutdated,
	SecurityReasonImageChanged,
	SecurityReasonVersionsUnchecked,
}

// e21dCheckedStatuses are the results of a version or base check that count as
// checked.
var e21dCheckedStatuses = map[string]bool{"ok": true, "no_better": true, "cannot_compare": true}

// E21dOwner is what the status, the card, and the exports need to know about
// the resource that owns a scan. Callers build it from an application, a
// service application or database, or a standalone database.
type E21dOwner struct {
	// Kind is application, service, database, service_application, or
	// service_database.
	Kind string
	// DatabaseType is postgresql, redis, mysql, ... for a standalone database.
	DatabaseType string
	Name         string
	HumanName    string
	MorphType    string
	ID           any
	UUID         string
	// Image is the image attribute. Applications have none.
	Image              string
	BuildPack          string
	ExcludedFromStatus bool
	ServiceID          *int64
	// Environment holds the non-preview environment variables of the resource.
	Environment map[string]string
	// ComposeYAML is docker_compose or docker_compose_raw of a Compose app.
	ComposeYAML             string
	ComposeOverrides        map[string]E21dComposeOverride
	RawComposeDeployment    bool
	ComposeParsingVersion   int
	CustomBuildCommand      *string
	CustomStartCommand      *string
	DockerRegistryImageName *string
	DockerRegistryImageTag  *string
	Dockerfile              *string
	// LatestDeploymentCommit is the commit of the latest finished deployment
	// that is not a preview, when the caller knows it.
	LatestDeploymentCommit *string
	TransferredAway        bool
	// ForcedRebuildSurvivedIDs are the finding IDs that survived the latest
	// forced rebuild of the app. A Dockerfile app offers upgrade_in_dockerfile
	// instead of another rebuild for them.
	ForcedRebuildSurvivedIDs map[string]bool
}

// E21dComposeOverride is one active image override of a Compose app.
type E21dComposeOverride struct {
	From string
	To   string
}

// IsApplication is true for an application resource.
func (o E21dOwner) IsApplication() bool { return o.Kind == "application" }

// IsService is true for a service resource.
func (o E21dOwner) IsService() bool { return o.Kind == "service" }

// IsServiceMember is true for a service application or database.
func (o E21dOwner) IsServiceMember() bool {
	return o.Kind == "service_application" || o.Kind == "service_database"
}

// IsDatabase is true for a standalone database.
func (o E21dOwner) IsDatabase() bool { return o.Kind == "database" }

// IsCompose is true for a Compose application.
func (o E21dOwner) IsCompose() bool { return o.IsApplication() && o.BuildPack == "dockercompose" }

// Key is the resource key, unique across resource types.
func (o E21dOwner) Key() string { return o.MorphType + ":" + e21dAnyString(o.ID) }

// DisplayName is the name a card or an export shows.
func (o E21dOwner) DisplayName() string {
	if o.IsServiceMember() && strings.TrimSpace(o.HumanName) != "" {
		return o.HumanName
	}

	return o.Name
}

// IsCoolifyResource is true for the instance's own resources (key 0).
func (o E21dOwner) IsCoolifyResource() bool {
	if e21dAnyString(o.ID) == "0" {
		return true
	}

	return o.IsServiceMember() && o.ServiceID != nil && *o.ServiceID == 0
}

// E21dFindings are the stored findings of a scan, decoded.
func E21dFindings(scan *models.ImageScan) []Finding {
	if scan == nil || scan.Findings == nil {
		return []Finding{}
	}
	result := make([]Finding, 0, len(scan.Findings.V))
	for _, row := range scan.Findings.V {
		result = append(result, FindingFromArray(row))
	}

	return result
}

// E21dSecurityStatusForScan is the status of one scanned image, with the age of
// the result.
func E21dSecurityStatusForScan(scan *models.ImageScan, owner E21dOwner, rules RelevanceRules, now time.Time) ResourceSecurity {
	if scan == nil || scan.Status != models.ImageScanCompleted || owner.MorphType == "" {
		return e21dNotChecked(SecurityNotScanned)
	}

	return e21dEvaluate(scan, owner, rules, now)
}

// E21dSecurityStatusFromStored reads the status a completed scan stored.
func E21dSecurityStatusFromStored(scan *models.ImageScan) (ResourceSecurity, bool) {
	if scan == nil || scan.Summary == nil {
		return ResourceSecurity{}, false
	}
	security, ok := scan.Summary.V["security"].(map[string]any)
	if !ok {
		return ResourceSecurity{}, false
	}

	return ResourceSecurityFromArray(security), true
}

// E21dImageGroup is the statuses of the current scans of one scan owner and the
// images of that owner without a completed result. A current scan without a
// stored status is not a part: count it in Unchecked.
type E21dImageGroup struct {
	Parts     []ResourceSecurity
	Unchecked int
}

// E21dCombineGroups combines the statuses of the images of a resource and
// applies the rules of spec 15.6.
func E21dCombineGroups(groups []E21dImageGroup, isService bool, now time.Time) ResourceSecurity {
	total := 0
	parts := []ResourceSecurity{}
	for _, group := range groups {
		count := len(group.Parts)
		if count < 1 {
			count = 1
		}
		total += count + group.Unchecked
		parts = append(parts, group.Parts...)
	}
	if len(parts) == 0 {
		return e21dNotChecked(SecurityNotScanned)
	}

	return e21dResolve(parts, &e21dImageCounts{Checked: len(parts), Total: total}, isService, now)
}

type e21dImageCounts struct {
	Checked int
	Total   int
}

// E21dStoreSecurityStatus adds the status of a completed scan to its summary
// (not saved). Preview scans get none.
func E21dStoreSecurityStatus(scan *models.ImageScan, owner E21dOwner, rules RelevanceRules, now time.Time) {
	if scan == nil || scan.Status != models.ImageScanCompleted {
		return
	}
	if scan.Summary == nil {
		scan.Summary = &db.JSON[map[string]any]{V: map[string]any{}}
	}
	summary := make(map[string]any, len(scan.Summary.V))
	for key, value := range scan.Summary.V {
		summary[key] = value
	}
	delete(summary, "security")
	// Preview scans get no status: their actions would compare with the scans
	// of the application. A loaded deployment decides; an unloaded one is
	// treated as unknown and gets none.
	if scan.DeploymentQueueID == nil || (scan.DeploymentQueue != nil && scan.DeploymentQueue.PullRequestID == 0) {
		security := e21dEvaluate(scan, owner, rules, now)
		summary["security"] = security.ToArray()
	}
	scan.Summary.V = summary
}

func e21dNotChecked(reason string) ResourceSecurity {
	text := reason

	return ResourceSecurity{
		Status:       SecurityStatusNotChecked,
		CheckReason:  &text,
		CheckContext: map[string]any{},
		Facts:        ResourceFacts{Counts: E21dEmptyCounts(), Reasons: []string{}, UnfixedWhy: []SecurityWhy{}},
		EmptyFacts:   true,
	}
}

// e21dEvaluate is the status of one scan before it is combined with other
// images.
func e21dEvaluate(scan *models.ImageScan, owner E21dOwner, rules RelevanceRules, now time.Time) ResourceSecurity {
	result := E21dActionsForScan(scan, owner, rules)
	actions := result.Actions

	stats := make([]E21dStats, 0, len(actions))
	for range actions {
		stats = append(stats, e21dOwnerStats(owner))
	}
	counts := E21dEmptyCounts()
	unfixed := []SecurityWhy{}
	seen := map[string]bool{}
	hasRelevant := false
	isBuilder := E21dImageKind(scan, owner) == "builder"

	for _, finding := range E21dFindings(scan) {
		key := strings.ToLower(finding.ID)
		if seen[key] || !IsRelevant(finding, rules) {
			continue
		}
		seen[key] = true
		hasRelevant = true

		signal := ExploitSignal(finding)
		severity := strings.ToLower(finding.Severity)
		index, hasAction := result.ByFinding[finding.ID]
		why := E21dWhyFor(finding, signal)

		if !hasAction {
			if signal != nil {
				counts["signal_unfixed"]++
				if *signal == Exploited {
					counts["kev_unfixed"]++
				}
				if isBuilder && e21dBuilderCanFix(finding) {
					counts["builder_unfixed"]++
				}
				unfixed = append(unfixed, why)
			}

			continue
		}

		stats[index].Relevant++
		stats[index].Why = append(stats[index].Why, why)
		counts["relevant_fixed"]++
		if signal != nil {
			stats[index].Signal++
			counts["signal_fixed"]++
		}
		if signal != nil && *signal == Exploited {
			stats[index].KEV++
			counts["kev_fixed"]++
		}
		switch severity {
		case "critical", "high", "medium":
			stats[index].add(severity, 1)
			counts[severity+"_fixed"]++
		}
	}

	// Leaving an end-of-life OS counts as one critical relevant fix (spec 15.3).
	if result.EOL != nil {
		index := *result.EOL
		stats[index].EOL = 1
		stats[index].Critical++
		stats[index].Relevant++
		counts["critical_fixed"]++
		counts["relevant_fixed"]++
	}
	for index := range stats {
		stats[index].Why = E21dTopWhy(stats[index].Why)
	}

	var eol *E21dEOL
	if eolDistro, ok := e21dDataGet(e21dSummaryValue(scan), "eol_distro").(map[string]any); ok {
		fixed := result.EOL != nil
		eol = &E21dEOL{
			Name:    e21dString(eolDistro, "name"),
			Version: e21dString(eolDistro, "version"),
			Fixed:   fixed,
		}
	}

	reasons := []string{}
	if e21Bool(e21dDataGet(e21dSummaryValue(scan), "truncated")) {
		reasons = append(reasons, SecurityReasonTruncated)
	}
	if e21dDatabaseWasOld(scan) {
		reasons = append(reasons, SecurityReasonDBOutdated)
	}
	if E21dRunsOtherImage(scan, owner) {
		reasons = append(reasons, SecurityReasonImageChanged)
	}
	if (hasRelevant || eol != nil) && !E21dVersionsChecked(scan, owner, true) {
		reasons = append(reasons, SecurityReasonVersionsUnchecked)
	}

	checkedAt := scan.ScannedAt
	return e21dResolve([]ResourceSecurity{{
		Status:    SecurityStatusOk,
		Actions:   actions,
		EOL:       eol,
		CheckedAt: checkedAt,
		Facts: ResourceFacts{
			Reasons:     reasons,
			Counts:      counts,
			ActionStats: stats,
			UnfixedWhy:  E21dTopWhy(unfixed),
		},
	}}, nil, false, now)
}

func e21dOwnerStats(owner E21dOwner) E21dStats {
	name := owner.DisplayName()
	morph := owner.MorphType
	id := owner.ID

	return E21dStats{
		Owner:     e21dOptionalBlank(&name),
		OwnerType: e21dOptionalBlank(&morph),
		OwnerID:   id,
		Why:       []SecurityWhy{},
	}
}

func e21dOptionalBlank(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}

	return value
}

func (s *E21dStats) add(severity string, count int) {
	switch severity {
	case "critical":
		s.Critical += count
	case "high":
		s.High += count
	case "medium":
		s.Medium += count
	}
}

func (s E21dStats) get(severity string) int {
	switch severity {
	case "critical":
		return s.Critical
	case "high":
		return s.High
	case "medium":
		return s.Medium
	default:
		return 0
	}
}

func (s *E21dStats) addOther(other E21dStats) {
	s.Signal += other.Signal
	s.KEV += other.KEV
	s.Critical += other.Critical
	s.High += other.High
	s.Medium += other.Medium
	s.Relevant += other.Relevant
	s.EOL += other.EOL
}

func e21dSummaryValue(s *models.ImageScan) any {
	if s.Summary == nil {
		return nil
	}

	return s.Summary.V
}

// e21dEntry is one action of a status with its stats.
type e21dEntry struct {
	Action SecurityAction
	Stats  E21dStats
	Index  int
}

// e21dResolve combines the statuses of images (or the raw data of one image)
// and applies the rules of spec 15.6.
func e21dResolve(parts []ResourceSecurity, images *e21dImageCounts, isService bool, now time.Time) ResourceSecurity {
	entries := []e21dEntry{}
	counts := E21dEmptyCounts()
	reasons := []string{}
	unfixed := []SecurityWhy{}
	var eol *E21dEOL
	var checkedAt *time.Time
	unknownTime := false

	reasonSet := map[string]bool{}
	for _, part := range parts {
		for index, action := range part.Actions {
			var stats E21dStats
			if index < len(part.Facts.ActionStats) {
				stats = part.Facts.ActionStats[index]
			} else {
				stats = e21dEmptyStats()
			}
			entries = append(entries, e21dEntry{Action: action, Stats: stats, Index: len(entries)})
		}
		for _, key := range E21dCountKeys {
			counts[key] += part.Facts.Counts[key]
		}
		for _, reason := range part.Facts.Reasons {
			if !reasonSet[reason] {
				reasonSet[reason] = true
				reasons = append(reasons, reason)
			}
		}
		for _, entry := range part.Facts.UnfixedWhy {
			unfixed = append(unfixed, E21dWhyFromArray(entry.ToArray()))
		}
		if part.EOL != nil {
			if eol == nil || (eol.Fixed && !part.EOL.Fixed) {
				eol = part.EOL
			}
		}
		if part.CheckedAt == nil {
			unknownTime = true
		} else if checkedAt == nil || part.CheckedAt.Before(*checkedAt) {
			checkedAt = part.CheckedAt
		}
	}
	if unknownTime {
		checkedAt = nil
	}

	if isService {
		entries = e21dMergeUpdates(entries)
	}
	entries = e21dSortEntries(entries)

	actionStatus := SecurityStatusOk
	switch {
	case counts["signal_fixed"] > 0:
		actionStatus = SecurityStatusUpdateNow
	case counts["relevant_fixed"] > 0:
		actionStatus = SecurityStatusUpdateAvailable
	case counts["signal_unfixed"] > 0:
		actionStatus = SecurityStatusNoFix
	}

	storedReasons := reasons
	allReasons := append([]string{}, reasons...)
	if checkedAt == nil || checkedAt.Before(now.AddDate(0, 0, -E21dStaleAfterDays)) {
		allReasons = append(allReasons, SecurityReasonStale)
	}
	if images != nil && images.Checked < images.Total {
		allReasons = append(allReasons, SecurityReasonImagesUnchecked)
	}
	var checkReason *string
	for _, code := range e21dReasonOrder {
		if containsString(allReasons, code) {
			value := code
			checkReason = &value

			break
		}
	}
	status := actionStatus
	if checkReason != nil {
		status = SecurityStatusCheckNeeded
	}

	var primary *E21dStats
	if len(entries) > 0 {
		primary = &entries[0].Stats
	}
	why := []SecurityWhy{}
	moreFixed := 0
	if primary != nil && (actionStatus == SecurityStatusUpdateNow || actionStatus == SecurityStatusUpdateAvailable) {
		why = primary.Why
		moreFixed = primary.Relevant - primary.EOL - len(why)
		if moreFixed < 0 {
			moreFixed = 0
		}
	} else if actionStatus == SecurityStatusNoFix {
		why = E21dTopWhy(unfixed)
	}

	context := map[string]any{}
	switch {
	case checkReason != nil && *checkReason == SecurityReasonImagesUnchecked && images != nil:
		context = map[string]any{"checked": images.Checked, "total": images.Total}
	case checkReason != nil && *checkReason == SecurityReasonStale:
		context = map[string]any{"time": e21dTimeString(checkedAt)}
	}

	exploitedWithoutFix := counts["signal_unfixed"] > 0 && (status == SecurityStatusUpdateNow || status == SecurityStatusUpdateAvailable)

	problemCount := 0
	switch actionStatus {
	case SecurityStatusUpdateNow:
		problemCount = counts["signal_fixed"]
	case SecurityStatusUpdateAvailable:
		problemCount = counts["critical_fixed"] + counts["high_fixed"] + counts["medium_fixed"]
	case SecurityStatusNoFix:
		problemCount = counts["signal_unfixed"]
	}

	anyExploited := false
	switch actionStatus {
	case SecurityStatusUpdateNow:
		anyExploited = counts["kev_fixed"] > 0
	case SecurityStatusNoFix:
		anyExploited = counts["kev_unfixed"] > 0
	}

	fixedByPrimary := 0
	if primary != nil {
		switch actionStatus {
		case SecurityStatusUpdateNow:
			fixedByPrimary = primary.Signal
		case SecurityStatusUpdateAvailable:
			fixedByPrimary = primary.Critical + primary.High + primary.Medium
		}
	}
	primaryCritical, primaryHigh, primaryMedium := 0, 0, 0
	if primary != nil {
		primaryCritical, primaryHigh, primaryMedium = primary.Critical, primary.High, primary.Medium
	}

	stats := make([]E21dStats, 0, len(entries))
	actions := make([]SecurityAction, 0, len(entries))
	for _, entry := range entries {
		stats = append(stats, entry.Stats)
		actions = append(actions, entry.Action)
	}
	unfixedTop := E21dTopWhy(unfixed)

	return ResourceSecurity{
		Status:              status,
		CheckReason:         checkReason,
		CheckContext:        context,
		Actions:             actions,
		Why:                 why,
		MoreFixed:           moreFixed,
		ExploitedWithoutFix: exploitedWithoutFix,
		ProblemCount:        problemCount,
		ExploitedCount:      counts["signal_fixed"] + counts["signal_unfixed"],
		AnyExploited:        anyExploited,
		CriticalCount:       counts["critical_fixed"],
		HighCount:           counts["high_fixed"],
		MediumCount:         counts["medium_fixed"],
		FixedByPrimary:      fixedByPrimary,
		PrimaryCritical:     primaryCritical,
		PrimaryHigh:         primaryHigh,
		PrimaryMedium:       primaryMedium,
		EOL:                 eol,
		CheckedAt:           checkedAt,
		Facts: ResourceFacts{
			ActionStatus: actionStatus,
			Reasons:      storedReasons,
			Counts:       counts,
			ActionStats:  stats,
			UnfixedWhy:   unfixedTop,
		},
		BuilderImage: counts["signal_unfixed"] > 0 && counts["builder_unfixed"] == counts["signal_unfixed"],
	}
}

// e21dMergeUpdates merges the updates of images of one service that run the
// same tag and update to the same tag.
func e21dMergeUpdates(entries []e21dEntry) []e21dEntry {
	groups := map[string][]int{}
	order := []string{}
	for index, entry := range entries {
		key := e21dUpdateKey(entry)
		if key == nil {
			key = e21dStringPointer("single:" + e21Itoa(index))
		}
		if _, ok := groups[*key]; !ok {
			order = append(order, *key)
		}
		groups[*key] = append(groups[*key], index)
	}

	merged := []e21dEntry{}
	for _, key := range order {
		indexes := groups[key]
		group := make([]e21dEntry, 0, len(indexes))
		for _, index := range indexes {
			group = append(group, entries[index])
		}
		names := []string{}
		for _, entry := range group {
			if entry.Stats.Owner != nil {
				name := *entry.Stats.Owner
				if !containsString(names, name) {
					names = append(names, name)
				}
			}
		}
		if len(group) == 1 || len(names) < 2 {
			merged = append(merged, group...)

			continue
		}

		first := group[0].Action
		last := names[len(names)-1]
		names = names[:len(names)-1]
		stats := e21dEmptyStats()
		for _, entry := range group {
			stats.addOther(entry.Stats)
			stats.Why = append(stats.Why, entry.Stats.Why...)
		}
		stats.Why = E21dTopWhy(stats.Why)

		fixedIDs := []string{}
		seen := map[string]bool{}
		button := true
		parts := []SecurityActionPart{}
		for _, entry := range group {
			for _, id := range entry.Action.FixedIDs {
				if !seen[id] {
					seen[id] = true
					fixedIDs = append(fixedIDs, id)
				}
			}
			button = button && entry.Action.Button
			ownerType := ""
			if entry.Stats.OwnerType != nil {
				ownerType = *entry.Stats.OwnerType
			}
			parts = append(parts, SecurityActionPart{
				OwnerType: ownerType,
				OwnerID:   entry.Stats.OwnerID,
				Image:     e21dCopy(entry.Action.Image),
				Ref:       e21dCopy(entry.Action.Ref),
			})
		}

		merged = append(merged, e21dEntry{
			Action: SecurityAction{
				Type:     SecurityActionUpdateImage,
				Sentence: "Update " + strings.Join(names, ", ") + " and " + last + " to " + e21dStr(first.Target) + ".",
				Target:   e21dCopy(first.Target),
				Copy:     nil,
				FixedIDs: fixedIDs,
				Button:   button,
				Image:    e21dCopy(first.Image),
				Ref:      e21dCopy(first.Ref),
				Parts:    parts,
			},
			Stats: stats,
			Index: group[0].Index,
		})
	}

	return merged
}

// e21dUpdateKey is the current tag and target tag of an update that can merge.
func e21dUpdateKey(entry e21dEntry) *string {
	action := entry.Action
	if action.Type != SecurityActionUpdateImage || action.Sentence == E21dCoolifyText ||
		strings.TrimSpace(e21dStr(action.Target)) == "" || strings.TrimSpace(e21dStr(action.Image)) == "" ||
		entry.Stats.Owner == nil || strings.TrimSpace(*entry.Stats.Owner) == "" ||
		entry.Stats.OwnerType == nil || strings.TrimSpace(*entry.Stats.OwnerType) == "" {
		return nil
	}

	current, err := ParseImageRef(e21dStr(action.Image))
	if err != nil {
		return nil
	}
	if current.Digest != nil {
		return nil
	}
	tag := "latest"
	if current.Tag != nil {
		tag = *current.Tag
	}
	key := tag + "|" + e21dStr(action.Target)

	return &key
}

// e21dSortEntries sorts by most fixes with an exploit signal first, then most
// critical and high fixes, then most medium fixes, then the action type order.
func e21dSortEntries(entries []e21dEntry) []e21dEntry {
	sorted := append([]e21dEntry{}, entries...)
	sort.SliceStable(sorted, func(left, right int) bool {
		a, b := sorted[left], sorted[right]
		aSignal, bSignal := a.Stats.Signal, b.Stats.Signal
		if aSignal != bSignal {
			return aSignal > bSignal
		}
		aSevere, bSevere := a.Stats.Critical+a.Stats.High, b.Stats.Critical+b.Stats.High
		if aSevere != bSevere {
			return aSevere > bSevere
		}
		if a.Stats.Medium != b.Stats.Medium {
			return a.Stats.Medium > b.Stats.Medium
		}
		if rankA, rankB := e21dActionRank(a.Action.Type), e21dActionRank(b.Action.Type); rankA != rankB {
			return rankA < rankB
		}

		return a.Index < b.Index
	})

	return sorted
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

// E21dWhyFor is one why row of a finding.
func E21dWhyFor(finding Finding, signal *string) SecurityWhy {
	return SecurityWhy{
		Title:     finding.Title,
		DisplayID: finding.DisplayID,
		Link:      E21dAdvisoryURL(finding.DisplayID),
		Score:     finding.CVSSScore,
		Severity:  strings.ToLower(finding.Severity),
		Signal:    signal,
		Package:   finding.Package,
		Version:   finding.Version,
	}
}

// E21dTopWhy sorts exploited, then likely, then the highest score (no score
// last), then severity, and keeps at most limit rows.
func E21dTopWhy(entries []SecurityWhy) []SecurityWhy {
	ordered := append([]SecurityWhy{}, entries...)
	sort.SliceStable(ordered, func(left, right int) bool {
		a, b := ordered[left], ordered[right]
		aSignal, bSignal := e21dSignalRank(a.Signal), e21dSignalRank(b.Signal)
		if aSignal != bSignal {
			return aSignal < bSignal
		}
		aScore, bScore := -1.0, -1.0
		if a.Score != nil {
			aScore = *a.Score
		}
		if b.Score != nil {
			bScore = *b.Score
		}
		if aScore != bScore {
			return aScore > bScore
		}
		aSeverity, bSeverity := e21dSeverityRank(a.Severity), e21dSeverityRank(b.Severity)
		if aSeverity != bSeverity {
			return aSeverity < bSeverity
		}

		return a.DisplayID < b.DisplayID
	})
	if len(ordered) > E21dWhyLimit {
		ordered = ordered[:E21dWhyLimit]
	}

	return ordered
}

func e21dSignalRank(signal *string) int {
	if signal == nil {
		return 2
	}
	switch *signal {
	case Exploited:
		return 0
	case Likely:
		return 1
	default:
		return 2
	}
}

func e21dSeverityRank(severity string) int {
	switch strings.ToLower(severity) {
	case "critical":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 3
	default:
		return 4
	}
}

func e21dBuilderCanFix(finding Finding) bool {
	switch strings.ToLower(finding.Type) {
	case "apk", "deb", "rpm":
		return finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != ""
	default:
		return false
	}
}

// e21dDatabaseWasOld is true when the vulnerability database was more than
// E21dDatabaseMaxAgeDays old when the image was scanned.
func e21dDatabaseWasOld(scan *models.ImageScan) bool {
	builtAt, scannedAt := scan.GrypeDBBuiltAt, scan.ScannedAt

	return builtAt != nil && scannedAt != nil && builtAt.Before(scannedAt.AddDate(0, 0, -E21dDatabaseMaxAgeDays))
}

// E21dVersionsChecked is true when the version check (images the user does not
// build) and the base check (Dockerfile apps with a base image) have a result.
func E21dVersionsChecked(scan *models.ImageScan, owner E21dOwner, blockedCounts bool) bool {
	settled := func(status *string, message *string) bool {
		if status != nil && e21dCheckedStatuses[*status] {
			return true
		}

		return blockedCounts && E21dIsBlockedCheck(status, message)
	}

	needsImageCheck := !owner.IsApplication() || owner.BuildPack == "dockerimage" ||
		(owner.BuildPack == "dockercompose" && !scan.BuildsImage)
	if needsImageCheck && !settled(scan.CandidateStatus(), e21dOptionalStringField(e21dCandidateMap(scan), "error")) {
		return false
	}

	if owner.IsApplication() && owner.BuildPack == "dockerfile" && scan.BaseImageRef != nil && *scan.BaseImageRef != "" {
		base := e21dDataMap(e21dCandidatesValue(scan), "base")
		if base == nil || e21dString(base, "image") != *scan.BaseImageRef {
			return false
		}
		status := e21dOptionalStringField(base, "status")
		message := e21dOptionalStringField(base, "error")
		if !settled(status, message) {
			return false
		}
		_, ok := base["attributable"].(float64)
		if !ok {
			_, ok = base["attributable"].(int)
		}

		return ok
	}

	return true
}

func e21dCandidatesValue(scan *models.ImageScan) any {
	if scan.Candidates == nil {
		return nil
	}

	return scan.Candidates.V
}

func e21dCandidateMap(scan *models.ImageScan) map[string]any {
	value, ok := e21dCandidatesValue(scan).(map[string]any)
	if !ok {
		return nil
	}

	return value
}

// E21dIsBlockedCheck is true for a version or base check that Coolify cannot
// finish by itself: auth_required, registry_tls, or daily_limit.
func E21dIsBlockedCheck(status *string, message *string) bool {
	if status == nil {
		return false
	}
	if *status == "auth_required" {
		return true
	}
	if *status != "failed" || message == nil {
		return false
	}

	return *message == "daily_limit" || *message == "registry_tls"
}
