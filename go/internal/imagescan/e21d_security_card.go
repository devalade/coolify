package imagescan

import (
	"crypto/md5"
	"fmt"
	"sort"
	"strings"
	"time"

	"app/models"
)

// E21dOtherActionsLimit is how many other actions an image row lists.
const E21dOtherActionsLimit = 5

var (
	e21dRowOrder        = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}
	e21dProblemStatuses = map[string]bool{
		"update_now": true, "update_available": true, "no_fix": true, "check_needed": true,
	}
	e21dDatabaseNames = map[string]string{
		"postgresql": "PostgreSQL",
		"redis":      "Redis",
		"mongodb":    "MongoDB",
		"mysql":      "MySQL",
		"mariadb":    "MariaDB",
		"keydb":      "KeyDB",
		"dragonfly":  "Dragonfly",
		"clickhouse": "ClickHouse",
	}
)

// E21dCardScan is one current scan with the owner that owns it.
type E21dCardScan struct {
	Scan  *models.ImageScan
	Owner E21dOwner
}

// E21dDeploymentView is the running deployment a rebuild button needs.
type E21dDeploymentView struct {
	Commit string
}

// E21dCardOptions are the callers' data and permissions for the card.
type E21dCardOptions struct {
	// ImageStatuses are the statuses the caller computed, keyed by scan UUID.
	ImageStatuses map[string]ResourceSecurity
	// RulesFor returns the relevance rules of an owner.
	RulesFor func(E21dOwner) RelevanceRules
	// IsQueued is true while the queued version check of a scan runs.
	IsQueued func(*models.ImageScan) bool
	// CanUpdate and CanDeploy answer the policy questions of the buttons.
	CanUpdate func(E21dOwner) bool
	CanDeploy func(E21dOwner) bool
	// RunningDeployment is the latest finished deployment of an app that is not
	// a preview.
	RunningDeployment func(E21dOwner) *E21dDeploymentView
	// SubResourcesUsing are the service applications and databases that use an
	// image.
	SubResourcesUsing func(E21dOwner, string) []E21dOwner
	// ServerRegistriesURL is the registries page of a server.
	ServerRegistriesURL func(uuid string) *string
	// CanUpdateServer answers whether the user may change a server.
	CanUpdateServer func(uuid string) bool
}

// E21dCard is what the main card of the Security page shows (spec 15.7,
// 15.11).
func E21dCard(resource E21dOwner, security ResourceSecurity, owners []E21dOwner, scans []E21dCardScan, options E21dCardOptions, now time.Time) map[string]any {
	rows := E21dCardImages(resource, security, owners, scans, options, now)
	total := len(rows)
	needsUpdate := 0
	waiting := []map[string]any{}
	for _, row := range rows {
		status, _ := row["status"].(string)
		if status == string(SecurityStatusUpdateNow) || status == string(SecurityStatusUpdateAvailable) {
			needsUpdate++
		}
		if status == string(SecurityStatusCheckNeeded) {
			waiting = append(waiting, row)
		}
	}
	checking := security.Status == SecurityStatusCheckNeeded && len(waiting) > 0
	for _, row := range waiting {
		if value, ok := row["checking"].(bool); !ok || !value {
			checking = false
		}
	}

	var badge any
	if checking {
		badge = E21dCheckingBadge
	} else {
		badge = e21dOptionalString(E21dBadge(security.Status))
	}

	rowValues := make([]any, 0, len(rows))
	for _, row := range rows {
		rowValues = append(rowValues, row)
	}
	var header any
	if total > 1 {
		header = e21dOptionalString(E21dImagesNeedingUpdate(needsUpdate, total))
	}

	return map[string]any{
		"status":    string(security.Status),
		"checking":  checking,
		"badge":     badge,
		"badgeType": e21dBadgeType(security.Status),
		"header":    header,
		"total":     total,
		"single":    total == 1,
		"rows":      rowValues,
	}
}

// E21dCardImages is one row per image the status counts, worst first.
func E21dCardImages(resource E21dOwner, security ResourceSecurity, owners []E21dOwner, scans []E21dCardScan, options E21dCardOptions, now time.Time) []map[string]any {
	rulesFor := options.RulesFor
	if rulesFor == nil {
		rulesFor = func(E21dOwner) RelevanceRules { return RelevanceRules{} }
	}
	isService := resource.IsService()
	statusOwners := owners
	if isService {
		statusOwners = []E21dOwner{}
		for _, owner := range owners {
			if E21dIsScanTarget(owner) {
				statusOwners = append(statusOwners, owner)
			}
		}
	}
	isStatusOwner := func(owner E21dOwner) bool {
		for _, candidate := range statusOwners {
			if candidate.MorphType == owner.MorphType && e21dSameID(candidate.ID, owner.ID) {
				return true
			}
		}

		return false
	}

	digests := map[string]*string{}
	for _, entry := range scans {
		key := entry.Owner.Key()
		if _, ok := digests[key]; ok {
			continue
		}
		digest := entry.Scan.RepoDigest
		if digest == nil || *digest == "" {
			digest = &entry.Scan.ImageID
		}
		digests[key] = E21dShortDigest(digest)
	}

	notChecked := e21dNotChecked(SecurityNotScanned)
	composeServices := E21dComposeServiceNames(resource)

	type cardEntry struct {
		Key      string
		Scan     *models.ImageScan
		Owner    E21dOwner
		Ref      string
		Name     *string
		Security ResourceSecurity
	}
	entries := []cardEntry{}
	for _, entry := range scans {
		if isService && !isStatusOwner(entry.Owner) {
			continue
		}
		var name *string
		if isService {
			if value := entry.Owner.DisplayName(); value != "" {
				name = &value
			}
		} else if service, ok := composeServices[E21dImageName(entry.Scan.ImageRef)]; ok {
			name = &service
		}
		imageSecurity, ok := options.ImageStatuses[entry.Scan.UUID]
		if !ok {
			imageSecurity = E21dSecurityStatusForScan(entry.Scan, entry.Owner, rulesFor(entry.Owner), now)
		}
		entries = append(entries, cardEntry{
			Key:      "scan-" + entry.Scan.UUID,
			Scan:     entry.Scan,
			Owner:    entry.Owner,
			Ref:      entry.Scan.ImageRef,
			Name:     name,
			Security: imageSecurity,
		})
	}
	if isService {
		for _, owner := range statusOwners {
			matched := false
			for _, entry := range scans {
				if entry.Owner.MorphType == owner.MorphType && e21dSameID(entry.Owner.ID, owner.ID) {
					matched = true

					break
				}
			}
			if matched {
				continue
			}
			var name *string
			if value := owner.DisplayName(); value != "" {
				name = &value
			}
			entries = append(entries, cardEntry{
				Key:      "owner-" + owner.UUID,
				Owner:    owner,
				Ref:      E21dConfiguredImage(owner),
				Name:     name,
				Security: notChecked,
			})
		}
	}

	currentScans := make([]*models.ImageScan, 0, len(scans))
	for _, entry := range scans {
		currentScans = append(currentScans, entry.Scan)
	}
	for _, image := range E21dUncheckedComposeRefs(resource, currentScans, nil) {
		identity := image.Ref
		if image.Name != nil {
			identity = *image.Name
		}
		entries = append(entries, cardEntry{
			Key:      "compose-" + e21dMD5(identity),
			Owner:    resource,
			Ref:      image.Ref,
			Name:     image.Name,
			Security: notChecked,
		})
	}

	rank := map[string]int{}
	for index, status := range e21dRowOrder {
		rank[status] = index
	}
	sort.SliceStable(entries, func(left, right int) bool {
		a, b := entries[left], entries[right]
		if rank[string(a.Security.Status)] != rank[string(b.Security.Status)] {
			return rank[string(a.Security.Status)] < rank[string(b.Security.Status)]
		}
		aName, bName := "", ""
		if a.Name != nil {
			aName = strings.ToLower(*a.Name)
		}
		if b.Name != nil {
			bName = strings.ToLower(*b.Name)
		}
		if aName != bName {
			return aName < bName
		}

		return a.Ref < b.Ref
	})

	merged := []SecurityAction{}
	for _, action := range security.Actions {
		if len(action.Parts) > 0 {
			merged = append(merged, action)
		}
	}
	mergedStats := map[string]E21dStats{}
	for index, action := range security.Actions {
		if len(action.Parts) > 0 {
			if index < len(security.Facts.ActionStats) {
				mergedStats[E21dCardKey(action)] = security.Facts.ActionStats[index]
			}
		}
	}

	groupFirst := map[string]string{}
	single := len(entries) == 1
	noun := "this database"
	if resource.IsApplication() {
		noun = "this app"
	} else if resource.IsService() {
		noun = "this service"
	}
	composeOverrides := map[string]E21dComposeOverride{}
	if resource.IsCompose() {
		composeOverrides = resource.ComposeOverrides
	}
	opened := false
	rows := []map[string]any{}
	for _, entry := range entries {
		imageSecurity := entry.Security
		scan := entry.Scan
		owner := entry.Owner
		status := imageSecurity.Status
		ref := entry.Ref
		name := entry.Name
		showsActions := status == SecurityStatusUpdateNow || status == SecurityStatusUpdateAvailable

		actions := []map[string]any{}
		if showsActions {
			for index, action := range imageSecurity.Actions {
				var stats E21dStats
				if index < len(imageSecurity.Facts.ActionStats) {
					stats = imageSecurity.Facts.ActionStats[index]
				}
				actions = append(actions, e21dCardAction(resource, action, stats, owners, options, digests))
			}
		}

		primaryAction := (*SecurityAction)(nil)
		if showsActions {
			primaryAction = imageSecurity.Primary()
		}
		var primary any
		if len(actions) > 0 {
			primary = actions[0]
		}
		var mergedWith any
		var group *SecurityAction
		if primaryAction != nil {
			group = e21dMergedGroup(merged, *primaryAction, owner)
		}
		if group != nil {
			groupKey := E21dCardKey(*group)
			if first, ok := groupFirst[groupKey]; ok {
				mergedWith = first
				primary = nil
			} else {
				groupFirst[groupKey] = ref
				if name != nil {
					groupFirst[groupKey] = *name
				}
				stats := mergedStats[groupKey]
				primary = e21dCardAction(resource, *group, stats, owners, options, digests)
			}
		}

		open := single || (!opened && e21dProblemStatuses[string(status)])
		opened = opened || open
		others := []map[string]any{}
		if len(actions) > 1 {
			others = actions[1:]
		}
		checking := status == SecurityStatusCheckNeeded && scan != nil && imageSecurity.CheckReason != nil &&
			*imageSecurity.CheckReason == SecurityReasonVersionsUnchecked &&
			options.IsQueued != nil && options.IsQueued(scan)

		var badge any
		if checking {
			badge = E21dCheckingBadge
		} else {
			badge = e21dOptionalString(E21dBadge(status))
		}

		sentence := ""
		if checking {
			sentence = E21dVersionCheckRunning(ref, scan, owner)
		} else {
			sentence = E21dImageSentence(imageSecurity, ref, scan, owner, now)
		}
		why := []any{}
		switch status {
		case SecurityStatusUpdateNow, SecurityStatusUpdateAvailable, SecurityStatusNoFix:
			for _, entry := range imageSecurity.Why {
				why = append(why, E21dWhyRow(entry))
			}
		}
		var provenance any
		if scan != nil {
			switch status {
			case SecurityStatusUpdateNow, SecurityStatusUpdateAvailable, SecurityStatusNoFix:
				provenance = e21dOptionalString(E21dProvenance(scan, primaryAction, imageSecurity, e21dProvenanceCounts(scan, primaryAction), now))
			}
		}
		versionNotes := []any{}
		if scan != nil {
			for _, note := range E21dVersionCheckNotes([]*models.ImageScan{scan}, options) {
				versionNotes = append(versionNotes, note)
			}
		}
		lines := []any{}
		for _, line := range E21dLines(imageSecurity) {
			lines = append(lines, line)
		}
		for _, line := range e21dEOLLine(imageSecurity) {
			lines = append(lines, line)
		}
		var filter any
		if !single {
			filter = ref
		}
		var override any
		if name != nil {
			if value, ok := composeOverrides[*name]; ok {
				override = map[string]any{"service": *name, "from": value.From, "to": value.To}
			}
		}
		whyMore := 0
		if showsActions && imageSecurity.MoreFixed > 0 {
			whyMore = imageSecurity.MoreFixed
		}
		otherRows := []any{}
		for index := 0; index < len(others) && index < E21dOtherActionsLimit; index++ {
			otherRows = append(otherRows, others[index])
		}
		moreActions := len(others) - len(otherRows)
		if moreActions < 0 {
			moreActions = 0
		}
		var nameValue any
		if name != nil {
			nameValue = *name
		}

		rows = append(rows, map[string]any{
			"key":          entry.Key,
			"name":         nameValue,
			"ref":          ref,
			"status":       string(status),
			"checking":     checking,
			"badge":        badge,
			"badgeType":    e21dBadgeType(status),
			"open":         open,
			"sentence":     sentence,
			"attackNote":   e21dOptionalString(E21dAttackNote(imageSecurity)),
			"advice":       e21dOptionalString(E21dNoFixAdvice(imageSecurity, noun)),
			"lines":        lines,
			"primary":      primary,
			"mergedWith":   mergedWith,
			"why":          why,
			"whyMore":      whyMore,
			"provenance":   provenance,
			"others":       otherRows,
			"moreActions":  moreActions,
			"versionNotes": versionNotes,
			"filter":       filter,
			"override":     override,
		})
	}

	return rows
}

func e21dBadgeType(status SecurityStatusType) string {
	switch status {
	case SecurityStatusUpdateNow:
		return "error"
	case SecurityStatusUpdateAvailable:
		return "warning"
	default:
		return "neutral"
	}
}

// E21dCvssSeverity is the severity of a CVSS base score.
func E21dCvssSeverity(score float64) string {
	switch {
	case score >= 9.0:
		return "critical"
	case score >= 7.0:
		return "high"
	case score >= 4.0:
		return "medium"
	case score > 0.0:
		return "low"
	default:
		return "unknown"
	}
}

// E21dWhyRow is a why row of an image row.
func E21dWhyRow(why SecurityWhy) map[string]any {
	severity := strings.ToLower(why.Severity)
	var cvss *string
	if why.Score != nil {
		value := fmt.Sprintf("%.1f", *why.Score)
		cvss = &value
	}
	matches := cvss != nil && E21dCvssSeverity(*why.Score) == severity
	score := "No score"
	if why.Score != nil {
		label := severity
		if label == "" {
			label = "unknown"
		}
		score = fmt.Sprintf("%.1f", *why.Score) + " " + strings.ToUpper(label[:1]) + label[1:]
	}
	var cvssValue any
	if matches {
		cvssValue = *cvss
	}
	var cvssNote any
	if cvss != nil {
		cvssNote = "CVSS " + *cvss
	}
	var signal any
	switch {
	case why.Signal != nil && *why.Signal == Exploited:
		signal = "Used by attackers"
	case why.Signal != nil && *why.Signal == Likely:
		signal = "Likely to be exploited"
	}

	return map[string]any{
		"title":      TidyTitle(why.Title),
		"display_id": why.DisplayID,
		"link":       e21dOptionalString(why.Link),
		"score":      score,
		"cvss":       cvssValue,
		"cvssNote":   cvssNote,
		"severity":   severity,
		"signal":     signal,
		"exploited":  why.Signal != nil && *why.Signal == Exploited,
		"package":    why.Package,
		"version":    why.Version,
	}
}

func e21dMergedGroup(merged []SecurityAction, action SecurityAction, owner E21dOwner) *SecurityAction {
	if action.Type != SecurityActionUpdateImage {
		return nil
	}
	for index := range merged {
		for _, part := range merged[index].Parts {
			if part.OwnerType == owner.MorphType && e21dSameID(part.OwnerID, owner.ID) && e21dStr(part.Ref) == e21dStr(action.Ref) {
				return &merged[index]
			}
		}
	}

	return nil
}

func e21dProvenanceCounts(scan *models.ImageScan, action *SecurityAction) map[string]any {
	if action == nil || (action.Type != SecurityActionUpgradePackage && action.Type != SecurityActionUpgradeInDockerfile) {
		return map[string]any{}
	}

	ids := map[string]bool{}
	for _, id := range action.FixedIDs {
		ids[strings.ToLower(id)] = true
	}
	var fixedIn *string
	for _, finding := range E21dFindings(scan) {
		if finding.Package != e21dStr(action.Target) || !ids[strings.ToLower(finding.ID)] || finding.FixedIn == nil || *finding.FixedIn == "" {
			continue
		}
		if fixedIn == nil || e21dVersionCompare(strings.TrimLeft(*finding.FixedIn, "vV"), strings.TrimLeft(*fixedIn, "vV")) > 0 {
			value := *finding.FixedIn
			fixedIn = &value
		}
	}

	return map[string]any{"fixed_in": e21dOptionalString(fixedIn)}
}

// E21dVersionCheckNotes are lines for version and base checks that only the
// user can unblock.
func E21dVersionCheckNotes(scans []*models.ImageScan, options E21dCardOptions) []map[string]any {
	notes := []map[string]any{}
	seen := map[string]bool{}
	for _, scan := range scans {
		type check struct {
			IsBase  bool
			Status  *string
			Message *string
		}
		checks := []check{{IsBase: false, Status: scan.CandidateStatus(), Message: e21dOptionalStringField(e21dCandidateMap(scan), "error")}}
		base := e21dDataMap(e21dCandidatesValue(scan), "base")
		if scan.BaseImageRef != nil && *scan.BaseImageRef != "" && base != nil && e21dString(base, "image") == *scan.BaseImageRef {
			checks = append(checks, check{IsBase: true, Status: e21dOptionalStringField(base, "status"), Message: e21dOptionalStringField(base, "error")})
		}

		for _, entry := range checks {
			if !E21dIsBlockedCheck(entry.Status, entry.Message) {
				continue
			}
			text := E21dRefreshCandidatesMessage(scan, entry.IsBase)
			if text == nil || seen[*text] {
				continue
			}
			seen[*text] = true
			var link any
			if entry.Status != nil && *entry.Status == "auth_required" && scan.Server != nil && options.CanUpdateServer != nil &&
				options.CanUpdateServer(scan.Server.UUID) && options.ServerRegistriesURL != nil {
				link = e21dOptionalString(options.ServerRegistriesURL(scan.Server.UUID))
			}
			notes = append(notes, map[string]any{"text": *text, "link": link})
		}
	}

	return notes
}

// E21dRefreshCandidatesMessage is what a version or base check could not finish.
func E21dRefreshCandidatesMessage(scan *models.ImageScan, base bool) *string {
	var result any
	if base {
		result = e21dDataGet(e21dCandidatesValue(scan), "base")
	} else {
		result = e21dCandidatesValue(scan)
	}
	status := ""
	if values, ok := result.(map[string]any); ok {
		status = e21dString(values, "status")
	}
	source := scan.ImageRef
	if base && scan.BaseImageRef != nil {
		source = *scan.BaseImageRef
	}
	image, err := ParseImageRef(source)
	if err != nil {
		return nil
	}
	name := image.QualifiedName()
	server := "the server"
	if scan.Server != nil && scan.Server.Name != "" {
		server = scan.Server.Name
	}

	var value string
	switch status {
	case "no_better":
		value = "No newer version of " + name + " is better yet. Coolify checks again every day."
	case "cannot_compare":
		value = "Coolify cannot compare versions of this image. Check the image page for a newer version."
	case "auth_required":
		value = "Cannot read the tags of " + name + ". Log in to " + image.Registry + " on " + server + "."
	case "failed":
		message := ""
		if values, ok := result.(map[string]any); ok {
			message = e21dString(values, "error")
		}
		switch message {
		case "daily_limit":
			value = "Daily limit of version checks reached on " + server + ". Coolify checks again tomorrow."
		case "registry_tls":
			value = "Untrusted certificate on " + image.Registry + ". Install its CA on " + server + "."
		default:
			value = "Coolify could not check for newer versions of " + name + ". It tries again tomorrow."
		}
	default:
		return nil
	}

	return &value
}

// E21dCardAction is one action of an image row.
func e21dCardAction(resource E21dOwner, action SecurityAction, stats E21dStats, owners []E21dOwner, options E21dCardOptions, digests map[string]*string) map[string]any {
	var button any
	if action.Button && e21dAnyString(resource.ID) != "0" {
		button = e21dCardButton(resource, action, stats, owners, options, digests)
	}

	return map[string]any{
		"key":      E21dCardKey(action),
		"type":     string(action.Type),
		"sentence": action.Sentence,
		"copy":     e21dOptionalString(action.Copy),
		"button":   button,
	}
}

func e21dCardButton(resource E21dOwner, action SecurityAction, stats E21dStats, owners []E21dOwner, options E21dCardOptions, digests map[string]*string) map[string]any {
	switch action.Type {
	case SecurityActionRebuild:
		if !resource.IsApplication() || options.CanDeploy == nil || !options.CanDeploy(resource) {
			return nil
		}
		deployment := (*E21dDeploymentView)(nil)
		if options.RunningDeployment != nil {
			deployment = options.RunningDeployment(resource)
		}
		if deployment == nil || !E21dKnowsRunningCommit(resource, deployment.Commit) {
			return nil
		}
		commit := E21dShortCommit(deployment.Commit)

		return map[string]any{
			"label":   "Rebuild",
			"title":   "Rebuild without cache?",
			"submit":  "rebuild",
			"actions": []any{"Rebuild commit " + commit + " without cache.", "Redeploy the app."},
			"warning": "Coolify rebuilds commit " + commit + " without cache and redeploys it.",
		}
	case SecurityActionUpdateImage, SecurityActionPullLatest:
		if options.CanUpdate == nil || !options.CanUpdate(resource) {
			return nil
		}
	default:
		return nil
	}

	if len(action.Parts) > 0 {
		return e21dMergedButton(resource, action, owners, options, digests)
	}
	image := e21dStr(action.Image)
	ref := e21dStr(action.Ref)
	if image == "" || ref == "" {
		return nil
	}
	var owner E21dOwner
	if resource.IsService() {
		found := false
		for _, candidate := range owners {
			ownerType := ""
			if stats.OwnerType != nil {
				ownerType = *stats.OwnerType
			}
			if candidate.MorphType == ownerType && e21dSameID(candidate.ID, stats.OwnerID) {
				owner = candidate
				found = true

				break
			}
		}
		if !found {
			return nil
		}
	} else {
		owner = resource
	}
	ownerUUID := ""
	if resource.IsService() {
		ownerUUID = owner.UUID
	}
	submit := "updateImage(" + e21dQuote(ref) + ", " + e21dQuote(ownerUUID) + ")"
	restart := e21dRestartLine(resource, owners)

	if action.Type == SecurityActionPullLatest {
		return map[string]any{
			"label":  "Pull latest and restart",
			"title":  "Pull the newest build of " + image + "?",
			"submit": submit,
			"actions": []any{
				"Pull the build of " + image + " that Coolify scanned.",
				restart,
			},
			"warning": "Coolify pulls exactly the build that it scanned, not a build pushed after the check. The settings keep " + image + ", so later restarts pull its newest build as usual.",
		}
	}

	tag := e21dStr(action.Target)
	changes := []any{}
	if resource.IsService() {
		if options.SubResourcesUsing != nil {
			for _, sub := range options.SubResourcesUsing(resource, image) {
				changes = append(changes, sub.DisplayName()+": "+e21dChange(image, digests[sub.Key()], ref))
			}
		}
	} else {
		changes = append(changes, e21dChange(image, digests[resource.Key()], ref))
	}

	return map[string]any{
		"label":   "Update to " + tag,
		"title":   "Update to " + tag + "?",
		"submit":  submit,
		"actions": append(changes, restart),
		"warning": e21dUpdateWarning(resource, image, ref),
	}
}

func e21dMergedButton(resource E21dOwner, action SecurityAction, owners []E21dOwner, options E21dCardOptions, digests map[string]*string) map[string]any {
	if !resource.IsService() {
		return nil
	}
	changes := map[string]string{}
	order := []string{}
	for _, part := range action.Parts {
		image := e21dStr(part.Image)
		ref := e21dStr(part.Ref)
		if image == "" || ref == "" {
			return nil
		}
		if options.SubResourcesUsing == nil {
			return nil
		}
		for _, sub := range options.SubResourcesUsing(resource, image) {
			key := sub.Key()
			if _, ok := changes[key]; !ok {
				order = append(order, key)
			}
			changes[key] = sub.DisplayName() + ": " + e21dChange(image, digests[key], ref)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	actions := []any{}
	for _, key := range order {
		actions = append(actions, changes[key])
	}
	tag := e21dStr(action.Target)

	return map[string]any{
		"label":   "Update to " + tag,
		"title":   "Update to " + tag + "?",
		"submit":  "updateImages(" + e21dQuote(E21dCardKey(action)) + ")",
		"actions": append(actions, e21dRestartLine(resource, owners)),
		"warning": e21dUpdateWarning(resource, "", ""),
	}
}

func e21dUpdateWarning(resource E21dOwner, image, ref string) string {
	switch {
	case resource.IsService():
		return "One-click services pin versions that work together. Check the service template before you update."
	case resource.IsCompose():
		return "Coolify redeploys the app with the new image. Your compose file in Git does not change: Coolify keeps using the new image until the file names another one."
	case resource.IsApplication():
		return "Coolify redeploys the app with the new image."
	}

	fromTag := e21dTagOf(image)
	toTag := e21dTagOf(ref)
	name, ok := e21dDatabaseNames[resource.DatabaseType]
	if ok && fromTag != nil && toTag != nil {
		fromMajor := e21dTagMajor(*fromTag)
		toMajor := e21dTagMajor(*toTag)
		if fromMajor != nil && toMajor != nil && *fromMajor == *toMajor {
			return E21dDatabaseUpdateConfirmation(name, *fromTag, *toTag)
		}
	}

	return "Check the release notes. Some updates need a data migration."
}

func e21dRestartLine(resource E21dOwner, owners []E21dOwner) string {
	if resource.IsService() {
		names := []string{}
		for _, owner := range owners {
			if name := owner.DisplayName(); name != "" {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return "Pull the images and restart the service."
		}

		return "Pull the images and restart the service: " + strings.Join(names, ", ") + "."
	}
	if resource.IsApplication() {
		return "Redeploy the app."
	}

	return "Restart the database."
}

func e21dChange(image string, digest *string, ref string) string {
	text := strings.TrimSpace(image + " " + e21dStr(digest))

	return text + " → " + ref
}

// e21dEOLLine is the end-of-life OS line, when the sentence does not say it.
func e21dEOLLine(security ResourceSecurity) []string {
	if security.EOL == nil || security.EOL.Name == "" {
		return []string{}
	}
	said := (security.Status == SecurityStatusUpdateNow || security.Status == SecurityStatusUpdateAvailable) &&
		len(security.Facts.ActionStats) > 0 && security.Facts.ActionStats[0].EOL > 0
	if said {
		return []string{}
	}
	name := strings.ToUpper(security.EOL.Name[:1]) + security.EOL.Name[1:]

	return []string{strings.TrimSpace(name+" "+security.EOL.Version) + " no longer gets security fixes."}
}

// E21dKnowsRunningCommit is true for a rebuilt app whose commit Coolify knows.
func E21dKnowsRunningCommit(resource E21dOwner, commit string) bool {
	if !e21dGitBased(resource) {
		return true
	}
	trimmed := strings.TrimSpace(commit)

	return trimmed != "" && strings.ToUpper(trimmed) != "HEAD"
}

func e21dGitBased(resource E21dOwner) bool {
	if resource.Dockerfile != nil && strings.TrimSpace(*resource.Dockerfile) != "" {
		return false
	}

	return resource.BuildPack != "dockerimage"
}

// E21dShortCommit is the first 7 characters of a commit, or HEAD.
func E21dShortCommit(commit string) string {
	trimmed := strings.TrimSpace(commit)
	if trimmed == "" {
		return "HEAD"
	}
	if len(trimmed) > 7 {
		trimmed = trimmed[:7]
	}

	return trimmed
}

// E21dGateActionStored is the action a blocked deploy stored, if any.
func E21dGateActionStored(deployment *models.ApplicationDeploymentQueue) map[string]any {
	if deployment == nil || deployment.ScanGateResult == nil {
		return nil
	}
	stored, ok := deployment.ScanGateResult.V["action"].(map[string]any)
	if !ok {
		return nil
	}
	sentence := e21dString(stored, "sentence")
	if sentence == "" {
		return nil
	}

	return map[string]any{"sentence": sentence, "button": e21Bool(stored["button"])}
}

// E21dBlockedImageAction is the primary action of a blocked image, with its
// rank, for the deploy gate popover.
func E21dBlockedImageAction(scan *models.ImageScan, owner E21dOwner, now time.Time) (map[string]any, []int) {
	security := E21dSecurityStatusForScan(scan, owner, RelevanceRules{}, now)
	primary := security.Primary()
	if primary == nil {
		return nil, nil
	}
	var stats E21dStats
	if len(security.Facts.ActionStats) > 0 {
		stats = security.Facts.ActionStats[0]
	}
	summary := map[string]any{"sentence": primary.Sentence, "button": primary.Button}

	return summary, []int{stats.Signal, stats.Critical + stats.High, stats.Medium}
}

func e21dQuote(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "'", "\\'")

	return "'" + replacer.Replace(value) + "'"
}

// e21dMD5 is a stable short identity for a Compose row key.
func e21dMD5(value string) string {
	return fmt.Sprintf("%x", md5.Sum([]byte(value)))
}
