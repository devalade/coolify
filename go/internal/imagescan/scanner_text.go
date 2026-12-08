package imagescan

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ScannerText cleans scanner output and turns a vulnerability description into
// a short display title. It mirrors App\Services\ImageScan\ScannerText.

var (
	e21ControlChars    = regexp.MustCompile(`[\p{Cc}\p{Cf}]`)
	e21Spaces          = regexp.MustCompile(`\s+`)
	e21MarkdownLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)\s]*\)`)
	e21BracketedURL    = regexp.MustCompile(`(?i)\(\s*(?:https?|ftp)://[^\s()]*\s*\)`)
	e21URL             = regexp.MustCompile(`(?i)(?:https?|ftp)://\S+|\bwww\.\S+`)
	e21HeadingPrefix   = regexp.MustCompile(`^(?:#{1,6}|>)\s+`)
	e21ChangelogStart  = regexp.MustCompile(`^(?:\[[^\]]*\]\s*[-:]|-)\s+`)
	e21ChangelogRepeat = regexp.MustCompile(`^(?:(?:\[[^\]]*\]\s*[-:]|-)\s+)+`)
	e21Orabug          = regexp.MustCompile(`(?i)\s*\[Orabug:[^\]]*\]`)
	e21TrailingCVE     = regexp.MustCompile(`(?i)(\s*\[CVE-\d{4}-\d+\])+(\s*[.…]?\s*)$`)
	e21TitlePrefix     = regexp.MustCompile(`(?i)^(?:(?:issue\s+summary|summary|description|vulnerability)\s*:\s*)+`)
	e21ChangelogLine   = regexp.MustCompile(`^(.+?)\s+-\s+\S`)
	e21WordCounter     = regexp.MustCompile(`\S+`)
	e21CVEID           = regexp.MustCompile(`(?i)^CVE-\d{4}-\d{4,}$`)
)

// Clean strips control and format characters and cuts to max characters.
func Clean(value any, max int) string {
	text, ok := e21StringValue(value)
	if !ok {
		return ""
	}

	text = e21ControlChars.ReplaceAllString(text, "")

	return e21Substr(text, max)
}

// Title is the first sentence of the description, else of the related
// description, without Markdown, URLs, or invisible characters.
func Title(description, relatedDescription *string, pkg, version, severity string) string {
	own := ""
	if !LooksLikeChangelog(description) {
		own = e21Sentence(description)
	}
	text := own
	if text == "" {
		text = e21Sentence(relatedDescription)
	}
	if text == "" {
		text = e21Sentence(description)
	}

	if len(e21WordCounter.FindAllString(text, -1)) < 4 {
		return FallbackTitle(pkg, version, severity)
	}

	return text
}

// LooksLikeChangelog reports whether a description is a package changelog
// entry rather than text about the vulnerability.
func LooksLikeChangelog(description *string) bool {
	if description == nil {
		return false
	}
	text := strings.TrimLeft(*description, " \t\n\r\x00\v\f")

	return strings.HasPrefix(text, "[") || strings.HasPrefix(text, "- ") ||
		strings.Contains(text, "Orabug") || strings.Contains(text, "Resolves:")
}

// TidyTitle cleans a title, also one stored before these rules.
func TidyTitle(text string) string {
	text = strings.TrimSpace(text)
	changelog := e21ChangelogStart.MatchString(text)
	text = e21ChangelogRepeat.ReplaceAllString(text, "")
	text = e21Orabug.ReplaceAllString(text, "")
	text = e21TrailingCVE.ReplaceAllString(text, "$2")
	text = strings.TrimSpace(e21Spaces.ReplaceAllString(text, " "))
	if changelog {
		if match := e21ChangelogLine.FindStringSubmatch(text); match != nil {
			text = match[1]
		}
	}

	return StripTitlePrefix(text)
}

// StoredTitle is the title for display: the fallback while the stored one is a
// changelog entry, else the tidied title.
func StoredTitle(title, pkg, version, severity string) string {
	title = strings.TrimSpace(title)
	if title == "" || LooksLikeChangelog(&title) {
		return FallbackTitle(pkg, version, severity)
	}

	tidy := TidyTitle(title)
	if tidy != "" {
		return tidy
	}

	return FallbackTitle(pkg, version, severity)
}

// StripTitlePrefix removes the label some advisories start with.
func StripTitlePrefix(text string) string {
	stripped := e21TitlePrefix.ReplaceAllString(text, "")
	if stripped == text {
		return text
	}
	runeValue, size := utf8.DecodeRuneInString(stripped)

	return string(unicode.ToUpper(runeValue)) + stripped[size:]
}

// FallbackTitle is the package and version with the severity.
func FallbackTitle(pkg, version, severity string) string {
	prefix := strings.TrimSpace(e21Spaces.ReplaceAllString(Clean(strings.TrimSpace(pkg+" "+version), 80), " "))
	label := strings.TrimSpace(Clean(severity, 16))
	if label == "" {
		label = "unknown"
	}

	if prefix != "" {
		return prefix + ": " + label + " vulnerability"
	}

	return label + " vulnerability"
}

// DisplayIDFor is the first CVE ID from the finding ID or its aliases, else
// the finding ID.
func DisplayIDFor(id string, aliases []string) string {
	for _, candidate := range append([]string{id}, aliases...) {
		if e21CVEID.MatchString(candidate) {
			return candidate
		}
	}

	return id
}

func e21Sentence(text *string) string {
	if text == nil {
		return ""
	}

	value := e21Spaces.ReplaceAllString(*text, " ")
	value = Clean(value, 2000)
	value = e21MarkdownLink.ReplaceAllString(value, "$1")
	value = e21BracketedURL.ReplaceAllString(value, "")
	value = e21ReplaceURLs(value)
	value = e21ReplaceDelimited(value, "**")
	value = e21ReplaceDelimited(value, "~~")
	value = e21ReplaceUnderscoreBold(value)
	value = e21ReplaceBackticks(value)
	value = e21HeadingPrefix.ReplaceAllString(value, "")
	value = TidyTitle(strings.TrimSpace(e21Spaces.ReplaceAllString(value, " ")))

	value = e21FirstSentence(value)

	if e21RuneLen(value) <= 120 {
		return value
	}

	cut := e21Substr(value, 119)
	if space := strings.LastIndex(cut, " "); space > 0 {
		cut = cut[:space]
	}

	return strings.TrimRight(cut, " \t,;:.-") + "…"
}

// e21ReplaceURLs keeps the punctuation that follows a URL.
func e21ReplaceURLs(text string) string {
	indexes := e21URL.FindAllStringIndex(text, -1)
	if indexes == nil {
		return text
	}

	var builder strings.Builder
	last := 0
	for _, index := range indexes {
		builder.WriteString(text[last:index[0]])
		match := text[index[0]:index[1]]
		trimmed := strings.TrimRight(match, ".,;:)")
		builder.WriteString(match[len(trimmed):])
		last = index[1]
	}
	builder.WriteString(text[last:])

	return builder.String()
}

// e21ReplaceDelimited removes **bold** and ~~strike~~ markers with the same
// boundary rules as the PHP regular expression.
func e21ReplaceDelimited(text, delimiter string) string {
	for {
		start := -1
		for i := 0; i+len(delimiter) <= len(text); i++ {
			if text[i:i+len(delimiter)] != delimiter {
				continue
			}
			beforeOK := i == 0 || !e21IsWordRuneBefore(text, i)
			after := i + len(delimiter)
			if after < len(text) && !unicode.IsSpace(rune(text[after])) && beforeOK {
				start = i
				break
			}
		}
		if start < 0 {
			return text
		}

		contentStart := start + len(delimiter)
		closing := -1
		for i := contentStart + 1; i+len(delimiter) <= len(text); i++ {
			if text[i:i+len(delimiter)] != delimiter {
				continue
			}
			if unicode.IsSpace(rune(text[i-1])) {
				continue
			}
			after := i + len(delimiter)
			if after < len(text) && e21IsWordRuneAfter(text, after) {
				continue
			}
			closing = i
			break
		}
		if closing < 0 {
			return text
		}

		text = text[:start] + text[contentStart:closing] + text[closing+len(delimiter):]
	}
}

// e21ReplaceUnderscoreBold removes __bold text__ markers when the content
// contains whitespace, as the PHP rule does.
func e21ReplaceUnderscoreBold(text string) string {
	for {
		start := strings.Index(text, "__")
		for start > 0 && e21IsWordRuneBefore(text, start) {
			next := strings.Index(text[start+2:], "__")
			if next < 0 {
				return text
			}
			start = start + 2 + next
		}
		if start < 0 {
			return text
		}

		contentStart := start + 2
		closing := -1
		for i := contentStart + 1; i+2 <= len(text); i++ {
			if text[i:i+2] != "__" || unicode.IsSpace(rune(text[i-1])) {
				continue
			}
			after := i + 2
			if after < len(text) && e21IsWordRuneAfter(text, after) {
				continue
			}
			closing = i
			break
		}
		if closing < 0 {
			return text
		}

		inner := text[contentStart:closing]
		if !strings.ContainsAny(inner, " \t\n\r\v\f") {
			text = text[:start] + "__" + text[start+2:]
			continue
		}
		text = text[:start] + inner + text[closing+2:]
	}
}

// e21ReplaceBackticks removes `code` markers with non-space boundaries.
func e21ReplaceBackticks(text string) string {
	for start := 0; start < len(text); {
		open := strings.IndexByte(text[start:], '`')
		if open < 0 {
			return text
		}
		open += start
		if open+1 >= len(text) || e21IsSpaceByte(text[open+1]) {
			start = open + 1
			continue
		}

		closing := -1
		for i := open + 2; i < len(text); i++ {
			if text[i] != '`' || e21IsSpaceByte(text[i-1]) {
				continue
			}
			if i+1 < len(text) && e21IsWordByte(text[i+1]) {
				continue
			}
			closing = i
			break
		}
		if closing < 0 {
			return text
		}
		text = text[:open] + text[open+1:closing] + text[closing+1:]
		start = open
	}

	return text
}

// e21FirstSentence cuts at the first sentence end that is followed by an
// uppercase letter, ignoring e.g. and i.e.
func e21FirstSentence(text string) string {
	for i := 0; i < len(text); i++ {
		if text[i] != '.' && text[i] != '!' && text[i] != '?' {
			continue
		}
		after := i + 1
		for after < len(text) && e21IsSpaceByte(text[after]) {
			after++
		}
		if after >= len(text) {
			continue
		}
		next, _ := utf8.DecodeRuneInString(text[after:])
		if !unicode.IsUpper(next) {
			continue
		}
		if text[i] == '.' && e21IsAbbreviation(text, i) {
			continue
		}

		return text[:i+1]
	}

	return text
}

func e21IsAbbreviation(text string, dot int) bool {
	if dot < 3 {
		return false
	}
	prefix := strings.ToLower(text[dot-3 : dot])

	return prefix == "e.g" || prefix == "i.e"
}

func e21StringValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case int:
		return e21Itoa(typed), true
	case int64:
		return e21Itoa64(typed), true
	case float64:
		return e21FormatFloat(typed), true
	case bool:
		if typed {
			return "1", true
		}

		return "", true
	default:
		return "", false
	}
}

func e21IsWordRuneBefore(text string, index int) bool {
	runeValue, _ := utf8.DecodeLastRuneInString(text[:index])

	return e21IsWordRune(runeValue)
}

func e21IsWordRuneAfter(text string, index int) bool {
	runeValue, _ := utf8.DecodeRuneInString(text[index:])

	return e21IsWordRune(runeValue)
}

func e21IsWordRune(runeValue rune) bool {
	return runeValue == '_' || unicode.IsLetter(runeValue) || unicode.IsDigit(runeValue)
}

func e21IsWordByte(value byte) bool {
	return value == '_' || (value >= '0' && value <= '9') || (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z')
}

func e21IsSpaceByte(value byte) bool {
	switch value {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	default:
		return false
	}
}

func e21RuneLen(text string) int {
	return utf8.RuneCountInString(text)
}

func e21Substr(text string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}

	return string(runes[:max])
}
