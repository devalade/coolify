package imagescan

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Constants of app/Actions/ImageScan/RefreshCandidates.
const (
	MaxCandidateScans     = 2
	DailyCandidateScans   = 20
	MajorScanDailyReserve = 5
	FreshHours            = 20

	e21bTimeoutRegistry = 90 * time.Second
)

// RegistryAuth is the login of one registry on a server, as a base64 Docker
// config that holds only that registry. Status is ok, helper, or none.
type RegistryAuth struct {
	Status string
	Config *string
}

// RefreshCandidates looks for newer versions of a scanned image that fix
// vulnerabilities: the same tag with a newer build, the newest tag of the same
// line, and the next major for information. It writes image_scans.candidates.
// It never returns an error for registry or scan problems: they become the
// status. It returns LockBusy when a retrying caller must try later.
func RefreshCandidates(ctx context.Context, deps Deps, scanID int64, lockWaitSeconds int, retryWhenBusy bool) error {
	scanRow, err := model.Find[models.ImageScan](ctx, scanID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load scan %d: %w", scanID, err)
	}
	scan := &scanRow
	owner, err := LoadScanOwner(ctx, scan.ResourceType, scan.ResourceID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the resource of scan %d: %w", scanID, err)
	}
	serverRow, err := model.Find[models.Server](ctx, scan.ServerID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the server of scan %d: %w", scanID, err)
	}
	server := &serverRow
	if server.Settings == nil {
		settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err == nil {
			server.Settings = &settings
		}
	}
	if !NeedsCandidates(ctx, scan, owner) {
		e21bNotifyAfterScan(ctx, deps, scan, nil, true)

		return nil
	}
	if !CanRunScanOn(server) || !e21bScanEnabled(owner, server) {
		e21bNotifyAfterScan(ctx, deps, scan, nil, true)

		return nil
	}

	checker, err := e21bNewCandidateChecker(ctx, deps, scan, owner, server, lockWaitSeconds, retryWhenBusy)
	if err != nil {
		return err
	}
	result := e21bCandidateResult{Status: "skipped", Entries: []map[string]any{}}
	var base *e21bCandidateResult

	// The PHP action loses its "ran on the server" flag through the arrow
	// function that captures it by value, so it never cleans up here. The port
	// keeps the same transcript until E-21c changes both stacks together.
	if e21bNeedsImageCandidates(ctx, scan, owner) {
		result, err = checker.guarded(checker.check)
		if err != nil {
			return err
		}
	}
	if e21bNeedsBaseCandidates(ctx, scan, owner) {
		base, err = checker.guardedBase(checker.checkBase)
		if err != nil {
			return err
		}
	}
	if err := checker.store(result, base); err != nil {
		return err
	}

	return nil
}

// MarkCandidatesQueued marks the version check of a scan as queued.
func MarkCandidatesQueued(ctx context.Context, scan *models.ImageScan, ttl time.Duration) error {
	return cache.Put(ctx, e21bQueuedCacheKey(scan), true, ttl)
}

// CandidatesQueued reports whether a queued or running check covers the scan.
func CandidatesQueued(ctx context.Context, scan *models.ImageScan) bool {
	queued, err := cache.Has(ctx, e21bQueuedCacheKey(scan))

	return err == nil && queued
}

// ForgetCandidatesQueued clears the queued mark once the check ended.
func ForgetCandidatesQueued(ctx context.Context, scan *models.ImageScan) {
	_ = cache.Forget(ctx, e21bQueuedCacheKey(scan))
}

func e21bQueuedCacheKey(scan *models.ImageScan) string {
	return "image-scan:version-check-queued:" + fmt.Sprintf("%d", scan.ID)
}

// NeedsCandidates reports whether a scan needs a version check at all.
func NeedsCandidates(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	return e21bNeedsImageCandidates(ctx, scan, owner) || e21bNeedsBaseCandidates(ctx, scan, owner)
}

func e21bNeedsImageCandidates(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	if scan.Status != models.ImageScanCompleted {
		return false
	}
	if owner.HasApplication && owner.BuildPack != models.BuildPackDockerImage &&
		(owner.BuildPack != models.BuildPackDockerCompose || scan.BuildsImage) {
		return false
	}

	return e21bHasEOLDistro(scan) || len(e21bRelevantFindings(ctx, scan, owner)) > 0
}

func e21bNeedsBaseCandidates(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	return scan.Status == models.ImageScanCompleted && owner.HasApplication &&
		owner.BuildPack == models.BuildPackDockerfile && scan.BaseImageRef != nil && *scan.BaseImageRef != "" &&
		(e21bHasEOLDistro(scan) || len(e21bRelevantFindings(ctx, scan, owner)) > 0)
}

func e21bHasEOLDistro(scan *models.ImageScan) bool {
	if scan.Summary == nil {
		return false
	}
	_, ok := scan.Summary.V["eol_distro"].(map[string]any)

	return ok
}

// ShouldRefresh reports whether the scan needs a check now.
func ShouldRefresh(ctx context.Context, scan models.ImageScan) bool {
	if scan.ID == 0 {
		return false
	}
	owner, err := e21bOwnerForRefresh(ctx, &scan)
	if err != nil {
		return false
	}

	return !e21bIsFresh(ctx, &scan, owner) && NeedsCandidates(ctx, &scan, owner)
}

func e21bOwnerForRefresh(ctx context.Context, scan *models.ImageScan) (ScanOwner, error) {
	if scan.ResourceType == "" {
		return ScanOwner{}, errors.New("scan has no resource")
	}

	return LoadScanOwner(ctx, scan.ResourceType, scan.ResourceID)
}

// e21bIsFresh reports whether the last check finished less than 20 hours ago
// with a result that does not need a retry.
func e21bIsFresh(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	candidates, ok := scan.Candidates.V.(map[string]any)
	if !ok {
		return false
	}
	checkedAt, _ := candidates["checked_at"].(string)
	status, _ := candidates["status"].(string)
	if checkedAt == "" || !e21bFreshStatus(status) {
		return false
	}
	if e21bNeedsBaseCandidates(ctx, scan, owner) {
		base, _ := candidates["base"].(map[string]any)
		if baseStatus, _ := base["status"].(string); !e21bFreshStatus(baseStatus) {
			return false
		}
	}
	moment, err := time.Parse(time.RFC3339, checkedAt)
	if err != nil {
		return false
	}

	return time.Now().UTC().Add(-FreshHours * time.Hour).Before(moment)
}

func e21bFreshStatus(status string) bool {
	switch status {
	case "ok", "no_better", "cannot_compare", "skipped":
		return true
	default:
		return false
	}
}

// e21bRelevantFindings is the relevant findings of a scan by the rules of the
// resource.
func e21bRelevantFindings(ctx context.Context, scan *models.ImageScan, owner ScanOwner) []Finding {
	rules, err := e21bRulesFor(ctx, owner, nil)
	if err != nil {
		return nil
	}

	return e21bRelevantFindingsWith(scan, rules)
}

func e21bRelevantFindingsWith(scan *models.ImageScan, rules RelevanceRules) []Finding {
	findings := e21bFindingsFromStored(scan)
	relevant := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if IsRelevant(finding, rules) {
			relevant = append(relevant, finding)
		}
	}

	return relevant
}

func e21bRulesFor(ctx context.Context, owner ScanOwner, countMedium *bool) (RelevanceRules, error) {
	ignores, err := e21bLoadIgnores(ctx, owner)
	if err != nil {
		return RelevanceRules{}, err
	}
	value := false
	if countMedium != nil {
		value = *countMedium
	} else if resolved, err := e21bCountMedium(ctx, owner, nil); err == nil {
		value = resolved
	}

	return RelevanceRules{Ignores: NewIgnoreMatcher(ignores, time.Now().UTC()), CountMedium: value}, nil
}

// e21bCandidateChecker is one RefreshCandidates run.
type e21bCandidateChecker struct {
	ctx     context.Context
	deps    Deps
	scan    *models.ImageScan
	owner   ScanOwner
	server  *models.Server
	scanner *ScannerCommands

	image            *ImageRef
	auth             *string
	loginRead        bool
	authRequired     bool
	anonymousWorked  bool
	tagsTruncated    bool
	currentImageID   *string
	currentImageSize *int64
	runError         *string
	retryWhenBusy    bool
	lockWait         time.Duration
	platform         string
	currentFindings  []Finding
	baseRules        RelevanceRules
}

type e21bCandidateResult struct {
	Status          string
	Error           *string
	Entries         []map[string]any
	TagsTruncated   bool
	Attributable    *int
	AttributableIDs []string
	CurrentDigest   *string
}

func e21bNewCandidateChecker(ctx context.Context, deps Deps, scan *models.ImageScan, owner ScanOwner, server *models.Server, lockWaitSeconds int, retryWhenBusy bool) (*e21bCandidateChecker, error) {
	scanner, err := NewScannerCommands(server, RunIDLower(deps))
	if err != nil {
		return nil, err
	}
	checker := &e21bCandidateChecker{
		ctx:             ctx,
		deps:            deps,
		scan:            scan,
		owner:           owner,
		server:          server,
		scanner:         scanner,
		retryWhenBusy:   retryWhenBusy && lockWaitSeconds <= 0,
		lockWait:        time.Duration(lockWaitSeconds) * time.Second,
		currentFindings: e21bFindingsFromStored(scan),
	}
	rules, err := e21bRulesFor(ctx, owner, nil)
	if err != nil {
		return nil, err
	}
	checker.baseRules = rules
	platform, err := e21bScanPlatform(ctx, scan)
	if err != nil {
		return nil, err
	}
	checker.platform = platform

	return checker, nil
}

func e21bScanPlatform(ctx context.Context, scan *models.ImageScan) (string, error) {
	if scan.ImageSbomID == nil {
		return "", nil
	}
	sbom, err := model.Find[models.ImageSbom](ctx, *scan.ImageSbomID)
	if err != nil {
		if e21bIsNotFound(err) {
			return "", nil
		}

		return "", fmt.Errorf("load the SBOM of scan %d: %w", scan.ID, err)
	}

	return sbom.Platform, nil
}

func (c *e21bCandidateChecker) guarded(check func() (e21bCandidateResult, error)) (e21bCandidateResult, error) {
	c.reset()
	result, err := check()
	if err != nil {
		var busy *ScanLockBusy
		if errors.As(err, &busy) {
			return e21bCandidateResult{}, err
		}
		c.deps.logger().Warn("the version check failed", "scan", c.scan.ID, "error", err)
		result = e21bCandidateResult{Status: "failed", Entries: []map[string]any{}}
		errorText := "unknown"
		result.Error = &errorText
	}
	result.TagsTruncated = c.tagsTruncated

	return result, nil
}

func (c *e21bCandidateChecker) guardedBase(check func() (e21bCandidateResult, error)) (*e21bCandidateResult, error) {
	result, err := c.guarded(check)
	if err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *e21bCandidateChecker) reset() {
	c.auth = nil
	c.loginRead = false
	c.authRequired = false
	c.anonymousWorked = false
	c.tagsTruncated = false
	c.runError = nil
}

// ScanLockBusy tells a retrying caller that the server lock was busy.
type ScanLockBusy struct{}

func (e *ScanLockBusy) Error() string { return "the scan lock is busy" }

func (c *e21bCandidateChecker) check() (e21bCandidateResult, error) {
	image, err := ParseImageRef(c.scan.ImageRef)
	if err != nil {
		return e21bCandidateResult{Status: "cannot_compare", Entries: []map[string]any{}}, nil
	}
	if image.Digest != nil {
		return e21bCandidateResult{Status: "cannot_compare", Entries: []map[string]any{}}, nil
	}
	c.image = &image
	if c.platform == "" {
		errorText := "unknown"

		return e21bCandidateResult{Status: "failed", Error: &errorText, Entries: []map[string]any{}}, nil
	}

	c.currentImageID = &c.scan.ImageID
	tag := "latest"
	if image.Tag != nil {
		tag = *image.Tag
	}
	selector := TagSelector{}
	isVersion := selector.IsVersion(tag)
	selected := TagCandidates{}
	if isVersion {
		tags, err := c.tags()
		if err != nil {
			return e21bCandidateResult{}, err
		}
		if tags == nil {
			return c.failure(), nil
		}
		lines := e21bNonEmptyLines(*tags)
		c.tagsTruncated = len(lines) > MaxTags
		selected = selector.Select(tag, lines)
	}

	entries := []map[string]any{}
	scannedDigests := []string{}
	tagScans := 0
	if c.scan.RepoDigest != nil {
		digest, err := c.digest(tag)
		if err != nil {
			return e21bCandidateResult{}, err
		}
		if digest == nil && (c.authRequired || !isVersion) {
			return c.failure(), nil
		}
		if digest != nil && *digest != *c.scan.RepoDigest {
			scannedDigests = append(scannedDigests, *digest)
			evaluated, err := c.evaluate([]map[string]string{{"kind": "same_tag", "tag": tag, "digest": *digest}})
			if err != nil {
				return e21bCandidateResult{}, err
			}
			entries = append(entries, evaluated...)
		}
	}

	lineTags := []string{}
	for _, lineTag := range []*string{selected.Patch, selected.Line} {
		if lineTag != nil && *lineTag != tag {
			lineTags = append(lineTags, *lineTag)
		}
	}
	for _, lineTag := range lineTags {
		digest, err := c.digest(lineTag)
		if err != nil {
			return e21bCandidateResult{}, err
		}
		if digest == nil {
			if c.runError == nil {
				value := "registry"
				c.runError = &value
			}

			continue
		}
		if (c.scan.RepoDigest != nil && *digest == *c.scan.RepoDigest) || e21bContains(scannedDigests, *digest) {
			continue
		}
		scannedDigests = append(scannedDigests, *digest)
		tagScans++
		lineEntries, err := c.evaluate([]map[string]string{{"kind": "line", "tag": lineTag, "digest": *digest}})
		if err != nil {
			return e21bCandidateResult{}, err
		}
		entries = append(entries, lineEntries...)
		if len(lineEntries) > 0 && e21bEntryBetter(lineEntries[0]) {
			break
		}
	}

	if selected.Major != nil {
		withScan := !e21bAnyBetter(entries) && tagScans < MaxCandidateScans
		entry, err := c.majorEntry(*selected.Major, withScan)
		if err != nil {
			return e21bCandidateResult{}, err
		}
		entries = append(entries, entry)
	}

	scanned := 0
	for _, entry := range entries {
		if entry["kind"] != "major" {
			scanned++
		}
	}
	status := "no_better"
	switch {
	case e21bAnyBetter(entries):
		status = "ok"
	case c.authRequired:
		status = "auth_required"
	case c.runError != nil:
		status = "failed"
	case !isVersion && scanned == 0:
		status = "cannot_compare"
	}

	return e21bCandidateResult{Status: status, Error: c.runError, Entries: entries}, nil
}

func e21bNonEmptyLines(value string) []string {
	lines := []string{}
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}

	return lines
}

func e21bEntryBetter(entry map[string]any) bool {
	better, _ := entry["better"].(bool)

	return better
}

func e21bAnyBetter(entries []map[string]any) bool {
	for _, entry := range entries {
		if e21bEntryBetter(entry) {
			return true
		}
	}

	return false
}

// majorEntry offers the newest tag of a higher major for information only.
func (c *e21bCandidateChecker) majorEntry(majorTag string, withScan bool) (map[string]any, error) {
	entry := map[string]any{
		"ref":        e21bWithTagOrEmpty(c.image, majorTag),
		"digest":     nil,
		"kind":       "major",
		"better":     false,
		"fixed_ids":  []string{},
		"fixes":      nil,
		"added":      nil,
		"left":       nil,
		"eol":        nil,
		"scanned_at": nil,
	}
	left, err := e21bDailyScansLeft(c.ctx, c.server)
	if err != nil {
		return nil, err
	}
	if !withScan || left < MajorScanDailyReserve {
		return entry, nil
	}

	savedError, savedAuth := c.runError, c.authRequired
	digest, err := c.digest(majorTag)
	if err != nil {
		return nil, err
	}
	var scanned []map[string]any
	if digest != nil {
		scanned, err = c.evaluate([]map[string]string{{"kind": "major", "tag": majorTag, "digest": *digest}})
		if err != nil {
			var busy *ScanLockBusy
			if !errors.As(err, &busy) {
				return nil, err
			}
			scanned = nil
		}
	}
	c.runError, c.authRequired = savedError, savedAuth
	if len(scanned) == 0 {
		return entry, nil
	}
	result := map[string]any{}
	for key, value := range scanned[0] {
		result[key] = value
	}
	result["better"] = false
	result["fixes_problems"] = e21bEntryBetter(scanned[0])

	return result, nil
}

// checkBase scans the current base image and the newest tag of its line.
func (c *e21bCandidateChecker) checkBase() (e21bCandidateResult, error) {
	result := func(status string, entries []map[string]any, attributable []Finding, currentDigest *string) e21bCandidateResult {
		var count *int
		ids := []string{}
		if attributable != nil {
			value := len(attributable)
			count = &value
			seen := map[string]bool{}
			for _, finding := range attributable {
				if !seen[finding.ID] {
					seen[finding.ID] = true
					ids = append(ids, finding.ID)
				}
			}
		}
		var errorText *string
		if status != "cannot_compare" {
			errorText = c.runError
		}

		return e21bCandidateResult{Status: status, Error: errorText, Entries: entries, Attributable: count, AttributableIDs: ids, CurrentDigest: currentDigest}
	}
	failure := func(attributable []Finding, currentDigest *string) e21bCandidateResult {
		value := result("failed", []map[string]any{}, attributable, currentDigest)
		failed := c.failure()
		if failed.Status == "auth_required" || failed.Error != nil {
			value.Status, value.Error = failed.Status, failed.Error
		}

		return value
	}

	image, err := ParseImageRef(*c.scan.BaseImageRef)
	if err != nil {
		return result("cannot_compare", []map[string]any{}, nil, nil), nil
	}
	c.image = &image
	tag := "latest"
	if image.Tag != nil {
		tag = *image.Tag
	}
	selector := TagSelector{}
	comparable := image.Digest == nil && selector.IsVersion(tag)
	if c.platform == "" {
		value := "unknown"
		c.runError = &value

		return result("failed", []map[string]any{}, nil, nil), nil
	}

	c.currentImageID = &c.scan.ImageID
	c.currentImageSize = nil
	attributableOf := func(currentBase []Finding, truncated bool) []Finding {
		if truncated {
			return nil
		}
		rules := c.baseRules.WithAllMediums()

		return newCandidateEvaluator().shared(e21bRelevantFindingsWith(c.scan, rules), currentBase)
	}

	if !comparable {
		currentDigest := image.Digest
		if currentDigest == nil {
			currentDigest, err = c.digest(tag)
			if err != nil {
				return e21bCandidateResult{}, err
			}
		}
		if currentDigest == nil {
			return failure(nil, nil), nil
		}
		currentBase, err := c.scanCandidate(*currentDigest)
		if err != nil {
			return e21bCandidateResult{}, err
		}
		if currentBase == nil {
			return failure(nil, currentDigest), nil
		}

		return result("cannot_compare", []map[string]any{}, attributableOf(currentBase.findings, currentBase.truncated), currentDigest), nil
	}

	tags, err := c.tags()
	if err != nil {
		return e21bCandidateResult{}, err
	}
	if tags == nil {
		return failure(nil, nil), nil
	}
	lines := e21bNonEmptyLines(*tags)
	c.tagsTruncated = len(lines) > MaxTags
	line := selector.Select(tag, lines).Line
	hasLine := line != nil && *line != tag

	currentDigest, err := c.digest(tag)
	if err != nil {
		return e21bCandidateResult{}, err
	}
	var lineDigest *string
	if currentDigest != nil && hasLine {
		lineDigest, err = c.digest(*line)
		if err != nil {
			return e21bCandidateResult{}, err
		}
	}
	if currentDigest == nil || (hasLine && lineDigest == nil) {
		return failure(nil, currentDigest), nil
	}

	currentBase, err := c.scanCandidate(*currentDigest)
	if err != nil {
		return e21bCandidateResult{}, err
	}
	if currentBase == nil {
		return failure(nil, currentDigest), nil
	}

	evaluator := newCandidateEvaluator()
	attributable := attributableOf(currentBase.findings, currentBase.truncated)
	if !hasLine || (lineDigest != nil && *lineDigest == *currentDigest) {
		return result("no_better", []map[string]any{}, attributable, currentDigest), nil
	}

	candidate, err := c.scanCandidate(*lineDigest)
	if err != nil {
		return e21bCandidateResult{}, err
	}
	if candidate == nil {
		return failure(attributable, currentDigest), nil
	}

	better := !currentBase.truncated && !candidate.truncated &&
		evaluator.isBetter(currentBase.findings, candidate.findings, c.baseRules, currentBase.eol, candidate.eol)
	entry := map[string]any{
		"ref":        e21bWithTagOrEmpty(c.image, *line),
		"digest":     *lineDigest,
		"kind":       "line",
		"better":     better,
		"fixed_ids":  evaluator.fixedIDs(attributable, candidate.findings, c.baseRules.WithAllMediums()),
		"fixes":      evaluator.counts(evaluator.fixed(attributable, candidate.findings)),
		"added":      evaluator.added(evaluator.relevant(currentBase.findings, c.baseRules), candidate.findings, c.baseRules),
		"left":       evaluator.counts(evaluator.relevant(candidate.findings, c.baseRules)),
		"eol":        e21bEOLValue(candidate.eol),
		"scanned_at": c.deps.now().Format(time.RFC3339),
	}
	status := "no_better"
	if better {
		status = "ok"
	}

	return result(status, []map[string]any{entry}, attributable, currentDigest), nil
}

func (c *e21bCandidateChecker) evaluate(candidates []map[string]string) ([]map[string]any, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	evaluator := newCandidateEvaluator()
	current := c.currentFindings
	rules := c.baseRules
	currentRelevant := evaluator.relevant(current, rules)
	var currentEOL *EOL
	if c.scan.Summary != nil {
		if value, ok := c.scan.Summary.V["eol_distro"].(map[string]any); ok {
			currentEOL = &EOL{Name: e21bAnyString(value["name"]), Version: e21bAnyString(value["version"])}
		}
	}
	entries := []map[string]any{}
	for _, candidate := range candidates {
		report, err := c.scanCandidate(candidate["digest"])
		if err != nil {
			return nil, err
		}
		if report == nil {
			continue
		}
		entries = append(entries, map[string]any{
			"ref":        e21bWithTagOrEmpty(c.image, candidate["tag"]),
			"digest":     candidate["digest"],
			"kind":       candidate["kind"],
			"better":     !report.truncated && evaluator.isBetter(current, report.findings, rules, currentEOL, report.eol),
			"fixed_ids":  evaluator.fixedIDs(current, report.findings, rules.WithAllMediums()),
			"fixes":      evaluator.counts(evaluator.fixed(currentRelevant, report.findings)),
			"added":      evaluator.added(currentRelevant, report.findings, rules),
			"left":       evaluator.counts(evaluator.relevant(report.findings, rules)),
			"eol":        e21bEOLValue(report.eol),
			"scanned_at": c.deps.now().Format(time.RFC3339),
		})
	}

	return entries, nil
}

type e21bCandidateReport struct {
	findings  []Finding
	eol       *EOL
	truncated bool
}

// scanCandidate runs Grype on the SBOM of a candidate digest; makes the SBOM
// from the registry first when this server has none.
func (c *e21bCandidateChecker) scanCandidate(digest string) (*e21bCandidateReport, error) {
	release, acquired, err := e21bAcquireServerLock(c.ctx, c.deps, c.server, c.lockWait)
	if err != nil {
		return nil, err
	}
	if !acquired {
		if c.retryWhenBusy {
			return nil, &ScanLockBusy{}
		}
		if c.runError == nil {
			value := "lock_busy"
			c.runError = &value
		}

		return nil, nil
	}
	defer release(c.ctx)

	hex := strings.TrimPrefix(digest, "sha256:")
	sbom, err := e21bFindSBOM(c.ctx, c.server.ID, digest)
	if err != nil {
		return nil, err
	}
	if sbom != nil {
		grype, err := c.runStep(c.grypeCommands(hex), "grype", GrypeStepTimeout(c.server))
		if err != nil {
			return nil, err
		}
		if grype != nil && grype.Code == 0 {
			sbom.LastUsedAt = c.deps.now()
			if err := model.Save(c.ctx, sbom); err != nil {
				return nil, fmt.Errorf("mark SBOM %d as used: %w", sbom.ID, err)
			}

			return c.report(*grype), nil
		}
		if grype == nil || grype.Code != e21bExitDockerRun {
			if c.runError == nil {
				value := "scan"
				c.runError = &value
			}

			return nil, nil
		}
	}

	hasDisk, err := c.hasDiskSpace()
	if err != nil {
		return nil, err
	}
	if !hasDisk {
		if c.runError == nil {
			value := "disk"
			c.runError = &value
		}

		return nil, nil
	}
	reserved, err := e21bReserveDailyScan(c.ctx, c.server)
	if err != nil {
		return nil, err
	}
	if !reserved {
		if c.runError == nil {
			value := "daily_limit"
			c.runError = &value
		}

		return nil, nil
	}

	commands, err := c.scanner.SBOMFromRegistry(c.image.QualifiedName()+"@"+digest, c.platform, hex, c.auth)
	if err != nil {
		return nil, err
	}
	created, err := c.runStep(commands, "sbom", RegistrySBOMStepTimeout(c.server))
	if err != nil {
		return nil, err
	}
	var packages *e21bRegistryStep
	if created != nil && created.Code == 0 {
		packageCommands, err := c.scanner.Packages(hex)
		if err != nil {
			return nil, err
		}
		packages, err = c.runStep(packageCommands, "packages", e21bTimeoutPackages)
		if err != nil {
			return nil, err
		}
	}
	if packages == nil || packages.Code != 0 {
		if c.runError == nil {
			value := "scan"
			c.runError = &value
		}

		return nil, nil
	}

	payload, cut := e21bReadPayloadLike(packages.Payload, packages.Size)
	parsed := ParseSyft(payload, DefaultSyftLimit)
	rows := make([]map[string]any, 0, len(parsed.Packages))
	for _, item := range parsed.Packages {
		rows = append(rows, e21bPackageArray(item))
	}
	createSBOM := sbom == nil
	if createSBOM {
		sbom = &models.ImageSbom{ServerID: c.server.ID, ImageID: digest}
	}
	sbom.Platform = c.platform
	sbom.Packages = e21bPackageJSON(rows)
	sbom.PackagesTruncated = parsed.Truncated || cut
	sbom.LastUsedAt = c.deps.now()
	if createSBOM {
		if err := model.Create(c.ctx, sbom); err != nil {
			return nil, fmt.Errorf("create the candidate SBOM %s: %w", digest, err)
		}
	} else if err := model.Save(c.ctx, sbom); err != nil {
		return nil, fmt.Errorf("save the candidate SBOM %s: %w", digest, err)
	}

	grype, err := c.runStep(c.grypeCommands(hex), "grype", GrypeStepTimeout(c.server))
	if err != nil {
		return nil, err
	}
	if grype == nil || grype.Code != 0 {
		if c.runError == nil {
			value := "scan"
			c.runError = &value
		}

		return nil, nil
	}

	return c.report(*grype), nil
}

func (c *e21bCandidateChecker) grypeCommands(hex string) []string {
	commands, err := c.scanner.Grype(hex)
	if err != nil {
		return nil
	}

	return commands
}

func (c *e21bCandidateChecker) hasDiskSpace() (bool, error) {
	if c.currentImageSize == nil {
		size := int64(0)
		c.currentImageSize = &size
		if c.currentImageID != nil && e21bImageIDPattern.MatchString(*c.currentImageID) {
			commands, err := c.scanner.Inspect(*c.currentImageID)
			if err != nil {
				return false, err
			}
			inspect, err := c.runStep(commands, "inspect", e21bTimeoutDefault)
			if err != nil {
				return false, err
			}
			parts := []string{}
			if inspect != nil && inspect.Code == 0 {
				parts = strings.Split(strings.TrimSpace(inspect.Payload), "|")
			}
			if len(parts) == 4 && e21bSizeLine.MatchString(parts[3]) {
				size = e21bParseInt(parts[3])
				c.currentImageSize = &size
			}
		}
	}

	if err := CheckDiskSpace(c.ctx, c.deps, c.scanner, *c.currentImageSize); err != nil {
		return false, nil
	}

	return true, nil
}

// e21bRegistryStep is one registry command result.
type e21bRegistryStep struct {
	Code    int
	Size    *int
	TLS     bool
	Payload string
}

func (c *e21bCandidateChecker) runStep(commands []string, step string, timeout time.Duration) (*e21bRegistryStep, error) {
	if commands == nil {
		return nil, nil
	}
	output, err := c.deps.remote().Run(c.ctx, c.server, commands, timeout)
	if err != nil {
		output = ""
	}
	parsed := ParseScannerOutput(&output)
	code, ok := parsed.ExitCodes[step]
	if !ok {
		return nil, nil
	}
	step2 := e21bRegistryStep{Code: code, Payload: parsed.Payload, TLS: e21bContains(parsed.TLS, step)}
	if size, ok := parsed.Sizes[step]; ok && size != 0 {
		step2.Size = &size
	}

	return &step2, nil
}

func (c *e21bCandidateChecker) report(grype e21bRegistryStep) *e21bCandidateReport {
	payload, cut := e21bReadPayloadLike(grype.Payload, grype.Size)
	report := ParseGrype(payload, DefaultGrypeLimit)

	return &e21bCandidateReport{findings: report.Findings, eol: report.EOL, truncated: report.Truncated || cut}
}

func (c *e21bCandidateChecker) tags() (*string, error) {
	upstream, ok := c.image.DockerHubUpstream()
	if ok {
		commands, err := c.scanner.Tags(upstream.QualifiedName(), nil)
		if err != nil {
			return nil, err
		}
		result, err := c.runStep(commands, "tags", e21bTimeoutRegistry)
		if err != nil {
			return nil, err
		}
		if result != nil && result.Code == 0 {
			payload, _ := e21bReadPayloadLike(result.Payload, result.Size)

			return &payload, nil
		}
		if c.runError == nil {
			value := "registry"
			c.runError = &value
		}

		return nil, nil
	}
	commands, err := c.scanner.Tags(c.image.QualifiedName(), c.auth)
	if err != nil {
		return nil, err
	}

	return c.registry(commands, "tags")
}

func (c *e21bCandidateChecker) digest(tag string) (*string, error) {
	ref, err := c.image.WithTag(tag)
	if err != nil {
		return nil, err
	}
	commands, err := c.scanner.Digest(ref.String(), nil, c.auth)
	if err != nil {
		return nil, err
	}
	payload, err := c.registry(commands, "digest")
	if err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*payload)
	if !IsValidImageDigest(value) {
		return nil, nil
	}

	return &value, nil
}

// registry runs a registry command anonymously first, then with the server's
// login for the registry once.
func (c *e21bCandidateChecker) registry(commands []string, step string) (*string, error) {
	result, err := c.runStep(commands, step, e21bTimeoutRegistry)
	if err != nil {
		return nil, err
	}
	if result != nil && result.Code == 0 {
		c.anonymousWorked = c.anonymousWorked || c.auth == nil
		payload, _ := e21bReadPayloadLike(result.Payload, result.Size)

		return &payload, nil
	}
	if result == nil || e21bIsTimeout(result.Code) {
		c.setRegistryError("registry")

		return nil, nil
	}
	if result.TLS {
		c.setRegistryError("registry_tls")

		return nil, nil
	}
	if c.loginRead || c.anonymousWorked {
		c.setRegistryError("registry")

		return nil, nil
	}

	c.loginRead = true
	login, err := e21bRegistryLogin(c.ctx, c.deps, c.server, c.image.Registry)
	if err != nil {
		return nil, err
	}
	if login.Status != "ok" {
		c.authRequired = login.Status == "helper" || !c.image.IsDockerOfficial()
		c.setRegistryError("registry")

		return nil, nil
	}
	c.auth = login.Config
	retry, err := c.runStep(commands, step, e21bTimeoutRegistry)
	if err != nil {
		return nil, err
	}
	if retry != nil && retry.Code == 0 {
		payload, _ := e21bReadPayloadLike(retry.Payload, retry.Size)

		return &payload, nil
	}
	if retry != nil && retry.TLS {
		c.setRegistryError("registry_tls")

		return nil, nil
	}
	c.authRequired = true
	c.setRegistryError("registry")

	return nil, nil
}

func (c *e21bCandidateChecker) setRegistryError(value string) {
	if c.runError == nil {
		c.runError = &value
	}
}

func (c *e21bCandidateChecker) failure() e21bCandidateResult {
	status := "failed"
	errorText := c.runError
	if c.authRequired {
		status = "auth_required"
		value := "registry_auth"
		errorText = &value
	} else if errorText == nil {
		value := "registry"
		errorText = &value
	}

	return e21bCandidateResult{Status: status, Error: errorText, Entries: []map[string]any{}}
}

// store writes the result on the current row and recomputes its summary.
func (c *e21bCandidateChecker) store(result e21bCandidateResult, base *e21bCandidateResult) error {
	fresh, err := model.Find[models.ImageScan](c.ctx, c.scan.ID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil
		}

		return fmt.Errorf("reload scan %d: %w", c.scan.ID, err)
	}
	checkedAt := c.deps.now().Format(time.RFC3339)
	candidates := map[string]any{
		"status":         result.Status,
		"checked_at":     checkedAt,
		"error":          result.Error,
		"tags_truncated": result.TagsTruncated,
		"entries":        result.Entries,
	}
	if base != nil {
		candidates["base"] = map[string]any{
			"image":            e21bAnyStringValue(c.scan.BaseImageRef),
			"status":           base.Status,
			"checked_at":       checkedAt,
			"error":            base.Error,
			"tags_truncated":   base.TagsTruncated,
			"attributable":     base.Attributable,
			"attributable_ids": base.AttributableIDs,
			"current_digest":   base.CurrentDigest,
			"entries":          base.Entries,
		}
	}
	encoded := db.NewJSON[any](candidates)
	fresh.Candidates = &encoded
	if err := e21bRefreshSummary(c.ctx, c.deps, &fresh, c.owner); err != nil {
		return err
	}
	if err := model.Save(c.ctx, &fresh); err != nil {
		return fmt.Errorf("save the version check of scan %d: %w", c.scan.ID, err)
	}

	e21bNotifyAfterScan(c.ctx, c.deps, &fresh, nil, true)
	ForgetCandidatesQueued(c.ctx, &fresh)

	return nil
}

func e21bRefreshSummary(ctx context.Context, deps Deps, scan *models.ImageScan, owner ScanOwner) error {
	ignores, err := e21bLoadIgnores(ctx, owner)
	if err != nil {
		return err
	}
	summary := map[string]any{}
	if scan.Summary != nil {
		summary = scan.Summary.V
	}
	var eol *EOL
	if value, ok := summary["eol_distro"].(map[string]any); ok {
		eol = &EOL{Name: e21bAnyString(value["name"]), Version: e21bAnyString(value["version"])}
	}
	truncated, _ := summary["truncated"].(bool)
	scan.Summary = e21bJSONMap(e21bSummaryFor(e21bFindingsFromStored(scan), NewIgnoreMatcher(ignores, deps.now()), eol, truncated))
	if deps.StoreSecurity != nil {
		if err := deps.StoreSecurity(ctx, scan); err != nil {
			deps.logger().Warn("could not store the security status of a scan", "scan", scan.ID, "error", err)
		}
	}

	return nil
}

// Registry helper -----------------------------------------------------------

const e21bReadDockerConfig = `cat "$HOME/.docker/config.json" 2>/dev/null || true`

func e21bRegistryLogin(ctx context.Context, deps Deps, server *models.Server, registry string) (RegistryAuth, error) {
	output, err := deps.remote().Run(ctx, server, []string{e21bReadDockerConfig}, e21bTimeoutDefault)
	if err != nil {
		output = ""
	}

	return e21bSingleRegistryConfig(output, registry), nil
}

func e21bSingleRegistryConfig(config, registry string) RegistryAuth {
	registry = e21bNormalizeRegistry(registry)
	var decoded map[string]any
	if err := json.Unmarshal([]byte(config), &decoded); err != nil || decoded == nil {
		return RegistryAuth{Status: "none"}
	}
	if helpers, ok := decoded["credHelpers"].(map[string]any); ok {
		for key := range helpers {
			if e21bNormalizeRegistry(key) == registry {
				return RegistryAuth{Status: "helper"}
			}
		}
	}
	if store, ok := decoded["credsStore"].(string); ok && store != "" {
		return RegistryAuth{Status: "helper"}
	}
	auths, _ := decoded["auths"].(map[string]any)
	for key, entry := range auths {
		if e21bNormalizeRegistry(key) != registry {
			continue
		}
		auth := e21bBasicAuth(entry)
		if auth == nil {
			continue
		}
		configKey := registry
		if registry == "docker.io" {
			configKey = "https://index.docker.io/v1/"
		}
		payload, err := json.Marshal(map[string]any{"auths": map[string]any{configKey: map[string]any{"auth": *auth}}})
		if err != nil {
			return RegistryAuth{Status: "none"}
		}
		encoded := base64.StdEncoding.EncodeToString(payload)

		return RegistryAuth{Status: "ok", Config: &encoded}
	}

	return RegistryAuth{Status: "none"}
}

func e21bBasicAuth(entry any) *string {
	values, ok := entry.(map[string]any)
	if !ok {
		return nil
	}
	auth, _ := values["auth"].(string)
	if decoded, err := base64.StdEncoding.DecodeString(auth); err == nil && strings.Contains(string(decoded), ":") {
		return &auth
	}
	username, _ := values["username"].(string)
	password, _ := values["password"].(string)
	if username != "" && !strings.Contains(username, ":") && password != "" {
		value := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))

		return &value
	}

	return nil
}

func e21bNormalizeRegistry(key string) string {
	host := strings.ToLower(strings.TrimSpace(key))
	if scheme := strings.Index(host, "://"); scheme >= 0 {
		host = host[scheme+3:]
	}
	if slash := strings.Index(host, "/"); slash >= 0 {
		host = host[:slash]
	}
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com", "docker.io":
		return "docker.io"
	}

	return host
}

// Daily registry scan budget ------------------------------------------------

func e21bDailyScansLeft(ctx context.Context, server *models.Server) (int, error) {
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return DailyCandidateScans, nil
		}

		return 0, fmt.Errorf("load the scan settings of server %d: %w", server.ID, err)
	}
	if settings.ImageCandidateScansDate == nil || *settings.ImageCandidateScansDate != date.Of(time.Now().UTC()) {
		return DailyCandidateScans, nil
	}
	left := DailyCandidateScans - int(settings.ImageCandidateScansToday)
	if left < 0 {
		return 0, nil
	}

	return left, nil
}

func e21bReserveDailyScan(ctx context.Context, server *models.Server) (bool, error) {
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("load the scan settings of server %d: %w", server.ID, err)
	}
	today := date.Of(time.Now().UTC())
	if settings.ImageCandidateScansDate == nil || *settings.ImageCandidateScansDate != today {
		settings.ImageCandidateScansToday = 0
		settings.ImageCandidateScansDate = &today
	}
	if int(settings.ImageCandidateScansToday) >= DailyCandidateScans {
		return false, nil
	}
	settings.ImageCandidateScansToday++
	if err := models.F14Update(ctx, &settings, db.Values{
		"image_candidate_scans_today": settings.ImageCandidateScansToday,
		"image_candidate_scans_date":  settings.ImageCandidateScansDate,
	}); err != nil {
		return false, fmt.Errorf("count a registry scan of server %d: %w", server.ID, err)
	}

	return true, nil
}

func e21bEOLValue(eol *EOL) any {
	if eol == nil {
		return nil
	}

	return map[string]any{"name": eol.Name, "version": eol.Version}
}

func e21bWithTagOrEmpty(ref *ImageRef, tag string) string {
	if ref == nil {
		return tag
	}
	tagged, err := ref.WithTag(tag)
	if err != nil {
		return tag
	}

	return tagged.String()
}
