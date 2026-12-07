package audit

import (
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"app/models"
)

// URL returns the scheme, host, port, and path of a URL, without the user
// info, query string, or fragment. A value that is not a URL is reported as
// "[invalid-url]"; a value that is not a string, or is empty, is nil.
func URL(value any) *string {
	text, ok := value.(string)
	if !ok || text == "" {
		return nil
	}

	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		invalid := "[invalid-url]"

		return &invalid
	}

	stripped := parsed.Scheme + "://" + parsed.Host + parsed.Path

	return &stripped
}

// ChangedFields returns the names of the columns whose value differs between
// before and after, without timestamps. Loosely equal values, such as false
// and 0 in an uncast boolean column, do not count as changes.
func ChangedFields(before, after map[string]any) []string {
	fields := make([]string, 0, len(after))
	for field, value := range after {
		if field == "created_at" || field == "updated_at" {
			continue
		}
		if looselyEqual(before[field], value) {
			continue
		}

		fields = append(fields, field)
	}
	sort.Strings(fields)

	return fields
}

// SavedFields returns the names of the recorded changes, without timestamps.
// Call it after a save, so changes made by saving hooks are included.
func SavedFields(changes map[string]models.AuditChange) []string {
	fields := make([]string, 0, len(changes))
	for field := range changes {
		if field == "created_at" || field == "updated_at" {
			continue
		}

		fields = append(fields, field)
	}
	sort.Strings(fields)

	return fields
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func looselyEqual(a, b any) bool {
	if a == nil || b == nil {
		if a == nil && b == nil {
			return true
		}
		if a == nil {
			return isFalsy(b)
		}

		return isFalsy(a)
	}

	if left, ok := a.(bool); ok {
		return left == truthy(b)
	}
	if right, ok := b.(bool); ok {
		return truthy(a) == right
	}

	leftNumber, leftOK := number(a)
	rightNumber, rightOK := number(b)
	if leftOK && rightOK {
		return leftNumber == rightNumber
	}

	leftText, leftIsText := a.(string)
	rightText, rightIsText := b.(string)
	if leftIsText && rightIsText {
		return leftText == rightText
	}

	return reflect.DeepEqual(a, b)
}

func isFalsy(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case bool:
		return !value
	case string:
		return value == "" || value == "0"
	case []any:
		return len(value) == 0
	case []string:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}

	if number, ok := number(value); ok {
		return number == 0
	}

	return false
}

func truthy(value any) bool {
	return !isFalsy(value)
}

func number(value any) (float64, bool) {
	switch value := value.(type) {
	case int:
		return float64(value), true
	case int32:
		return float64(value), true
	case int64:
		return float64(value), true
	case float32:
		return float64(value), true
	case float64:
		return value, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return 0, false
		}

		return parsed, true
	}

	return 0, false
}
