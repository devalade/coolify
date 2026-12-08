package imagescan

import (
	"encoding/json"
	"sort"
	"strings"
)

const (
	e21SyftMaxBytes       = 10 * 1024 * 1024
	e21SyftMaxLicenses    = 32
	e21GrypeMaxBytes      = 10 * 1024 * 1024
	e21GrypeFindingsLimit = 5000
)

// SyftReport is the parsed package list of one syft SBOM.
type SyftReport struct {
	Packages  []Package
	Truncated bool
}

// GrypeReport is the parsed vulnerability report of one image.
type GrypeReport struct {
	Findings  []Finding
	Truncated bool
	EOL       *EOL
}

// EOL is the end-of-life distribution that Grype reports.
type EOL struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ParseSyft parses the NDJSON of the syft template. Rows without a package ID
// are skipped.
func ParseSyft(ndjson string, limit int) SyftReport {
	packages := []Package{}
	truncated := false

	if len(ndjson) > e21SyftMaxBytes {
		return SyftReport{Packages: packages, Truncated: true}
	}

	for _, line := range strings.Split(ndjson, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil || row == nil {
			continue
		}

		pkg, ok := e21SyftPackage(row)
		if !ok {
			continue
		}
		if len(packages) >= limit {
			truncated = true
			break
		}
		packages = append(packages, pkg)
	}

	return SyftReport{Packages: packages, Truncated: truncated}
}

func e21SyftPackage(row map[string]any) (Package, bool) {
	id := Clean(row["id"], 64)
	name := Clean(row["name"], 214)
	if id == "" || name == "" {
		return Package{}, false
	}

	licenses := []string{}
	for _, license := range e21Slice(row["licenses"]) {
		value := Clean(license, 128)
		if value != "" && len(licenses) < e21SyftMaxLicenses {
			licenses = append(licenses, value)
		}
	}

	return Package{
		ID:       id,
		Name:     name,
		Version:  Clean(row["version"], 128),
		Type:     Clean(row["type"], 32),
		Licenses: licenses,
		PURL:     Clean(row["purl"], 512),
		LayerID:  Clean(row["layer"], 80),
	}, true
}

// ParseGrype parses the NDJSON of the grype template. Over limit, the findings
// with an exploit signal are kept first, then the highest risk.
func ParseGrype(ndjson string, limit int) GrypeReport {
	findings := []Finding{}
	var eol *EOL

	if len(ndjson) > e21GrypeMaxBytes {
		return GrypeReport{Findings: findings, Truncated: true}
	}

	for _, line := range strings.Split(ndjson, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil || row == nil {
			continue
		}

		if _, hasEOL := row["eol"]; hasEOL {
			if _, hasID := row["id"]; !hasID {
				eol = e21EOL(row["eol"])
				continue
			}
		}

		if finding, ok := e21GrypeFinding(row); ok {
			findings = append(findings, finding)
		}
	}

	truncated := len(findings) > limit
	if truncated {
		findings = e21MostImportantFirst(findings)[:limit]
	}

	return GrypeReport{Findings: findings, Truncated: truncated, EOL: eol}
}

// e21MostImportantFirst orders KEV first, then likely to be exploited, then the
// highest risk; the report order breaks ties.
func e21MostImportantFirst(findings []Finding) []Finding {
	rank := func(finding Finding) int {
		signal := ExploitSignal(finding)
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
	indexes := make([]int, len(findings))
	for index := range findings {
		indexes[index] = index
	}
	sort.SliceStable(indexes, func(i, j int) bool {
		left, right := indexes[i], indexes[j]
		leftRank, rightRank := rank(findings[left]), rank(findings[right])
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		leftRisk, rightRisk := e21Risk(findings[left]), e21Risk(findings[right])
		if leftRisk != rightRisk {
			return leftRisk > rightRisk
		}

		return left < right
	})

	ordered := make([]Finding, len(findings))
	for position, index := range indexes {
		ordered[position] = findings[index]
	}

	return ordered
}

func e21Risk(finding Finding) float64 {
	if finding.Risk == nil {
		return 0
	}

	return *finding.Risk
}

func e21EOL(value any) *EOL {
	row, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	name := Clean(row["name"], 64)
	if name == "" {
		return nil
	}

	return &EOL{Name: name, Version: Clean(row["version"], 64)}
}

func e21GrypeFinding(row map[string]any) (Finding, bool) {
	id := Clean(row["id"], 256)
	if !e21ValidFindingID(id) {
		return Finding{}, false
	}

	severity := strings.ToLower(Clean(row["sev"], 16))
	if severity == "negligible" {
		severity = "low"
	}
	fixState := Clean(row["fix"], 32)
	fixVersions := e21Slice(row["fixv"])
	fixedIn := Clean(row["sugg"], 128)
	if fixedIn == "" && fixState == "fixed" && len(fixVersions) > 0 {
		fixedIn = Clean(fixVersions[0], 128)
	}

	aliases := []string{}
	seen := map[string]bool{}
	for _, related := range e21Slice(row["rel"]) {
		alias := Clean(related, 64)
		if alias == "" || alias == id || seen[alias] {
			continue
		}
		seen[alias] = true
		aliases = append(aliases, alias)
	}

	switch severity {
	case "critical", "high", "medium", "low":
	default:
		severity = "unknown"
	}

	pkg := Clean(row["pkg"], 214)
	version := Clean(row["ver"], 128)
	namespace := Clean(row["ns"], 128)
	var fixedInValue *string
	if fixedIn != "" {
		fixedInValue = &fixedIn
	}
	var description *string
	if text, ok := row["desc"].(string); ok {
		description = &text
	}
	var relatedDescription *string
	if text, ok := row["rdesc"].(string); ok {
		relatedDescription = &text
	}

	return Finding{
		ID:         id,
		Aliases:    aliases,
		Severity:   severity,
		Package:    pkg,
		Version:    version,
		Type:       Clean(row["type"], 32),
		ArtifactID: Clean(row["art"], 64),
		FixedIn:    fixedInValue,
		FixState:   fixState,
		KEV:        e21Bool(row["kev"]),
		EPSS:       e21OptionalFloat(row["epss"]),
		Risk:       e21OptionalFloat(row["risk"]),
		Summary:    Clean(row["desc"], 300),
		Layer:      "app",
		CVSSScore:  e21Score(row["cvss"], row["rcvss"], namespace),
		Title:      Title(description, relatedDescription, pkg, version, severity),
		DisplayID:  DisplayIDFor(id, aliases),
		Namespace:  namespace,
		MatchType:  Clean(row["mt"], 64),
	}, true
}

func e21ValidFindingID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for index, r := range id {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case index > 0 && (r == '.' || r == '_' || r == ':' || r == '-'):
		default:
			return false
		}
	}

	return true
}

// e21Score picks the base score of the finding's own source, then the NVD
// score of the finding or its first related vulnerability.
func e21Score(ownValue, relatedValue any, namespace string) *float64 {
	own := e21ScoreEntries(ownValue)
	related := e21ScoreEntries(relatedValue)
	isNVD := strings.HasPrefix(strings.ToLower(namespace), "nvd")

	first := own
	if !isNVD {
		first = make([]e21ScoreEntry, 0, len(own))
		for _, entry := range own {
			if !entry.NVD {
				first = append(first, entry)
			}
		}
	}
	second := make([]e21ScoreEntry, 0, len(own)+len(related))
	second = append(second, own...)
	second = append(second, related...)
	nvdEntries := make([]e21ScoreEntry, 0, len(second))
	for _, entry := range second {
		if entry.NVD {
			nvdEntries = append(nvdEntries, entry)
		}
	}

	for _, group := range [][]e21ScoreEntry{first, nvdEntries} {
		var best *e21ScoreEntry
		for index := range group {
			entry := group[index]
			if best == nil || entry.Version > best.Version || (entry.Version == best.Version && entry.NVD && !best.NVD) {
				best = &entry
			}
		}
		if best != nil {
			score := best.Score

			return &score
		}
	}

	return nil
}

type e21ScoreEntry struct {
	NVD     bool
	Version float64
	Score   float64
}

func e21ScoreEntries(value any) []e21ScoreEntry {
	result := []e21ScoreEntry{}
	for index, item := range e21Slice(value) {
		if index >= 32 {
			break
		}
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		score, ok := e21FloatValue(row["score"])
		if !ok {
			continue
		}
		version, ok := e21FloatValue(row["version"])
		if !ok {
			continue
		}
		if version < 3.0 || score <= 0 || score > 10 {
			continue
		}
		result = append(result, e21ScoreEntry{
			NVD:     strings.Contains(strings.ToLower(Clean(row["source"], 128)), "nvd"),
			Version: version,
			Score:   score,
		})
	}

	return result
}

func e21Slice(value any) []any {
	if items, ok := value.([]any); ok {
		return items
	}

	return nil
}
