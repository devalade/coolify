package imagescan

import "strings"

// e21bCandidateEvaluator decides whether a candidate image is better than the
// current image (spec 15.4), like App\Services\ImageScan\CandidateEvaluator.
type e21bCandidateEvaluator struct{}

var e21bCountedSeverities = []string{"critical", "high", "medium"}

func newCandidateEvaluator() *e21bCandidateEvaluator { return &e21bCandidateEvaluator{} }

// isBetter is true when the candidate adds no finding with an exploit signal,
// and fixes one, leaves an end-of-life distro, or has fewer relevant findings.
func (e *e21bCandidateEvaluator) isBetter(currentFindings, candidateFindings []Finding, rules RelevanceRules, currentEOL, candidateEOL *EOL) bool {
	current := map[string]bool{}
	for _, finding := range e.notIgnored(currentFindings, rules) {
		for _, key := range e.keys(finding) {
			current[key] = true
		}
	}

	candidateRelevant := e.relevant(candidateFindings, rules)
	for _, finding := range candidateRelevant {
		if ExploitSignal(finding) == nil {
			continue
		}
		adds := false
		for _, key := range e.keys(finding) {
			if !current[key] {
				adds = true
				break
			}
		}
		if adds {
			return false
		}
	}

	currentRelevant := e.relevant(currentFindings, rules)
	fixesExploit := false
	for _, finding := range e.fixed(currentRelevant, candidateFindings) {
		if ExploitSignal(finding) != nil {
			fixesExploit = true
			break
		}
	}

	candidateScore := len(candidateRelevant)
	if candidateEOL != nil {
		candidateScore++
	}
	currentScore := len(currentRelevant)
	if currentEOL != nil {
		currentScore++
	}

	return fixesExploit || (currentEOL != nil && candidateEOL == nil) || candidateScore < currentScore
}

func (e *e21bCandidateEvaluator) fixedIDs(current, candidate []Finding, rules RelevanceRules) []string {
	ids := []string{}
	seen := map[string]bool{}
	for _, finding := range e.fixed(e.relevant(current, rules), candidate) {
		for _, id := range e.ids(finding) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}

	return ids
}

func (e *e21bCandidateEvaluator) relevant(findings []Finding, rules RelevanceRules) []Finding {
	result := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if IsRelevant(finding, rules) {
			result = append(result, finding)
		}
	}

	return result
}

// fixed is the current findings that the candidate no longer has.
func (e *e21bCandidateEvaluator) fixed(current, candidate []Finding) []Finding {
	remaining := map[string]bool{}
	for _, finding := range candidate {
		for _, key := range e.keys(finding) {
			remaining[key] = true
		}
	}
	result := make([]Finding, 0, len(current))
	for _, finding := range current {
		present := false
		for _, key := range e.keys(finding) {
			if remaining[key] {
				present = true
				break
			}
		}
		if !present {
			result = append(result, finding)
		}
	}

	return result
}

// shared is the current findings that the other list also has under one of
// their IDs.
func (e *e21bCandidateEvaluator) shared(current, other []Finding) []Finding {
	fixed := map[string]bool{}
	for _, finding := range e.fixed(current, other) {
		fixed[finding.ID] = true
	}
	result := make([]Finding, 0, len(current))
	for _, finding := range current {
		if !fixed[finding.ID] {
			result = append(result, finding)
		}
	}

	return result
}

// added counts the relevant critical, high, and medium findings of the
// candidate that the relevant current findings do not have.
func (e *e21bCandidateEvaluator) added(currentRelevant, candidate []Finding, rules RelevanceRules) int {
	known := map[string]bool{}
	for _, finding := range currentRelevant {
		for _, key := range e.keys(finding) {
			known[key] = true
		}
	}
	added := map[string]bool{}
	for _, finding := range e.relevant(candidate, rules) {
		if !e21bCounted(strings.ToLower(finding.Severity)) {
			continue
		}
		seen := false
		for _, key := range e.keys(finding) {
			if known[key] {
				seen = true
				break
			}
		}
		if !seen {
			added[strings.ToLower(finding.ID)] = true
		}
	}

	return len(added)
}

func (e *e21bCandidateEvaluator) counts(findings []Finding) map[string]int {
	counts := map[string]int{"critical": 0, "high": 0, "medium": 0}
	for _, finding := range findings {
		severity := strings.ToLower(finding.Severity)
		if _, ok := counts[severity]; ok {
			counts[severity]++
		}
	}

	return counts
}

func (e *e21bCandidateEvaluator) notIgnored(findings []Finding, rules RelevanceRules) []Finding {
	result := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if rules.Ignores.Matches(finding) == nil {
			result = append(result, finding)
		}
	}

	return result
}

func (e *e21bCandidateEvaluator) ids(finding Finding) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, id := range append([]string{finding.ID}, finding.Aliases...) {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, id)
	}

	return result
}

func (e *e21bCandidateEvaluator) keys(finding Finding) []string {
	keys := []string{}
	seen := map[string]bool{}
	for _, id := range e.ids(finding) {
		key := strings.ToLower(id)
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}

	return keys
}

func e21bCounted(severity string) bool {
	for _, value := range e21bCountedSeverities {
		if value == severity {
			return true
		}
	}

	return false
}
