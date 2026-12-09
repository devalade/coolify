package vulnerabilities

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/imagescan"
	"app/models"
)

func a19RulesFor(r *web.Request, teamID int64, resource a19Resource, owners []imagescan.E21dOwner) (map[string]a19LoadedRules, error) {
	cache := make(map[string]a19LoadedRules, len(owners))
	for _, owner := range owners {
		ignores, err := a19Ignores(r, teamID, owner)
		if err != nil {
			return nil, err
		}
		countMedium, err := a19CountMedium(r, teamID, resource, owner)
		if err != nil {
			return nil, err
		}
		matcher := make([]imagescan.Ignore, 0, len(ignores))
		for index := range ignores {
			matcher = append(matcher, imagescan.Ignore{
				VulnerabilityID: ignores[index].VulnerabilityID,
				Package:         ignores[index].Package,
				CreatedAt:       ignores[index].CreatedAt,
				ExpiresAt:       ignores[index].ExpiresAt,
			})
		}
		cache[owner.Key()] = a19LoadedRules{
			rules: imagescan.RelevanceRules{
				Ignores:     imagescan.NewIgnoreMatcher(matcher, time.Now().UTC()),
				CountMedium: countMedium,
			},
			ignores: ignores,
		}
	}

	return cache, nil
}

// a19Ignores loads the active ignores of the owner and of the whole team.
func a19Ignores(r *web.Request, teamID int64, owner imagescan.E21dOwner) ([]models.ImageScanIgnore, error) {
	now := time.Now().UTC()
	rows, err := model.Query[models.ImageScanIgnore]().
		WhereEq("team_id", teamID).
		WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
			return q.WhereNull("expires_at").OrWhereGt("expires_at", now)
		}).
		WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
			return q.WhereNull("resource_type").
				OrWhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
					return q.WhereEq("resource_type", owner.MorphType).WhereEq("resource_id", a19NumericID(owner.ID))
				})
		}).
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the image scan ignores of team %d: %w", teamID, err)
	}

	return rows, nil
}

// a19CountMedium resolves the "Count medium problems" rule through the
// instance, team, server, and app rows.
func a19CountMedium(r *web.Request, teamID int64, resource a19Resource, owner imagescan.E21dOwner) (bool, error) {
	resolved := false
	apply := func(row *models.ImageScanPolicy) {
		if row != nil && row.CountMedium != nil {
			resolved = *row.CountMedium
		}
	}

	instance, err := a19PolicyRow(r, nil, nil)
	if err != nil {
		return false, err
	}
	apply(instance)
	team, err := a19PolicyRow(r, a19StringPointer(`App\Models\Team`), &teamID)
	if err != nil {
		return false, err
	}
	apply(team)
	if resource.Server != nil {
		serverID := resource.Server.ID
		server, err := a19PolicyRow(r, a19StringPointer(`App\Models\Server`), &serverID)
		if err != nil {
			return false, err
		}
		apply(server)
	}
	if owner.IsApplication() {
		applicationID := a19NumericID(owner.ID)
		application, err := a19PolicyRow(r, a19StringPointer(`App\Models\Application`), &applicationID)
		if err != nil {
			return false, err
		}
		apply(application)
	}

	return resolved, nil
}

func a19PolicyRow(r *web.Request, scopeType *string, scopeID *int64) (*models.ImageScanPolicy, error) {
	query := model.Query[models.ImageScanPolicy]()
	if scopeType == nil {
		query = query.WhereNull("scope_type").OrderBy("id")
	} else {
		query = query.WhereEq("scope_type", *scopeType).WhereEq("scope_id", *scopeID)
	}
	row, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the image scan policy: %w", err)
	}

	return &row, nil
}

func a19StringPointer(value string) *string {
	return &value
}

// a19Findings are the current findings of every scan, worst first.
func a19Findings(scans []models.ImageScan, owners []imagescan.E21dOwner, rules map[string]a19LoadedRules) ([]map[string]any, error) {
	rows := []map[string]any{}
	for index := range scans {
		scan := &scans[index]
		owner, found := a19OwnerOfScan(owners, scan)
		if !found {
			continue
		}
		loaded := rules[owner.Key()]
		actions := imagescan.E21dActionsForScan(scan, owner, loaded.rules)

		for _, finding := range imagescan.E21dFindings(scan) {
			ignore := loaded.rules.Ignores.Matches(finding)
			state := "no_fix"
			if ignore != nil {
				state = "ignored"
			} else if _, fixed := actions.ByFinding[finding.ID]; fixed || (finding.FixState == "fixed" && finding.FixedIn != nil && *finding.FixedIn != "") {
				state = "fixed"
			}
			row := a19Finding(finding, state, a19IgnoreDetails(loaded.ignores, ignore))
			row["image_ref"] = scan.ImageRef
			row["owner_uuid"] = owner.UUID
			rows = append(rows, row)
		}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		left, right := rows[i], rows[j]
		leftKEV, _ := left["kev"].(bool)
		rightKEV, _ := right["kev"].(bool)
		if leftKEV != rightKEV {
			return leftKEV
		}
		leftSeverity, _ := left["severity"].(string)
		rightSeverity, _ := right["severity"].(string)
		if a19SeverityRank[leftSeverity] != a19SeverityRank[rightSeverity] {
			return a19SeverityRank[leftSeverity] > a19SeverityRank[rightSeverity]
		}

		return a19Risk(left) > a19Risk(right)
	})

	return rows, nil
}

func a19Risk(row map[string]any) float64 {
	if risk, ok := row["risk"].(*float64); ok && risk != nil {
		return *risk
	}

	return 0
}

// a19IgnoreDetails finds the row of a matched ignore, so the finding reports
// the reason it was ignored.
func a19IgnoreDetails(rows []models.ImageScanIgnore, matched *imagescan.Ignore) *models.ImageScanIgnore {
	if matched == nil {
		return nil
	}
	for index := range rows {
		row := &rows[index]
		if !a19SameString(row.VulnerabilityID, matched.VulnerabilityID) || !a19SameString(row.Package, matched.Package) {
			continue
		}
		if !a19SameTime(row.CreatedAt, matched.CreatedAt) || !a19SameTime(row.ExpiresAt, matched.ExpiresAt) {
			continue
		}

		return row
	}

	return nil
}

func a19SameString(first, second *string) bool {
	if first == nil || second == nil {
		return first == second
	}

	return *first == *second
}

func a19SameTime(first, second *time.Time) bool {
	if first == nil || second == nil {
		return first == second
	}

	return first.Equal(*second)
}

// a19Finding is one finding in the shape of the resource page.
func a19Finding(finding imagescan.Finding, state string, ignore *models.ImageScanIgnore) map[string]any {
	aliases := finding.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	var ignoreData any
	if ignore != nil {
		ignoreData = map[string]any{
			"reason":     ignore.Reason,
			"expires_at": a19Time(ignore.ExpiresAt),
			"team_wide":  ignore.ResourceType == nil,
		}
	}

	return map[string]any{
		"id":           finding.ID,
		"display_id":   finding.DisplayID,
		"aliases":      aliases,
		"title":        finding.Title,
		"severity":     imagescan.E21dSeverityOf(finding),
		"package":      finding.Package,
		"version":      finding.Version,
		"package_type": finding.Type,
		"fixed_in":     finding.FixedIn,
		"state":        state,
		"ignore":       ignoreData,
		"kev":          finding.KEV,
		"epss":         finding.EPSS,
		"risk":         finding.Risk,
		"cvss_score":   finding.CVSSScore,
		"advisory_url": imagescan.E21dAdvisoryURL(finding.DisplayID),
	}
}

// filterFindings applies the query filters to the rows.
func filterFindings(rows []map[string]any, filter a19ShowFilterValues) []map[string]any {
	kept := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		state, _ := row["state"].(string)
		severity, _ := row["severity"].(string)
		imageRef, _ := row["image_ref"].(string)
		if len(filter.states) > 0 && !contains(filter.states, state) {
			continue
		}
		if len(filter.severities) > 0 && !contains(filter.severities, severity) {
			continue
		}
		if filter.image != "" && imageRef != filter.image {
			continue
		}
		if filter.search != "" && !a19RowMatchesSearch(row, filter.search) {
			continue
		}
		kept = append(kept, row)
	}

	return kept
}

func a19RowMatchesSearch(row map[string]any, search string) bool {
	values := make([]string, 0, 4)
	for _, key := range []string{"id", "package", "version"} {
		if value, ok := row[key].(string); ok {
			values = append(values, value)
		}
	}
	if aliases, ok := row["aliases"].([]string); ok {
		values = append(values, aliases...)
	}

	return strings.Contains(strings.ToLower(strings.Join(values, " ")), search)
}

type a19ShowFilterValues struct {
	states     []string
	severities []string
	image      string
	search     string
	page       int
	perPage    int
}

// a19ShowFilters validates the query of a resource security page.
func a19ShowFilters(r *web.Request) (a19ShowFilterValues, *web.Response) {
	query := r.URL.Query()
	fields := map[string][]string{}
	values := a19ShowFilterValues{page: 1, perPage: 50}

	if raw, present := a19Value(query, "image"); present && utf8.RuneCountInString(raw) > 1000 {
		fields["image"] = []string{"The image field must not be greater than 1000 characters."}
	} else {
		values.image = strings.TrimSpace(raw)
	}
	if raw, present := a19Value(query, "search"); present {
		if utf8.RuneCountInString(raw) > 200 {
			fields["search"] = []string{"The search field must not be greater than 200 characters."}
		} else {
			values.search = strings.ToLower(strings.TrimSpace(raw))
		}
	}
	if raw, present := a19Value(query, "page"); present {
		number, err := strconv.Atoi(raw)
		switch {
		case err != nil:
			fields["page"] = []string{"The page field must be an integer."}
		case number < 1:
			fields["page"] = []string{"The page field must be at least 1."}
		default:
			values.page = number
		}
	}
	if raw, present := a19Value(query, "per_page"); present {
		number, err := strconv.Atoi(raw)
		switch {
		case err != nil:
			fields["per_page"] = []string{"The per page field must be an integer."}
		case number < 1:
			fields["per_page"] = []string{"The per page field must be at least 1."}
		case number > 200:
			fields["per_page"] = []string{"The per page field must not be greater than 200."}
		default:
			values.perPage = number
		}
	}
	if len(fields) > 0 {
		return values, apiresponse.A19ValidationFailed(fields)
	}

	states, failure := a19ListParameter(r, "state", a19FindingStates)
	if failure != nil {
		return values, failure
	}
	severities, failure := a19ListParameter(r, "severity", []string{"critical", "high", "medium", "low", "unknown"})
	if failure != nil {
		return values, failure
	}
	values.states = states
	values.severities = severities

	return values, nil
}

func a19Value(values map[string][]string, key string) (string, bool) {
	raw, present := values[key]
	if !present || len(raw) == 0 {
		return "", false
	}

	return raw[0], true
}
