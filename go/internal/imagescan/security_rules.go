package imagescan

import (
	"strings"
	"time"
)

// Exploit signals of a finding (spec 15.2).
const (
	Exploited = "exploited"
	Likely    = "likely"
)

const (
	e21LikelyEPSS      = 0.10
	e21LikelyScore     = 7.0
	e21IgnoreSignalAge = 90 * 24 * time.Hour
)

var (
	e21SeriousSeverities = map[string]bool{"critical": true, "high": true}
	e21OSPackageTypes    = map[string]bool{"apk": true, "deb": true, "rpm": true}
)

// ExploitSignal is exploited for a CISA KEV finding, likely for EPSS 0.10 or
// more with CVSS 7.0 or more (severity high or critical without a score).
func ExploitSignal(finding Finding) *string {
	if finding.KEV {
		value := Exploited

		return &value
	}

	severe := IsSerious(finding)
	if finding.CVSSScore != nil {
		severe = *finding.CVSSScore >= e21LikelyScore
	}
	if finding.EPSS != nil && *finding.EPSS >= e21LikelyEPSS && severe {
		value := Likely

		return &value
	}

	return nil
}

// IsRelevant is true for a finding that is not ignored, not a CPE-only OS
// match, and has an exploit signal, a serious severity, or a counted medium.
func IsRelevant(finding Finding, rules RelevanceRules) bool {
	return !IsCPEOnlyOSMatch(finding) &&
		(ExploitSignal(finding) != nil || IsSerious(finding) || e21IsCountedMedium(finding, rules.CountMedium)) &&
		rules.Ignores.Matches(finding) == nil
}

// IsCPEOnlyOSMatch is true for an OS package that Grype matched only by CPE.
func IsCPEOnlyOSMatch(finding Finding) bool {
	return strings.HasPrefix(strings.ToLower(finding.Namespace), "nvd:cpe") &&
		e21OSPackageTypes[strings.ToLower(finding.Type)]
}

// RelevantIDs are the IDs and aliases of the relevant findings, lowercase.
func RelevantIDs(findings []Finding, rules RelevanceRules) []string {
	ids := []string{}
	seen := map[string]bool{}
	for _, finding := range findings {
		if !IsRelevant(finding, rules) {
			continue
		}
		for _, id := range append([]string{finding.ID}, finding.Aliases...) {
			if id == "" {
				continue
			}
			lower := strings.ToLower(id)
			if !seen[lower] {
				seen[lower] = true
				ids = append(ids, lower)
			}
		}
	}

	return ids
}

// IsSerious reports whether the severity is critical or high.
func IsSerious(finding Finding) bool {
	return e21SeriousSeverities[strings.ToLower(finding.Severity)]
}

func e21IsCountedMedium(finding Finding, countMedium bool) bool {
	return strings.ToLower(finding.Severity) == "medium" &&
		(countMedium || (finding.EPSS != nil && *finding.EPSS >= e21LikelyEPSS))
}

// Ignore is one active or expired ignore row.
type Ignore struct {
	VulnerabilityID *string
	Package         *string
	CreatedAt       *time.Time
	ExpiresAt       *time.Time
}

// RelevanceRules decide relevance for one resource: its active ignores and the
// "Count medium problems" rule.
type RelevanceRules struct {
	Ignores     *IgnoreMatcher
	CountMedium bool
}

// WithAllMediums returns the same ignores with every medium counted.
func (r RelevanceRules) WithAllMediums() RelevanceRules {
	return RelevanceRules{Ignores: r.Ignores, CountMedium: true}
}

// IgnoreMatcher matches findings against the active ignores of one resource.
type IgnoreMatcher struct {
	byVulnerability map[string][]Ignore
	byPackage       map[string][]Ignore
	now             time.Time
}

// NewIgnoreMatcher indexes the ignores that have not expired at now.
func NewIgnoreMatcher(ignores []Ignore, now time.Time) *IgnoreMatcher {
	matcher := &IgnoreMatcher{
		byVulnerability: map[string][]Ignore{},
		byPackage:       map[string][]Ignore{},
		now:             now,
	}
	for _, ignore := range ignores {
		if ignore.ExpiresAt != nil && ignore.ExpiresAt.Before(now) {
			continue
		}
		if vulnerability := e21Normalize(ignore.VulnerabilityID); vulnerability != nil {
			matcher.byVulnerability[*vulnerability] = append(matcher.byVulnerability[*vulnerability], ignore)
		} else if pkg := e21NormalizePackage(ignore.Package); pkg != nil {
			matcher.byPackage[*pkg] = append(matcher.byPackage[*pkg], ignore)
		}
	}

	return matcher
}

// Matches returns the ignore that covers the finding, or nil.
func (m *IgnoreMatcher) Matches(finding Finding) *Ignore {
	if m == nil {
		return nil
	}

	exploitSignal := ExploitSignal(finding) != nil && !IsCPEOnlyOSMatch(finding)

	for _, candidate := range append([]string{finding.ID}, finding.Aliases...) {
		key := e21Normalize(&candidate)
		if key == nil {
			continue
		}
		for index := range m.byVulnerability[*key] {
			ignore := &m.byVulnerability[*key][index]
			pkg := e21NormalizePackage(ignore.Package)
			if (pkg == nil || *pkg == finding.Package) && m.applies(ignore, exploitSignal) {
				return ignore
			}
		}
	}

	for index := range m.byPackage[finding.Package] {
		ignore := &m.byPackage[finding.Package][index]
		if m.applies(ignore, exploitSignal) {
			return ignore
		}
	}

	return nil
}

// applies ends an ignore of a problem with an exploit signal 90 days after it
// was made, also when it was set to never end.
func (m *IgnoreMatcher) applies(ignore *Ignore, exploitSignal bool) bool {
	if !exploitSignal || ignore.CreatedAt == nil {
		return true
	}

	return !ignore.CreatedAt.Before(m.now.Add(-e21IgnoreSignalAge))
}

func e21Normalize(value *string) *string {
	if value == nil {
		return nil
	}
	text := strings.TrimSpace(*value)
	if text == "" {
		return nil
	}
	lower := strings.ToLower(text)

	return &lower
}

func e21NormalizePackage(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}

	return value
}
