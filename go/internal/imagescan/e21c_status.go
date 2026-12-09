package imagescan

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/model"

	"app/models"
)

// E21cGateResult is SecurityGate::evaluate. The fields keep the names the
// deployment stores and the surfaces read.
type E21cGateResult struct {
	Blocked         bool
	Headline        string
	HeadlinePlain   string
	New             []E21cGateRow
	Carried         []E21cGateRow
	Error           *models.ImageScanErrorCode
	ScanRan         bool
	Mode            models.ImageScanGateMode
	EOL             *E21cGateEOL
	BaselineMissing bool
}

// E21cGateEOL is the end-of-life OS a strict gate blocks.
type E21cGateEOL struct {
	Name    string
	Version string
}

// E21cGateRow is one blocking or carried problem in the deploy log.
type E21cGateRow struct {
	ID        string
	DisplayID string
	Severity  string
	Score     *float64
	Package   string
	Version   string
	FixedIn   *string
	KEV       bool
	Signal    *string
}

// E21cStoredGateResult is SecurityGate::stored.
func E21cStoredGateResult(result E21cGateResult) map[string]any {
	top := result.New
	if len(top) > 5 {
		top = top[:5]
	}
	carried := result.Carried
	if len(carried) > 5 {
		carried = carried[:5]
	}
	count := len(result.New)
	if result.EOL != nil {
		count++
	}

	return map[string]any{
		"blocked":          result.Blocked,
		"scan_ran":         result.ScanRan,
		"error":            e21cErrorValue(result.Error),
		"mode":             string(result.Mode),
		"count":            count,
		"headline":         result.Headline,
		"headline_plain":   result.HeadlinePlain,
		"top":              e21cGateRows(top),
		"carried":          e21cGateRows(carried),
		"carried_count":    len(result.Carried),
		"baseline_missing": result.BaselineMissing,
	}
}

func e21cErrorValue(code *models.ImageScanErrorCode) any {
	if code == nil {
		return nil
	}

	return string(*code)
}

func e21cGateRows(rows []E21cGateRow) []any {
	result := make([]any, 0, len(rows))
	for _, row := range rows {
		result = append(result, map[string]any{
			"id":         row.ID,
			"display_id": row.DisplayID,
			"severity":   row.Severity,
			"score":      e21cFloatValue(row.Score),
			"package":    row.Package,
			"version":    row.Version,
			"fixed_in":   e21cStringValue(row.FixedIn),
			"kev":        row.KEV,
			"signal":     e21cStringValue(row.Signal),
		})
	}

	return result
}

func e21cFloatValue(value *float64) any {
	if value == nil {
		return nil
	}

	return *value
}

func e21cStringValue(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

// E21cEvaluateGate is SecurityGate::evaluate.
func E21cEvaluateGate(newScan, running *models.ImageScan, mode models.ImageScanGateMode, rules RelevanceRules, failure *models.ImageScanErrorCode, failureContext map[string]string, onScanError models.ImageScanOnError, baselineMissing bool) E21cGateResult {
	completed := newScan != nil && newScan.Status == models.ImageScanCompleted
	scanRan := completed && failure == nil
	if mode == models.ImageScanGateOff {
		return E21cGateResult{ScanRan: scanRan, Mode: mode}
	}
	if failure == nil && !completed {
		code := models.ImageScanErrorUnknown
		failure = &code
	}
	if failure == nil && newScan != nil && newScan.Summary != nil {
		if truncated, ok := newScan.Summary.V["truncated"].(bool); ok && truncated {
			code := models.ImageScanErrorTruncated
			failure = &code
		}
	}
	if failure != nil {
		blocked := onScanError == models.ImageScanOnErrorBlock
		prefix := "Scan skipped: "
		if blocked {
			prefix = "Deploy blocked: "
		}
		headline := prefix + E21cErrorCodeMessage(*failure, failureContext)

		return E21cGateResult{Blocked: blocked, Headline: headline, HeadlinePlain: headline, Error: failure, Mode: mode}
	}

	runningIDs := map[string]bool{}
	if running != nil {
		for _, finding := range E21dFindings(running) {
			for _, id := range append([]string{finding.ID}, finding.Aliases...) {
				if id != "" {
					runningIDs[strings.ToLower(id)] = true
				}
			}
		}
	}
	blocking := []E21cGateRow{}
	carried := []E21cGateRow{}
	seen := map[string]bool{}
	for _, finding := range E21dFindings(newScan) {
		key := strings.ToLower(finding.ID)
		if seen[key] || !IsRelevant(finding, rules) {
			continue
		}
		seen[key] = true
		signal := ExploitSignal(finding)
		if mode == models.ImageScanGateStrict {
			if signal != nil || (finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != "") {
				blocking = append(blocking, e21cGateRow(finding, signal))
			}

			continue
		}
		if signal == nil {
			continue
		}
		if baselineMissing || e21cFindingInSet(finding, runningIDs) {
			carried = append(carried, e21cGateRow(finding, signal))
		} else {
			blocking = append(blocking, e21cGateRow(finding, signal))
		}
	}

	var eol *E21cGateEOL
	if mode == models.ImageScanGateStrict && newScan != nil && newScan.Summary != nil {
		if distro, ok := newScan.Summary.V["eol_distro"].(map[string]any); ok {
			name, _ := distro["name"].(string)
			version, _ := distro["version"].(string)
			eol = &E21cGateEOL{Name: Clean(name, 64), Version: Clean(version, 32)}
		}
	}
	blocking = e21cSortGateRows(blocking)
	blocked := len(blocking) > 0 || eol != nil

	return E21cGateResult{
		Blocked:         blocked,
		Headline:        e21cGateHeadline(blocking, eol, true),
		HeadlinePlain:   e21cGateHeadline(blocking, eol, false),
		New:             blocking,
		Carried:         e21cSortGateRows(carried),
		ScanRan:         true,
		Mode:            mode,
		EOL:             eol,
		BaselineMissing: baselineMissing && mode == models.ImageScanGateOn,
	}
}

func e21cGateRow(finding Finding, signal *string) E21cGateRow {
	return E21cGateRow{
		ID:        Clean(finding.ID, 128),
		DisplayID: Clean(finding.DisplayID, 128),
		Severity:  strings.ToLower(Clean(finding.Severity, 16)),
		Score:     finding.CVSSScore,
		Package:   Clean(finding.Package, 200),
		Version:   Clean(finding.Version, 100),
		FixedIn:   e21cCleanedPointer(finding.FixedIn, 100),
		KEV:       finding.KEV,
		Signal:    signal,
	}
}

func e21cCleanedPointer(value *string, limit int) *string {
	if value == nil {
		return nil
	}
	cleaned := Clean(*value, limit)

	return &cleaned
}

func e21cFindingInSet(finding Finding, ids map[string]bool) bool {
	for _, id := range append([]string{finding.ID}, finding.Aliases...) {
		if id != "" && ids[strings.ToLower(id)] {
			return true
		}
	}

	return false
}

func e21cSortGateRows(rows []E21cGateRow) []E21cGateRow {
	rank := func(signal *string) int {
		switch {
		case signal == nil:
			return 0
		case *signal == Likely:
			return 1
		case *signal == Exploited:
			return 2
		default:
			return 0
		}
	}
	severity := func(value string) int {
		switch value {
		case "critical":
			return 2
		case "high":
			return 1
		default:
			return 0
		}
	}
	score := func(row E21cGateRow) float64 {
		if row.Score == nil {
			return -1
		}

		return *row.Score
	}
	sort.SliceStable(rows, func(i, j int) bool {
		first, second := rows[i], rows[j]
		if rank(first.Signal) != rank(second.Signal) {
			return rank(first.Signal) > rank(second.Signal)
		}
		if score(first) != score(second) {
			return score(first) > score(second)
		}

		return severity(first.Severity) > severity(second.Severity)
	})

	return rows
}

func e21cGateHeadline(blocking []E21cGateRow, eol *E21cGateEOL, counted bool) string {
	signals := []E21cGateRow{}
	for _, row := range blocking {
		if row.Signal != nil {
			signals = append(signals, row)
		}
	}
	if len(signals) > 0 {
		use := "are likely to use"
		for _, row := range signals {
			if *row.Signal == Exploited {
				use = "are using"

				break
			}
		}
		if counted {
			return "Deploy blocked: this image has " + e21cProblems(len(signals)) + " that attackers " + use + "."
		}

		return "Deploy blocked: this image has security problems that attackers " + use + "."
	}
	if !counted {
		return "Deploy blocked: this image needs a security update."
	}
	count := len(blocking)
	if eol != nil {
		count++
	}
	needs := "need"
	if count == 1 {
		needs = "needs"
	}

	return "Deploy blocked: this image has " + e21cProblems(count) + " that " + needs + " a security update."
}

func e21cProblems(count int) string {
	if count > 1 {
		return strconv.Itoa(count) + " security problems"
	}

	return "a security problem"
}

// E21cGateLogLines is SecurityGate::logLines.
func E21cGateLogLines(result E21cGateResult) []string {
	lines := []string{}
	if result.Error != nil {
		if result.Headline == "" {
			return []string{}
		}

		return []string{result.Headline}
	}
	if !result.ScanRan {
		return []string{}
	}
	if result.Blocked {
		lines = append(lines, result.Headline)
		lines = append(lines, e21cGateRowLines(result.New, nil)...)
		if result.EOL != nil {
			lines = append(lines, "  "+strings.TrimSpace("This image uses "+e21cUpperFirst(result.EOL.Name)+" "+result.EOL.Version)+", which no longer gets security fixes.")
		}
		lines = append(lines, "See the Security page for all problems.")
	} else {
		lines = append(lines, "Image scan: passed.")
	}
	if result.BaselineMissing {
		lines = append(lines, "Coolify has no earlier scan of this app to compare with. This deploy becomes the baseline.")
	}
	if len(result.Carried) > 0 {
		use := "are likely to use"
		for _, row := range result.Carried {
			if row.Signal != nil && *row.Signal == Exploited {
				use = "are using"

				break
			}
		}
		prefix := "Already in the running image: "
		if result.BaselineMissing {
			prefix = "This image has "
		}
		lines = append(lines, prefix+e21cProblems(len(result.Carried))+" that attackers "+use+".")
		suffix := "already running"
		if result.BaselineMissing {
			suffix = ""
		}
		lines = append(lines, e21cGateRowLines(result.Carried, &suffix)...)
	}

	return lines
}

func e21cGateRowLines(rows []E21cGateRow, suffix *string) []string {
	lines := []string{}
	limit := len(rows)
	if limit > 5 {
		limit = 5
	}
	for _, row := range rows[:limit] {
		score := ""
		if row.Score != nil {
			score = strconv.FormatFloat(*row.Score, 'f', 1, 64) + " "
		}
		note := ""
		if suffix != nil {
			note = *suffix
		} else {
			switch {
			case row.Signal != nil && *row.Signal == Exploited:
				note = "used by attackers"
			case row.Signal != nil && *row.Signal == Likely:
				note = "likely to be exploited"
			case row.FixedIn != nil && *row.FixedIn != "":
				note = "fixed in " + *row.FixedIn
			}
		}
		lines = append(lines, strings.TrimRight(fmt.Sprintf("  %s  %s%s  %s %s  %s", row.DisplayID, score, e21cUpperFirst(row.Severity), row.Package, row.Version, note), " "))
	}
	if len(rows) > 5 {
		lines = append(lines, "  and "+strconv.Itoa(len(rows)-5)+" more")
	}

	return lines
}

func e21cUpperFirst(value string) string {
	if value == "" {
		return value
	}

	return strings.ToUpper(value[:1]) + value[1:]
}

// E21cErrorCodeMessage is ImageScanErrorCode::message.
func E21cErrorCodeMessage(code models.ImageScanErrorCode, context map[string]string) string {
	return code.Message(context)
}

// E21cStoreStatus adds the status of a completed scan to its summary (not
// saved), through the E-21d engine.
func E21cStoreStatus(ctx context.Context, scan *models.ImageScan) error {
	if scan == nil || scan.Status != models.ImageScanCompleted {
		return nil
	}
	owner, err := E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
	if err != nil {
		return err
	}
	if scan.DeploymentQueue == nil && scan.DeploymentQueueID != nil {
		if deployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, *scan.DeploymentQueueID); err == nil {
			scan.DeploymentQueue = &deployment
		}
	}
	rules, err := E21cRulesFor(ctx, owner)
	if err != nil {
		return err
	}
	E21dStoreSecurityStatus(scan, owner, rules, E21cNow(ctx))

	return nil
}

// E21cBlockedImageAction is SecurityCard::blockedImageAction.
func E21cBlockedImageAction(ctx context.Context, scan *models.ImageScan) (map[string]any, error) {
	owner, err := E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
	if err != nil {
		return nil, err
	}
	action, _ := E21dBlockedImageAction(scan, owner, E21cNow(ctx))

	return action, nil
}

// E21cVersionsChecked is SecurityStatus::versionsChecked.
func E21cVersionsChecked(scan *models.ImageScan, owner E21dOwner, blockedCounts bool) bool {
	return E21dVersionsChecked(scan, owner, blockedCounts)
}
