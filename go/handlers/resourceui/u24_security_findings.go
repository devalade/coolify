package resourceui

import (
	"crypto/md5"
	"fmt"
	"sort"
	"strings"
	"time"

	"app/internal/imagescan"
	"app/models"
)

// u24Row is one finding of a current scan with its fix state and the ignore
// that covers it.
type u24Row struct {
	Key                 string
	Scan                string
	Finding             imagescan.Finding
	State               string
	Ignore              *models.ImageScanIgnore
	Image               string
	Owner               string
	Base                *string
	NeverAllowed        bool
	PackageNeverAllowed bool
}

type u24IgnoreView struct {
	Reason string  `json:"reason"`
	Until  *string `json:"until"`
}

// u24FindingJSON is one finding row of the table.
type u24FindingJSON struct {
	Key          string         `json:"key"`
	ID           string         `json:"id"`
	URL          *string        `json:"url"`
	Package      string         `json:"package"`
	Version      string         `json:"version"`
	FixedIn      *string        `json:"fixedIn"`
	Severity     string         `json:"severity"`
	KEV          bool           `json:"kev"`
	Summary      string         `json:"summary"`
	Likelihood   *string        `json:"likelihood"`
	Aliases      []u24Alias     `json:"aliases"`
	Base         *string        `json:"base"`
	Ignore       *u24IgnoreView `json:"ignore"`
	Image        string         `json:"image"`
	Owner        string         `json:"owner"`
	NeverAllowed bool           `json:"neverAllowed"`
}

type u24Alias struct {
	ID  string  `json:"id"`
	URL *string `json:"url"`
}

// u24Group is one row of the By package view.
type u24Group struct {
	Key          string           `json:"key"`
	Package      string           `json:"package"`
	Version      string           `json:"version"`
	Type         string           `json:"type"`
	Image        string           `json:"image"`
	Owner        string           `json:"owner"`
	Severity     string           `json:"severity"`
	KEV          bool             `json:"kev"`
	NeverAllowed bool             `json:"neverAllowed"`
	Fixed        *string          `json:"fixed"`
	Count        int              `json:"count"`
	Rows         []u24FindingJSON `json:"rows"`
}

// u24FindingsView is the findings table of the page.
type u24FindingsView struct {
	Findings     []u24FindingJSON  `json:"findings"`
	Groups       []u24Group        `json:"groups"`
	Grouped      bool              `json:"grouped"`
	Total        int               `json:"total"`
	Page         int               `json:"page"`
	PerPage      int               `json:"perPage"`
	LastPage     int               `json:"lastPage"`
	FindingCount int               `json:"findingCount"`
	ShownCount   int               `json:"shownCount"`
	StateCounts  map[string]int    `json:"stateCounts"`
	FixStates    map[string]string `json:"fixStates"`
	IgnoredCount int               `json:"ignoredCount"`
	ImageOptions []string          `json:"imageOptions"`
	ShowsImage   bool              `json:"showsImage"`
	HasFilters   bool              `json:"hasFilters"`
	Severities   []string          `json:"severityOptions"`
}

// u24AllRows reads one row per finding of the current scans.
func (c *u24Context) allRows() []u24Row {
	rows := []u24Row{}
	for index := range c.scans {
		scan := &c.scans[index]
		owner, found := c.ownerOfScan(scan)
		if !found {
			continue
		}
		rules := c.rules[owner.Key()]
		actions := imagescan.E21dActionsForScan(scan, owner, rules)
		baseIDs := u24BaseIDs(scan)
		for position, finding := range imagescan.E21dFindings(scan) {
			ignore := rules.Ignores.Matches(finding)
			state := "no_fix"
			switch {
			case ignore != nil:
				state = "ignored"
			case u24Fixed(finding, actions):
				state = "fixed"
			}
			var base *string
			if len(baseIDs) > 0 && scan.BaseImageRef != nil {
				for _, id := range append([]string{finding.ID}, finding.Aliases...) {
					if baseIDs[strings.ToLower(id)] {
						value := *scan.BaseImageRef
						base = &value

						break
					}
				}
			}
			rows = append(rows, u24Row{
				Key:     fmt.Sprintf("%s-%d", scan.UUID, position),
				Scan:    scan.UUID,
				Finding: finding,
				State:   state,
				Ignore:  u24IgnoreDetails(c.ignores[owner.Key()], ignore),
				Image:   scan.ImageRef,
				Owner:   owner.UUID,
				Base:    base,
			})
		}
	}

	// The ignore modal offers "Never" only when no finding the ignore would
	// match has an exploit signal.
	signalIDs := map[string]bool{}
	signalPackages := map[string]bool{}
	for _, row := range rows {
		if !u24HasExploitSignal(row.Finding) {
			continue
		}
		for _, id := range append([]string{row.Finding.ID}, row.Finding.Aliases...) {
			signalIDs[row.Owner+"\x00"+strings.ToLower(id)] = true
		}
		signalPackages[row.Owner+"\x00"+row.Finding.Package] = true
	}
	for index := range rows {
		rows[index].NeverAllowed = !signalIDs[rows[index].Owner+"\x00"+strings.ToLower(rows[index].Finding.ID)]
		rows[index].PackageNeverAllowed = !signalPackages[rows[index].Owner+"\x00"+rows[index].Finding.Package]
	}

	return rows
}

func u24Fixed(finding imagescan.Finding, actions imagescan.E21dActionsResult) bool {
	if _, fixed := actions.ByFinding[finding.ID]; fixed {
		return true
	}

	return finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != ""
}

// u24HasExploitSignal is a finding whose ignore must expire (spec 15.2).
func u24HasExploitSignal(finding imagescan.Finding) bool {
	return imagescan.ExploitSignal(finding) != nil && !imagescan.IsCPEOnlyOSMatch(finding)
}

// u24BaseIDs are the IDs of the findings that the current base image of a
// Dockerfile build has too, from the last base check.
func u24BaseIDs(scan *models.ImageScan) map[string]bool {
	ids := map[string]bool{}
	if scan.BaseImageRef == nil || *scan.BaseImageRef == "" || scan.Candidates == nil {
		return ids
	}
	candidates, ok := scan.Candidates.V.(map[string]any)
	if !ok {
		return ids
	}
	base, ok := candidates["base"].(map[string]any)
	if !ok {
		return ids
	}
	if image, _ := base["image"].(string); image != *scan.BaseImageRef {
		return ids
	}
	list, _ := base["attributable_ids"].([]any)
	for _, item := range list {
		if id, ok := item.(string); ok && id != "" {
			ids[strings.ToLower(id)] = true
		}
	}

	return ids
}

// u24IgnoreDetails finds the ignore row that a matcher result stands for.
func u24IgnoreDetails(rows []models.ImageScanIgnore, matched *imagescan.Ignore) *models.ImageScanIgnore {
	if matched == nil {
		return nil
	}
	for index := range rows {
		row := &rows[index]
		if !u24SameString(row.VulnerabilityID, matched.VulnerabilityID) || !u24SameString(row.Package, matched.Package) {
			continue
		}
		if !u24SameTime(row.CreatedAt, matched.CreatedAt) || !u24SameTime(row.ExpiresAt, matched.ExpiresAt) {
			continue
		}

		return row
	}

	return nil
}

func u24SameString(first, second *string) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}

	return *first == *second
}

func u24SameTime(first, second *time.Time) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}

	return first.Equal(*second)
}

// filter applies the search, severity, and image filters of the page.
func (q u24Query) filter(rows []u24Row) []u24Row {
	search := strings.ToLower(q.Search)
	result := make([]u24Row, 0, len(rows))
	for _, row := range rows {
		finding := row.Finding
		if len(q.Severities) > 0 && !u24Contains(q.Severities, imagescan.E21dSeverityOf(finding)) {
			continue
		}
		if len(q.Images) > 0 && !u24Contains(q.Images, row.Image) {
			continue
		}
		if search != "" {
			haystack := strings.ToLower(strings.Join(append(append([]string{finding.ID}, finding.Aliases...), finding.Package, finding.Version), " "))
			if !strings.Contains(haystack, search) {
				continue
			}
		}
		result = append(result, row)
	}

	return result
}

// shown are the findings the list shows on all its pages: the ignored ones, or
// the current fix state, with the filters, worst first.
func (c *u24Context) shown(query u24Query, all []u24Row) []u24Row {
	rows := make([]u24Row, 0, len(all))
	for _, row := range all {
		if query.ShowIgnored {
			if row.Ignore != nil {
				rows = append(rows, row)
			}

			continue
		}
		if row.Ignore == nil && row.State == query.FixState {
			rows = append(rows, row)
		}
	}
	rows = query.filter(rows)
	sort.SliceStable(rows, func(i, j int) bool {
		left, right := rows[i].Finding, rows[j].Finding
		if left.KEV != right.KEV {
			return left.KEV
		}
		leftRank, rightRank := u24SeverityRank[imagescan.E21dSeverityOf(left)], u24SeverityRank[imagescan.E21dSeverityOf(right)]
		if leftRank != rightRank {
			return leftRank > rightRank
		}

		return u24Risk(left) > u24Risk(right)
	})

	return rows
}

func u24Risk(finding imagescan.Finding) float64 {
	if finding.Risk == nil {
		return 0
	}

	return *finding.Risk
}

func u24RowJSON(row u24Row) u24FindingJSON {
	finding := row.Finding
	aliases := []u24Alias{}
	for _, alias := range finding.Aliases {
		if alias != finding.ID && imagescan.E21dIsAdvisoryID(alias) {
			aliases = append(aliases, u24Alias{ID: alias, URL: imagescan.E21dAdvisoryURL(alias)})
		}
	}
	item := u24FindingJSON{
		Key: row.Key, ID: finding.ID, URL: imagescan.E21dAdvisoryURL(finding.ID), Package: finding.Package,
		Version: finding.Version, FixedIn: finding.FixedIn, Severity: imagescan.E21dSeverityOf(finding), KEV: finding.KEV,
		Summary: finding.Summary, Likelihood: imagescan.E21dExploitLikelihood(finding.EPSS), Aliases: aliases,
		Base: row.Base, Image: row.Image, Owner: row.Owner, NeverAllowed: row.NeverAllowed,
	}
	if row.Ignore != nil {
		view := &u24IgnoreView{Reason: row.Ignore.Reason}
		if row.Ignore.ExpiresAt != nil {
			until := row.Ignore.ExpiresAt.UTC().Format(time.RFC3339)
			view.Until = &until
		}
		item.Ignore = view
	}

	return item
}

// groups are the rows of the By package view: one per package version of an
// image, worst first.
func u24Groups(rows []u24Row) []u24Group {
	order := []string{}
	groups := map[string]*u24Group{}
	fixed := map[string][]string{}
	for _, row := range rows {
		finding := row.Finding
		key := fmt.Sprintf("%x", md5.Sum([]byte(row.Owner+"\x00"+row.Image+"\x00"+finding.Package+"\x00"+finding.Version)))
		group, ok := groups[key]
		if !ok {
			group = &u24Group{
				Key: key, Package: finding.Package, Version: finding.Version, Type: finding.Type, Image: row.Image,
				Owner: row.Owner, Severity: "unknown", NeverAllowed: row.PackageNeverAllowed, Rows: []u24FindingJSON{},
			}
			groups[key] = group
			order = append(order, key)
		}
		group.Rows = append(group.Rows, u24RowJSON(row))
		group.KEV = group.KEV || finding.KEV
		if severity := imagescan.E21dSeverityOf(finding); u24SeverityRank[severity] > u24SeverityRank[group.Severity] {
			group.Severity = severity
		}
		if finding.FixedIn != nil && *finding.FixedIn != "" && !u24Contains(fixed[key], *finding.FixedIn) {
			fixed[key] = append(fixed[key], *finding.FixedIn)
		}
	}
	result := make([]u24Group, 0, len(order))
	for _, key := range order {
		group := groups[key]
		group.Count = len(group.Rows)
		versions := fixed[key]
		sort.SliceStable(versions, func(i, j int) bool { return imagescan.U24VersionCompare(versions[i], versions[j]) > 0 })
		if len(versions) > 0 {
			group.Fixed = &versions[0]
		}
		result = append(result, *group)
	}
	sort.SliceStable(result, func(i, j int) bool {
		left, right := result[i], result[j]
		if left.KEV != right.KEV {
			return left.KEV
		}
		if u24SeverityRank[left.Severity] != u24SeverityRank[right.Severity] {
			return u24SeverityRank[left.Severity] > u24SeverityRank[right.Severity]
		}
		if left.Count != right.Count {
			return left.Count > right.Count
		}

		return left.Package < right.Package
	})

	return result
}

// u24BuildFindings is the findings table of the page.
func u24BuildFindings(c *u24Context, query u24Query) (*u24FindingsView, error) {
	all := c.allRows()
	active := make([]u24Row, 0, len(all))
	for _, row := range all {
		if row.Ignore == nil {
			active = append(active, row)
		}
	}
	counts := map[string]int{"fixed": 0, "no_fix": 0}
	for _, row := range query.filter(active) {
		counts[row.State]++
	}
	listed := c.shown(query, all)
	grouped := !query.ShowIgnored && query.View == "package"
	var groups []u24Group
	total := len(listed)
	if grouped {
		groups = u24Groups(listed)
		total = len(groups)
	}
	lastPage := (total + query.PerPage - 1) / query.PerPage
	if lastPage < 1 {
		lastPage = 1
	}
	page := query.Page
	if page < 1 {
		page = 1
	}
	if page > lastPage {
		page = lastPage
	}
	from := (page - 1) * query.PerPage
	to := from + query.PerPage
	if to > total {
		to = total
	}

	view := &u24FindingsView{
		Findings: []u24FindingJSON{}, Groups: []u24Group{}, Grouped: grouped, Total: total, Page: page, PerPage: query.PerPage,
		LastPage: lastPage, FindingCount: len(active), ShownCount: len(listed), StateCounts: counts, FixStates: u24FixStates,
		IgnoredCount: len(all) - len(active), ImageOptions: []string{}, Severities: u24Severities,
		HasFilters: len(query.Severities) > 0 || len(query.Images) > 0 || query.Search != "",
	}
	images := c.imageOptions()
	if len(images) > 1 {
		view.ImageOptions = images
		view.ShowsImage = true
	}
	if grouped {
		view.Groups = groups[from:to]
	} else {
		for _, row := range listed[from:to] {
			view.Findings = append(view.Findings, u24RowJSON(row))
		}
	}

	return view, nil
}
