package envvars

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Assignment is one environment entry of a compose service, as
// extractHardcodedEnvironmentVariables() reads it.
type Assignment struct {
	Service string
	Key     string
	// Value is the parsed YAML value: a string for a KEY=value list item, the
	// YAML scalar for a mapping entry, or nil for an entry without a value.
	Value any
	// Comment is the inline comment of the entry, if the raw YAML has one.
	Comment *string
	// Passthrough is true when the entry only names a variable, so Compose reads
	// it from the environment.
	Passthrough bool
}

// Info is dockerComposeEnvironmentVariableInfo(): where the compose file
// references a variable, the first operator and default, and whether a
// reference requires it.
type Info struct {
	Services []string
	Default  *string
	Operator *string
	Required bool
}

// YamlEnvironmentComments is extractYamlEnvironmentComments(): the inline
// comment of every environment entry in the raw YAML. Standard YAML parsers
// discard comments, so this reads the raw text.
func YamlEnvironmentComments(rawYAML string) map[string]string {
	comments := map[string]string{}
	inEnvironmentBlock := false
	environmentIndent := 0

	for _, line := range strings.Split(rawYAML, "\n") {
		if trimPHP(line) == "" {
			continue
		}
		currentIndent := len(line) - len(strings.TrimLeft(line, " \t\n\r\x00\x0B"))

		if match := environmentBlockPattern.FindStringSubmatch(line); match != nil {
			inEnvironmentBlock = true
			environmentIndent = len(match[1])

			continue
		}
		if environmentInlinePattern.MatchString(line) {
			continue
		}

		if !inEnvironmentBlock {
			continue
		}

		trimmed := strings.TrimLeft(line, " \t\n\r\x00\x0B")
		if currentIndent <= environmentIndent && !strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "#") &&
			yamlKeyPattern.MatchString(trimmed) {
			inEnvironmentBlock = false

			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			continue
		}

		key, comment, ok := ExtractEnvVarComment(trimmed)
		if ok && comment != nil {
			comments[key] = *comment
		}
	}

	return comments
}

var (
	environmentBlockPattern  = regexp.MustCompile(`^(\s*)environment\s*:\s*$`)
	environmentInlinePattern = regexp.MustCompile(`^(\s*)environment\s*:\s*\{`)
	yamlKeyPattern           = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*\s*:`)
	yamlEnvKeyPattern        = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)`)
	yamlMapKeyPattern        = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*:`)
	yamlUnquotedComment      = regexp.MustCompile(`\s+#\s*(.*)$`)
	yamlBareReference        = regexp.MustCompile(`\A\$([A-Za-z_][A-Za-z0-9_]*)\z`)
)

// ExtractEnvVarComment is extractEnvVarCommentFromYamlLine(): the key and
// inline comment of one trimmed environment line, in either the list or the
// mapping form.
func ExtractEnvVarComment(line string) (string, *string, bool) {
	if strings.HasPrefix(line, "-") {
		content := strings.TrimLeft(line[1:], " \t\n\r\x00\x0B")
		match := yamlEnvKeyPattern.FindStringSubmatch(content)
		if match == nil {
			return "", nil, false
		}

		return match[1], commentAfterValue(content), true
	}

	if match := yamlMapKeyPattern.FindStringSubmatch(line); match != nil {
		return match[1], commentAfterValue(line[len(match[0]):]), true
	}

	return "", nil, false
}

// commentAfterValue is extractCommentAfterValue(): the inline comment after a
// YAML value, where a # inside quotes is not a comment.
func commentAfterValue(valueAndComment string) *string {
	valueAndComment = strings.TrimLeft(valueAndComment, " \t\n\r\x00\x0B")
	if valueAndComment == "" {
		return nil
	}

	switch valueAndComment[0] {
	case '#':
		return nonEmptyComment(trimPHP(valueAndComment[1:]))
	case '"':
		for position := 1; position < len(valueAndComment); position++ {
			if valueAndComment[position] == '\\' && position+1 < len(valueAndComment) {
				position++

				continue
			}
			if valueAndComment[position] == '"' {
				return commentFromRemainder(valueAndComment[position+1:])
			}
		}

		return nil
	case '\'':
		if closing := strings.IndexByte(valueAndComment[1:], '\''); closing >= 0 {
			return commentFromRemainder(valueAndComment[closing+2:])
		}

		return nil
	}

	if match := yamlUnquotedComment.FindStringSubmatch(valueAndComment); match != nil {
		return nonEmptyComment(trimPHP(match[1]))
	}

	return nil
}

// commentFromRemainder is extractCommentFromRemainder().
func commentFromRemainder(remainder string) *string {
	if hash := strings.IndexByte(remainder, '#'); hash >= 0 {
		return nonEmptyComment(trimPHP(remainder[hash+1:]))
	}

	return nil
}

func nonEmptyComment(comment string) *string {
	if comment == "" {
		return nil
	}

	return &comment
}

// PassthroughKeys is extractDockerComposePassthroughKeys(): the keys that only
// name a variable, from a list or mapping environment that Go already decoded.
func PassthroughKeys(environment any) []string {
	keys := []string{}
	seen := map[string]bool{}
	add := func(key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		keys = append(keys, key)
	}

	switch value := environment.(type) {
	case []string:
		for _, item := range value {
			if !strings.Contains(item, "=") {
				add(item)
			}
		}
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if ok && !strings.Contains(text, "=") {
				add(text)
			}
		}
	case map[string]any:
		names := make([]string, 0, len(value))
		for key := range value {
			names = append(names, key)
		}
		// A Go map has no order; callers that need the YAML order read the
		// assignments of HardcodedVariables instead.
		sortStrings(names)
		for _, key := range names {
			if value[key] == nil {
				add(key)
			}
		}
	}

	return keys
}

// PassthroughKeysOf is PassthroughKeys() over assignments that keep the YAML
// order.
func PassthroughKeysOf(assignments []Assignment) []string {
	keys := []string{}
	seen := map[string]bool{}
	for _, assignment := range assignments {
		if !assignment.Passthrough || seen[assignment.Key] {
			continue
		}
		seen[assignment.Key] = true
		keys = append(keys, assignment.Key)
	}

	return keys
}

// References is extractDockerComposeEnvironmentVariableReferences(): the
// variables a value references. It returns every braced reference first, then
// every bare one, unique, the order the two PHP patterns run in.
func References(value string) []string {
	if !strings.Contains(value, "$") {
		return []string{}
	}
	braced := []string{}
	bare := []string{}
	for position := 0; position < len(value); position++ {
		if value[position] != '$' || (position > 0 && value[position-1] == '$') {
			continue
		}
		start := position + 1
		bracedReference := start < len(value) && value[start] == '{'
		if bracedReference {
			start++
		}
		name := leadingIdentifier(value[start:])
		if name == "" {
			continue
		}
		if bracedReference {
			braced = append(braced, name)
		} else {
			bare = append(bare, name)
		}
	}

	keys := []string{}
	seen := map[string]bool{}
	for _, key := range append(braced, bare...) {
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}

	return keys
}

// HardcodedVariables is extractHardcodedEnvironmentVariables(): every
// environment entry of every service, in YAML order, with its comment and
// whether it is a passthrough. Malformed YAML returns nothing, as in PHP.
func HardcodedVariables(rawYAML string) []Assignment {
	if trimPHP(rawYAML) == "" {
		return []Assignment{}
	}

	var document yaml.Node
	if err := yaml.Unmarshal([]byte(rawYAML), &document); err != nil || len(document.Content) == 0 {
		return []Assignment{}
	}
	services := mappingValue(document.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return []Assignment{}
	}
	comments := YamlEnvironmentComments(rawYAML)

	assignments := []Assignment{}
	for index := 0; index+1 < len(services.Content); index += 2 {
		serviceName := services.Content[index].Value
		environment := mappingValue(services.Content[index+1], "environment")
		if environment == nil {
			continue
		}
		for _, entry := range environmentEntries(environment) {
			assignment := Assignment{
				Service:     serviceName,
				Key:         entry.key,
				Value:       entry.value,
				Passthrough: entry.passthrough,
			}
			if comment, ok := comments[entry.key]; ok {
				assignment.Comment = &comment
			}
			assignments = append(assignments, assignment)
		}
	}

	return assignments
}

type environmentEntry struct {
	key         string
	value       any
	passthrough bool
}

func environmentEntries(node *yaml.Node) []environmentEntry {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}

	switch node.Kind {
	case yaml.SequenceNode:
		entries := make([]environmentEntry, 0, len(node.Content))
		for _, item := range node.Content {
			var text any
			if err := item.Decode(&text); err != nil {
				continue
			}
			line, ok := text.(string)
			if !ok {
				continue
			}
			key, value, hasValue := strings.Cut(line, "=")
			if !hasValue {
				entries = append(entries, environmentEntry{key: line, value: "", passthrough: true})

				continue
			}
			entries = append(entries, environmentEntry{key: key, value: value})
		}

		return entries
	case yaml.MappingNode:
		entries := make([]environmentEntry, 0, len(node.Content)/2)
		for index := 0; index+1 < len(node.Content); index += 2 {
			keyNode := node.Content[index]
			valueNode := node.Content[index+1]
			var value any
			if valueNode.Kind != 0 {
				_ = valueNode.Decode(&value)
			}
			entries = append(entries, environmentEntry{
				key:         keyNode.Value,
				value:       value,
				passthrough: value == nil,
			})
		}

		return entries
	}

	return nil
}

// mappingValue returns the value node of a key of a YAML mapping node.
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			value := node.Content[index+1]
			if value.Kind == yaml.AliasNode && value.Alias != nil {
				return value.Alias
			}

			return value
		}
	}

	return nil
}

// VariableInfo is dockerComposeEnvironmentVariableInfo().
func VariableInfo(rawYAML, key string) *Info {
	if trimPHP(rawYAML) == "" {
		return nil
	}

	info := &Info{}
	services := []string{}
	for _, assignment := range HardcodedVariables(rawYAML) {
		value, isString := assignment.Value.(string)
		passthrough := assignment.Passthrough && assignment.Key == key
		if !passthrough && (!isString || !containsString(References(value), key)) {
			continue
		}
		if assignment.Service != "" {
			services = append(services, assignment.Service)
		}
		if !isString {
			continue
		}

		for offset := 0; ; {
			start := strings.Index(value[offset:], "${")
			if start == -1 {
				break
			}
			start += offset
			offset = start + 2
			if start > 0 && value[start-1] == '$' {
				continue
			}
			content, _, _, ok := ExtractBalancedBrace(value[start:], 0)
			if !ok {
				break
			}
			variable, operator, defaultValue, split := SplitOnOperator(content)
			if !split || variable != key {
				continue
			}
			if info.Operator == nil {
				info.Operator = &operator
			}
			if strings.Contains(operator, "-") && info.Default == nil {
				info.Default = &defaultValue
			}
			if strings.Contains(operator, "?") {
				info.Required = true
			}
		}
	}
	if len(services) == 0 {
		return nil
	}
	info.Services = uniqueStrings(services)

	return info
}

// IsRequired is dockerComposeEnvironmentVariableIsRequired().
func IsRequired(rawYAML, key string) bool {
	if trimPHP(rawYAML) == "" {
		return false
	}
	needle := "${" + key
	for offset := 0; ; {
		start := strings.Index(rawYAML[offset:], needle)
		if start == -1 {
			return false
		}
		start += offset
		offset = start + 1
		if start > 0 && rawYAML[start-1] == '$' {
			continue
		}
		after := start + len(needle)
		if after < len(rawYAML) && (rawYAML[after] == '?' || strings.HasPrefix(rawYAML[after:], ":?")) {
			return true
		}
	}
}

// BareReferenceDefault is dockerComposeBareReferenceDefault(): the single
// default of a variable that the compose file also references without an
// operator, otherwise nil. A required reference cancels it.
func BareReferenceDefault(rawYAML, key string) *string {
	if !hasBareReference(rawYAML, key) {
		return nil
	}

	defaults := []string{}
	seen := map[string]bool{}
	needle := "${" + key
	for offset := 0; ; {
		start := strings.Index(rawYAML[offset:], needle)
		if start == -1 {
			break
		}
		start += offset
		offset = start + 2
		if start > 0 && rawYAML[start-1] == '$' {
			continue
		}
		content, _, _, ok := ExtractBalancedBrace(rawYAML[start:], 0)
		if !ok {
			continue
		}
		variable, operator, defaultValue, split := SplitOnOperator(content)
		if !split || variable != key {
			continue
		}
		if strings.Contains(operator, "?") {
			return nil
		}
		if !seen[defaultValue] {
			seen[defaultValue] = true
			defaults = append(defaults, defaultValue)
		}
	}
	if len(defaults) != 1 {
		return nil
	}

	return &defaults[0]
}

// hasBareReference is the first check of dockerComposeBareReferenceDefault().
func hasBareReference(compose, key string) bool {
	for position := 0; position < len(compose); position++ {
		if compose[position] != '$' || (position > 0 && compose[position-1] == '$') {
			continue
		}
		rest := compose[position+1:]
		if strings.HasPrefix(rest, "{") {
			if strings.HasPrefix(rest[1:], key+"}") {
				return true
			}

			continue
		}
		if !strings.HasPrefix(rest, key) {
			continue
		}
		if len(rest) == len(key) {
			return true
		}
		next := rest[len(key)]
		if !isIdentifierByte(next) {
			return true
		}
	}

	return false
}

// ShouldBeUnset is dockerComposeEnvironmentVariableShouldBeUnset(): a variable
// without a value that the compose file reads from the environment.
func ShouldBeUnset(rawYAML, key string, value *string) bool {
	if value != nil || trimPHP(rawYAML) == "" {
		return false
	}
	for _, assignment := range HardcodedVariables(rawYAML) {
		if assignment.Key == key && assignment.Passthrough {
			return true
		}
	}

	return containsString(References(rawYAML), key)
}

// VariablesWithStoredValueBeforeExactEscaping is
// dockerComposeVariablesWithStoredValueBeforeExactEscaping(): the variables
// whose stored value the compose parser before v4.5.0 wrote straight into the
// container, so it received the value without the old .env escaping.
func VariablesWithStoredValueBeforeExactEscaping(rawYAML string) []string {
	if trimPHP(rawYAML) == "" {
		return []string{}
	}

	keys := []string{}
	for _, assignment := range HardcodedVariables(rawYAML) {
		value, ok := assignment.Value.(string)
		if !ok || !strings.HasPrefix(value, "$") || replaceVariables(value) == assignment.Key {
			continue
		}

		content, _, _, balanced := ExtractBalancedBrace(value, 0)
		if !balanced {
			if match := yamlBareReference.FindStringSubmatch(value); match != nil {
				keys = append(keys, match[1])
			}

			continue
		}

		variable, _, defaultValue, split := SplitOnOperator(content)
		if split {
			keys = append(keys, variable)
		} else {
			keys = append(keys, content)
		}
		if split {
			keys = append(keys, References(defaultValue)...)
		}
	}

	filtered := []string{}
	for _, key := range keys {
		if strings.HasPrefix(key, "SERVICE_") {
			continue
		}
		filtered = append(filtered, key)
	}

	return uniqueStrings(filtered)
}

// ExtractBalancedBrace is extractBalancedBraceContent(): the text between
// balanced braces, with the byte offsets of the braces.
func ExtractBalancedBrace(text string, from int) (content string, start int, end int, ok bool) {
	if from >= len(text) {
		return "", 0, 0, false
	}
	open := strings.IndexByte(text[from:], '{')
	if open == -1 {
		return "", 0, 0, false
	}
	open += from

	depth := 1
	position := open + 1
	for position < len(text) && depth > 0 {
		switch text[position] {
		case '{':
			depth++
		case '}':
			depth--
		}
		position++
	}
	if depth != 0 {
		return "", 0, 0, false
	}

	return text[open+1 : position-1], open, position - 1, true
}

// SplitOnOperator is splitOnOperatorOutsideNested(): it splits a variable
// expression on :-, -, :? or ? at the top level of nested braces.
func SplitOnOperator(content string) (variable, operator, defaultValue string, ok bool) {
	operators := []string{":-", "-", ":?", "?"}
	depth := 0
	for index := 0; index < len(content); index++ {
		switch content[index] {
		case '{':
			depth++
		case '}':
			depth--
		default:
			if depth != 0 {
				continue
			}
			for _, candidate := range operators {
				if strings.HasPrefix(content[index:], candidate) {
					return content[:index], candidate, content[index+len(candidate):], true
				}
			}
		}
	}

	return "", "", "", false
}

// replaceVariables is replaceVariables(): the variable name inside a
// reference.
func replaceVariables(value string) string {
	if strings.HasPrefix(value, "${") {
		if content, _, _, ok := ExtractBalancedBrace(value, 0); ok {
			return content
		}

		name := before(value, "}")
		name = strings.Replace(name, "$", "", 1)
		name = strings.Replace(name, "{", "", 1)

		return name
	}
	if strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}") {
		return value[1 : len(value)-1]
	}
	if strings.HasPrefix(value, "{") {
		if content, _, _, ok := ExtractBalancedBrace("$"+value, 0); ok {
			return content
		}
		content := strings.Replace(value, "{", "", 1)

		return before(content, "}")
	}
	if strings.HasPrefix(value, "$") {
		return value[1:]
	}

	return value
}

func leadingIdentifier(value string) string {
	end := 0
	for end < len(value) && isIdentifierByte(value[end]) {
		end++
	}
	if end == 0 || (value[0] >= '0' && value[0] <= '9') {
		return ""
	}

	return value[:end]
}

func isIdentifierByte(char byte) bool {
	return char == '_' ||
		(char >= 'a' && char <= 'z') ||
		(char >= 'A' && char <= 'Z') ||
		(char >= '0' && char <= '9')
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func uniqueStrings(values []string) []string {
	unique := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}

func sortStrings(values []string) {
	for index := 1; index < len(values); index++ {
		for position := index; position > 0 && values[position] < values[position-1]; position-- {
			values[position], values[position-1] = values[position-1], values[position]
		}
	}
}
