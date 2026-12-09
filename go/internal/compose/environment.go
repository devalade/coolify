package compose

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
)

// keyValues is a PHP array: an ordered map where a repeated key keeps its
// first position and takes the last value.
type keyValues struct {
	order  []string
	values map[string]any
}

func newKeyValues() *keyValues {
	return &keyValues{values: map[string]any{}}
}

func (kv *keyValues) put(key string, value any) {
	if _, exists := kv.values[key]; !exists {
		kv.order = append(kv.order, key)
	}
	kv.values[key] = value
}

func (kv *keyValues) get(key string) (any, bool) {
	value, ok := kv.values[key]

	return value, ok
}

func (kv *keyValues) has(key string) bool {
	_, ok := kv.values[key]

	return ok
}

func (kv *keyValues) count() int {
	return len(kv.order)
}

func (kv *keyValues) keys() []string {
	return append([]string(nil), kv.order...)
}

// convertToKeyValueCollection is convertToKeyValueCollection(): a list of
// "KEY=value" strings and a mapping both become a key/value map.
func convertToKeyValueCollection(environment any) *keyValues {
	converted := newKeyValues()

	switch value := environment.(type) {
	case map[string]any:
		for key, item := range value {
			converted.put(key, item)
		}

		return converted
	case *keyValues:
		return value
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				continue
			}
			key, rest, hasValue := strings.Cut(text, "=")
			if !hasValue {
				if text == "" {
					continue
				}
				converted.put(text, "")

				continue
			}
			converted.put(key, rest)
		}

		return converted
	case nil:
		return converted
	default:
		return converted
	}
}

// merge appends another mapping, as Collection::merge().
func (kv *keyValues) merge(other *keyValues) *keyValues {
	for _, key := range other.order {
		kv.put(key, other.values[key])
	}

	return kv
}

// extractBalancedBraceContent is extractBalancedBraceContent(): the text
// between balanced braces, with the byte offsets of the braces.
func extractBalancedBraceContent(value string, startPos int) (content string, start int, end int, ok bool) {
	if startPos >= len(value) {
		return "", 0, 0, false
	}
	openPos := strings.Index(value[startPos:], "{")
	if openPos == -1 {
		return "", 0, 0, false
	}
	openPos += startPos

	depth := 1
	pos := openPos + 1
	for pos < len(value) && depth > 0 {
		switch value[pos] {
		case '{':
			depth++
		case '}':
			depth--
		}
		pos++
	}
	if depth != 0 {
		return "", 0, 0, false
	}

	return value[openPos+1 : pos-1], openPos, pos - 1, true
}

// splitOnOperatorOutsideNested is splitOnOperatorOutsideNested().
func splitOnOperatorOutsideNested(content string) (variable string, operator string, defaultValue string, ok bool) {
	operators := []string{":-", "-", ":?", "?"}
	depth := 0
	for i := 0; i < len(content); i++ {
		switch content[i] {
		case '{':
			depth++
		case '}':
			depth--
		default:
			if depth != 0 {
				continue
			}
			for _, candidate := range operators {
				if strings.HasPrefix(content[i:], candidate) {
					return content[:i], candidate, content[i+len(candidate):], true
				}
			}
		}
	}

	return "", "", "", false
}

// replaceVariables is replaceVariables(): the variable name inside a reference.
func replaceVariables(value string) string {
	if strings.HasPrefix(value, "${") {
		if content, _, _, ok := extractBalancedBraceContent(value, 0); ok {
			return content
		}

		name := value
		name = strings.TrimPrefix(name, "$")
		name = strings.TrimPrefix(name, "{")
		if index := strings.Index(name, "}"); index >= 0 {
			name = name[:index]
		}

		return name
	}

	if strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}") {
		return value[1 : len(value)-1]
	}

	if strings.HasPrefix(value, "{") {
		if content, _, _, ok := extractBalancedBraceContent("$"+value, 0); ok {
			return content
		}

		name := strings.TrimPrefix(value, "{")
		if index := strings.Index(name, "}"); index >= 0 {
			name = name[:index]
		}

		return name
	}

	if strings.HasPrefix(value, "$") {
		return value[1:]
	}

	return value
}

var referenceNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

// extractEnvironmentReferences is
// extractDockerComposeEnvironmentVariableReferences(): every variable a value
// references, without duplicates.
func extractEnvironmentReferences(value string) []string {
	if !strings.Contains(value, "$") {
		return nil
	}

	seen := map[string]bool{}
	list := []string{}
	for i := 0; i < len(value); i++ {
		if value[i] != '$' {
			continue
		}
		if i > 0 && value[i-1] == '$' {
			continue
		}
		start := i + 1
		if start < len(value) && value[start] == '{' {
			start++
		}
		name := referenceNamePattern.FindString(value[start:])
		if name == "" {
			continue
		}
		if !seen[name] {
			seen[name] = true
			list = append(list, name)
		}
		i = start + len(name) - 1
	}

	return list
}

// coolifyProvidedVariables are the keys that Coolify sets itself.
var coolifyProvidedVariables = map[string]bool{
	"COOLIFY_RESOURCE_UUID":    true,
	"COOLIFY_CONTAINER_NAME":   true,
	"COOLIFY_BRANCH":           true,
	"COOLIFY_URL":              true,
	"COOLIFY_FQDN":             true,
	"COOLIFY_APP_NAME":         true,
	"COOLIFY_PROJECT_NAME":     true,
	"COOLIFY_ENVIRONMENT_NAME": true,
	"COOLIFY_SERVER_IP":        true,
}

// isCoolifyProvidedVariable tells if Coolify sets this variable itself.
func isCoolifyProvidedVariable(key string) bool {
	return coolifyProvidedVariables[key]
}

var referenceStart = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// composeValueReferencesCoolifyProvidedVariable tells if a value starts with a
// reference to a variable that Coolify sets.
func composeValueReferencesCoolifyProvidedVariable(value string) bool {
	match := referenceStart.FindStringSubmatch(value)
	if match == nil {
		return false
	}

	return coolifyProvidedVariables[match[1]]
}

// serviceEnvironmentVariable is parseServiceEnvironmentVariable().
type serviceEnvironmentVariable struct {
	ServiceName string
	Port        string
	HasPort     bool
}

// parseServiceEnvironmentVariable splits a SERVICE_URL_/SERVICE_FQDN_ key.
func parseServiceEnvironmentVariable(key string) serviceEnvironmentVariable {
	lastSegment := key[strings.LastIndex(key, "_")+1:]
	hasPort := digitOnly(lastSegment)

	var serviceName string
	if hasPort {
		switch {
		case strings.HasPrefix(key, "SERVICE_URL_"):
			serviceName = strings.TrimPrefix(key, "SERVICE_URL_")
			serviceName = serviceName[:strings.LastIndex(serviceName, "_")]
		case strings.HasPrefix(key, "SERVICE_FQDN_"):
			serviceName = strings.TrimPrefix(key, "SERVICE_FQDN_")
			serviceName = serviceName[:strings.LastIndex(serviceName, "_")]
		}
	} else {
		switch {
		case strings.HasPrefix(key, "SERVICE_URL_"):
			serviceName = strings.TrimPrefix(key, "SERVICE_URL_")
		case strings.HasPrefix(key, "SERVICE_FQDN_"):
			serviceName = strings.TrimPrefix(key, "SERVICE_FQDN_")
		}
	}

	result := serviceEnvironmentVariable{ServiceName: strings.ToLower(serviceName), HasPort: hasPort}
	if hasPort {
		result.Port = lastSegment
	}

	return result
}

// parseCommandFromMagicEnvVariable is parseCommandFromMagicEnvVariable().
func parseCommandFromMagicEnvVariable(key string) string {
	count := strings.Count(key, "_")
	switch {
	case count == 2:
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			return key[strings.Index(key, "_")+1 : strings.LastIndex(key, "_")]
		}

		return key[strings.Index(key, "_")+1 : strings.LastIndex(key, "_")]
	case count == 3:
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			rest := key[strings.Index(key, "_")+1:]
			return rest[:strings.Index(rest, "_")]
		}
		rest := key[strings.Index(key, "_")+1:]
		return rest[:strings.LastIndex(rest, "_")]
	default:
		return ""
	}
}

func generatedRandom(length int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buffer := make([]byte, length)
	random := make([]byte, length)
	if _, err := rand.Read(random); err != nil {
		for i := range buffer {
			buffer[i] = alphabet[0]
		}

		return string(buffer)
	}
	for i, value := range random {
		buffer[i] = alphabet[int(value)%len(alphabet)]
	}

	return string(buffer)
}

// generateEnvValue is generateEnvValue(): the value of a magic variable. The
// lengths are what the recorded snapshots normalize.
func generateEnvValue(command string, parser *ServiceParser) *string {
	value := func(text string) *string { return &text }
	randomBytes := func(length int) string {
		buffer := make([]byte, length)
		if _, err := rand.Read(buffer); err != nil {
			return strings.Repeat("0", length)
		}

		return string(buffer)
	}

	switch command {
	case "PASSWORD":
		return value(generatedRandom(32))
	case "PASSWORD_64":
		return value(generatedRandom(64))
	case "PASSWORDWITHSYMBOLS":
		return value(generatedRandom(32))
	case "PASSWORDWITHSYMBOLS_64":
		return value(generatedRandom(64))
	case "BASE64_64":
		return value(generatedRandom(64))
	case "BASE64_128":
		return value(generatedRandom(128))
	case "BASE64", "BASE64_32":
		return value(generatedRandom(32))
	case "REALBASE64_64":
		return value(base64.StdEncoding.EncodeToString([]byte(randomBytes(64))))
	case "REALBASE64_128":
		return value(base64.StdEncoding.EncodeToString([]byte(randomBytes(128))))
	case "REALBASE64", "REALBASE64_32":
		return value(base64.StdEncoding.EncodeToString([]byte(randomBytes(32))))
	case "HEX_32":
		return value(hex.EncodeToString([]byte(randomBytes(16))))
	case "HEX_64":
		return value(hex.EncodeToString([]byte(randomBytes(32))))
	case "HEX_128":
		return value(hex.EncodeToString([]byte(randomBytes(64))))
	case "USER":
		return value(generatedRandom(16))
	case "LOWERCASEUSER":
		return value(strings.ToLower(generatedRandom(16)))
	case "SUPABASEANON":
		return parser.p08SupabaseJWT("anon")
	case "SUPABASESERVICE":
		return parser.p08SupabaseJWT("service_role")
	default:
		_ = parser

		return nil
	}
}

var sharedVariableReference = regexp.MustCompile(`{{\s*(\w+)\.([^}\s]+)\s*}}`)

// resolveSharedEnvironmentVariables replaces {{type.KEY}} references.
func (p *ServiceParser) resolveSharedEnvironmentVariables(value string) string {
	if !strings.Contains(value, "{{") {
		return value
	}
	trimmed := strings.TrimSpace(value)
	for _, match := range sharedVariableReference.FindAllStringSubmatch(trimmed, -1) {
		switch match[1] {
		case "team", "project", "environment", "server":
			if resolved, ok := p.SharedVariables[match[1]+"."+match[2]]; ok {
				trimmed = strings.ReplaceAll(trimmed, match[0], resolved)
			}
		}
	}

	return trimmed
}

// dockerComposeEnvironmentVariableIsRequired is
// dockerComposeEnvironmentVariableIsRequired().
func dockerComposeEnvironmentVariableIsRequired(compose string, key string) bool {
	if strings.TrimSpace(compose) == "" {
		return false
	}
	needle := "${" + key
	offset := 0
	for {
		index := strings.Index(compose[offset:], needle)
		if index == -1 {
			return false
		}
		index += offset
		offset = index + 1
		if index > 0 && compose[index-1] == '$' {
			continue
		}
		after := index + len(needle)
		if after < len(compose) && (compose[after] == '?' || strings.HasPrefix(compose[after:], ":?")) {
			return true
		}
	}
}

// extractPassthroughKeys is extractDockerComposePassthroughKeys(): the keys
// whose value is only the name, so Compose reads it from the environment.
func extractPassthroughKeys(environment any) []string {
	seen := map[string]bool{}
	list := []string{}
	switch value := environment.(type) {
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if !ok || strings.Contains(text, "=") || text == "" {
				continue
			}
			if !seen[text] {
				seen[text] = true
				list = append(list, text)
			}
		}
	case map[string]any:
		for key, item := range value {
			if item == nil && key != "" && !seen[key] {
				seen[key] = true
				list = append(list, key)
			}
		}
	}

	return list
}

// fillBareReferenceDefaults is fillDockerComposeDefaultsForBareReferences(): a
// variable with a bare reference and one default gets that default.
func (p *ServiceParser) fillBareReferenceDefaults(existingKeys map[string]bool) {
	raw := p.DockerComposeRaw
	if strings.TrimSpace(raw) == "" {
		return
	}
	for _, key := range p.EnvironmentVariableKeysSorted() {
		variable := p.EnvironmentVariables[key]
		if variable.Value != nil || existingKeys[key] {
			continue
		}
		defaultValue := bareReferenceDefault(raw, key)
		if defaultValue != "" && !strings.Contains(defaultValue, "$") {
			value := defaultValue
			variable.Value = &value
		}
	}
}

// bareReferenceDefault is dockerComposeBareReferenceDefault().
func bareReferenceDefault(compose string, key string) string {
	if !hasBareReference(compose, key) {
		return ""
	}

	defaults := map[string]bool{}
	offset := 0
	needle := "${" + key
	for {
		index := strings.Index(compose[offset:], needle)
		if index == -1 {
			break
		}
		index += offset
		offset = index + 2
		if index > 0 && compose[index-1] == '$' {
			continue
		}
		content, _, _, ok := extractBalancedBraceContent(compose[index:], 0)
		if !ok {
			continue
		}
		variable, operator, defaultValue, found := splitOnOperatorOutsideNested(content)
		if !found || variable != key {
			continue
		}
		if strings.Contains(operator, "?") {
			return ""
		}
		defaults[defaultValue] = true
	}
	if len(defaults) != 1 {
		return ""
	}
	for defaultValue := range defaults {
		return defaultValue
	}

	return ""
}

// hasBareReference reports whether the compose file references the key without
// an operator.
func hasBareReference(compose string, key string) bool {
	for i := 0; i < len(compose); i++ {
		if compose[i] != '$' || (i > 0 && compose[i-1] == '$') {
			continue
		}
		rest := compose[i+1:]
		if strings.HasPrefix(rest, "{") {
			rest = rest[1:]
			if strings.HasPrefix(rest, key) && len(rest) > len(key) && rest[len(key)] == '}' {
				return true
			}

			continue
		}
		if strings.HasPrefix(rest, key) {
			after := len(key)
			if len(rest) == after {
				return true
			}
			char := rest[after]
			if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') && char != '_' {
				return true
			}
		}
	}

	return false
}

// syncRequired is syncDockerComposeEnvironmentVariableRequiredState().
func (p *ServiceParser) syncRequired() {
	for _, key := range p.EnvironmentVariableKeysSorted() {
		variable := p.EnvironmentVariables[key]
		variable.IsRequired = dockerComposeEnvironmentVariableIsRequired(p.DockerComposeRaw, key)
	}
}

// generateDockerComposeServiceName is generateDockerComposeServiceName().
func generateDockerComposeServiceName(serviceNames []string) *keyValues {
	names := newKeyValues()
	for _, name := range serviceNames {
		names.put("SERVICE_NAME_"+upperUnderscore(name), name)
	}

	return names
}
