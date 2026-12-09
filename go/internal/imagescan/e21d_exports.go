package imagescan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// E21dExportCells are cell values for exported tables.
type E21dExportCells struct{}

var e21dFormulaPrefixes = []string{"=", "+", "-", "@", "\t", "\r"}

// Markdown makes a cell that cannot break a table.
func (E21dExportCells) Markdown(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "|", `\|`)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")

	return value
}

// CSV makes a cell that a spreadsheet does not run as a formula.
func (E21dExportCells) CSV(value any) string {
	text := ""
	switch typed := value.(type) {
	case nil:
		text = ""
	case bool:
		if typed {
			text = "yes"
		} else {
			text = "no"
		}
	case float64:
		text = e21FormatFloat(typed)
	case float32:
		text = e21FormatFloat(float64(typed))
	case int:
		text = e21Itoa(typed)
	default:
		if converted, ok := e21dStringValue(typed); ok {
			text = converted
		}
	}
	if text != "" && containsString(e21dFormulaPrefixes, text[:1]) {
		return "'" + text
	}

	return text
}

// CSVDocument writes a header and rows the way PHP's fputcsv does.
func (E21dExportCells) CSVDocument(header []string, rows [][]any) string {
	var buffer bytes.Buffer
	e21dWriteCSVRow(&buffer, header)
	for _, row := range rows {
		values := make([]string, 0, len(row))
		for _, cell := range row {
			values = append(values, (E21dExportCells{}).CSV(cell))
		}
		e21dWriteCSVRow(&buffer, values)
	}

	return buffer.String()
}

// e21dWriteCSVRow mirrors fputcsv with an empty escape: a field is quoted when
// it holds a delimiter, a quote, a newline, a carriage return, a tab, or a
// space.
func e21dWriteCSVRow(buffer *bytes.Buffer, values []string) {
	for index, value := range values {
		if index > 0 {
			buffer.WriteByte(',')
		}
		quoted := strings.ContainsAny(value, ",\"\n\r\t ")
		if !quoted {
			buffer.WriteString(value)

			continue
		}
		buffer.WriteByte('"')
		buffer.WriteString(strings.ReplaceAll(value, `"`, `""`))
		buffer.WriteByte('"')
	}
	buffer.WriteByte('\n')
}

// MarkdownTable is a titled Markdown table of cells that are Markdown already.
func (E21dExportCells) MarkdownTable(title string, header []string, rows [][]string) string {
	lines := []string{
		"**" + (E21dExportCells{}).Markdown(title) + "**",
		"",
		"| " + strings.Join(header, " | ") + " |",
		"|" + strings.Repeat(" --- |", len(header)),
	}
	for _, row := range rows {
		lines = append(lines, "| "+strings.Join(row, " | ")+" |")
	}

	return strings.Join(lines, "\n") + "\n"
}

// MarkdownLink is a link, or plain text without a URL.
func (E21dExportCells) MarkdownLink(text string, url *string) string {
	cells := E21dExportCells{}
	if url == nil || *url == "" {
		return cells.Markdown(text)
	}
	escaped := strings.NewReplacer("[", `\[`, "]", `\]`).Replace(cells.Markdown(text))
	target := strings.NewReplacer(" ", "%20", ")", "%29").Replace(*url)

	return "[" + escaped + "](" + target + ")"
}

// E21dExportRow is one finding of a findings export.
type E21dExportRow struct {
	Finding Finding
	State   string
	Ignore  *E21dIgnoreView
	Image   string
	ID      *string
}

// E21dIgnoreView is the ignore that covers an exported finding.
type E21dIgnoreView struct {
	Reason    string
	ExpiresAt *time.Time
}

// FindingsExportMarkdown is a Markdown table for an issue, a pull request, or a
// chat.
func FindingsExportMarkdown(title string, rows []E21dExportRow, withImage, ignored bool) string {
	cells := E21dExportCells{}
	header := []string{"ID", "Severity", "Package", "Version", "Fixed in"}
	if withImage {
		header = append(header, "Image")
	}
	if ignored {
		header = append(header, "Ignored because")
	}

	lines := make([][]string, 0, len(rows))
	for _, row := range rows {
		finding := row.Finding
		id := e21dExportID(row)
		line := []string{
			cells.MarkdownLink(id, E21dAdvisoryURL(id)),
			e21dExportSeverity(finding),
			cells.Markdown(finding.Package),
			cells.Markdown(finding.Version),
			cells.Markdown(e21dStr(finding.FixedIn)),
		}
		if finding.KEV {
			line[1] += ", known exploited"
		}
		if withImage {
			line = append(line, cells.Markdown(row.Image))
		}
		if ignored {
			reason := ""
			if row.Ignore != nil {
				reason = row.Ignore.Reason
			}
			line = append(line, cells.Markdown(reason))
		}
		lines = append(lines, line)
	}

	return cells.MarkdownTable(title, header, lines)
}

// FindingsExportIDs are the finding IDs, once each, one per line.
func FindingsExportIDs(rows []E21dExportRow) string {
	ids := []string{}
	for _, row := range rows {
		id := e21dExportID(row)
		if !containsString(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}

	return strings.Join(ids, "\n") + "\n"
}

// FindingsExportCSV writes the findings as a CSV document.
func FindingsExportCSV(rows []E21dExportRow, stateLabels map[string]string) string {
	entries := e21dExportEntries(rows, stateLabels)
	header := []string{"id", "severity", "known_exploited", "package", "version", "fixed_in", "package_type", "image", "fix_state", "epss", "cvss", "aliases", "ignored_reason", "ignored_until", "url", "summary"}
	table := make([][]any, 0, len(entries))
	for _, entry := range entries {
		aliases, _ := entry["aliases"].([]any)
		ignoredReason := any(nil)
		ignoredUntil := any(nil)
		if ignored, ok := entry["ignored"].(map[string]any); ok {
			ignoredReason = ignored["reason"]
			ignoredUntil = ignored["until"]
		}
		table = append(table, []any{
			entry["id"], entry["severity"], entry["known_exploited"], entry["package"], entry["version"], entry["fixed_in"],
			entry["package_type"], entry["image"], entry["fix_state"], entry["epss"], entry["cvss"], strings.Join(e21dStrings(aliases), " "),
			ignoredReason, ignoredUntil, entry["url"], entry["summary"],
		})
	}

	return (E21dExportCells{}).CSVDocument(header, table)
}

// FindingsExportJSON writes the findings as pretty JSON.
func FindingsExportJSON(resource map[string]any, rows []E21dExportRow, stateLabels map[string]string, now time.Time) (string, error) {
	document := map[string]any{
		"resource":    resource,
		"exported_at": e21dTimeString(&now),
		"count":       len(rows),
		"findings":    e21dExportEntries(rows, stateLabels),
	}
	encoded, err := e21dJSON(document)
	if err != nil {
		return "", err
	}

	return encoded + "\n", nil
}

func e21dExportEntries(rows []E21dExportRow, stateLabels map[string]string) []map[string]any {
	entries := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		finding := row.Finding
		id := e21dExportID(row)
		aliases := []any{}
		seen := map[string]bool{id: true}
		for _, alias := range append([]string{finding.ID}, finding.Aliases...) {
			if alias == "" || seen[alias] {
				continue
			}
			seen[alias] = true
			aliases = append(aliases, alias)
		}
		var fixedIn any
		if finding.FixedIn != nil && *finding.FixedIn != "" {
			fixedIn = *finding.FixedIn
		}
		state := row.State
		if label, ok := stateLabels[row.State]; ok {
			state = label
		}
		entries = append(entries, map[string]any{
			"id":              id,
			"aliases":         aliases,
			"severity":        e21dExportSeverity(finding),
			"known_exploited": finding.KEV,
			"package":         finding.Package,
			"version":         finding.Version,
			"fixed_in":        fixedIn,
			"package_type":    finding.Type,
			"image":           row.Image,
			"fix_state":       state,
			"epss":            e21dOptionalFloat(finding.EPSS),
			"cvss":            e21dOptionalFloat(finding.CVSSScore),
			"url":             e21dOptionalString(E21dAdvisoryURL(id)),
			"summary":         finding.Summary,
			"ignored":         e21dIgnoreJSON(row.Ignore),
		})
	}

	return entries
}

func e21dIgnoreJSON(ignore *E21dIgnoreView) any {
	if ignore == nil {
		return nil
	}
	var until any
	if ignore.ExpiresAt != nil {
		until = ignore.ExpiresAt.Format("2006-01-02")
	}
	value := map[string]any{"reason": ignore.Reason, "until": until}

	return value
}

func e21dStrings(values []any) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := e21dStringValue(value); ok {
			result = append(result, text)
		}
	}

	return result
}

func e21dExportID(row E21dExportRow) string {
	if row.ID != nil {
		return *row.ID
	}

	return row.Finding.ID
}

func e21dExportSeverity(finding Finding) string {
	severity := strings.ToLower(finding.Severity)
	switch severity {
	case "critical", "high", "medium", "low":
		return strings.ToUpper(severity[:1]) + severity[1:]
	default:
		return "Unknown"
	}
}

// FleetExportEntries are the resources of the team page as export rows.
func FleetExportEntries(rows []E21dFleetEntry, searching bool, stateLabels map[string]string, now time.Time) []map[string]any {
	entries := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		checkedAt := row.Security.CheckedAt
		if checkedAt == nil {
			checkedAt = row.ScansCheckedAt
		}
		values := map[string]any{
			"resource":    row.ResourceName,
			"type":        row.ResourceType,
			"project":     e21dOptionalString(row.Project),
			"environment": e21dOptionalString(row.Environment),
			"server":      e21dOptionalString(row.Server),
			"status":      E21dStatusLabel(row.Security.Status),
		}
		if searching {
			if row.Match != nil {
				state := row.Match.State
				if label, ok := stateLabels[state]; ok {
					state = label
				}
				severity := row.Match.Severity
				if severity != "" {
					severity = strings.ToUpper(severity[:1]) + severity[1:]
				}
				values["match_id"] = row.Match.ID
				values["severity"] = severity
				values["package"] = row.Match.Package
				values["version"] = row.Match.Version
				values["state"] = state
				values["fixed_in"] = e21dOptionalString(row.Match.FixedIn)
				values["other_matches"] = row.Match.More
			}
		} else {
			values["action"] = e21dActionText(row.Security, now)
			values["images"] = e21dOptionalString(E21dImagesLine(row.Security, row.Images))
		}
		values["checked_at"] = e21dTimeString(checkedAt)
		values["url"] = e21dOptionalString(row.Link)
		entries = append(entries, values)
	}

	return entries
}

// E21dFleetEntry is one resource of the team page.
type E21dFleetEntry struct {
	ResourceName   string
	ResourceType   string
	Project        *string
	Environment    *string
	Server         *string
	Security       ResourceSecurity
	ScansCheckedAt *time.Time
	Link           *string
	Images         E21dImageCounts
	Match          *E21dFleetMatch
}

// E21dFleetMatch is the best match of a resource while the page searches.
type E21dFleetMatch struct {
	ID       string
	Severity string
	Package  string
	Version  string
	State    string
	FixedIn  *string
	More     int
}

func e21dActionText(security ResourceSecurity, now time.Time) any {
	action := E21dTeamAction(security, now)
	if action == nil {
		return nil
	}

	return action["text"]
}

// FleetExportMarkdown is a Markdown table of the team page.
func FleetExportMarkdown(title string, entries []map[string]any, searching bool) string {
	header := []string{"Resource", "Project / Environment", "Server", "Status", "Action"}
	if searching {
		header = []string{"Resource", "Project / Environment", "Server", "Match", "State"}
	}
	cells := E21dExportCells{}
	rows := make([][]string, 0, len(entries))
	for _, entry := range entries {
		project := e21dStrFrom(entry["project"])
		environment := e21dStrFrom(entry["environment"])
		projectLine := strings.Trim(project+" / "+environment, " /")
		if searching {
			matchID := e21dStrFrom(entry["match_id"])
			severity := e21dStrFrom(entry["severity"])
			pkg := e21dStrFrom(entry["package"])
			version := e21dStrFrom(entry["version"])
			more := e21dInt(entry["other_matches"])
			matchText := matchID + " (" + severity + ") " + pkg + " " + version
			if more > 0 {
				matchText += fmt.Sprintf(", +%d more", more)
			}
			state := e21dStrFrom(entry["state"])
			if fixedIn := e21dStrFrom(entry["fixed_in"]); fixedIn != "" {
				state += " → " + fixedIn
			}
			rows = append(rows, []string{
				cells.MarkdownLink(e21dStrFrom(entry["resource"]), e21dPtrFrom(entry["url"])),
				cells.Markdown(projectLine),
				cells.Markdown(e21dStrFrom(entry["server"])),
				cells.Markdown(matchText),
				cells.Markdown(state),
			})

			continue
		}
		rows = append(rows, []string{
			cells.MarkdownLink(e21dStrFrom(entry["resource"]), e21dPtrFrom(entry["url"])),
			cells.Markdown(projectLine),
			cells.Markdown(e21dStrFrom(entry["server"])),
			cells.Markdown(e21dStrFrom(entry["status"])),
			cells.Markdown(e21dStrFrom(entry["action"])),
		})
	}

	return cells.MarkdownTable(title, header, rows)
}

// FleetExportCSV writes the team page as CSV.
func FleetExportCSV(entries []map[string]any, searching bool) string {
	header := []string{"resource", "type", "project", "environment", "server", "status", "action", "images", "checked_at", "url"}
	if searching {
		header = []string{"resource", "type", "project", "environment", "server", "status", "match_id", "severity", "package", "version", "state", "fixed_in", "other_matches", "checked_at", "url"}
	}
	rows := make([][]any, 0, len(entries))
	for _, entry := range entries {
		row := make([]any, 0, len(header))
		for _, column := range header {
			row = append(row, entry[column])
		}
		rows = append(rows, row)
	}

	return (E21dExportCells{}).CSVDocument(header, rows)
}

// FleetExportJSON writes the team page as pretty JSON.
func FleetExportJSON(meta map[string]any, entries []map[string]any, now time.Time) (string, error) {
	document := map[string]any{}
	for key, value := range meta {
		document[key] = value
	}
	document["exported_at"] = e21dTimeString(&now)
	document["count"] = len(entries)
	document["resources"] = entries
	encoded, err := e21dJSON(document)
	if err != nil {
		return "", err
	}

	return encoded + "\n", nil
}

func e21dStrFrom(value any) string {
	text, ok := e21dStringValue(value)
	if !ok {
		return ""
	}

	return text
}

func e21dPtrFrom(value any) *string {
	text, ok := e21dStringValue(value)
	if !ok {
		return nil
	}

	return &text
}

// e21dJSON is PHP's json_encode with JSON_PRETTY_PRINT and
// JSON_UNESCAPED_SLASHES.
func e21dJSON(value any) (string, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(value); err != nil {
		return "", err
	}

	return strings.TrimRight(buffer.String(), "\n"), nil
}
