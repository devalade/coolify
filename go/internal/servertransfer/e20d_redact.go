package servertransfer

import (
	"regexp"
	"strings"
)

// e20dRedacted is the marker of SensitiveDataRedactor.
const e20dRedacted = "<REDACTED>"

var (
	e20dEmailPattern  = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)
	e20dBearerPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	e20dAssignPattern = regexp.MustCompile(`(?i)((?:password|passwd|secret|api[_-]?key|access[_-]?key|private[_-]?key|token|authorization)[a-z0-9_-]*\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;}\]]+)`)
)

// e20dSensitiveKey reports a map key whose value SensitiveDataRedactor hides.
func e20dSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, candidate := range []string{
		"password", "passwd", "secret", "client_secret", "api_key", "apikey",
		"access_key", "private_key", "token", "access_token", "refresh_token",
		"auth_token", "authorization", "proxy_authorization", "cookie",
		"set_cookie", "webhook_secret", "signing_secret", "credential",
		"credentials", "connection_string", "database_url",
	} {
		if lower == candidate {
			return true
		}
	}

	return false
}

// e20dRemoveIIP is remove_iip() for the text of a transfer message: it hides
// emails and credentials that a target or a library put in a message.
func e20dRemoveIIP(text string) string {
	text = e20dEmailPattern.ReplaceAllString(text, e20dRedacted)
	text = e20dBearerPattern.ReplaceAllString(text, "${1}"+e20dRedacted)
	text = e20dAssignPattern.ReplaceAllString(text, "${1}"+e20dRedacted)

	return text
}

// e20dRedactValue hides every sensitive key of a decoded JSON value.
func e20dRedactValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(typed))
		for key, item := range typed {
			if e20dSensitiveKey(key) {
				redacted[key] = e20dRedacted

				continue
			}
			redacted[key] = e20dRedactValue(item)
		}

		return redacted
	case []any:
		redacted := make([]any, 0, len(typed))
		for _, item := range typed {
			redacted = append(redacted, e20dRedactValue(item))
		}

		return redacted
	case string:
		return e20dRemoveIIP(typed)
	default:
		return value
	}
}
