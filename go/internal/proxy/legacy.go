package proxy

import (
	"reflect"
	"strings"
)

var legacyTraefikDashboardLabels = []string{
	"traefik.enable=true",
	"traefik.http.routers.traefik.entrypoints=http",
	"traefik.http.routers.traefik.service=api@internal",
	"traefik.http.services.traefik.loadbalancer.server.port=8080",
}

// RemoveLegacyTraefikDashboardLabels removes the dashboard router labels that
// older Coolify versions generated for Traefik. These labels route requests with
// the proxy container name as Host header to the Traefik API and dashboard.
//
// Comments and formatting are kept. A router or label set that the user changed
// is not touched.
func RemoveLegacyTraefikDashboardLabels(configuration string) string {
	parsed, err := ParseYAML(configuration)
	if err != nil {
		return configuration
	}

	expected := deepCopy(parsed)
	changed := false
	for _, path := range []string{"services.traefik.labels", "services.traefik.deploy.labels"} {
		rawLabels := dataGet(parsed, path, nil)
		labels, ok := rawLabels.([]any)
		if !ok || !allStrings(labels) {
			continue
		}

		var traefikLabels []string
		for _, label := range labels {
			text := label.(string)
			if strings.HasPrefix(text, "traefik.") {
				traefikLabels = append(traefikLabels, text)
			}
		}
		if !containsString(traefikLabels, "traefik.http.routers.traefik.service=api@internal") ||
			hasStringOutside(traefikLabels, legacyTraefikDashboardLabels) {
			continue
		}

		newLabels := make([]any, 0, len(labels))
		for _, label := range labels {
			text := label.(string)
			switch {
			case text == "traefik.enable=true":
				newLabels = append(newLabels, "traefik.enable=false")
			case containsString(legacyTraefikDashboardLabels, text):
			default:
				newLabels = append(newLabels, text)
			}
		}

		root, ok := expected.(map[string]any)
		if !ok {
			return configuration
		}
		dataSet(root, path, newLabels)
		expected = root
		changed = true
	}

	if !changed {
		return configuration
	}

	// Edit only the lines of the traefik service, so equal labels of other
	// services stay unchanged.
	start, length, ok := traefikServiceBlockRange(configuration)
	if !ok {
		return configuration
	}
	block := removeLegacyLabelLines(configuration[start : start+length])
	fixed := configuration[:start] + block + configuration[start+length:]

	// Keep the original when the line edit also changed other parts of the file.
	reparsed, err := ParseYAML(fixed)
	if err != nil {
		return configuration
	}
	if !reflect.DeepEqual(WithoutTags(reparsed), WithoutTags(expected)) {
		return configuration
	}

	return fixed
}

func removeLegacyLabelLines(block string) string {
	lines := splitLines(block)
	var builder strings.Builder
	builder.Grow(len(block))
	for _, line := range lines {
		text := line.text
		if converted, ok := replaceEnableLabel(text); ok {
			builder.WriteString(converted)
			builder.WriteString(line.eol)
			continue
		}
		if isLegacyLabelLine(text) {
			continue
		}
		builder.WriteString(text)
		builder.WriteString(line.eol)
	}

	return builder.String()
}

func replaceEnableLabel(text string) (string, bool) {
	prefix := leadingListItem(text)
	rest := text[len(prefix):]

	quote := ""
	if strings.HasPrefix(rest, "'") || strings.HasPrefix(rest, `"`) {
		quote = rest[:1]
		rest = rest[1:]
	}
	if !strings.HasPrefix(rest, "traefik.enable=true") {
		return "", false
	}
	tail := rest[len("traefik.enable=true"):]
	if quote != "" {
		if !strings.HasPrefix(tail, quote) {
			return "", false
		}
		tail = tail[1:]
	}
	if strings.Trim(tail, " \t") != "" {
		return "", false
	}

	return prefix + quote + "traefik.enable=false" + quote + tail, true
}

func isLegacyLabelLine(text string) bool {
	prefix := leadingListItem(text)
	rest := text[len(prefix):]

	quote := ""
	if strings.HasPrefix(rest, "'") || strings.HasPrefix(rest, `"`) {
		quote = rest[:1]
		rest = rest[1:]
	}
	for _, label := range legacyTraefikDashboardLabels[1:] {
		if !strings.HasPrefix(rest, label) {
			continue
		}
		tail := rest[len(label):]
		if quote != "" {
			if !strings.HasPrefix(tail, quote) {
				continue
			}
			tail = tail[1:]
		}
		if strings.Trim(tail, " \t") == "" {
			return true
		}
	}

	return false
}

// leadingListItem returns the whitespace and dash of a YAML list item, or an
// empty string when the line is not one.
func leadingListItem(text string) string {
	index := 0
	for index < len(text) && (text[index] == ' ' || text[index] == '\t') {
		index++
	}
	if index >= len(text) || text[index] != '-' {
		return ""
	}
	index++
	for index < len(text) && (text[index] == ' ' || text[index] == '\t') {
		index++
	}

	return text[:index]
}

type yamlLine struct {
	text string
	eol  string
}

func splitLines(source string) []yamlLine {
	lines := make([]yamlLine, 0, strings.Count(source, "\n")+1)
	for len(source) > 0 {
		index := strings.IndexByte(source, '\n')
		if index < 0 {
			lines = append(lines, yamlLine{text: source})
			break
		}
		line := source[:index]
		eol := "\n"
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
			eol = "\r\n"
		}
		lines = append(lines, yamlLine{text: line, eol: eol})
		source = source[index+1:]
	}

	return lines
}

// traefikServiceBlockRange returns the byte offset and length of the traefik
// service block under the top-level services key.
func traefikServiceBlockRange(configuration string) (int, int, bool) {
	lines := splitLines(configuration)

	header := -1
	for index, line := range lines {
		if isServicesHeader(line.text) {
			header = index
			break
		}
	}
	if header < 0 {
		return 0, 0, false
	}

	indent := ""
	foundContent := false
	for index := header + 1; index < len(lines); index++ {
		text := lines[index].text
		trimmed := strings.TrimLeft(text, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent = text[:len(text)-len(trimmed)]
		foundContent = true
		break
	}
	if !foundContent {
		return 0, 0, false
	}

	traefikLine := -1
	for index := header + 1; index < len(lines); index++ {
		if isTraefikServiceHeader(lines[index].text, indent) {
			traefikLine = index
			break
		}
	}
	if traefikLine < 0 {
		return 0, 0, false
	}

	start := offsetOfLine(lines, traefikLine) + len(lines[traefikLine].text) + len(lines[traefikLine].eol)
	end := len(configuration)
	for index := traefikLine + 1; index < len(lines); index++ {
		text := lines[index].text
		trimmed := strings.TrimLeft(text, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(text, indent+" ") || strings.HasPrefix(text, indent+"\t") {
			continue
		}
		end = offsetOfLine(lines, index)
		break
	}

	return start, end - start, true
}

func offsetOfLine(lines []yamlLine, index int) int {
	offset := 0
	for i := 0; i < index; i++ {
		offset += len(lines[i].text) + len(lines[i].eol)
	}

	return offset
}

func isServicesHeader(text string) bool {
	text = strings.TrimRight(text, " \t\r")
	if !strings.HasPrefix(text, "services:") {
		return false
	}
	rest := strings.TrimLeft(text[len("services:"):], " \t")

	return rest == "" || strings.HasPrefix(rest, "#")
}

func isTraefikServiceHeader(text string, indent string) bool {
	if !strings.HasPrefix(text, indent) {
		return false
	}
	rest := text[len(indent):]
	if rest == "" {
		return false
	}

	quote := ""
	if rest[0] == '\'' || rest[0] == '"' {
		quote = rest[:1]
		rest = rest[1:]
	}
	if !strings.HasPrefix(rest, "traefik") {
		return false
	}
	rest = rest[len("traefik"):]
	if quote != "" {
		if !strings.HasPrefix(rest, quote) {
			return false
		}
		rest = rest[1:]
	}
	if !strings.HasPrefix(rest, ":") {
		return false
	}
	rest = strings.TrimLeft(rest[1:], " \t\r")

	return rest == "" || strings.HasPrefix(rest, "#")
}

func allStrings(values []any) bool {
	for _, value := range values {
		if _, ok := value.(string); !ok {
			return false
		}
	}

	return true
}

func hasStringOutside(values []string, allowed []string) bool {
	for _, value := range values {
		if !containsString(allowed, value) {
			return true
		}
	}

	return false
}
