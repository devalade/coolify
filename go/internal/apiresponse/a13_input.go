package apiresponse

import (
	"encoding/json"
	"io"
	"strings"

	"go.laravel.com/web"
)

// A13Body reads the JSON object of a request body the way the PHP API does: the
// global TrimStrings and ConvertEmptyStringsToNull middleware run first, then
// validateIncomingRequest() rejects a body that is not JSON, does not parse, or
// is empty. It returns the normalized object, or the 400 response.
func A13Body(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return nil, A13InvalidRequest("Content-Type must be application/json.")
	}

	var raw []byte
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, A13InvalidRequest("Invalid JSON.")
		}
		raw = body
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil || !a13TruthyJSON(decoded) {
		return nil, A13InvalidRequest("Invalid JSON.")
	}

	object, ok := decoded.(map[string]any)
	if !ok || len(object) == 0 {
		return nil, A13InvalidRequest("Empty JSON.")
	}

	for key, value := range object {
		object[key] = a13NormalizeInput(value)
	}

	return object, nil
}

// A13InvalidRequest answers the 400 body of validateIncomingRequest().
func A13InvalidRequest(detail string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   detail,
	}).WithStatus(400)
}

// a13TruthyJSON mirrors the `if (! json_decode($body))` check of PHP: null,
// false, zero, "0", "", and an empty list are invalid bodies.
func a13TruthyJSON(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed != "" && typed != "0"
	case []any:
		return len(typed) > 0
	}

	return true
}

// a13NormalizeInput applies TrimStrings and ConvertEmptyStringsToNull, which
// every API request passes through in PHP.
func a13NormalizeInput(value any) any {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}

		return trimmed
	case []any:
		for index, item := range typed {
			typed[index] = a13NormalizeInput(item)
		}

		return typed
	case map[string]any:
		for key, item := range typed {
			typed[key] = a13NormalizeInput(item)
		}

		return typed
	}

	return value
}
