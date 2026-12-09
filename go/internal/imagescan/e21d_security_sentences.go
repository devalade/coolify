package imagescan

import (
	"strings"
	"time"

	"app/models"
)

// E21dCheckingBadge is the badge while the queued version check runs.
const E21dCheckingBadge = "Checking"

var e21dRegistryNames = map[string]string{
	"docker.io": "Docker Hub",
	"ghcr.io":   "GitHub Container Registry",
	"quay.io":   "Quay",
}

var e21dCheckReasons = []string{
	SecurityReasonImagesUnchecked,
	SecurityReasonTruncated,
	SecurityReasonStale,
	SecurityReasonDBOutdated,
	SecurityReasonImageChanged,
	SecurityReasonVersionsUnchecked,
}

// E21dHeadline is the sentence under the status line.
func E21dHeadline(security ResourceSecurity, now time.Time) string {
	switch security.Status {
	case SecurityStatusUpdateNow:
		return e21dUpdateNow(security, "This image", "A newer build of this image", now)
	case SecurityStatusUpdateAvailable:
		return e21dUpdateAvailable(security, now)
	case SecurityStatusNoFix:
		return e21dNoFix(security, "This image")
	case SecurityStatusOk:
		return "No action needed."
	case SecurityStatusCheckNeeded:
		reason := "the last check is incomplete"
		if security.CheckReason != nil && containsString(e21dCheckReasons, *security.CheckReason) {
			reason = E21dCheckReason(*security.CheckReason, e21dCheckContext(security), now)
		}

		return "Coolify needs to check this image again: " + reason + "."
	case SecurityStatusNotChecked:
		code := SecurityNotScanned
		if security.CheckReason != nil {
			code = *security.CheckReason
		}

		return E21dCheckReason(code, security.CheckContext, now)
	default:
		return ""
	}
}

// E21dLines are the extra lines under the headline.
func E21dLines(security ResourceSecurity) []string {
	if !security.ExploitedWithoutFix {
		return []string{}
	}
	unfixed := 0
	switch security.Status {
	case SecurityStatusUpdateNow:
		unfixed = security.ExploitedCount - security.ProblemCount
	case SecurityStatusUpdateAvailable:
		unfixed = security.ExploitedCount
	}
	if unfixed < 1 {
		return []string{}
	}
	use := "are likely to use"
	if security.Facts.Counts["kev_unfixed"] > 0 {
		use = "are using"
	}
	if unfixed > 1 {
		return []string{e21Itoa(unfixed) + " more problems that attackers " + use + " have no fix yet."}
	}

	return []string{"One more problem that attackers " + use + " has no fix yet."}
}

// E21dCheckReason is the reason of a check_needed status, or the text of a
// not_checked status.
func E21dCheckReason(code string, context map[string]any, now time.Time) string {
	switch code {
	case SecurityReasonImagesUnchecked:
		return e21Itoa(e21dInt(context["checked"])) + " of " + e21Itoa(e21dInt(context["total"])) + " images were checked"
	case SecurityReasonTruncated:
		return "the scan result was too large to read completely"
	case SecurityReasonStale:
		return "the last check was " + e21dAgo(context["time"], now)
	case SecurityReasonDBOutdated:
		return "the vulnerability database is out of date"
	case SecurityReasonImageChanged:
		return "the running image is not the checked image"
	case SecurityReasonVersionsUnchecked:
		return "Coolify has not checked for newer versions yet"
	case SecurityReasonServer:
		return "Image scanning is off for this server."
	case SecurityReasonApplication:
		return "Image scanning is off for this app."
	default:
		return "This image has not been scanned yet."
	}
}

// E21dWhyMore is the line after the why-list. Empty for none.
func E21dWhyMore(count int) string {
	if count <= 0 {
		return ""
	}
	if count == 1 {
		return "and 1 more problem that this update fixes"
	}

	return "and " + e21Itoa(count) + " more problems that this update fixes"
}

// E21dBadge is the badge of a status, or nil.
func E21dBadge(status SecurityStatusType) *string {
	var value string
	switch status {
	case SecurityStatusUpdateNow:
		value = "Update now"
	case SecurityStatusUpdateAvailable:
		value = "Security update"
	case SecurityStatusNoFix:
		value = "No fix yet"
	case SecurityStatusCheckNeeded:
		value = "Check needed"
	default:
		return nil
	}

	return &value
}

// E21dDatabaseUpdateConfirmation is the confirmation before a database moves to
// a newer tag of the same major version.
func E21dDatabaseUpdateConfirmation(dbType, fromTag, toTag string) string {
	major := e21dTagMajor(toTag)
	if major == nil {
		major = e21dTagMajor(fromTag)
	}
	name := dbType
	if major != nil {
		name = dbType + " " + *major
	}

	return "This is a patch release of " + name + ". Your data stays as it is. The database restarts and is unavailable for a few seconds."
}

// E21dImageSentence is the sentence of one image row (spec 15.11).
func E21dImageSentence(security ResourceSecurity, imageRef string, scan *models.ImageScan, owner E21dOwner, now time.Time) string {
	subject := imageRef
	if e21dBuiltByCoolify(scan, owner) {
		subject = "This app"
	}

	switch security.Status {
	case SecurityStatusUpdateNow:
		return e21dUpdateNow(security, subject, "A newer build", now)
	case SecurityStatusUpdateAvailable:
		return e21dImageUpdateAvailable(security, subject, now)
	case SecurityStatusNoFix:
		if security.BuilderImage {
			return e21dNoFix(security, subject)
		}
		use := "are likely to use"
		if security.AnyExploited {
			use = "are using"
		}

		return subject + " has " + e21dProblems(security.ProblemCount) + " that attackers " + use + ". " + e21dNoFixState(scan, security, now)
	case SecurityStatusOk:
		return subject + " needs no action."
	case SecurityStatusCheckNeeded:
		reason := "the last check is incomplete"
		if security.CheckReason != nil && containsString(e21dCheckReasons, *security.CheckReason) {
			reason = E21dCheckReason(*security.CheckReason, e21dCheckContext(security), now)
		}

		return subject + " needs another check: " + reason + "."
	case SecurityStatusNotChecked:
		if security.CheckReason == nil || *security.CheckReason == SecurityNotScanned {
			return subject + " has not been checked yet."
		}

		return E21dCheckReason(*security.CheckReason, security.CheckContext, now)
	default:
		return ""
	}
}

// E21dVersionCheckRunning is the sentence of an image row while its queued
// version check runs.
func E21dVersionCheckRunning(imageRef string, scan *models.ImageScan, owner E21dOwner) string {
	subject := imageRef
	if e21dBuiltByCoolify(scan, owner) {
		subject = "this app"
	}

	return "Coolify is checking for newer versions of " + subject + "."
}

// E21dNoFixAction is the short action text of a no_fix status for the team page.
func E21dNoFixAction(security ResourceSecurity) *string {
	if security.Status != SecurityStatusNoFix {
		return nil
	}
	value := "No fix released yet. Coolify checks daily."
	if security.BuilderImage {
		value = "Needs a builder update in a Coolify release."
	}

	return &value
}

// e21dBuiltByCoolify is true when Coolify builds the image.
func e21dBuiltByCoolify(scan *models.ImageScan, owner E21dOwner) bool {
	if scan == nil || !scan.BuildsImage {
		return false
	}
	kind := E21dImageKind(scan, owner)

	return kind == "dockerfile" || kind == "compose" || kind == "builder"
}

// e21dNoFixState is what a no_fix image row says about a fix.
func e21dNoFixState(scan *models.ImageScan, security ResourceSecurity, now time.Time) string {
	none := "No fixed version exists yet."
	findings := []Finding{}
	if scan != nil {
		findings = e21dWhyFindings(scan, security)
	}
	withFix := 0
	for _, finding := range findings {
		if e21dHasPackageFix(finding) {
			withFix++
		}
	}
	if len(findings) == 0 || withFix == 0 {
		return none
	}

	many := security.ProblemCount > 1
	if withFix < len(findings) {
		return "The image does not include some of the fixes yet."
	}

	newest := e21dNewestImageWithout(scan, findings)
	switch {
	case newest != nil:
		if many {
			return "The fixes are not in the newest " + *newest + " image yet."
		}

		return "The fix is not in the newest " + *newest + " image yet."
	case many:
		return "The image does not include the fixes yet."
	default:
		return "The image does not include the fix yet."
	}
}

// e21dNewestImageWithout is "mysql 8.x" when the stored version check found no
// newer build or tag of the line that has a fix of the findings.
func e21dNewestImageWithout(scan *models.ImageScan, findings []Finding) *string {
	if scan == nil {
		return nil
	}
	status := scan.CandidateStatus()
	if status == nil || (*status != "ok" && *status != "no_better") {
		return nil
	}

	image, err := ParseImageRef(scan.ImageRef)
	if err != nil {
		return nil
	}
	nameRef, err := ParseImageRef(image.QualifiedName())
	if err != nil {
		return nil
	}
	line := e21dReleaseLine(image.Tag, image.Tag)
	if line == nil {
		return nil
	}

	ids := map[string]bool{}
	for _, finding := range findings {
		for _, id := range append([]string{finding.ID}, finding.Aliases...) {
			ids[strings.ToLower(id)] = true
		}
	}
	for _, entry := range scan.CandidateEntries() {
		kind, _ := entry["kind"].(string)
		if kind != "same_tag" && kind != "line" {
			continue
		}
		for _, id := range e21dSlice(entry["fixed_ids"]) {
			if text, ok := e21dStringValue(id); ok && ids[strings.ToLower(text)] {
				return nil
			}
		}
	}
	value := nameRef.String() + " " + *line

	return &value
}

// e21dWhyFindings are the stored findings of the why-list.
func e21dWhyFindings(scan *models.ImageScan, security ResourceSecurity) []Finding {
	whyIDs := map[string]bool{}
	for _, why := range security.Why {
		whyIDs[strings.ToLower(why.DisplayID)] = true
	}

	result := []Finding{}
	for _, finding := range E21dFindings(scan) {
		ids := append([]string{finding.ID, finding.DisplayID}, finding.Aliases...)
		for _, id := range ids {
			if whyIDs[strings.ToLower(id)] {
				result = append(result, finding)

				break
			}
		}
	}

	return result
}

func e21dHasPackageFix(finding Finding) bool {
	return finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != ""
}

// E21dAttackNote is the short note after the sentence of an image row that does
// not mention attackers itself.
func E21dAttackNote(security ResourceSecurity) *string {
	if security.Status != SecurityStatusUpdateAvailable || security.ExploitedWithoutFix {
		return nil
	}
	subject := "this problem"
	if security.FixedByPrimary > 1 {
		subject = "these problems"
	}
	value := "No known attacks on " + subject + "."

	return &value
}

// E21dNoFixAdvice is the advice under a no_fix image row.
func E21dNoFixAdvice(security ResourceSecurity, resourceNoun string) *string {
	if security.Status != SecurityStatusNoFix || security.BuilderImage {
		return nil
	}
	if resourceNoun == "" {
		resourceNoun = "this app"
	}
	var value string
	if security.ProblemCount > 1 {
		value = "Until then, limit access to " + resourceNoun + ", or ignore problems in unused parts."
	} else {
		value = "Until then, limit access to " + resourceNoun + ", or ignore the problem if the part is not used."
	}

	return &value
}

// E21dProvenance is how Coolify knows that the action of an image row fixes its
// problems, or that no fix exists. Counts carry `fixed_in` for a package
// upgrade.
func E21dProvenance(scan *models.ImageScan, action *SecurityAction, security ResourceSecurity, counts map[string]any, now time.Time) *string {
	if action == nil {
		if security.Status == SecurityStatusNoFix && !security.BuilderImage {
			return e21dNoFixProvenance(scan, security, now)
		}

		return nil
	}

	registry := E21dRegistryName(scan.ImageRef)
	switch action.Type {
	case SecurityActionPullLatest, SecurityActionUpdateImage:
		entry := e21dCandidateEntry(scan, *action)
		if entry == nil {
			return nil
		}
		tag := e21dStr(action.Ref)
		if action.Target != nil {
			tag = *action.Target
		} else if parsed, err := ParseImageRef(e21dStr(action.Ref)); err == nil && parsed.Tag != nil {
			tag = *parsed.Tag
		}
		var currentTag *string
		if parsed, err := ParseImageRef(scan.ImageRef); err == nil {
			currentTag = parsed.Tag
		}
		line := e21dReleaseLine(currentTag, &tag)
		var intro string
		switch {
		case action.Type == SecurityActionPullLatest:
			intro = registry + " has a newer build of " + tag + "."
		case line == nil:
			intro = tag + " is the newest release of this line on " + registry + "."
		default:
			intro = tag + " is the newest " + *line + " release on " + registry + "."
		}
		value := intro + " Coolify scanned it" + e21dScannedAt(entry["scanned_at"], now) + e21dCandidateFindings(entry)
		return &value
	case SecurityActionChangeBase:
		var entry map[string]any
		for _, raw := range e21dSlice(e21dDataGet(e21dCandidatesValue(scan), "base.entries")) {
			candidate, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if e21dString(candidate, "kind") == "line" && e21Bool(candidate["better"]) && e21dString(candidate, "ref") != "" {
				target := e21dTagOf(e21dStr(action.Target))
				if tag := e21dTagOf(e21dString(candidate, "ref")); tag != nil && target != nil && *tag == *target {
					entry = candidate

					break
				}
			}
		}
		if entry == nil {
			return nil
		}
		value := e21dStr(action.Target) + " is the newest release of your base image. Coolify scanned it" + e21dScannedAt(entry["scanned_at"], now) + e21dCandidateFindings(entry)
		return &value
	case SecurityActionUpgradePackage, SecurityActionUpgradeInDockerfile:
		fixedIn, _ := e21dStringValue(counts["fixed_in"])
		target := e21dStr(action.Target)
		if fixedIn != "" && target != "" {
			value := "The advisory lists " + target + " " + fixedIn + " as the first fixed version."
			return &value
		}

		return nil
	case SecurityActionRebuild:
		if scan.BaseImageRef != nil && *scan.BaseImageRef != "" {
			value := "The current " + *scan.BaseImageRef + " image already has the fixed system packages."
			return &value
		}
		value := "The current base image already has the fixed system packages."
		return &value
	default:
		return nil
	}
}

// E21dRegistryName is "Docker Hub" for docker.io, "GitHub Container Registry"
// for ghcr.io, "Quay" for quay.io, else the host.
func E21dRegistryName(imageRef string) string {
	ref, err := ParseImageRef(imageRef)
	if err != nil {
		return "the registry"
	}
	if name, ok := e21dRegistryNames[ref.Registry]; ok {
		return name
	}

	return ref.Registry
}

// E21dImagesNeedingUpdate is the header of a list of several images.
func E21dImagesNeedingUpdate(count, total int) *string {
	if count < 1 {
		return nil
	}
	verb := "need"
	if count == 1 {
		verb = "needs"
	}
	value := e21Itoa(count) + " of " + e21Itoa(total) + " images " + verb + " an update"

	return &value
}

// E21dKnownIssues is the count in the footer of an image row.
func E21dKnownIssues(known int) string {
	switch {
	case known < 1:
		return "No known issues"
	case known == 1:
		return "1 known issue"
	default:
		return e21Itoa(known) + " known issues"
	}
}

// E21dShortDigest is "sha256:" and the first 12 characters of the digest.
func E21dShortDigest(digest *string) *string {
	if digest == nil {
		return nil
	}
	text := strings.TrimSpace(*digest)
	if text == "" {
		return nil
	}
	hex := text
	if index := strings.Index(text, "sha256:"); index >= 0 {
		hex = text[index+len("sha256:"):]
	}
	if len(hex) > 12 {
		hex = hex[:12]
	}
	if hex == "" {
		return nil
	}

	return &hex
}

func e21dNoFixProvenance(scan *models.ImageScan, security ResourceSecurity, now time.Time) *string {
	checkedAt, _ := e21dStringValue(e21dDataGet(e21dCandidatesValue(scan), "checked_at"))
	status := scan.CandidateStatus()
	if checkedAt == "" || status == nil || (*status != "ok" && *status != "no_better") {
		return nil
	}

	one := security.ProblemCount <= 1
	entries := scan.CandidateEntries()
	tag := e21dTagOf(scan.ImageRef)
	tagText := ""
	if tag != nil {
		tagText = *tag
	}
	checked := "Coolify checked " + E21dRegistryName(scan.ImageRef) + e21dScannedAt(checkedAt, now)

	newer := []string{}
	for _, entry := range entries {
		kind, _ := entry["kind"].(string)
		var text string
		if kind == "same_tag" {
			text = "a newer build of " + tagText
		} else if kind == "line" {
			value := e21dTagOf(e21dString(entry, "ref"))
			if value == nil {
				continue
			}
			text = *value
		} else {
			continue
		}
		if !containsString(newer, text) {
			newer = append(newer, text)
		}
	}
	line := e21dReleaseLine(tag, tag)
	var sentence string
	if len(newer) == 0 {
		newest := "build of " + tagText
		if line != nil {
			newest = *line + " version"
		}
		sentence = checked + ": you already run the newest " + newest + "."
	} else {
		verb := " is"
		if len(newer) > 1 {
			verb = " are"
		}
		sentence = checked + ": " + e21dAndList(newer) + verb + " newer, but not better."
	}
	sentences := []string{sentence}

	if packages := e21dNoFixPackages(scan, security, one); packages != nil {
		sentences = append(sentences, *packages)
	}

	var major map[string]any
	for _, entry := range entries {
		if e21dString(entry, "kind") == "major" {
			if _, ok := entry["fixes_problems"]; ok {
				major = entry

				break
			}
		}
	}
	if major != nil {
		fixed := map[string]bool{}
		for _, id := range e21dSlice(major["fixed_ids"]) {
			if text, ok := e21dStringValue(id); ok {
				fixed[strings.ToLower(text)] = true
			}
		}
		whyIDs := []string{}
		for _, why := range security.Why {
			whyIDs = append(whyIDs, strings.ToLower(why.DisplayID))
		}
		fixedWhy := 0
		for _, id := range whyIDs {
			if fixed[id] {
				fixedWhy++
			}
		}
		ref := e21dString(major, "ref")
		if e21Bool(major["fixes_problems"]) && fixedWhy > 0 {
			target := "them"
			if fixedWhy < len(whyIDs) {
				target = "some of them"
			} else if one {
				target = "it"
			}
			sentences = append(sentences, ref+", a new major version, fixes "+target+". Coolify does not change major versions for you, because they can need a data migration or code changes: read its upgrade notes first.")
		} else {
			sentences = append(sentences, "The newest major version, "+ref+", is not better either.")
		}
	}

	kept := []string{}
	for _, sentence := range sentences {
		if sentence != "" {
			kept = append(kept, sentence)
		}
	}
	value := strings.Join(kept, " ")

	return &value
}

func e21dNoFixPackages(scan *models.ImageScan, security ResourceSecurity, one bool) *string {
	packages := []string{}
	for _, why := range security.Why {
		if why.Package != "" && !containsString(packages, why.Package) {
			packages = append(packages, why.Package)
		}
	}
	if len(packages) == 0 {
		return nil
	}

	findings := e21dWhyFindings(scan, security)
	withFix := 0
	for _, finding := range findings {
		if e21dHasPackageFix(finding) {
			withFix++
		}
	}
	names := e21dAndList(packages)
	where := ""
	switch {
	case security.ProblemCount > len(security.Why):
		where = "The listed problems are"
	case one:
		where = "The problem is"
	default:
		where = "The problems are"
	}
	where += " in " + names

	var value string
	switch {
	case len(findings) == 0:
		value = where + "."
	case withFix == 0:
		pronoun := "it"
		if len(packages) > 1 {
			pronoun = "them"
		}
		value = where + ", and no fixed version of " + pronoun + " exists yet."
	case withFix == len(findings):
		value = where + ". Fixed versions exist, but the image does not include them yet."
	default:
		value = where + ". Some of them have a fixed version that the image does not include yet."
	}

	return &value
}

// e21dReleaseLine is "8.x" for the line of a tag, or "8.0.x" for a patch of
// that minor.
func e21dReleaseLine(currentTag, tag *string) *string {
	parts := func(value *string) []string {
		if value == nil {
			return nil
		}
		digits := ""
		seen := false
		for _, r := range *value {
			if r >= '0' && r <= '9' {
				digits += string(r)
				seen = true

				continue
			}
			if seen {
				if r == '.' {
					digits += "."

					continue
				}

				break
			}
		}
		digits = strings.Trim(digits, ".")
		if digits == "" {
			return nil
		}

		return strings.Split(digits, ".")
	}
	current, candidate := parts(currentTag), parts(tag)
	if len(candidate) == 0 {
		return nil
	}
	currentText, candidateText := "", e21dStr(tag)
	if currentTag != nil {
		currentText = *currentTag
	}
	if len(candidate) >= 3 && len(current) >= 3 && current[0] == candidate[0] && current[1] == candidate[1] && currentText != candidateText {
		value := candidate[0] + "." + candidate[1] + ".x"

		return &value
	}
	value := candidate[0] + ".x"

	return &value
}

// e21dAndList is "a", "a and b", "a, b, and c".
func e21dAndList(items []string) string {
	if len(items) < 3 {
		return strings.Join(items, " and ")
	}

	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}

func e21dCandidateFindings(entry map[string]any) string {
	text := ": it fixes these problems and adds none that attackers use."
	added := 0
	if value, ok := entry["added"].(float64); ok {
		added = int(value)
	} else if value, ok := entry["added"].(int); ok {
		added = value
	}
	switch {
	case added == 1:
		text += " It has 1 other problem that attackers are not known to use."
	case added > 1:
		text += " It has " + e21Itoa(added) + " other problems that attackers are not known to use."
	}

	return text
}

func e21dCandidateEntry(scan *models.ImageScan, action SecurityAction) map[string]any {
	kind := "line"
	if action.Type == SecurityActionPullLatest {
		kind = "same_tag"
	}
	for _, entry := range scan.UpdateCandidates() {
		if e21dString(entry, "kind") != kind {
			continue
		}
		if action.Ref == nil || e21dString(entry, "ref") == *action.Ref {
			return entry
		}
	}

	return nil
}

func e21dScannedAt(value any, now time.Time) string {
	text, ok := e21dStringValue(value)
	if !ok || text == "" {
		return ""
	}

	return " " + e21dAgo(text, now)
}

func e21dTagOf(ref string) *string {
	parsed, err := ParseImageRef(ref)
	if err != nil || parsed.Tag == nil {
		return nil
	}

	return parsed.Tag
}

func e21dTagMajor(tag string) *string {
	trimmed := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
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

	return &digits
}

func e21dImageUpdateAvailable(security ResourceSecurity, imageRef string, now time.Time) string {
	action := security.Primary()
	fixed := security.FixedByPrimary
	if fixed < 1 {
		fixed = 1
	}
	only := ""
	switch {
	case security.PrimaryCritical > 0 && security.PrimaryHigh == 0 && security.PrimaryMedium == 0:
		only = "critical"
	case security.PrimaryMedium > 0 && security.PrimaryCritical == 0 && security.PrimaryHigh == 0:
		only = "medium"
	}
	parts := e21dSeverityParts(security)
	var problems string
	switch {
	case fixed == 1 && only == "":
		problems = "a serious problem"
	case fixed == 1:
		problems = "a " + only + " problem"
	case only != "":
		problems = e21Itoa(fixed) + " " + only + " problems"
	default:
		problems = e21Itoa(fixed) + " " + e21dProblemsNoun(security, "problems")
		if len(parts) > 0 {
			problems += " (" + strings.Join(parts, ", ") + ")"
		}
	}
	it := "them"
	if fixed == 1 {
		it = "it"
	}

	sentence := ""
	if action != nil {
		sentence = action.Sentence
	}
	majorNote := " This is a major version change. Check for breaking changes."
	note := ""
	if strings.HasSuffix(sentence, majorNote) {
		sentence = sentence[:len(sentence)-len(majorNote)]
		note = majorNote
	}

	text := ""
	switch {
	case action == nil:
		text = imageRef + " has " + problems + "."
	case action.Type == SecurityActionPullLatest && sentence != E21dCoolifyText:
		text = imageRef + " has a newer build that fixes " + problems + "."
		if strings.Contains(sentence, "Redeploy this app to pull it.") {
			text += " Redeploy this app to pull it."
		}
	case action.Type == SecurityActionUpdateImage && strings.HasPrefix(sentence, "Update to ") && strings.HasSuffix(sentence, "."):
		text = imageRef + " has " + problems + ". " + sentence[:len(sentence)-1] + " to fix " + it + "."
	default:
		text = imageRef + " has " + problems + ". " + sentence
	}
	eol := e21dEolSentence(security)
	text = strings.TrimSpace(text + note)
	if eol != "" {
		text += " " + eol
	}

	return text
}

func e21dUpdateNow(security ResourceSecurity, subject, newerBuild string, now time.Time) string {
	problems := e21dProblems(security.ProblemCount)
	use := "are likely to use"
	if security.AnyExploited {
		use = "are using"
	}
	headline := subject + " has " + problems + " that attackers " + use + "."

	action := security.Primary()
	if action == nil {
		return headline
	}

	fixed := security.FixedByPrimary
	what := "them"
	if fixed > 0 && fixed < security.ProblemCount {
		what = e21Itoa(fixed) + " of them"
	} else if security.ProblemCount == 1 {
		what = "it"
	}
	sentence := action.Sentence
	if action.Type == SecurityActionUpdateImage && strings.HasPrefix(sentence, "Update ") && sentence != E21dCoolifyText && strings.HasSuffix(sentence, ".") {
		sentence = sentence[:len(sentence)-1] + " to fix " + what + "."
	} else if action.Type == SecurityActionPullLatest && sentence != E21dCoolifyText {
		sentence = newerBuild + " fixes " + what + ". " + e21dPullInstruction(sentence)
	}

	return strings.TrimSpace(headline + " " + sentence + " " + e21dEolSentence(security))
}

func e21dUpdateAvailable(security ResourceSecurity, now time.Time) string {
	action := security.Primary()
	fixed := security.FixedByPrimary
	if fixed < 1 {
		fixed = 1
	}
	parts := e21dSeverityParts(security)
	breakdown := ""
	if len(parts) > 0 {
		breakdown = " (" + strings.Join(parts, ", ") + ")"
	}
	noun := "problems"
	if fixed == 1 {
		noun = "problem"
	}
	noun = e21dProblemsNoun(security, noun)
	fixes := "This fixes " + e21Itoa(fixed) + " " + noun + breakdown + "."

	sentence := ""
	if action != nil {
		sentence = action.Sentence
	}
	if action != nil && action.Type == SecurityActionPullLatest && sentence != E21dCoolifyText {
		sentence = "A newer build of this image is available. " + e21dPullInstruction(sentence)
	}
	note := ""
	majorNote := " This is a major version change. Check for breaking changes."
	if strings.HasSuffix(sentence, majorNote) {
		sentence = sentence[:len(sentence)-len(majorNote)]
		note = majorNote
	}

	text := strings.TrimSpace(sentence+" "+fixes) + note
	eol := e21dEolSentence(security)
	if eol != "" {
		text += " " + eol
	}
	if !security.ExploitedWithoutFix {
		pronoun := "them"
		if fixed == 1 {
			pronoun = "it"
		}
		text += " Attackers are not known to use " + pronoun + "."
	}

	return text
}

func e21dSeverityParts(security ResourceSecurity) []string {
	parts := []string{}
	if security.PrimaryCritical > 0 {
		parts = append(parts, e21Itoa(security.PrimaryCritical)+" critical")
	}
	if security.PrimaryHigh > 0 {
		parts = append(parts, e21Itoa(security.PrimaryHigh)+" high")
	}
	if security.PrimaryMedium > 0 {
		parts = append(parts, e21Itoa(security.PrimaryMedium)+" medium")
	}

	return parts
}

func e21dProblemsNoun(security ResourceSecurity, noun string) string {
	if security.PrimaryMedium > 0 {
		return noun
	}

	return "serious " + noun
}

func e21dNoFix(security ResourceSecurity, subject string) string {
	problems := e21dProblems(security.ProblemCount)
	use := "are likely to use"
	if security.AnyExploited {
		use = "are using"
	}
	if security.BuilderImage {
		return subject + " has " + problems + " that attackers " + use + ". " + E21dBuilderText
	}

	many := security.ProblemCount > 1
	ignore := "ignore the problem if the affected part is not used"
	if many {
		ignore = "ignore the problems if the affected parts are not used"
	}

	return subject + " has " + problems + " that attackers " + use + ", and no fixed version exists yet. Coolify checks every day and tells you when a fix is out. Until then, limit who can reach this app, or " + ignore + "."
}

func e21dPullInstruction(sentence string) string {
	switch {
	case strings.Contains(sentence, "Redeploy this app to pull it."):
		return "Redeploy this app to pull it."
	case strings.HasSuffix(sentence, " and redeploy."):
		return "Pull it and redeploy."
	default:
		return "Pull it and restart."
	}
}

func e21dEolSentence(security ResourceSecurity) string {
	if security.EOL == nil || security.EOL.Name == "" {
		return ""
	}
	if len(security.Facts.ActionStats) == 0 || security.Facts.ActionStats[0].EOL < 1 {
		return ""
	}
	name := strings.ToUpper(security.EOL.Name[:1]) + security.EOL.Name[1:]

	return strings.TrimSpace("It moves off "+name+" "+security.EOL.Version) + ", which no longer gets security fixes."
}

func e21dProblems(count int) string {
	if count > 1 {
		return e21Itoa(count) + " security problems"
	}

	return "a security problem"
}

func e21dCheckContext(security ResourceSecurity) map[string]any {
	context := e21dAnyMap(security.CheckContext)
	if _, ok := context["time"]; !ok && security.CheckedAt != nil {
		context["time"] = e21dTimeString(security.CheckedAt)
	}

	return context
}

// e21dAgo is Carbon's diffForHumans for the times the copy shows.
func e21dAgo(value any, now time.Time) string {
	text, ok := e21dStringValue(value)
	if !ok || text == "" {
		return "a while ago"
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return "a while ago"
	}
	seconds := int(now.Sub(parsed).Seconds())
	if seconds < 0 {
		seconds = 0
	}
	switch {
	case seconds < 45:
		return "a few seconds ago"
	case seconds < 90:
		return "1 minute ago"
	}
	minutes := (seconds + 30) / 60
	if minutes < 45 {
		return e21Itoa(minutes) + " minutes ago"
	}
	if minutes < 90 {
		return "1 hour ago"
	}
	hours := minutes / 60
	if hours < 24 {
		if hours == 1 {
			return "1 hour ago"
		}

		return e21Itoa(hours) + " hours ago"
	}
	if hours < 72 {
		return "1 day ago"
	}
	days := (hours + 12) / 24
	if days < 7 {
		return e21Itoa(days) + " days ago"
	}
	if days < 11 {
		return "1 week ago"
	}
	weeks := (days + 3) / 7
	if weeks < 4 {
		return e21Itoa(weeks) + " weeks ago"
	}
	if weeks < 5 {
		return "1 month ago"
	}
	months := (days + 15) / 30
	if months < 12 {
		return e21Itoa(months) + " months ago"
	}
	years := (months + 6) / 12
	if years < 2 {
		return "1 year ago"
	}

	return e21Itoa(years) + " years ago"
}
