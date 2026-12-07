package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"go.laravel.com/cache"
)

// dedupPrefix names the cache keys that remember a recorded failure.
const dedupPrefix = "audit-failure-dedup:"

var (
	abilityDeniedPattern          = regexp.MustCompile(`^(api|mcp)\.auth\.(ability|scope)_denied$`)
	webhookSignatureFailedPattern = regexp.MustCompile(`(?i)^webhook\.[a-z0-9_-]+\.signature_failed$`)
)

// FailureDeduplicationWindow returns how long a repeated failure stays
// unrecorded, or zero when every occurrence is recorded. Failed logins use a
// short window so an ongoing brute-force attempt stays visible. Sentinel
// pushes for a deleted server or an unpaid team fail until someone acts, so
// one row an hour is enough.
func FailureDeduplicationWindow(event string, attrs map[string]any) time.Duration {
	reason := textOrEmpty(attrs["reason"])

	switch {
	case event == "auth.user.login_failed":
		return time.Minute
	case event == "webhook.sentinel.signature_failed" && (reason == "server_not_found" || reason == "subscription_unpaid"):
		return time.Hour
	case event == "api.auth.unauthenticated":
		return 5 * time.Minute
	case abilityDeniedPattern.MatchString(event):
		return 5 * time.Minute
	case webhookSignatureFailedPattern.MatchString(event):
		return 5 * time.Minute
	}

	return 0
}

// ShouldRecord reports whether a failure must be recorded now. The first
// failure per event, source IP, reason, server, attempted email, token, and
// required abilities in each deduplication window is kept; the rest are
// dropped. Every other event is always recorded.
func ShouldRecord(ctx context.Context, event string, attrs map[string]any) bool {
	return shouldRecord(ctx, event, attrs, RequestFromContext(ctx))
}

func shouldRecord(ctx context.Context, event string, attrs map[string]any, request *Request) bool {
	window := FailureDeduplicationWindow(event, attrs)
	if window == 0 {
		return true
	}

	added, err := cache.Add(ctx, DeduplicationKey(event, attrs, request), true, window)
	if err != nil {
		return true
	}

	return added
}

// DeduplicationKey is the cache key of a failure. It hashes the same JSON
// array that the PHP helper hashes, so a failure that PHP and Go both see is
// recorded once while the two stacks share a cache.
func DeduplicationKey(event string, attrs map[string]any, request *Request) string {
	tokenID := int64Pointer(attrs["token_id"])

	var ip any
	if tokenID == nil && request != nil {
		ip = request.IP
	}

	fingerprint := phpJSON([]any{
		event,
		ip,
		attrs["reason"],
		attrs["server_uuid"],
		strings.ToLower(strings.TrimSpace(textOrEmpty(attrs["attempted_email"]))),
		tokenID,
		attrs["required_abilities"],
	})

	sum := sha256.Sum256([]byte(fingerprint))

	return dedupPrefix + hex.EncodeToString(sum[:])
}

func textOrEmpty(value any) string {
	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

// phpJSON encodes a value the way PHP's json_encode does with its default
// flags, so both stacks hash the same bytes: a slash and a non-ASCII
// character are escaped, and an integer is written in decimal.
func phpJSON(value any) string {
	switch value := value.(type) {
	case nil:
		return "null"
	case string:
		return phpJSONString(value)
	case int:
		return strconv.Itoa(value)
	case int32:
		return strconv.FormatInt(int64(value), 10)
	case int64:
		return strconv.FormatInt(value, 10)
	case *int64:
		if value == nil {
			return "null"
		}

		return strconv.FormatInt(*value, 10)
	case json.Number:
		return value.String()
	case []string:
		return phpJSONArray(value)
	case []any:
		return phpJSONArray(value)
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return "null"
	}

	return string(encoded)
}

func phpJSONArray[T any](values []T) string {
	items := make([]string, len(values))
	for i, value := range values {
		items[i] = phpJSON(value)
	}

	return "[" + strings.Join(items, ",") + "]"
}

func phpJSONString(value string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('"')

	for _, char := range value {
		switch char {
		case '"', '\\', '/':
			b.WriteByte('\\')
			b.WriteRune(char)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			switch {
			case char < 0x20:
				writeUnicodeEscape(&b, uint16(char))
			case char < 0x80:
				b.WriteRune(char)
			case char <= 0xFFFF:
				writeUnicodeEscape(&b, uint16(char))
			default:
				high, low := utf16.EncodeRune(char)
				writeUnicodeEscape(&b, uint16(high))
				writeUnicodeEscape(&b, uint16(low))
			}
		}
	}

	b.WriteByte('"')

	return b.String()
}

func writeUnicodeEscape(b *strings.Builder, char uint16) {
	const hexDigits = "0123456789abcdef"

	b.WriteString(`\u`)
	b.WriteByte(hexDigits[char>>12&0xF])
	b.WriteByte(hexDigits[char>>8&0xF])
	b.WriteByte(hexDigits[char>>4&0xF])
	b.WriteByte(hexDigits[char&0xF])
}
