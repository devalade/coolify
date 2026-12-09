package imagescan

import (
	"fmt"
	"strconv"
	"strings"
)

// e21dOptionalString turns a pointer into the value or nil for JSON.
func e21dOptionalString(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

// e21dString reads a string field, accepting numbers as PHP does.
func e21dString(data map[string]any, key string) string {
	value, ok := e21dStringValue(data[key])
	if !ok {
		return ""
	}

	return value
}

func e21dStringValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case []byte:
		return string(typed), true
	case int:
		return strconv.Itoa(typed), true
	case int64:
		return strconv.FormatInt(typed, 10), true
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

// e21dOptionalStringField reads a field that may be absent or null.
func e21dOptionalStringField(data map[string]any, key string) *string {
	value, ok := data[key]
	if !ok || value == nil {
		return nil
	}
	text, ok := e21dStringValue(value)
	if !ok {
		return nil
	}

	return &text
}

// e21dAnyString renders an owner id the way PHP casts it in a string context.
func e21dAnyString(value any) string {
	text, ok := e21dStringValue(value)
	if !ok {
		return ""
	}

	return text
}

// e21dStr reads a nullable string with "" for nil.
func e21dStr(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// e21dSameID compares an owner id with a key from a fixture or a model.
func e21dSameID(left, right any) bool {
	return e21dAnyString(left) == e21dAnyString(right)
}

// e21dBlank is PHP blank(): nil, false, "", "0", 0, an empty list or map.
func e21dBlank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case bool:
		return !typed
	case string:
		return strings.TrimSpace(typed) == ""
	case int:
		return typed == 0
	case int64:
		return typed == 0
	case float64:
		return typed == 0
	case []any:
		return len(typed) == 0
	case []string:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	default:
		return false
	}
}

func e21dFilled(value any) bool {
	return !e21dBlank(value)
}

// e21dDataGet walks a decoded value with dots: data_get($value, 'a.b').
func e21dDataGet(value any, path string) any {
	current := value
	for _, segment := range strings.Split(path, ".") {
		switch typed := current.(type) {
		case map[string]any:
			current = typed[segment]
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(typed) {
				return nil
			}
			current = typed[index]
		default:
			return nil
		}
	}

	return current
}

func e21dDataString(value any, path string) string {
	text, ok := e21dStringValue(e21dDataGet(value, path))
	if !ok {
		return ""
	}

	return text
}

func e21dDataSlice(value any, path string) []any {
	list, ok := e21dDataGet(value, path).([]any)
	if !ok {
		return nil
	}

	return list
}

func e21dDataMap(value any, path string) map[string]any {
	result, ok := e21dDataGet(value, path).(map[string]any)
	if !ok {
		return nil
	}

	return result
}

// e21dOptionalFloat returns a pointer to a number, or nil.
func e21dOptionalFloat(value *float64) any {
	if value == nil {
		return nil
	}

	return *value
}

// e21dOptionalFloatField reads a numeric field, or nil.
func e21dOptionalFloatField(data map[string]any, key string) *float64 {
	value, ok := data[key]
	if !ok || value == nil {
		return nil
	}

	return e21OptionalFloat(value)
}

// e21dInt reads an integer field with PHP's (int) cast.
func e21dInt(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0
		}

		return parsed
	case bool:
		if typed {
			return 1
		}

		return 0
	default:
		return 0
	}
}

func e21dIntField(data map[string]any, key string) int {
	return e21dInt(data[key])
}

// e21dCopy returns the value of a pointer or nil.
func e21dCopy(value *string) *string {
	if value == nil {
		return nil
	}
	text := *value

	return &text
}

// e21dStringPointer returns a pointer to text.
func e21dStringPointer(text string) *string {
	return &text
}

// e21dLower trims and lowercases a string.
func e21dLower(text string) string {
	return strings.ToLower(strings.TrimSpace(text))
}

// e21dSliceOfStrings reads a list of strings from a decoded value.
func e21dSliceOfStrings(value any) []string {
	result := []string{}
	for _, item := range e21dSlice(value) {
		if text, ok := e21dStringValue(item); ok {
			result = append(result, text)
		}
	}

	return result
}

// e21dSlice reads a decoded list, also when PHP encoded a single scalar.
func e21dSlice(value any) []any {
	list, ok := value.([]any)
	if ok {
		return list
	}
	if text, ok := value.([]string); ok {
		converted := make([]any, 0, len(text))
		for _, item := range text {
			converted = append(converted, item)
		}

		return converted
	}
	if value == nil {
		return nil
	}

	return []any{value}
}

func e21dErrorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
