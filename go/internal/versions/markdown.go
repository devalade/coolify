package versions

import (
	"regexp"
	"strings"
)

var (
	headingPattern = regexp.MustCompile(`^(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	bulletPattern  = regexp.MustCompile(`^[ \t]*[-*+][ \t]+(.*)$`)
	orderedPattern = regexp.MustCompile(`^[ \t]*\d{1,9}[.)][ \t]+(.*)$`)
	anchorPattern  = regexp.MustCompile(`(?s)<a\b[^>]*>.*?</a>`)
	urlPattern     = regexp.MustCompile(`https?://[^\s<>"]+`)
)

// MarkdownToHTML renders changelog markdown and applies the Tailwind classes the
// changelog view relies on. It covers the constructs changelog entries use:
// headings, paragraphs, lists, fenced code, links, bold, italics and inline code.
func MarkdownToHTML(content string) string {
	return ApplyCustomStyling(RenderMarkdown(content))
}

// RenderMarkdown renders the changelog markdown subset to HTML without styling.
func RenderMarkdown(source string) string {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")

	var out strings.Builder
	for index := 0; index < len(lines); {
		line := lines[index]

		switch {
		case strings.TrimSpace(line) == "":
			index++
		case isFence(line):
			index = renderCodeBlock(&out, lines, index)
		case hasHeading(line):
			renderHeading(&out, line)
			index++
		case isListItem(line):
			index = renderList(&out, lines, index)
		default:
			index = renderParagraph(&out, lines, index)
		}
	}

	return out.String()
}

func renderCodeBlock(out *strings.Builder, lines []string, start int) int {
	fence := strings.TrimSpace(lines[start])[:3]
	content := make([]string, 0)

	index := start + 1
	for ; index < len(lines); index++ {
		if strings.HasPrefix(strings.TrimSpace(lines[index]), fence) {
			index++
			break
		}
		content = append(content, lines[index])
	}

	out.WriteString("<pre><code>")
	if len(content) > 0 {
		out.WriteString(escapeHTML(strings.Join(content, "\n") + "\n"))
	}
	out.WriteString("</code></pre>\n")

	return index
}

func renderHeading(out *strings.Builder, line string) {
	matches := headingPattern.FindStringSubmatch(strings.TrimLeft(line, " "))
	if matches == nil {
		return
	}

	level := len(matches[1])
	out.WriteString("<h")
	out.WriteString(string(rune('0' + level)))
	out.WriteString(">")
	out.WriteString(renderInline(matches[2]))
	out.WriteString("</h")
	out.WriteString(string(rune('0' + level)))
	out.WriteString(">\n")
}

func renderList(out *strings.Builder, lines []string, start int) int {
	ordered := orderedPattern.MatchString(lines[start])
	tag := "ul"
	if ordered {
		tag = "ol"
	}

	out.WriteString("<" + tag + ">\n")

	index := start
	for ; index < len(lines); index++ {
		item, ok := listItem(lines[index], ordered)
		if !ok {
			break
		}
		out.WriteString("<li>" + renderInline(item) + "</li>\n")
	}

	out.WriteString("</" + tag + ">\n")

	return index
}

func renderParagraph(out *strings.Builder, lines []string, start int) int {
	content := make([]string, 0)

	index := start
	for ; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) == "" || isFence(line) || hasHeading(line) || isListItem(line) {
			break
		}
		content = append(content, line)
	}

	out.WriteString("<p>" + renderInline(strings.Join(content, "\n")) + "</p>\n")

	return index
}

func isFence(line string) bool {
	trimmed := strings.TrimSpace(line)

	return strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
}

func hasHeading(line string) bool {
	return headingPattern.MatchString(strings.TrimLeft(line, " "))
}

func isListItem(line string) bool {
	return bulletPattern.MatchString(line) || orderedPattern.MatchString(line)
}

func listItem(line string, ordered bool) (string, bool) {
	pattern := bulletPattern
	if ordered {
		pattern = orderedPattern
	}

	matches := pattern.FindStringSubmatch(line)
	if matches == nil {
		return "", false
	}

	return matches[1], true
}

func renderInline(text string) string {
	var out strings.Builder
	start := 0

	for index := 0; index < len(text); {
		var rendered string
		width := 0

		switch text[index] {
		case '`':
			rendered, width = renderCodeSpan(text[index:])
		case '[':
			rendered, width = renderLink(text[index:])
		case '*', '_':
			rendered, width = renderEmphasis(text[index:], text[index])
		}

		if width == 0 {
			index++
			continue
		}

		out.WriteString(escapeHTML(text[start:index]))
		out.WriteString(rendered)
		index += width
		start = index
	}

	out.WriteString(escapeHTML(text[start:]))

	return out.String()
}

func renderCodeSpan(text string) (string, int) {
	width := 0
	for width < len(text) && text[width] == '`' {
		width++
	}

	closing := strings.Index(text[width:], strings.Repeat("`", width))
	if closing < 0 {
		return "", 0
	}

	content := text[width : width+closing]
	consumed := width + closing + width

	return "<code>" + escapeHTML(content) + "</code>", consumed
}

func renderLink(text string) (string, int) {
	labelEnd := strings.IndexByte(text, ']')
	if labelEnd <= 0 || labelEnd+1 >= len(text) || text[labelEnd+1] != '(' {
		return "", 0
	}

	urlEnd := strings.IndexByte(text[labelEnd+2:], ')')
	if urlEnd < 0 {
		return "", 0
	}

	label := text[1:labelEnd]
	url := text[labelEnd+2 : labelEnd+2+urlEnd]

	return `<a href="` + escapeHTML(url) + `">` + renderInline(label) + `</a>`, labelEnd + 2 + urlEnd + 1
}

func renderEmphasis(text string, marker byte) (string, int) {
	double := len(text) >= 2 && text[1] == marker
	delimiter := string(marker)
	tag := "em"
	if double {
		delimiter = strings.Repeat(delimiter, 2)
		tag = "strong"
	}

	closing := strings.Index(text[len(delimiter):], delimiter)
	if closing <= 0 {
		return "", 0
	}

	content := text[len(delimiter) : len(delimiter)+closing]
	consumed := len(delimiter) + closing + len(delimiter)

	return "<" + tag + ">" + renderInline(content) + "</" + tag + ">", consumed
}

var htmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
)

func escapeHTML(value string) string {
	return htmlEscaper.Replace(value)
}

// ApplyCustomStyling adds the Tailwind classes of the changelog view to the
// rendered HTML and turns plain links into clickable ones.
func ApplyCustomStyling(html string) string {
	for _, replacement := range stylingReplacements {
		html = replacement.pattern.ReplaceAllString(html, replacement.replacement)
	}

	return autolinkURLs(html)
}

type stylingReplacement struct {
	pattern     *regexp.Regexp
	replacement string
}

var stylingReplacements = []stylingReplacement{
	{regexp.MustCompile(`<h1[^>]*>`), `<h1 class="text-xl font-bold dark:text-white mb-2">`},
	{regexp.MustCompile(`<h2[^>]*>`), `<h2 class="text-lg font-semibold dark:text-white mb-2">`},
	{regexp.MustCompile(`<h3[^>]*>`), `<h3 class="text-md font-semibold dark:text-white mb-1">`},
	{regexp.MustCompile(`<p[^>]*>`), `<p class="mb-2 dark:text-neutral-300">`},
	{regexp.MustCompile(`<ul[^>]*>`), `<ul class="mb-2 ml-4 list-disc">`},
	{regexp.MustCompile(`<ol[^>]*>`), `<ol class="mb-2 ml-4 list-decimal">`},
	{regexp.MustCompile(`<li[^>]*>`), `<li class="dark:text-neutral-300">`},
	{regexp.MustCompile(`<pre[^>]*>`), `<pre class="bg-gray-100 dark:bg-coolgray-300 p-2 rounded text-sm overflow-x-auto my-2">`},
	{regexp.MustCompile(`<code[^>]*>`), `<code class="bg-gray-100 dark:bg-coolgray-300 px-1 py-0.5 rounded text-sm">`},
	{regexp.MustCompile(`<a([^>]*)>`), `<a$1 class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener">`},
	{regexp.MustCompile(`<strong[^>]*>`), `<strong class="font-semibold dark:text-white">`},
	{regexp.MustCompile(`<em[^>]*>`), `<em class="italic dark:text-neutral-300">`},
}

const linkAttributes = ` class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener"`

func autolinkURLs(html string) string {
	anchors := anchorPattern.FindAllStringIndex(html, -1)
	matches := urlPattern.FindAllStringIndex(html, -1)

	var out strings.Builder
	position := 0

	for _, match := range matches {
		start, end := match[0], match[1]
		if start < position || insideAnchor(anchors, start) || hasLinkContext(html, start) {
			continue
		}

		url := html[start:end]
		out.WriteString(html[position:start])
		out.WriteString(`<a href="` + url + `"` + linkAttributes + `>` + url + `</a>`)
		position = end
	}

	out.WriteString(html[position:])

	return out.String()
}

func insideAnchor(anchors [][]int, position int) bool {
	for _, anchor := range anchors {
		if position >= anchor[0] && position < anchor[1] {
			return true
		}
	}

	return false
}

func hasLinkContext(html string, position int) bool {
	prefixes := []string{`href="`, `href='`, `src="`, `src='`, ">"}

	for _, prefix := range prefixes {
		if position >= len(prefix) && html[position-len(prefix):position] == prefix {
			return true
		}
	}

	return position > 0 && html[position-1] == '/'
}
