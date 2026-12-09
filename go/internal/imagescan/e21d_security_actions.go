package imagescan

import (
	"strconv"
	"strings"

	"app/models"
)

// E21dBuilderText is what a no_fix status of a builder image says.
const E21dBuilderText = "A fix exists, but it reaches this app only with a builder update in a Coolify release. To choose the base image yourself, use the Dockerfile build pack."

// E21dCoolifyText is the sentence of an action on a Coolify resource.
const E21dCoolifyText = "Update Coolify to get a newer version."

const e21dNoComposeService = "No service of the compose file runs this image in a way Coolify can change. Change the version in the compose file."

var (
	e21dOSPackageTypes       = map[string]bool{"apk": true, "deb": true, "rpm": true}
	e21dLanguagePackageTypes = map[string]bool{
		"npm": true, "python": true, "go-module": true, "java-archive": true,
		"gem": true, "php-composer": true, "rust-crate": true, "dotnet": true,
	}
	e21dButtonTypes = map[SecurityActionType]bool{
		SecurityActionUpdateImage: true,
		SecurityActionPullLatest:  true,
		SecurityActionRebuild:     true,
	}
)

// E21dActionsResult is the actions of a scan, keyed by finding ID, and the
// action that moves the image off an end-of-life OS.
type E21dActionsResult struct {
	Actions   []SecurityAction
	ByFinding map[string]int
	EOL       *int
}

// E21dActionsForScan maps each relevant finding of a scanned image to the one
// action that fixes it, or to none (spec 15.5).
func E21dActionsForScan(scan *models.ImageScan, owner E21dOwner, rules RelevanceRules) E21dActionsResult {
	result := E21dActionsResult{Actions: []SecurityAction{}, ByFinding: map[string]int{}}
	if scan == nil {
		return result
	}

	kind := E21dImageKind(scan, owner)
	var line, sameTag map[string]any
	if kind == "third_party" || kind == "docker_image" {
		line, sameTag = e21dImageCandidates(scan)
	}
	var base *e21dBaseCandidate
	if kind == "dockerfile" {
		base = e21dBetterBase(scan)
	}
	var fromBase map[string]bool
	originKnown := true
	if kind == "dockerfile" {
		fromBase = e21dBaseIDs(scan)
		originKnown = fromBase != nil
	}
	if fromBase == nil {
		fromBase = map[string]bool{}
	}
	lineFixed := e21dIDSet(e21dAnyList(line["fixed_ids"]))
	sameTagFixed := e21dIDSet(e21dAnyList(sameTag["fixed_ids"]))
	var baseFixed map[string]bool
	if base != nil {
		baseFixed = e21dIDSet(e21dAnyList(base.Entry["fixed_ids"]))
	}
	var beforeRebuild map[string]bool
	beforeLoaded := false

	plans := []string{}
	planByKey := map[string]*e21dPlan{}
	byFindingKey := map[string]string{}

	for _, finding := range E21dFindings(scan) {
		if !IsRelevant(finding, rules) {
			continue
		}

		ids := e21dFindingIDs(finding)
		packageType := strings.ToLower(finding.Type)
		hasFix := finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != ""
		isOS := e21dOSPackageTypes[packageType]
		isFromBase := e21dHits(ids, fromBase)
		isPackageFix := hasFix && originKnown && !isFromBase && e21dLanguagePackageTypes[packageType]

		var actionType *SecurityActionType
		switch {
		case e21dHits(ids, lineFixed):
			actionType = e21dActionTypePointer(SecurityActionUpdateImage)
		case e21dHits(ids, sameTagFixed):
			actionType = e21dActionTypePointer(SecurityActionPullLatest)
		case isFromBase && e21dHits(ids, baseFixed):
			actionType = e21dActionTypePointer(SecurityActionChangeBase)
		case kind == "dockerfile" && isOS && hasFix && originKnown && !isFromBase:
			if !beforeLoaded {
				beforeRebuild = owner.ForcedRebuildSurvivedIDs
				if beforeRebuild == nil {
					beforeRebuild = map[string]bool{}
				}
				beforeLoaded = true
			}
			if e21dHits(ids, beforeRebuild) {
				actionType = e21dActionTypePointer(SecurityActionUpgradeInDockerfile)
			} else {
				actionType = e21dActionTypePointer(SecurityActionRebuild)
			}
		case kind != "third_party" && isPackageFix:
			actionType = e21dActionTypePointer(SecurityActionUpgradePackage)
		case kind == "docker_image" && isOS && hasFix:
			actionType = e21dActionTypePointer(SecurityActionRebuildInCI)
		}
		if actionType == nil {
			continue
		}

		perPackage := *actionType == SecurityActionUpgradePackage || *actionType == SecurityActionUpgradeInDockerfile
		key := string(*actionType)
		if perPackage {
			key += ":" + packageType + "|" + finding.Package
		}
		entry, ok := planByKey[key]
		if !ok {
			entry = &e21dPlan{Type: *actionType}
			planByKey[key] = entry
			plans = append(plans, key)
		}
		entry.IDs = appendUniqueString(entry.IDs, finding.ID)
		if perPackage {
			fixedIn := e21dHigher(e21dCopy(entry.FixedIn), e21dStr(finding.FixedIn))
			entry.FixedIn = &fixedIn
			entry.Package = e21dCopy(e21dStringPointer(finding.Package))
			entry.Versions = append(entry.Versions, finding.Version)
		}
		if _, seen := byFindingKey[finding.ID]; !seen {
			byFindingKey[finding.ID] = key
		}
	}

	var eolKey *string
	if _, ok := e21dDataGet(e21dSummaryValue(scan), "eol_distro").(map[string]any); ok {
		var eolType *SecurityActionType
		switch {
		case line != nil && e21dEmptyEOL(line["eol"]):
			eolType = e21dActionTypePointer(SecurityActionUpdateImage)
		case sameTag != nil && e21dEmptyEOL(sameTag["eol"]):
			eolType = e21dActionTypePointer(SecurityActionPullLatest)
		case base != nil && e21dEmptyEOL(base.Entry["eol"]):
			eolType = e21dActionTypePointer(SecurityActionChangeBase)
		}
		if eolType != nil {
			key := string(*eolType)
			eolKey = &key
			if _, ok := planByKey[key]; !ok {
				planByKey[key] = &e21dPlan{Type: *eolType}
				plans = append(plans, key)
			}
		}
	}

	sortPlans(plans, planByKey)

	context := e21dActionContext{
		Image:         e21dOptionalBlank(e21dStringPointer(scan.ImageRef)),
		Coolify:       owner.IsCoolifyResource(),
		Compose:       owner.IsCompose(),
		Buttons:       !owner.IsCoolifyResource() && !e21dServerTransferredAway(scan.Server),
		SwitchBlocked: false,
		Line:          line,
		SameTag:       sameTag,
		Base:          base,
	}
	if line != nil || sameTag != nil {
		context.SwitchBlocked = e21dBlockedReason(scan, owner) != nil
	}

	keyIndex := map[string]int{}
	result.Actions = []SecurityAction{}
	for _, key := range plans {
		keyIndex[key] = len(result.Actions)
		result.Actions = append(result.Actions, e21dAction(*planByKey[key], context))
	}
	for findingID, key := range byFindingKey {
		if index, ok := keyIndex[key]; ok {
			result.ByFinding[findingID] = index
		}
	}
	if eolKey != nil {
		if index, ok := keyIndex[*eolKey]; ok {
			indexCopy := index
			result.EOL = &indexCopy
		}
	}

	return result
}

func e21dActionTypePointer(value SecurityActionType) *SecurityActionType {
	return &value
}

func e21dEmptyEOL(value any) bool {
	return e21dBlank(value)
}

func e21dAnyList(value any) []any {
	return e21dSlice(value)
}

type e21dPlan struct {
	Type     SecurityActionType
	IDs      []string
	Package  *string
	FixedIn  *string
	Versions []string
}

func sortPlans(keys []string, plans map[string]*e21dPlan) {
	for left := 0; left < len(keys); left++ {
		for right := left + 1; right < len(keys); right++ {
			if e21dActionRank(plans[keys[right]].Type) < e21dActionRank(plans[keys[left]].Type) {
				keys[left], keys[right] = keys[right], keys[left]
			}
		}
	}
}

func appendUniqueString(values []string, value string) []string {
	if value == "" || containsString(values, value) {
		return values
	}

	return append(values, value)
}

type e21dActionContext struct {
	Image         *string
	Coolify       bool
	Compose       bool
	Buttons       bool
	SwitchBlocked bool
	Line          map[string]any
	SameTag       map[string]any
	Base          *e21dBaseCandidate
}

func e21dAction(plan e21dPlan, context e21dActionContext) SecurityAction {
	actionType := plan.Type
	pkg := e21dStr(plan.Package)
	fixedIn := e21dStr(plan.FixedIn)
	var candidate map[string]any
	switch actionType {
	case SecurityActionUpdateImage:
		candidate = context.Line
	case SecurityActionPullLatest:
		candidate = context.SameTag
	}
	var ref *string
	if candidate != nil {
		ref = candidateRef(candidate)
	}
	var tag *string
	if ref != nil {
		if parsed, err := ParseImageRef(*ref); err == nil {
			tag = parsed.Tag
		}
	}
	var newBase *string
	if actionType == SecurityActionChangeBase && context.Base != nil {
		newBase = e21dStringPointer(context.Base.To)
	}
	image := context.Image
	displayImage := e21dStr(ref)
	if displayImage == "" {
		displayImage = e21dStr(image)
	}
	if displayImage == "" {
		displayImage = "this image"
	}

	var sentence string
	switch actionType {
	case SecurityActionUpdateImage:
		switch {
		case context.Coolify:
			sentence = E21dCoolifyText
		case context.Compose && context.SwitchBlocked:
			sentence = "Change the version to " + e21dStr(tag) + " in the compose file of this app, then redeploy."
		default:
			sentence = "Update to " + e21dStr(tag) + "."
		}
	case SecurityActionPullLatest:
		switch {
		case context.Coolify:
			sentence = E21dCoolifyText
		case context.Compose && context.SwitchBlocked:
			sentence = "A newer build of this image fixes it. Redeploy this app to pull it."
		case context.Compose:
			sentence = "Pull the newer build of " + displayImage + " and redeploy."
		default:
			sentence = "Pull the newer build of " + displayImage + " and restart."
		}
	case SecurityActionChangeBase:
		sentence = "Change the base image to " + e21dStr(newBase) + " in your Dockerfile, then redeploy."
	case SecurityActionRebuild:
		sentence = "Rebuild without cache to get the fixed system packages."
	case SecurityActionUpgradeInDockerfile:
		sentence = "Upgrade " + pkg + " to " + fixedIn + " or later in your Dockerfile."
	case SecurityActionUpgradePackage:
		sentence = "Upgrade " + pkg + " to " + fixedIn + " or later, then redeploy."
		if e21dChangesMajor(plan.Versions, fixedIn) {
			sentence += " This is a major version change. Check for breaking changes."
		}
	case SecurityActionRebuildInCI:
		sentence = "Rebuild the image in your CI, then redeploy."
	}

	var target, copyText *string
	switch actionType {
	case SecurityActionUpdateImage, SecurityActionPullLatest:
		target = tag
	case SecurityActionChangeBase:
		target = newBase
	case SecurityActionUpgradePackage, SecurityActionUpgradeInDockerfile:
		target = e21dCopy(plan.Package)
	}
	switch actionType {
	case SecurityActionChangeBase:
		value := "FROM " + e21dStr(newBase)
		copyText = &value
	case SecurityActionUpgradePackage:
		value := pkg + " " + fixedIn
		copyText = &value
	}

	return SecurityAction{
		Type:     actionType,
		Sentence: sentence,
		Target:   target,
		Copy:     copyText,
		FixedIDs: plan.IDs,
		Button: e21dButtonTypes[actionType] && context.Buttons &&
			(actionType == SecurityActionRebuild || !context.SwitchBlocked),
		Image: image,
		Ref:   ref,
	}
}

func candidateRef(candidate map[string]any) *string {
	ref, ok := candidate["ref"].(string)
	if !ok {
		return nil
	}

	return &ref
}

// E21dImageKind is third_party (Coolify pulls it), docker_image (a Docker
// image app the team builds), dockerfile, compose, or builder (Nixpacks,
// Railpack, static).
func E21dImageKind(scan *models.ImageScan, owner E21dOwner) string {
	if scan == nil || !scan.BuildsImage || !owner.IsApplication() {
		return "third_party"
	}

	switch owner.BuildPack {
	case "dockerimage":
		return "docker_image"
	case "dockerfile":
		return "dockerfile"
	case "dockercompose":
		return "compose"
	default:
		return "builder"
	}
}

func e21dImageCandidates(scan *models.ImageScan) (map[string]any, map[string]any) {
	var line, sameTag map[string]any
	for _, entry := range scan.UpdateCandidates() {
		kind, _ := entry["kind"].(string)
		switch kind {
		case "line":
			if line == nil {
				line = entry
			}
		case "same_tag":
			if sameTag == nil {
				sameTag = entry
			}
		}
	}

	return line, sameTag
}

// e21dBaseCandidate is the better base image of a Dockerfile build.
type e21dBaseCandidate struct {
	From  string
	To    string
	Entry map[string]any
}

func e21dBetterBase(scan *models.ImageScan) *e21dBaseCandidate {
	from := ""
	if scan.BaseImageRef != nil {
		from = *scan.BaseImageRef
	}
	base := e21dDataMap(e21dCandidatesValue(scan), "base")
	if from == "" || base == nil || e21dString(base, "status") != "ok" || e21dString(base, "image") != from {
		return nil
	}

	var entry map[string]any
	for _, raw := range e21dSlice(base["entries"]) {
		candidate, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if e21dString(candidate, "kind") == "line" && e21Bool(candidate["better"]) {
			if _, ok := candidate["ref"].(string); ok {
				entry = candidate

				break
			}
		}
	}
	if entry == nil {
		return nil
	}

	current, err := ParseImageRef(from)
	if err != nil {
		return nil
	}
	candidate, err := ParseImageRef(e21dString(entry, "ref"))
	if err != nil {
		return nil
	}
	if current.Tag == nil || current.Digest != nil || candidate.Tag == nil || *candidate.Tag == *current.Tag ||
		candidate.QualifiedName() != current.QualifiedName() {
		return nil
	}
	colon := strings.LastIndex(from, ":")

	return &e21dBaseCandidate{From: from, To: from[:colon] + ":" + *candidate.Tag, Entry: entry}
}

// e21dBaseIDs is the relevant findings that the current base image has too.
// Nil while unknown.
func e21dBaseIDs(scan *models.ImageScan) map[string]bool {
	from := ""
	if scan.BaseImageRef != nil {
		from = *scan.BaseImageRef
	}
	if from == "" {
		return map[string]bool{}
	}

	base := e21dDataMap(e21dCandidatesValue(scan), "base")
	if base == nil || e21dString(base, "image") != from {
		return nil
	}
	if _, ok := base["attributable"].(float64); !ok {
		if _, ok := base["attributable"].(int); !ok {
			return nil
		}
	}

	return e21dIDSet(e21dAnyList(base["attributable_ids"]))
}

// e21dBlockedReason is why Coolify cannot switch the image of a scan, even
// with a better candidate. Nil when it can.
func e21dBlockedReason(scan *models.ImageScan, owner E21dOwner) *string {
	if owner.IsCompose() {
		if refused := e21dComposeRefusal(owner); refused != nil {
			return refused
		}
		services, ok := e21dComposeServices(owner)
		if !ok {
			return e21dStringPointer("The compose file of this app is not valid.")
		}
		if len(e21dComposeMatches(owner, services, scan.ImageRef)) == 0 {
			return e21dStringPointer(e21dNoComposeService)
		}
	}

	if E21dHasComposeVariable(owner.Image) && E21dParseComposeImage(owner.Image) == nil {
		return e21dStringPointer("The compose file sets this image in a way Coolify cannot change. Change the version in the compose file.")
	}

	if E21dRunsOtherImage(scan, owner) {
		return e21dStringPointer("The running image is not the scanned image. Scan it again to check for newer versions.")
	}

	return nil
}

func e21dComposeRefusal(owner E21dOwner) *string {
	switch {
	case owner.RawComposeDeployment:
		return e21dStringPointer("This app deploys its compose file as written. Change the version in the compose file, then redeploy.")
	case owner.ComposeParsingVersion < 3:
		return e21dStringPointer("Change the version in the compose file of this app, then redeploy.")
	case owner.CustomBuildCommand != nil && strings.TrimSpace(*owner.CustomBuildCommand) != "":
		return e21dStringPointer("This app uses a custom build command, so Coolify cannot choose the image. Change the image in your compose file.")
	case owner.CustomStartCommand != nil && strings.TrimSpace(*owner.CustomStartCommand) != "":
		return e21dStringPointer("This app uses a custom start command, so Coolify cannot choose the image. Change the image in your compose file.")
	default:
		return nil
	}
}

func e21dComposeServices(owner E21dOwner) (map[string]string, bool) {
	compose, err := parseComposeYAML(owner.ComposeYAML)
	if err != nil || compose == nil {
		return nil, false
	}
	services := map[string]string{}
	for name, raw := range compose {
		service, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		image, ok := service["image"].(string)
		if ok && strings.TrimSpace(image) != "" {
			services[name] = strings.TrimSpace(image)
		}
	}

	return services, true
}

func e21dComposeMatches(owner E21dOwner, services map[string]string, imageRef string) map[string]bool {
	matches := map[string]bool{}
	for name, image := range services {
		variable := E21dParseComposeImage(image)
		var current *string
		if variable != nil {
			var value *string
			if raw, ok := owner.Environment[variable.Key]; ok {
				value = e21dStringPointer(raw)
			}
			current = variable.Resolve(value)
		} else {
			if E21dHasComposeVariable(image) {
				current = nil
			} else if override, ok := owner.ComposeOverrides[name]; ok {
				current = e21dStringPointer(override.To)
			} else {
				current = e21dStringPointer(image)
			}
		}

		if current != nil && e21dSameImage(*current, imageRef) {
			matches[name] = true
		}
	}

	return matches
}

// e21dSameImage is same repository and tag, without digests.
func e21dSameImage(first, second string) bool {
	a, err := ParseImageRef(strings.TrimSpace(first))
	if err != nil {
		return false
	}
	b, err := ParseImageRef(strings.TrimSpace(second))
	if err != nil {
		return false
	}
	tagA, tagB := "latest", "latest"
	if a.Tag != nil {
		tagA = *a.Tag
	}
	if b.Tag != nil {
		tagB = *b.Tag
	}

	return a.Digest == nil && b.Digest == nil && a.QualifiedName() == b.QualifiedName() && tagA == tagB
}

func e21dFindingIDs(finding Finding) []string {
	ids := []string{}
	for _, id := range append([]string{finding.ID}, finding.Aliases...) {
		lower := strings.ToLower(id)
		if lower != "" {
			ids = append(ids, lower)
		}
	}

	return ids
}

func e21dIDSet(values []any) map[string]bool {
	set := map[string]bool{}
	for _, value := range values {
		text, ok := e21dStringValue(value)
		if !ok {
			continue
		}
		if strings.TrimSpace(text) != "" {
			set[strings.ToLower(text)] = true
		}
	}

	return set
}

func e21dHits(ids []string, set map[string]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}

	return false
}

// e21dHigher is the higher of two fixed versions (a leading v is ignored). A
// version is preferred to a value that is not one.
func e21dHigher(current *string, candidate string) string {
	if current == nil {
		return candidate
	}
	a := strings.TrimPrefix(strings.TrimPrefix(*current, "v"), "V")
	b := strings.TrimPrefix(strings.TrimPrefix(candidate, "v"), "V")
	if !e21dIsVersion(a) || !e21dIsVersion(b) {
		if e21dIsVersion(b) {
			return candidate
		}

		return *current
	}
	if e21dVersionCompare(b, a) > 0 {
		return candidate
	}

	return *current
}

func e21dIsVersion(value string) bool {
	if value == "" {
		return false
	}

	_, err := strconv.Atoi(string(value[0]))

	return err == nil
}

// e21dVersionCompare is PHP version_compare for numeric versions.
func e21dVersionCompare(a, b string) int {
	partsA := e21dVersionParts(a)
	partsB := e21dVersionParts(b)
	for index := 0; index < len(partsA) || index < len(partsB); index++ {
		left, right := 0, 0
		if index < len(partsA) {
			left = partsA[index]
		}
		if index < len(partsB) {
			right = partsB[index]
		}
		if left != right {
			if left < right {
				return -1
			}

			return 1
		}
	}

	return 0
}

func e21dVersionParts(value string) []int {
	parts := []int{}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == '+'
	}) {
		number := 0
		for _, r := range part {
			if r < '0' || r > '9' {
				break
			}
			number = number*10 + int(r-'0')
		}
		parts = append(parts, number)
	}

	return parts
}

func e21dChangesMajor(versions []string, fixedIn string) bool {
	target := e21dMajorNumber(fixedIn)
	if target == nil {
		return false
	}
	for _, version := range versions {
		major := e21dMajorNumber(version)
		if major != nil && *major != *target {
			return true
		}
	}

	return false
}

func e21dMajorNumber(version string) *int {
	trimmed := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	digits := ""
	for _, r := range trimmed {
		if r < '0' || r > '9' {
			break
		}
		digits += string(r)
	}
	if digits == "" {
		return nil
	}
	value, err := strconv.Atoi(digits)
	if err != nil {
		return nil
	}

	return &value
}
