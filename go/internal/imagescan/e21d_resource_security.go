package imagescan

import (
	"time"
)

// SecurityStatusType is the security status of a resource or an image
// (spec 15.6). The values are listed in the order the rules are applied.
type SecurityStatusType string

const (
	SecurityStatusNotChecked      SecurityStatusType = "not_checked"
	SecurityStatusCheckNeeded     SecurityStatusType = "check_needed"
	SecurityStatusUpdateNow       SecurityStatusType = "update_now"
	SecurityStatusUpdateAvailable SecurityStatusType = "update_available"
	SecurityStatusNoFix           SecurityStatusType = "no_fix"
	SecurityStatusOk              SecurityStatusType = "ok"
)

// SecurityWhy is one row of the why-list of a status.
type SecurityWhy struct {
	Title     string   `json:"title"`
	DisplayID string   `json:"display_id"`
	Link      *string  `json:"link"`
	Score     *float64 `json:"score"`
	Severity  string   `json:"severity"`
	Signal    *string  `json:"signal"`
	Package   string   `json:"package"`
	Version   string   `json:"version"`
}

// ToArray is the stored shape of a why row.
func (w SecurityWhy) ToArray() map[string]any {
	return map[string]any{
		"title":      w.Title,
		"display_id": w.DisplayID,
		"link":       e21dOptionalString(w.Link),
		"score":      e21dOptionalFloat(w.Score),
		"severity":   w.Severity,
		"signal":     e21dOptionalString(w.Signal),
		"package":    w.Package,
		"version":    w.Version,
	}
}

// E21dWhyFromArray reads a stored why row, normalizing its text.
func E21dWhyFromArray(data map[string]any) SecurityWhy {
	severity := e21dString(data, "severity")
	if severity == "" {
		severity = "unknown"
	}
	score := e21dOptionalFloatField(data, "score")

	return SecurityWhy{
		Title: StoredTitle(
			e21dString(data, "title"),
			e21dString(data, "package"),
			e21dString(data, "version"),
			severity,
		),
		DisplayID: e21dString(data, "display_id"),
		Link:      e21dOptionalStringField(data, "link"),
		Score:     score,
		Severity:  severity,
		Signal:    e21dOptionalStringField(data, "signal"),
		Package:   e21dString(data, "package"),
		Version:   e21dString(data, "version"),
	}
}

// E21dEOL is the end-of-life OS of an image, and whether an action leaves it.
type E21dEOL struct {
	Name    string
	Version string
	Fixed   bool
}

func (e E21dEOL) toArray() map[string]any {
	return map[string]any{"name": e.Name, "version": e.Version, "fixed": e.Fixed}
}

// E21dStats is what one action fixes, for the facts of a status.
type E21dStats struct {
	Owner     *string
	OwnerType *string
	OwnerID   any
	Signal    int
	KEV       int
	Critical  int
	High      int
	Medium    int
	Relevant  int
	EOL       int
	Why       []SecurityWhy
}

func (s E21dStats) toArray() map[string]any {
	why := make([]any, 0, len(s.Why))
	for _, entry := range s.Why {
		why = append(why, entry.ToArray())
	}

	return map[string]any{
		"owner":      e21dOptionalString(s.Owner),
		"owner_type": e21dOptionalString(s.OwnerType),
		"owner_id":   s.OwnerID,
		"signal":     s.Signal,
		"kev":        s.KEV,
		"critical":   s.Critical,
		"high":       s.High,
		"medium":     s.Medium,
		"relevant":   s.Relevant,
		"eol":        s.EOL,
		"why":        why,
	}
}

// E21dCountKeys are the counters of a status, in stored order.
var E21dCountKeys = []string{
	"signal_fixed", "signal_unfixed", "kev_fixed", "kev_unfixed",
	"critical_fixed", "high_fixed", "medium_fixed", "relevant_fixed",
	"builder_unfixed",
}

// E21dEmptyCounts returns every counter at zero.
func E21dEmptyCounts() map[string]int {
	counts := make(map[string]int, len(E21dCountKeys))
	for _, key := range E21dCountKeys {
		counts[key] = 0
	}

	return counts
}

// ResourceFacts is what SecurityStatus needs to combine the statuses of
// several images without the findings.
type ResourceFacts struct {
	ActionStatus SecurityStatusType
	Reasons      []string
	Counts       map[string]int
	ActionStats  []E21dStats
	UnfixedWhy   []SecurityWhy
}

// ResourceSecurity is the security status of one image or one resource
// (spec 15.6), with what the main card shows (15.7).
type ResourceSecurity struct {
	Status              SecurityStatusType
	CheckReason         *string
	CheckContext        map[string]any
	Actions             []SecurityAction
	Why                 []SecurityWhy
	MoreFixed           int
	ExploitedWithoutFix bool
	ProblemCount        int
	ExploitedCount      int
	AnyExploited        bool
	CriticalCount       int
	HighCount           int
	MediumCount         int
	FixedByPrimary      int
	PrimaryCritical     int
	PrimaryHigh         int
	PrimaryMedium       int
	EOL                 *E21dEOL
	CheckedAt           *time.Time
	Facts               ResourceFacts
	BuilderImage        bool
	// EmptyFacts marks a status PHP built without facts (a not_checked one),
	// whose stored `facts` value is an empty array.
	EmptyFacts bool
}

// Primary returns the primary action, or nil.
func (r ResourceSecurity) Primary() *SecurityAction {
	if len(r.Actions) == 0 {
		return nil
	}

	return &r.Actions[0]
}

// ToArray is the stored shape of a status (the `summary.security` column).
func (r ResourceSecurity) ToArray() map[string]any {
	actions := make([]any, 0, len(r.Actions))
	for _, action := range r.Actions {
		actions = append(actions, action.ToArray())
	}
	why := make([]any, 0, len(r.Why))
	for _, entry := range r.Why {
		why = append(why, entry.ToArray())
	}
	stats := make([]any, 0, len(r.Facts.ActionStats))
	for _, stat := range r.Facts.ActionStats {
		stats = append(stats, stat.toArray())
	}
	unfixed := make([]any, 0, len(r.Facts.UnfixedWhy))
	for _, entry := range r.Facts.UnfixedWhy {
		unfixed = append(unfixed, entry.ToArray())
	}
	reasons := make([]any, 0, len(r.Facts.Reasons))
	for _, reason := range r.Facts.Reasons {
		reasons = append(reasons, reason)
	}
	countMap := map[string]any{}
	for _, key := range E21dCountKeys {
		countMap[key] = r.Facts.Counts[key]
	}
	context := any([]any{})
	if len(r.CheckContext) > 0 {
		context = e21dAnyMap(r.CheckContext)
	}
	var eol any
	if r.EOL != nil {
		eol = r.EOL.toArray()
	}

	var facts any = map[string]any{
		"action_status": string(r.Facts.ActionStatus),
		"reasons":       reasons,
		"counts":        countMap,
		"action_stats":  stats,
		"unfixed_why":   unfixed,
	}
	if r.EmptyFacts {
		facts = []any{}
	}

	return map[string]any{
		"status":                string(r.Status),
		"check_reason":          e21dOptionalString(r.CheckReason),
		"check_context":         context,
		"actions":               actions,
		"why":                   why,
		"more_fixed":            r.MoreFixed,
		"exploited_without_fix": r.ExploitedWithoutFix,
		"problem_count":         r.ProblemCount,
		"exploited_count":       r.ExploitedCount,
		"any_exploited":         r.AnyExploited,
		"critical_count":        r.CriticalCount,
		"high_count":            r.HighCount,
		"medium_count":          r.MediumCount,
		"fixed_by_primary":      r.FixedByPrimary,
		"primary_critical":      r.PrimaryCritical,
		"primary_high":          r.PrimaryHigh,
		"primary_medium":        r.PrimaryMedium,
		"eol":                   eol,
		"checked_at":            e21dTimeString(r.CheckedAt),
		"facts":                 facts,
		"builder_image":         r.BuilderImage,
	}
}

// e21dAnyMap copies a map for JSON.
func e21dAnyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func e21dTimeString(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.UTC().Format("2006-01-02T15:04:05-07:00")
}

// ResourceSecurityFromArray reads a stored status.
func ResourceSecurityFromArray(data map[string]any) ResourceSecurity {
	var eol *E21dEOL
	if raw, ok := data["eol"].(map[string]any); ok {
		eol = &E21dEOL{
			Name:    e21dString(raw, "name"),
			Version: e21dString(raw, "version"),
			Fixed:   e21Bool(raw["fixed"]),
		}
	}

	factsRaw, hasFacts := data["facts"].(map[string]any)
	emptyFacts := !hasFacts
	facts := ResourceFacts{
		ActionStatus: SecurityStatusType(e21dString(factsRaw, "action_status")),
		Reasons:      e21dSliceOfStrings(factsRaw["reasons"]),
		Counts:       e21dIntMap(factsRaw["counts"]),
		UnfixedWhy:   e21dWhyList(factsRaw["unfixed_why"]),
	}

	statsRaw := e21dSlice(factsRaw["action_stats"])
	actions := []SecurityAction{}
	stats := []E21dStats{}
	index := 0
	for _, raw := range e21dSlice(data["actions"]) {
		actionData, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		action, ok := SecurityActionFromArray(actionData)
		if !ok {
			continue
		}
		actions = append(actions, action)
		if index < len(statsRaw) {
			if statData, ok := statsRaw[index].(map[string]any); ok {
				stats = append(stats, e21dStatsFromArray(statData))
			} else {
				stats = append(stats, e21dEmptyStats())
			}
		} else {
			stats = append(stats, e21dEmptyStats())
		}
		index++
	}
	if _, ok := factsRaw["action_stats"]; ok {
		facts.ActionStats = stats
	}

	context := map[string]any{}
	if raw, ok := data["check_context"].(map[string]any); ok {
		context = raw
	}

	return ResourceSecurity{
		Status:              e21dStatusValue(e21dString(data, "status")),
		CheckReason:         e21dOptionalStringField(data, "check_reason"),
		CheckContext:        context,
		Actions:             actions,
		Why:                 e21dWhyList(data["why"]),
		MoreFixed:           e21dIntField(data, "more_fixed"),
		ExploitedWithoutFix: e21Bool(data["exploited_without_fix"]),
		ProblemCount:        e21dIntField(data, "problem_count"),
		ExploitedCount:      e21dIntField(data, "exploited_count"),
		AnyExploited:        e21Bool(data["any_exploited"]),
		CriticalCount:       e21dIntField(data, "critical_count"),
		HighCount:           e21dIntField(data, "high_count"),
		MediumCount:         e21dIntField(data, "medium_count"),
		FixedByPrimary:      e21dIntField(data, "fixed_by_primary"),
		PrimaryCritical:     e21dIntField(data, "primary_critical"),
		PrimaryHigh:         e21dIntField(data, "primary_high"),
		PrimaryMedium:       e21dIntField(data, "primary_medium"),
		EOL:                 eol,
		CheckedAt:           e21dTimeField(data["checked_at"]),
		Facts:               facts,
		BuilderImage:        e21Bool(data["builder_image"]),
		EmptyFacts:          emptyFacts,
	}
}

func e21dStatusValue(value string) SecurityStatusType {
	switch SecurityStatusType(value) {
	case SecurityStatusNotChecked, SecurityStatusCheckNeeded, SecurityStatusUpdateNow,
		SecurityStatusUpdateAvailable, SecurityStatusNoFix, SecurityStatusOk:
		return SecurityStatusType(value)
	default:
		return SecurityStatusNotChecked
	}
}

func e21dWhyList(value any) []SecurityWhy {
	result := []SecurityWhy{}
	for _, raw := range e21dSlice(value) {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		result = append(result, E21dWhyFromArray(entry))
	}

	return result
}

func e21dIntMap(value any) map[string]int {
	counts := E21dEmptyCounts()
	raw, ok := value.(map[string]any)
	if !ok {
		return counts
	}
	for _, key := range E21dCountKeys {
		counts[key] = e21dInt(raw[key])
	}

	return counts
}

func e21dStatsFromArray(data map[string]any) E21dStats {
	return E21dStats{
		Owner:     e21dOptionalStringField(data, "owner"),
		OwnerType: e21dOptionalStringField(data, "owner_type"),
		OwnerID:   data["owner_id"],
		Signal:    e21dIntField(data, "signal"),
		KEV:       e21dIntField(data, "kev"),
		Critical:  e21dIntField(data, "critical"),
		High:      e21dIntField(data, "high"),
		Medium:    e21dIntField(data, "medium"),
		Relevant:  e21dIntField(data, "relevant"),
		EOL:       e21dIntField(data, "eol"),
		Why:       e21dWhyList(data["why"]),
	}
}

func e21dEmptyStats() E21dStats {
	return E21dStats{Why: []SecurityWhy{}}
}

func e21dTimeField(value any) *time.Time {
	text, ok := e21dStringValue(value)
	if !ok || text == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil
	}

	return &parsed
}
