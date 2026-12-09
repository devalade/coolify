package imagescan

import (
	"regexp"
	"strings"
)

// e21dVariablePattern is the Compose variable syntax: ${KEY}, ${KEY:-default},
// ${KEY-default}, ${KEY:+value}, $KEY.
const e21dVariablePatternText = `\$\{(?P<key>[A-Za-z_][A-Za-z0-9_]*)(?:(?P<op>:?[-?+])(?P<default>[^}]*))?\}|\$(?P<bare>[A-Za-z_][A-Za-z0-9_]*)`

var (
	e21dVariablePattern = regexp.MustCompile(e21dVariablePatternText)
	e21dVariableOnly    = regexp.MustCompile(`^` + e21dVariablePatternText + `$`)
	e21dTagPrefix       = regexp.MustCompile(`^[^$:@\s]+(?::[0-9]+)?(?:/[^$:@\s]+)*$`)
)

// E21dComposeImage is an image of a compose file that a variable sets, in one
// of the two forms a security update can change: the whole image or the tag
// only.
type E21dComposeImage struct {
	Key     string
	TagOnly bool
	Prefix  string
	Default *string
}

// E21dParseComposeImage parses an image that a variable sets. It returns nil
// for an image without a variable, or with a form Coolify cannot change.
func E21dParseComposeImage(image string) *E21dComposeImage {
	image = strings.TrimSpace(image)
	if groups := e21dVariableOnly.FindStringSubmatch(image); groups != nil {
		return e21dComposeImageFrom(groups, false, "")
	}

	// `repo:${TAG}`: the variable is the whole tag.
	index := strings.LastIndex(image, ":")
	for index >= 0 {
		prefix, suffix := image[:index], image[index+1:]
		if e21dTagPrefix.MatchString(prefix) {
			if groups := e21dVariableOnly.FindStringSubmatch(suffix); groups != nil {
				return e21dComposeImageFrom(groups, true, prefix)
			}
		}
		index = strings.LastIndex(image[:index], ":")
	}

	return nil
}

func e21dComposeImageFrom(groups []string, tagOnly bool, prefix string) *E21dComposeImage {
	values := e21dNamedGroups(e21dVariableOnly, groups)
	key := values["bare"]
	if key == "" {
		key = values["key"]
	}
	// `${TAG:+value}` sets no value that Coolify can change.
	if strings.HasSuffix(values["op"], "+") {
		return nil
	}
	var defaultValue *string
	if strings.HasSuffix(values["op"], "-") {
		value := values["default"]
		defaultValue = &value
	}

	return &E21dComposeImage{Key: key, TagOnly: tagOnly, Prefix: prefix, Default: defaultValue}
}

// e21dNamedGroups maps the named groups of a regexp to their values.
func e21dNamedGroups(expression *regexp.Regexp, match []string) map[string]string {
	values := map[string]string{}
	for index, name := range expression.SubexpNames() {
		if index < len(match) && name != "" {
			values[name] = match[index]
		}
	}

	return values
}

// E21dComposeImageKeys returns the names of the variables in the image.
func E21dComposeImageKeys(image string) []string {
	result := []string{}
	for _, match := range e21dVariablePattern.FindAllStringSubmatch(image, -1) {
		values := e21dNamedGroups(e21dVariablePattern, match)
		key := values["bare"]
		if key == "" {
			key = values["key"]
		}
		if key != "" && !containsString(result, key) {
			result = append(result, key)
		}
	}

	return result
}

// E21dHasComposeVariable is true when the image names a variable at all.
func E21dHasComposeVariable(image string) bool {
	return strings.Contains(image, "$")
}

// E21dInterpolateComposeImage returns the image Compose starts with these
// variable values. An empty value counts as not set. It returns false when a
// variable has no value and no default, or requires one.
func E21dInterpolateComposeImage(image string, values map[string]string) (string, bool) {
	unresolved := false
	replaced := e21dReplaceVariables(strings.TrimSpace(image), func(key, op, defaultValue string) string {
		if key == "" {
			return "$"
		}
		value, isSet := values[key]
		if !isSet || value == "" {
			value, isSet = "", false
		}
		if strings.HasSuffix(op, "+") {
			if isSet {
				return defaultValue
			}

			return ""
		}
		if isSet {
			return value
		}
		if strings.HasSuffix(op, "-") {
			return defaultValue
		}
		unresolved = true

		return ""
	})
	if unresolved {
		return "", false
	}

	return replaced, true
}

// e21dReplaceVariables replaces every `$$` and variable of the image.
func e21dReplaceVariables(image string, replace func(key, op, defaultValue string) string) string {
	var builder strings.Builder
	index := 0
	for index < len(image) {
		if image[index] == '$' {
			if index+1 < len(image) && image[index+1] == '$' {
				builder.WriteString("$")
				index += 2

				continue
			}
			rest := image[index:]
			loc := e21dVariablePattern.FindStringIndex(rest)
			if loc != nil && loc[0] == 0 {
				match := e21dVariablePattern.FindStringSubmatch(rest)
				values := e21dNamedGroups(e21dVariablePattern, match)
				key := values["bare"]
				if key == "" {
					key = values["key"]
				}
				builder.WriteString(replace(key, values["op"], values["default"]))
				index += loc[1]

				continue
			}
		}
		builder.WriteByte(image[index])
		index++
	}

	return builder.String()
}

// E21dResolveComposeImage is the image Compose starts when the variable has
// this value (nil: not set, so the default applies).
func (c E21dComposeImage) Resolve(value *string) *string {
	text := ""
	if value != nil {
		text = *value
	}
	if text == "" && c.Default != nil {
		text = *c.Default
	}
	if text == "" {
		return nil
	}
	if c.TagOnly {
		resolved := c.Prefix + ":" + text

		return &resolved
	}

	return &text
}
