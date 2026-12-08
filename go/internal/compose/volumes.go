package compose

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// baseConfigurationDir is the directory of the Coolify configuration on the host.
const baseConfigurationDir = "/data/coolify"

var volumeVariablePattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?-([^}]*))?\}`)

// composeVolumeSourceVariables are the plain env values that the volume sources
// can resolve, as composeVolumeSourceVariables().
func (p *ServiceParser) composeVolumeSourceVariables() map[string]string {
	variables := map[string]string{}
	for key, variable := range p.EnvironmentVariables {
		if variable.Value == nil || *variable.Value == "" {
			continue
		}
		if strings.Contains(*variable.Value, "$") {
			continue
		}
		variables[key] = *variable.Value
	}

	return variables
}

// resolveVolumeSourceVariables is resolveComposeVolumeSourceVariables().
func resolveVolumeSourceVariables(source string, variables map[string]string) string {
	resolve := func(values map[string]string) string {
		return volumeVariablePattern.ReplaceAllStringFunc(source, func(match string) string {
			groups := volumeVariablePattern.FindStringSubmatch(match)
			value := values[groups[1]]
			if value != "" {
				return value
			}
			if groups[2] != "" {
				return groups[2]
			}

			return "${" + groups[1] + "}"
		})
	}

	withoutValues := resolve(map[string]string{})
	if variables == nil {
		return withoutValues
	}
	withValues := resolve(variables)
	if isLocalVolumeSource(withValues) {
		return withValues
	}

	return withoutValues
}

// validateShellSafePath is validateShellSafePath().
func validateShellSafePath(input string, context string) error {
	forbidden := []struct{ char, description string }{
		{"`", "backtick (command substitution)"},
		{"$(", "command substitution"},
		{"${", "variable substitution with potential command injection"},
		{"|", "pipe operator"},
		{"&", "background/AND operator"},
		{";", "command separator"},
		{"\n", "newline (command separator)"},
		{"\r", "carriage return"},
		{"\t", "tab (token separator)"},
		{">", "output redirection"},
		{"<", "input redirection"},
	}
	for _, entry := range forbidden {
		if strings.Contains(input, entry.char) {
			return fmt.Errorf("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, entry.char, entry.description)
		}
	}

	return nil
}

// legacyReplaceLocalSource is legacyReplaceLocalSource().
func legacyReplaceLocalSource(source string, directory string) string {
	if strings.HasPrefix(source, ".") {
		source = directory + source[1:]
	}
	if strings.HasPrefix(source, "~") {
		source = directory + source[1:]
	}
	if strings.HasPrefix(source, "..") {
		source = directory + source[2:]
	}
	if strings.HasSuffix(source, "/") && source != "/" {
		source = source[:len(source)-1]
	}

	return source
}

// replaceLocalSource is replaceLocalSource(): a source with a ".." segment is
// resolved the way Docker Compose resolves it.
func replaceLocalSource(source string, directory string) (string, error) {
	if !hasSegment(source, "..") {
		return legacyReplaceLocalSource(source, directory), nil
	}

	path := source
	switch {
	case strings.HasPrefix(path, "~"):
		path = directory + path[1:]
	case !strings.HasPrefix(path, "/"):
		path = directory + "/" + path
	}

	segments := []string{}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." {
			continue
		}
		if segment == ".." {
			if len(segments) == 0 {
				return "", fmt.Errorf("Volume source %s resolves to a path above /. Remove some ../ segments.", source)
			}
			segments = segments[:len(segments)-1]

			continue
		}
		segments = append(segments, segment)
	}

	resolved := "/" + strings.Join(segments, "/")
	if err := validateShellSafePath(resolved, "volume source"); err != nil {
		return "", err
	}

	return resolved, nil
}

func hasSegment(value string, segment string) bool {
	for _, part := range strings.Split(value, "/") {
		if part == segment {
			return true
		}
	}

	return false
}

// resolveComposeBindSource is resolveComposeBindSource().
func resolveComposeBindSource(source string, directory string, existingFsPath *string) (string, error) {
	legacy := legacyReplaceLocalSource(source, directory)
	if existingFsPath != nil {
		pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(legacy) + `(-pr-\d+)?$`)
		if *existingFsPath != "" && pattern.MatchString(*existingFsPath) {
			return legacy, nil
		}
	}

	return replaceLocalSource(source, directory)
}

// composeLongBindVolume is composeLongBindVolume(): a long-syntax bind keeps the
// options that Docker Compose accepts.
func composeLongBindVolume(volume map[string]any, source string) map[string]any {
	result := map[string]any{}
	for key, value := range volume {
		if key == "type" || key == "source" || key == "target" || key == "read_only" || key == "consistency" || key == "bind" || strings.HasPrefix(key, "x-") {
			result[key] = value
		}
	}
	if target, ok := result["target"].(string); ok {
		if match := regexp.MustCompile(`^(.+):(ro|rw)$`).FindStringSubmatch(target); match != nil {
			result["target"] = match[1]
			if _, exists := result["read_only"]; !exists {
				result["read_only"] = match[2] == "ro"
			}
		}
	}
	result["source"] = source
	bind, ok := result["bind"].(map[string]any)
	if !ok {
		bind = map[string]any{}
	}
	if _, exists := bind["create_host_path"]; !exists {
		bind["create_host_path"] = true
	}
	result["bind"] = bind

	return result
}

// composeBindKeepsMissingHostPath is composeBindKeepsMissingHostPath().
func composeBindKeepsMissingHostPath(volume any) bool {
	mapping, ok := volume.(map[string]any)
	if !ok {
		return false
	}
	bind, ok := mapping["bind"].(map[string]any)
	if !ok {
		return false
	}
	createHostPath, exists := bind["create_host_path"]
	if !exists || truthy(createHostPath) {
		return false
	}
	_, hasContent := mapping["content"]

	return !hasContent
}

// parsedVolume is parseDockerVolumeString().
type parsedVolume struct {
	Source *string
	Target *string
	Mode   *string
}

var validVolumeModes = map[string]bool{
	"ro": true, "rw": true, "z": true, "Z": true, "rslave": true, "rprivate": true,
	"rshared": true, "slave": true, "private": true, "shared": true, "cached": true,
	"delegated": true, "consistent": true,
}

// parseDockerVolumeString is parseDockerVolumeString().
func parseDockerVolumeString(volumeString string, variables map[string]string) (parsedVolume, error) {
	volumeString = phpTrim(volumeString)
	result := parsedVolume{}

	var variableTexts []string
	protected := regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllStringFunc(volumeString, func(match string) string {
		variableTexts = append(variableTexts, match)

		return "\x00" + itoa(len(variableTexts)-1) + "\x00"
	})
	restore := func(part *string) {
		if part == nil {
			return
		}
		pattern := regexp.MustCompile("\x00(\\d+)\x00")
		restored := pattern.ReplaceAllStringFunc(*part, func(match string) string {
			index, _ := atoi(pattern.FindStringSubmatch(match)[1])
			if index < len(variableTexts) {
				return variableTexts[index]
			}

			return match
		})
		*part = restored
	}

	var source, target, mode *string
	set := func(value string) *string { return &value }

	colonCount := strings.Count(protected, ":")
	switch {
	case colonCount == 0:
		source = set(protected)
		target = set(protected)
	case colonCount == 1:
		parts := strings.SplitN(protected, ":", 2)
		source = set(parts[0])
		target = set(parts[1])
	case colonCount == 2:
		if regexp.MustCompile(`^[A-Za-z]:`).MatchString(protected) {
			if second := strings.Index(protected[2:], ":"); second >= 0 {
				second += 2
				source = set(protected[:second])
				target = set(protected[second+1:])
			} else {
				source = set(protected)
				target = set(protected)
			}
		} else {
			lastColon := strings.LastIndex(protected, ":")
			possibleMode := protected[lastColon+1:]
			if isVolumeMode(possibleMode) {
				mode = set(possibleMode)
				withoutMode := protected[:lastColon]
				if colon := strings.Index(withoutMode, ":"); colon >= 0 {
					source = set(withoutMode[:colon])
					target = set(withoutMode[colon+1:])
				} else {
					source = set(withoutMode)
					target = set(withoutMode)
				}
			} else {
				first := strings.Index(protected, ":")
				source = set(protected[:first])
				target = set(protected[first+1:])
			}
		}
	default:
		if regexp.MustCompile(`^[A-Za-z]:`).MatchString(protected) {
			second := strings.Index(protected[2:], ":")
			if second >= 0 {
				second += 2
				source = set(protected[:second])
				remaining := protected[second+1:]
				last := strings.LastIndex(remaining, ":")
				if last >= 0 {
					possibleMode := remaining[last+1:]
					if validVolumeModes[possibleMode] {
						mode = set(possibleMode)
						target = set(remaining[:last])
					} else {
						target = set(remaining)
					}
				} else {
					target = set(remaining)
				}
			} else {
				source = set(protected)
				target = set(protected)
			}
		} else {
			first := strings.Index(protected, ":")
			source = set(protected[:first])
			remaining := protected[first+1:]
			last := strings.LastIndex(remaining, ":")
			if last >= 0 {
				possibleMode := remaining[last+1:]
				if isVolumeMode(possibleMode) {
					mode = set(possibleMode)
					target = set(remaining[:last])
				} else {
					target = set(remaining)
				}
			} else {
				target = set(remaining)
			}
		}
	}

	restore(source)
	restore(target)
	restore(mode)

	if source != nil && *source != "" {
		resolved := resolveVolumeSourceVariables(*source, variables)
		source = &resolved
	}

	if source != nil {
		withoutVariables := regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`).ReplaceAllString(*source, "")
		if err := validateShellSafePath(withoutVariables, "volume source"); err != nil {
			return result, fmt.Errorf("Invalid Docker volume definition: %s Please use safe path names without shell metacharacters.", err.Error())
		}
		if variables != nil && isLocalVolumeSource(*source) {
			if match := regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`).FindStringSubmatch(*source); match != nil {
				return result, fmt.Errorf("Invalid Docker volume definition: the host path %s uses the variable %s, which has no value. Set %s in the environment variables of the resource, or add a default, for example ${%s:-/data}.", *source, match[1], match[1], match[1])
			}
		}
	}

	if target != nil {
		if strings.Contains(*target, "${") {
			return result, fmt.Errorf("Invalid Docker volume definition: the container path %s contains a variable. Coolify does not support variables in the container path of a volume. Write the path without variables, for example /app/data.", *target)
		}
		if err := validateShellSafePath(*target, "volume target"); err != nil {
			return result, fmt.Errorf("Invalid Docker volume definition: %s Please use safe path names without shell metacharacters.", err.Error())
		}
	}

	result.Source = source
	result.Target = target
	result.Mode = mode

	return result, nil
}

func isVolumeMode(possibleMode string) bool {
	for _, part := range strings.Split(possibleMode, ",") {
		if !validVolumeModes[phpTrim(part)] {
			return false
		}
	}

	return true
}

// composeEnvFilesWithCoolifyEnv puts Coolify's .env file at the end of the
// env_file list.
func composeEnvFilesWithCoolifyEnv(envFile any) []any {
	entries := composeEnvFileEntries(envFile)
	result := make([]any, 0, len(entries)+1)
	seen := map[string]bool{}
	appendUnique := func(entry any) {
		key := fmt.Sprint(entry)
		if seen[key] {
			return
		}
		seen[key] = true
		result = append(result, entry)
	}
	for _, entry := range entries {
		if isCoolifyEnvFile(entry) {
			continue
		}
		appendUnique(entry)
	}
	appendUnique(".env")

	return result
}

func composeEnvFileEntries(envFile any) []any {
	if envFile == nil {
		return nil
	}
	if list, ok := envFile.([]any); ok {
		return list
	}

	return []any{envFile}
}

func isCoolifyEnvFile(entry any) bool {
	path := entry
	if mapping, ok := entry.(map[string]any); ok {
		path = mapping["path"]
	}

	value := str(path)

	return value == ".env" || value == "./.env"
}

// itoa and atoi are local to keep the parser readable.
func itoa(value int) string {
	return fmt.Sprintf("%d", value)
}

func atoi(value string) (int, error) {
	result := 0
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return 0, errors.New("not a number")
		}
		result = result*10 + int(value[i]-'0')
	}

	return result, nil
}
