package models

import (
	"regexp"

	"go.laravel.com/db"
)

// htmlTagPattern matches the tags PHP strip_tags removes. The text between
// tags stays, as it does in PHP.
var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// stripTags removes HTML tags from a name or description, like the PHP
// HasSafeStringAttribute setters.
func stripTags(value string) string {
	return htmlTagPattern.ReplaceAllString(value, "")
}

func stripTagsPointer(value *string) *string {
	if value == nil {
		return nil
	}
	sanitized := stripTags(*value)

	return &sanitized
}

// sanitizeNameValues applies a model's name setter to an update. customize is
// the extra transform a model declares, or nil when the name only loses tags.
func sanitizeNameValues(values db.Values, customize func(string) string) {
	name, ok := values["name"].(string)
	if !ok {
		return
	}
	if customize == nil {
		values["name"] = stripTags(name)

		return
	}

	values["name"] = customize(stripTags(name))
}

func sanitizeDescriptionValues(values db.Values) {
	if description, ok := values["description"].(string); ok {
		values["description"] = stripTags(description)
	}
}
