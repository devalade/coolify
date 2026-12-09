package scheduledjobs

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// Redacted replaces a secret in a task's output. It is the REDACTED constant of
// the PHP app.
const Redacted = "[REDACTED]"

// RedactionFailure replaces output that could not be redacted. The Go
// implementation cannot fail at run time, so it is only kept for parity with
// the PHP message.
const RedactionFailure = "[LOG SUPPRESSED: REDACTION FAILED]"

// minKnownSecretLength is the shortest value that is replaced wherever it
// appears; shorter values could hit inside ordinary words.
const minKnownSecretLength = 8

// Secrets are the values that a task run must not print: the unlocked values
// of its environment variables, and the values that are always hidden.
type Secrets struct {
	Known  []string
	Locked []string
}

// Redact hides the secrets of a task in its output. It is a port of
// SensitiveDataRedactor::redactText() that covers the secrets a scheduled task
// can print.
func (s Secrets) Redact(text string) string {
	text = j02NormalizeRedactionText(text)
	text = s.replaceValues(text)

	return j02RedactAssignments(j02RedactPatterns(text))
}

// replaceValues replaces the exact secret values, their URL-encoded form, and
// their JSON-escaped form, longest first so a secret that contains another is
// hidden whole.
func (s Secrets) replaceValues(text string) string {
	variants, shortVariants := j02SecretVariants(s.Known, s.Locked)
	text = j02ReplaceVariants(text, variants)
	if len(shortVariants) == 0 {
		return text
	}

	return j02ReplaceWholeTokens(text, shortVariants)
}

func j02SecretVariants(known, locked []string) ([]string, []string) {
	variants := []string{}
	shortVariants := []string{}
	for _, group := range []struct {
		secrets []string
		minimum int
	}{
		{known, minKnownSecretLength},
		{locked, 1},
	} {
		for _, secret := range group.secrets {
			if strings.TrimSpace(secret) == "" || len(secret) < group.minimum {
				continue
			}
			encoded, err := json.Marshal(secret)
			escaped := secret
			if err == nil {
				escaped = string(encoded[1 : len(encoded)-1])
			}
			if len(secret) < minKnownSecretLength {
				shortVariants = append(shortVariants, secret, j02RawURLEncode(secret), escaped)

				continue
			}
			variants = append(variants, secret, j02RawURLEncode(secret), escaped)
		}
	}

	return j02UniqueLongestFirst(variants), j02UniqueLongestFirst(shortVariants)
}

func j02UniqueLongestFirst(values []string) []string {
	seen := map[string]bool{}
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}
	sort.SliceStable(unique, func(left, right int) bool {
		return len(unique[left]) > len(unique[right])
	})

	return unique
}

func j02ReplaceVariants(text string, variants []string) string {
	for _, variant := range variants {
		text = strings.ReplaceAll(text, variant, Redacted)
	}

	return text
}

// j02ReplaceWholeTokens replaces short values only between non-word characters,
// so "ab" is hidden in "x=ab" but not in "about".
func j02ReplaceWholeTokens(text string, values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, regexp.QuoteMeta(value))
	}
	pattern, err := regexp.Compile(`(^|[^\p{L}\p{M}\p{N}_])(` + strings.Join(quoted, "|") + `)([^\p{L}\p{M}\p{N}_]|$)`)
	if err != nil {
		return text
	}

	for {
		next := pattern.ReplaceAllStringFunc(text, func(match string) string {
			parts := pattern.FindStringSubmatch(match)
			if parts == nil {
				return match
			}

			return parts[1] + Redacted + parts[3]
		})
		if next == text {
			return text
		}
		text = next
	}
}

// j02NormalizeRedactionText makes output valid UTF-8 and removes the ANSI
// escapes and control characters of a terminal.
func j02NormalizeRedactionText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = j02ANSIPattern.ReplaceAllString(text, "")

	return j02ControlPattern.ReplaceAllString(text, "")
}

var (
	j02ANSIPattern     = regexp.MustCompile("\x1b(?:[@-Z\\\\-_]|\\[[0-?]*[ -/]*[@-~])")
	j02ControlPattern  = regexp.MustCompile("[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]")
	j02RedactionPieces = []struct {
		pattern     *regexp.Regexp
		replacement string
	}{
		{regexp.MustCompile(`(?i)((?:Authorization|Proxy-Authorization)\s*:\s*)[^\r\n]+`), `$1` + Redacted},
		{regexp.MustCompile(`x-access-token:[^@\r\n]*@`), "x-access-token:" + Redacted + "@"},
		{regexp.MustCompile(`oauth2:[^@\r\n]*@`), "oauth2:" + Redacted + "@"},
		{regexp.MustCompile(`(?i)((?:https?|postgres|mysql|mongodb|rediss?|mariadb|ftp|sftp|ssh|amqp|amqps|ldap|ldaps|s3)://[^:\s@/]+:)[^@\s]+(@)`), `$1` + Redacted + `$2`},
		{regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`), Redacted},
		{regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+`), "Bearer " + Redacted},
		{regexp.MustCompile(`(?i)Bearer\s+[^\s,;]+`), "Bearer " + Redacted},
		{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9.\-_]{36,}\b`), Redacted},
		{regexp.MustCompile(`\bgl(?:pat|cbt|rt)-[A-Za-z0-9\-_]{20,}\b`), Redacted},
		{regexp.MustCompile(`\b(?:AKIA|ABIA|ACCA|ASIA)[A-Z0-9]{16}\b`), Redacted},
		{regexp.MustCompile(`(?i)(aws_secret_access_key)[=:]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`), `$1=` + Redacted},
		{regexp.MustCompile(`(?i)(api[_-]?key|apikey|api[_-]?secret|secret[_-]?key)[=:]\s*['"]?[A-Za-z0-9\-_]{16,}['"]?`), `$1=` + Redacted},
		{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), Redacted},
	}
)

func j02RedactPatterns(text string) string {
	for _, piece := range j02RedactionPieces {
		text = piece.pattern.ReplaceAllString(text, piece.replacement)
	}

	return text
}

// j02AssignmentPattern finds `KEY=value` and `KEY: value` for a sensitive key.
// It matches the boundary in front of the key, because Go's regexp has no
// lookbehind.
var j02AssignmentPattern = regexp.MustCompile(`(^|[^A-Za-z0-9_-])((?i:(?:[a-z0-9]+[_-])*(?:password|passwd|secret|client_secret|api_key|apikey|access_key|private_key|token|access_token|refresh_token|auth_token|cookie|set_cookie|webhook_secret|signing_secret|credential|credentials|connection_string|database_url))|[A-Z][A-Z0-9_]*(?:SECRET|PASSWORD|TOKEN|PASSWD|API_KEY|PRIVATE_KEY)[A-Z0-9_]*)("['"]?\s*[=:]\s*)("[^"\\\r\n]*"|'[^'\\\r\n]*'|[^\s,;}\]]+)`)

func j02RedactAssignments(text string) string {
	return j02AssignmentPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := j02AssignmentPattern.FindStringSubmatch(match)
		if parts == nil {
			return match
		}
		prefix, key, separator, value := parts[1], parts[2], parts[3], parts[4]
		if strings.TrimPrefix(value, `"`) == Redacted || strings.Trim(value, `"'`) == Redacted {
			return match
		}
		quote := ""
		if len(value) > 1 {
			if (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
				quote = value[:1]
			}
		}
		trimmedSeparator := strings.TrimSpace(separator)
		if quote == "" && trimmedSeparator == ":" && j02ProseKey(key) && j02AllLetters(value) {
			return match
		}

		return prefix + key + separator + quote + Redacted + quote
	})
}

// j02ProseKey reports a key that reads like a word, as in "Failed to refresh
// token: Connection refused".
func j02ProseKey(key string) bool {
	if key == "" || key[0] < 'A' || (key[0] > 'Z' && key[0] < 'a') || key[0] > 'z' {
		return false
	}
	for _, char := range key[1:] {
		if char < 'a' || char > 'z' {
			return false
		}
	}

	return true
}

func j02AllLetters(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if (char < 'A' || char > 'Z') && (char < 'a' || char > 'z') {
			return false
		}
	}

	return true
}

// j02RawURLEncode is rawurlencode(): every byte except A-Z, a-z, 0-9, - _ . ~.
func j02RawURLEncode(value string) string {
	var builder strings.Builder
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(value); i++ {
		char := value[i]
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') ||
			char == '-' || char == '_' || char == '.' || char == '~' {
			builder.WriteByte(char)

			continue
		}
		builder.WriteByte('%')
		builder.WriteByte(hex[char>>4])
		builder.WriteByte(hex[char&0x0F])
	}

	return builder.String()
}
