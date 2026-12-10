package deploy

import (
	"encoding/json"
	"io"
	"strings"

	"go.laravel.com/web"

	"app/middleware"
)

// a09Body reads the JSON object of a request body, with the global trim and
// empty-to-null middleware applied. A body that is absent or not a JSON object
// reads as no input, which is what $request->all() returns for it.
func a09Body(r *web.Request) map[string]any {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	object, ok := decoded.(map[string]any)
	if !ok {
		return nil
	}
	normalized := make(map[string]any, len(object))
	for key, value := range object {
		normalized[key] = a09NormalizeInput(value)
	}

	return normalized
}

// a09NormalizeInput applies TrimStrings and ConvertEmptyStringsToNull to one
// request value.
func a09NormalizeInput(value any) any {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}

		return trimmed
	case []any:
		for index := range typed {
			typed[index] = a09NormalizeInput(typed[index])
		}

		return typed
	case map[string]any:
		for key, child := range typed {
			typed[key] = a09NormalizeInput(child)
		}

		return typed
	}

	return value
}

// a09TokenCan reports whether the API token carries an ability, the
// $request->user()->tokenCan() check of the PHP controller.
func a09TokenCan(r *web.Request, ability string) bool {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return false
	}

	return token.Can(ability)
}
