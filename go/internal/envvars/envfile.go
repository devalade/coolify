// Package envvars is the Go port of the environment-variable helpers of
// bootstrap/helpers/shared.php (parseEnvFormatToArray, parseEnvVariable,
// generateEnvValue, resolveSharedEnvironmentVariables, the docker-compose
// environment introspection helpers) and of app/Support/RemoteSecretReferences.php.
//
// It holds behavior only: no database and no framework. A caller supplies the
// shared-variable lookup and the secret values.
package envvars

import (
	"regexp"
	"strings"
)

// Entry is one KEY=value line of an environment file.
type Entry struct {
	Key string
	// Value is the value without its quotes and without an inline comment.
	Value string
	// Comment is the inline comment after the value, if there is one.
	Comment *string
}

// ParseFile is parseEnvFormatToArray(): it reads .env text into its entries in
// file order. A repeated key keeps its first position and takes the last value,
// the way the PHP array does.
func ParseFile(contents string) []Entry {
	entries := []Entry{}
	index := map[string]int{}

	for _, line := range strings.Split(contents, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		equals := strings.Index(line, "=")
		if equals == -1 {
			continue
		}
		key := line[:equals]
		valueAndComment := line[equals+1:]
		var value, remainder string

		switch {
		case valueAndComment == "":
		case valueAndComment[0] == '"' || valueAndComment[0] == '\'':
			quote := valueAndComment[0]
			if closing := strings.IndexByte(valueAndComment[1:], quote); closing >= 0 {
				value = valueAndComment[1 : closing+1]
				remainder = valueAndComment[closing+2:]
			} else {
				value = valueAndComment[1:]
			}
		default:
			if match := inlineCommentPattern.FindStringIndex(valueAndComment); match != nil {
				remainder = valueAndComment[match[0]:]
				value = valueAndComment[:match[0]]
			} else {
				value = valueAndComment
			}
			// Like a .env file, an unquoted value loses its edge whitespace. Quotes keep it.
			value = trimPHP(value)
		}

		var comment *string
		if hash := strings.IndexByte(remainder, '#'); hash >= 0 {
			if text := trimPHP(remainder[hash+1:]); text != "" {
				comment = &text
			}
		}

		entry := Entry{Key: key, Value: value, Comment: comment}
		if position, exists := index[key]; exists {
			entries[position] = entry

			continue
		}
		index[key] = len(entries)
		entries = append(entries, entry)
	}

	return entries
}

var inlineCommentPattern = regexp.MustCompile(`\s+#`)

// FormatValue is formatEnvValueForDevView(): the form that ParseFile reads back
// unchanged. It reports false when the format cannot hold the value, which is a
// line break or a value that needs quotes and has both quote types.
func FormatValue(value string) (string, bool) {
	if strings.Contains(value, "\n") {
		return "", false
	}
	needsQuotes := strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'") ||
		inlineCommentPattern.MatchString(value) || value != trimPHP(value)
	if !needsQuotes {
		return value, true
	}
	if !strings.Contains(value, "'") {
		return "'" + value + "'", true
	}
	if !strings.Contains(value, `"`) {
		return `"` + value + `"`, true
	}

	return "", false
}

// Flag is one "# coolify:" flag and its default value, in the order that an
// unknown-flag error message lists them.
type Flag struct {
	Name    string
	Default bool
}

// DevViewEntry is a parsed developer-view line with the flags of its directive.
// A key without a directive has empty settings, which keeps its current flags.
type DevViewEntry struct {
	Entry
	Settings map[string]bool
}

// ParseDevView is parseEnvDevView(): ParseFile plus the flags of the
// "# coolify:" line directly above a key line, as "is_<flag>" settings. It
// returns an error when a directive is not directly above a KEY=value line, or
// has an unknown flag or value.
func ParseDevView(contents string, flags []Flag) ([]DevViewEntry, error) {
	defaults := make(map[string]bool, len(flags))
	allowed := make([]string, 0, len(flags))
	for _, flag := range flags {
		defaults[flag.Name] = flag.Default
		allowed = append(allowed, flag.Name)
	}

	var directive map[string]bool
	directiveLine := 0
	settingsByKey := map[string]map[string]bool{}

	for index, line := range strings.Split(contents, "\n") {
		isKeyLine := line != "" && !strings.HasPrefix(line, "#") && strings.Contains(line, "=")
		if directive != nil && !isKeyLine {
			return nil, notAboveKeyError(directiveLine)
		}

		switch {
		case isKeyLine:
			settingsByKey[line[:strings.Index(line, "=")]] = directive
			directive = nil
		case strings.HasPrefix(line, "# coolify:"):
			directiveLine = index + 1
			names := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "# coolify:")))
			if len(names) == 0 {
				return nil, directiveWithoutFlagsError(directiveLine)
			}

			directive = map[string]bool{}
			for _, name := range names {
				flagName, value, hasValue := strings.Cut(name, "=")
				if !hasValue {
					value = "true"
				}
				if _, known := defaults[flagName]; !known {
					return nil, unknownFlagError(directiveLine, flagName, allowed)
				}
				if value != "true" && value != "false" {
					return nil, flagValueError(directiveLine, flagName)
				}
				directive["is_"+flagName] = value == "true"
			}
		}
	}
	if directive != nil {
		return nil, notAboveKeyError(directiveLine)
	}

	entries := ParseFile(contents)
	parsed := make([]DevViewEntry, 0, len(entries))
	for _, entry := range entries {
		settings := settingsByKey[entry.Key]
		if settings == nil {
			settings = map[string]bool{}
		}
		parsed = append(parsed, DevViewEntry{Entry: entry, Settings: settings})
	}

	return parsed, nil
}

// trimPHP trims the characters that PHP's trim() strips by default.
func trimPHP(value string) string {
	return strings.Trim(value, " \t\n\r\x00\x0B")
}
