package projects

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/web"
)

// a02NamePattern and a02DescriptionPattern are ValidationPatterns::NAME_PATTERN
// and DESCRIPTION_PATTERN as Go regular expressions.
var (
	a02NamePattern        = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	a02DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
)

// a02Field validates one accepted field of a request body. a02Validate also
// rejects every other field, as the PHP controller does with array_diff.
type a02Field struct {
	name     string
	validate func(map[string]any) []string
}

// a02NameFields returns the name rule of ValidationPatterns::nameRules. A
// required name must be sent; an optional one may be left out or null.
func a02NameFields(required bool) a02Field {
	return a02Field{
		name: "name",
		validate: func(input map[string]any) []string {
			value, present := input["name"]
			if !present || value == nil {
				if required {
					return []string{"The name field is required."}
				}

				return nil
			}

			text, ok := value.(string)
			if !ok {
				return []string{"The name field must be a string."}
			}

			messages := make([]string, 0, 3)
			if utf8.RuneCountInString(text) < 3 {
				messages = append(messages, "The name must be at least 3 characters.")
			}
			if utf8.RuneCountInString(text) > 255 {
				messages = append(messages, "The name may not be greater than 255 characters.")
			}
			if !a02NamePattern.MatchString(text) {
				messages = append(messages, "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
			}

			return messages
		},
	}
}

// a02DescriptionField returns the description rule of
// ValidationPatterns::descriptionRules, which allows null.
func a02DescriptionField() a02Field {
	return a02Field{
		name: "description",
		validate: func(input map[string]any) []string {
			value, present := input["description"]
			if !present || value == nil {
				return nil
			}

			text, ok := value.(string)
			if !ok {
				return []string{"The description field must be a string."}
			}

			messages := make([]string, 0, 2)
			if utf8.RuneCountInString(text) > 255 {
				messages = append(messages, "The description may not be greater than 255 characters.")
			}
			if !a02DescriptionPattern.MatchString(text) {
				messages = append(messages, "The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &")
			}

			return messages
		},
	}
}

// a02Validate checks the accepted fields and reports every other field of the
// body as not allowed. It returns nil when nothing failed.
func a02Validate(input map[string]any, fields ...a02Field) map[string][]string {
	allowed := make(map[string]bool, len(fields))
	errors := map[string][]string{}

	for _, field := range fields {
		allowed[field.name] = true
		if messages := field.validate(input); len(messages) > 0 {
			errors[field.name] = messages
		}
	}

	for key := range input {
		if !allowed[key] {
			errors[key] = []string{"This field is not allowed."}
		}
	}

	if len(errors) == 0 {
		return nil
	}

	return errors
}

// a02JSONBody reads a JSON object body and applies the PHP request middleware:
// TrimStrings trims every string value, and ConvertEmptyStringsToNull turns a
// blank one into null. It returns the response of a body PHP rejects with 400.
func a02JSONBody(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return nil, a02BadRequest("Content-Type must be application/json.")
	}

	var raw []byte
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, a02BadRequest("Invalid JSON.")
		}
		raw = body
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil || !a02TruthyJSON(decoded) {
		return nil, a02BadRequest("Invalid JSON.")
	}

	object, ok := decoded.(map[string]any)
	if !ok || len(object) == 0 {
		return nil, a02BadRequest("Empty JSON.")
	}

	for key, value := range object {
		object[key] = a02NormalizeInput(value)
	}

	return object, nil
}

// a02TruthyJSON mirrors the `if (! json_decode($body))` check: null, false,
// zero, "0", "", and an empty list are invalid bodies.
func a02TruthyJSON(value any) bool {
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

// a02NormalizeInput applies TrimStrings and ConvertEmptyStringsToNull.
func a02NormalizeInput(value any) any {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}

		return trimmed
	case []any:
		for index, item := range typed {
			typed[index] = a02NormalizeInput(item)
		}

		return typed
	case map[string]any:
		for key, item := range typed {
			typed[key] = a02NormalizeInput(item)
		}

		return typed
	}

	return value
}

// a02String reads a validated string field.
func a02String(input map[string]any, name string) string {
	value, _ := input[name].(string)

	return value
}

// a02OptionalString reads a nullable string field.
func a02OptionalString(input map[string]any, name string) *string {
	value, ok := input[name].(string)
	if !ok {
		return nil
	}

	return &value
}

// a02ValidationFailed answers 422 with the body PHP builds from a MessageBag.
func a02ValidationFailed(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(422)
}

// a02Message answers status with the message of a PHP response()->json call.
func a02Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a02BadRequest answers the 400 body of validateIncomingRequest().
func a02BadRequest(detail string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   detail,
	}).WithStatus(400)
}

// a02InvalidToken answers the body of invalidTokenResponse().
func a02InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(400)
}

// a02Unauthorized answers the 403 of a failed $this->authorize call.
func a02Unauthorized() *web.Response {
	return a02Message(403, "This action is unauthorized.")
}
