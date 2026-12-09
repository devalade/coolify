package imagescan

import (
	"strings"
	"time"
)

// E21dStatusOrder is the sort order of the team page.
var E21dStatusOrder = []string{"update_now", "update_available", "no_fix", "check_needed", "ok", "not_checked"}

// E21dStateLabels are the fix states of a search match, in the words of the
// resource page.
var E21dStateLabels = map[string]string{
	"fixed":   "Fix available upstream",
	"no_fix":  "No fix yet",
	"ignored": "Ignored",
}

var (
	e21dStateRank        = map[string]int{"fixed": 0, "no_fix": 1, "ignored": 2}
	e21dTeamSeverityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "unknown": 0}
)

// E21dNoFixActionText is the Action column of a resource with a problem and no
// fix yet.
const E21dNoFixActionText = "No fix released yet. Coolify checks daily."

// E21dMaxDecodedScans is how many scans a search decodes.
const E21dMaxDecodedScans = 200

// E21dImageCounts are the images of a resource a status counts, and how many
// need an update.
type E21dImageCounts struct {
	Update int
	Total  int
}

// E21dImagesLine is "2 of 3 images" under a resource with several images that
// needs an update. Nil otherwise.
func E21dImagesLine(security ResourceSecurity, images E21dImageCounts) *string {
	if (security.Status != SecurityStatusUpdateNow && security.Status != SecurityStatusUpdateAvailable) ||
		images.Total < 2 || images.Update < 1 {
		return nil
	}
	value := e21Itoa(images.Update) + " of " + e21Itoa(images.Total) + " images"

	return &value
}

// E21dStatusLabel is the status text of the team page.
func E21dStatusLabel(status SecurityStatusType) string {
	switch status {
	case SecurityStatusOk:
		return "No action needed"
	case SecurityStatusNotChecked:
		return "Not checked"
	default:
		return e21dStr(E21dBadge(status))
	}
}

// E21dTeamAction is the Action column of a resource.
func E21dTeamAction(security ResourceSecurity, now time.Time) map[string]any {
	switch security.Status {
	case SecurityStatusNoFix:
		text := E21dNoFixActionText
		if value := E21dNoFixAction(security); value != nil {
			text = *value
		}

		return map[string]any{"text": text, "link": false, "muted": true}
	case SecurityStatusUpdateNow, SecurityStatusUpdateAvailable:
		primary := security.Primary()
		if primary == nil || strings.TrimSpace(primary.Sentence) == "" {
			return nil
		}

		return map[string]any{"text": primary.Sentence, "link": true, "muted": false}
	case SecurityStatusCheckNeeded:
		return map[string]any{"text": "Check again: " + e21dTeamCheckReason(security, now) + ".", "link": true, "muted": true}
	case SecurityStatusNotChecked:
		return map[string]any{"text": E21dHeadline(security, now), "link": false, "muted": true}
	default:
		return nil
	}
}

func e21dTeamCheckReason(security ResourceSecurity, now time.Time) string {
	context := e21dAnyMap(security.CheckContext)
	if _, ok := context["time"]; !ok && security.CheckedAt != nil {
		context["time"] = e21dTimeString(security.CheckedAt)
	}
	if security.CheckReason == nil {
		return "the last check is incomplete"
	}

	return E21dCheckReason(*security.CheckReason, context, now)
}

// E21dSearchTerm is the search term: lower case, at most 100 characters,
// without quotes and backslashes.
func E21dSearchTerm(term string) string {
	cleaned := strings.NewReplacer(`"`, "", `\`, "").Replace(strings.TrimSpace(term))
	cleaned = strings.ToLower(cleaned)
	if len([]rune(cleaned)) > 100 {
		cleaned = string([]rune(cleaned)[:100])
	}

	return cleaned
}

// E21dSeverityOf is the severity of a finding, or unknown.
func E21dSeverityOf(finding Finding) string {
	severity := strings.ToLower(finding.Severity)
	if _, ok := e21dTeamSeverityRank[severity]; ok {
		return severity
	}

	return "unknown"
}

// E21dFindingMatchesSearch is true when the ID, an alias, or the package of the
// finding contains the term.
func E21dFindingMatchesSearch(finding Finding, term string) bool {
	values := append([]string{finding.ID}, finding.Aliases...)
	values = append(values, finding.Package)
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), term) {
			return true
		}
	}

	return false
}

// E21dSortMatches sorts search matches by state, then severity, then ID.
func E21dSortMatches(matches []E21dFindingMatch) {
	stableSortMatches(matches)
}

// E21dFindingMatch is one match of a search on the team page.
type E21dFindingMatch struct {
	ID       string  `json:"id"`
	Package  string  `json:"package"`
	Version  string  `json:"version"`
	FixedIn  *string `json:"fixedIn"`
	Severity string  `json:"severity"`
	State    string  `json:"state"`
}

func stableSortMatches(matches []E21dFindingMatch) {
	for left := 0; left < len(matches); left++ {
		for right := left + 1; right < len(matches); right++ {
			a, b := matches[left], matches[right]
			aKey := []int{e21dStateRank[a.State], -e21dTeamSeverityRank[a.Severity]}
			bKey := []int{e21dStateRank[b.State], -e21dTeamSeverityRank[b.Severity]}
			swap := false
			if aKey[0] != bKey[0] {
				swap = aKey[0] > bKey[0]
			} else if aKey[1] != bKey[1] {
				swap = aKey[1] > bKey[1]
			} else {
				swap = a.ID > b.ID
			}
			if swap {
				matches[left], matches[right] = matches[right], matches[left]
			}
		}
	}
}
