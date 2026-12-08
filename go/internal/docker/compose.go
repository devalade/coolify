package docker

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

var p03VolumeModePattern = regexp.MustCompile(`^[a-zA-Z,]+$`)
var p03LineBreakPattern = regexp.MustCompile(`\r\n|\r|\n`)
var p03EntrypointPattern = regexp.MustCompile(`--entrypoint(?:=|\s+)("(?:\\.|[^"])*"|'(?:\\.|[^'])*'|[^\s]+)`)
var p03GPUsDevicePattern = regexp.MustCompile(`^device=([0-9A-Za-z-,]+)$`)

// ComposeServiceVolumeTargets returns the container paths of a Compose service's
// volumes, or ok=false when a path is not literal (for example ${DATA_PATH}).
func ComposeServiceVolumeTargets(volumes any) ([]string, bool) {
	targets := []string{}
	for _, volume := range p03List(volumes) {
		var target any
		if definition, ok := volume.(map[string]any); ok {
			target = definition["target"]
		} else {
			parts := strings.Split(p03String(volume), ":")
			if len(parts) > 1 && p03VolumeModePattern.MatchString(parts[len(parts)-1]) {
				parts = parts[:len(parts)-1]
			}
			target = parts[len(parts)-1]
		}

		text, ok := target.(string)
		if !ok || !strings.HasPrefix(text, "/") {
			return nil, false
		}
		targets = append(targets, p03NormalizePath(text))
	}

	return targets, true
}

// ComposeContainersWithRemovedVolumes returns the containers to remove before
// `docker compose up` would restore the mount of a volume that the user deleted.
func ComposeContainersWithRemovedVolumes(projectMounts string, composeServices map[string]any, uuid string, storageNames []string) map[string]string {
	containers := map[string]string{}
	mounts := p03LineBreakPattern.Split(strings.TrimSpace(projectMounts), -1)
	for _, line := range mounts {
		var container map[string]any
		if line == "" || p03DecodeJSON(line, &container) != nil {
			continue
		}
		serviceName, ok := container["service"].(string)
		if !ok {
			continue
		}
		service, ok := composeServices[serviceName].(map[string]any)
		if !ok {
			continue
		}
		targets, literal := ComposeServiceVolumeTargets(service["volumes"])
		if !literal {
			continue
		}

		imageVolumes := []string{}
		if volumes, ok := container["imageVolumes"].(map[string]any); ok {
			for path := range volumes {
				imageVolumes = append(imageVolumes, p03NormalizePath(path))
			}
		}

		for _, mount := range p03List(container["mounts"]) {
			definition, ok := mount.(map[string]any)
			if !ok {
				continue
			}
			name, _ := definition["Name"].(string)
			path := p03NormalizePath(p03String(definition["Destination"]))
			if definition["Type"] != "volume" || !strings.HasPrefix(name, uuid+"_") ||
				p03Contains(storageNames, name) || !p03Contains(imageVolumes, path) || p03Contains(targets, path) {
				continue
			}
			containers[strings.TrimLeft(p03String(container["name"]), "/")] = name
		}
	}

	return containers
}

// PortFromDockerfile returns the first EXPOSE port of a Dockerfile.
func PortFromDockerfile(dockerfile string) *int {
	for _, line := range strings.Split(dockerfile, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "EXPOSE") {
			continue
		}
		value := strings.TrimSpace(strings.ReplaceAll(line, "EXPOSE", ""))
		port := p03PHPInt(value)

		return &port
	}

	return nil
}

// FirstComposeServicePort returns the first TCP port that a Compose service publishes or exposes.
func FirstComposeServicePort(service map[string]any) *int {
	definitions := append(p03CollectList(service["expose"]), p03CollectList(service["ports"])...)
	for _, definition := range definitions {
		var protocol, target string
		if fields, ok := definition.(map[string]any); ok {
			protocol = "tcp"
			if raw, exists := fields["protocol"]; exists {
				protocol, _ = raw.(string)
			}
			target = p03String(fields["target"])
		} else {
			text := p03String(definition)
			protocol = "tcp"
			if slash := strings.LastIndex(text, "/"); slash >= 0 {
				protocol = text[slash+1:]
				text = text[:slash]
			}
			target = text
		}
		if protocol != "tcp" {
			continue
		}
		if colon := strings.LastIndex(target, ":"); colon >= 0 {
			target = target[colon+1:]
		}
		if port, ok := p03NumericInt(target); ok && port >= 1 && port <= 65535 {
			return &port
		}
	}

	return nil
}

// ComposeServicePort returns the first TCP port of one Compose service.
func ComposeServicePort(compose *string, serviceName *string) *int {
	ports := ComposeServicePorts(compose, serviceName)
	if len(ports) == 0 {
		return nil
	}

	return &ports[0]
}

// ComposeServicePorts returns every TCP port of one Compose service.
func ComposeServicePorts(compose *string, serviceName *string) []int {
	if compose == nil || p03Blank(*compose) || serviceName == nil || p03Blank(*serviceName) {
		return []int{}
	}

	var document map[string]any
	if yaml.Unmarshal([]byte(*compose), &document) != nil {
		return []int{}
	}
	services, _ := document["services"].(map[string]any)
	service, _ := services[*serviceName].(map[string]any)

	ports := []int{}
	seen := map[int]bool{}
	definitions := append(p03CollectList(service["expose"]), p03CollectList(service["ports"])...)
	for _, definition := range definitions {
		port := FirstComposeServicePort(map[string]any{"expose": []any{definition}})
		if port == nil || seen[*port] {
			continue
		}
		seen[*port] = true
		ports = append(ports, *port)
	}

	return ports
}

// StripCoolifyCustomFields removes the Coolify-only Compose fields before the
// file goes to Docker. The input stays unchanged.
func StripCoolifyCustomFields(compose map[string]any) map[string]any {
	result := p03CopyMap(compose)
	services, ok := result["services"].(map[string]any)
	if !ok {
		return result
	}

	strippedServices := make(map[string]any, len(services))
	for name, raw := range services {
		service, ok := raw.(map[string]any)
		if !ok {
			strippedServices[name] = raw
			continue
		}
		strippedServices[name] = p03StripService(service)
	}
	result["services"] = strippedServices

	return result
}

func p03StripService(service map[string]any) map[string]any {
	result := p03CopyMap(service)
	delete(result, "exclude_from_hc")

	switch volumes := result["volumes"].(type) {
	case []any:
		stripped := make([]any, len(volumes))
		for index, raw := range volumes {
			stripped[index] = p03StripVolume(raw)
		}
		result["volumes"] = stripped
	case map[string]any:
		stripped := make(map[string]any, len(volumes))
		for name, raw := range volumes {
			stripped[name] = p03StripVolume(raw)
		}
		result["volumes"] = stripped
	}

	return result
}

func p03StripVolume(raw any) any {
	volume, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	result := p03CopyMap(volume)
	delete(result, "content")
	delete(result, "isDirectory")
	delete(result, "is_directory")

	return result
}

func p03CopyMap(source map[string]any) map[string]any {
	result := make(map[string]any, len(source))
	for key, value := range source {
		result[key] = value
	}

	return result
}

type p03RunOption struct {
	name     string
	value    string
	hasValue bool
	inline   bool
}

var p03RunOptionMapping = map[string]string{
	"--add-host":     "extra_hosts",
	"--cap-add":      "cap_add",
	"--cap-drop":     "cap_drop",
	"--security-opt": "security_opt",
	"--sysctl":       "sysctls",
	"--device":       "devices",
	"--init":         "init",
	"--ulimit":       "ulimits",
	"--privileged":   "privileged",
	"--ip":           "ip",
	"--ip6":          "ip6",
	"--shm-size":     "shm_size",
	"--dns":          "dns",
	"--gpus":         "gpus",
	"--hostname":     "hostname",
	"--entrypoint":   "entrypoint",
	"--pids-limit":   "pids_limit",
	"--read-only":    "read_only",
	"--runtime":      "runtime",
	"--tmpfs":        "tmpfs",
}

var p03ListOptions = map[string]bool{
	"--add-host":     true,
	"--cap-add":      true,
	"--cap-drop":     true,
	"--security-opt": true,
	"--sysctl":       true,
	"--ulimit":       true,
	"--device":       true,
	"--shm-size":     true,
	"--dns":          true,
	"--tmpfs":        true,
}

var p03BooleanOptions = map[string]bool{"--init": true, "--privileged": true, "--read-only": true}

// DockerRunOptionsToCompose converts the custom `docker run` options of a
// resource into Compose fields.
func DockerRunOptionsToCompose(customDockerRunOptions *string) map[string]any {
	options := map[string]any{}
	if customDockerRunOptions != nil {
		p03CollectRunOptions(*customDockerRunOptions, options)
	}

	compose := map[string]any{}
	for _, direct := range []string{"stdin_open", "tty"} {
		if value, ok := options[direct]; ok {
			compose[direct] = value
		}
	}
	for name, value := range options {
		mapped, ok := p03RunOptionMapping[name]
		if !ok {
			continue
		}

		switch name {
		case "--ulimit":
			ulimits := map[string]any{}
			for _, text := range value.([]string) {
				equal := strings.Index(text, "=")
				if equal < 0 {
					continue
				}
				kind := text[:equal]
				limits := strings.Split(text[equal+1:], ":")
				if len(limits) == 2 {
					ulimits[kind] = map[string]string{"soft": limits[0], "hard": limits[1]}
				} else {
					ulimits[kind] = text[equal+1:]
				}
			}
			if len(ulimits) > 0 {
				compose[mapped] = ulimits
			}
		case "--shm-size", "--hostname", "--runtime":
			values := value.([]string)
			if len(values) > 0 && strings.TrimSpace(values[0]) != "" {
				compose[mapped] = values[0]
			}
		case "--pids-limit":
			values := value.([]string)
			if len(values) > 0 {
				if number, ok := p03NumericInt(values[0]); ok {
					compose[mapped] = number
				}
			}
		case "--entrypoint":
			values := value.([]string)
			if len(values) > 0 && strings.TrimSpace(values[0]) != "" {
				compose[mapped] = values[0]
			}
		case "--gpus":
			compose["deploy"] = map[string]any{
				"resources": map[string]any{
					"reservations": map[string]any{
						"devices": []any{value},
					},
				},
			}
		default:
			compose[mapped] = value
		}
	}

	return compose
}

func p03CollectRunOptions(input string, options map[string]any) {
	entrypoint := ""
	for i := 0; i < len(input); i++ {
		if input[i] != '-' {
			continue
		}
		option, next, ok := p03ReadRunOption(input, i)
		if !ok {
			continue
		}
		i = next - 1

		switch {
		case option.name == "--entrypoint":
			if entrypoint == "" {
				entrypoint = p03EntrypointValue(input)
			}
			if entrypoint != "" {
				values, _ := options["--entrypoint"].([]string)
				options["--entrypoint"] = p03Unique(append(values, entrypoint))
			}
		case option.name == "--gpus":
			options["--gpus"] = p03GPUsPayload(option.value)
		case p03BooleanOptions[option.name]:
			options[option.name] = !(option.inline && strings.ToLower(option.value) == "false")
		case option.hasValue && strings.TrimSpace(option.value) != "":
			values, _ := options[option.name].([]string)
			options[option.name] = p03Unique(append(values, option.value))
		}
	}

	for _, token := range p03ShellTokens(input) {
		switch {
		case token == "--interactive":
			options["stdin_open"] = true
		case token == "--tty":
			options["tty"] = true
		case p03ShortInteractiveToken(token):
			if strings.Contains(token, "i") {
				options["stdin_open"] = true
			}
			if strings.Contains(token, "t") {
				options["tty"] = true
			}
		}
	}
}

func p03ReadRunOption(input string, start int) (p03RunOption, int, bool) {
	option := p03RunOption{}
	position := start + 2
	if start+2 > len(input) || input[start:start+2] != "--" {
		return option, start + 1, false
	}
	nameEnd := position
	for nameEnd < len(input) && p03OptionNameChar(input, nameEnd) {
		nameEnd++
	}
	if nameEnd == position {
		return option, start + 1, false
	}
	option.name = input[start:nameEnd]
	position = nameEnd

	if position < len(input) && input[position] == '=' {
		option.inline = true
		position++
	} else if position < len(input) && p03ComposeSpace(input[position]) {
		for position < len(input) && p03ComposeSpace(input[position]) {
			position++
		}
	}

	if position < len(input) && !p03NegativeValue(input, position) {
		startValue := position
		for position < len(input) && !p03ComposeSpace(input[position]) {
			if input[position] == '"' || input[position] == '\'' {
				position = p03SkipQuoted(input, position)
				continue
			}
			position++
		}
		option.value = p03Unquote(input[startValue:position])
		option.hasValue = true
	}

	return option, position, true
}

func p03OptionNameChar(input string, position int) bool {
	char := input[position]
	if char == '-' {
		return position+1 < len(input) && p03WordChar(input[position+1])
	}

	return p03WordChar(char)
}

func p03WordChar(char byte) bool {
	return char == '_' || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')
}

func p03NegativeValue(input string, position int) bool {
	return input[position] == '-' && (position+1 >= len(input) || input[position+1] < '0' || input[position+1] > '9')
}

func p03SkipQuoted(input string, position int) int {
	quote := input[position]
	position++
	for position < len(input) {
		if quote == '"' && input[position] == '\\' && position+1 < len(input) {
			position += 2
			continue
		}
		if input[position] == quote {
			return position + 1
		}
		position++
	}

	return position
}

func p03Unquote(value string) string {
	var result strings.Builder
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '"':
			i++
			for i < len(value) && value[i] != '"' {
				if value[i] == '\\' && i+1 < len(value) {
					if strings.ContainsRune(`"$`+"`"+`\`, rune(value[i+1])) {
						result.WriteByte(value[i+1])
						i += 2
						continue
					}
				}
				result.WriteByte(value[i])
				i++
			}
		case '\'':
			i++
			for i < len(value) && value[i] != '\'' {
				result.WriteByte(value[i])
				i++
			}
		default:
			result.WriteByte(value[i])
		}
	}

	return result.String()
}

func p03EntrypointValue(input string) string {
	match := p03EntrypointPattern.FindStringSubmatch(input)
	if match == nil {
		return ""
	}

	return p03Unquote(match[1])
}

func p03GPUsPayload(value string) map[string]any {
	gpus := strings.Trim(value, `"`)
	payload := map[string]any{
		"driver":       "nvidia",
		"capabilities": []string{"gpu"},
	}
	if match := p03GPUsDevicePattern.FindStringSubmatch(gpus); match != nil {
		payload["device_ids"] = strings.Split(match[1], ",")
	} else if p03Digits(gpus) {
		count, _ := strconv.Atoi(gpus)
		payload["count"] = count
	}

	return payload
}

// UnsupportedDockerRunOptions lists the options that DockerRunOptionsToCompose drops.
func UnsupportedDockerRunOptions(customDockerRunOptions *string) []string {
	if customDockerRunOptions == nil {
		return []string{}
	}

	unsupported := []string{}
	for _, token := range p03ShellTokens(*customDockerRunOptions) {
		if !strings.HasPrefix(token, "-") || p03DigitsAfterDash(token) {
			continue
		}
		if p03ShortInteractiveToken(token) || token == "--interactive" || token == "--tty" {
			continue
		}
		name := token
		if equal := strings.Index(name, "="); equal >= 0 {
			name = name[:equal]
		}
		if strings.HasPrefix(name, "--") {
			name = "--" + strings.TrimLeft(name, "-")
		}
		if _, ok := p03RunOptionMapping[name]; !ok {
			unsupported = p03Unique(append(unsupported, name))
		}
	}

	return unsupported
}

// SeccompProfileMountFlags mounts the seccomp profiles of the custom options into
// the helper container.
func SeccompProfileMountFlags(customDockerRunOptions *string) string {
	flags := []string{}
	securityOptions, _ := DockerRunOptionsToCompose(customDockerRunOptions)["security_opt"].([]string)
	for _, option := range securityOptions {
		if !strings.HasPrefix(option, "seccomp=") && !strings.HasPrefix(option, "seccomp:") {
			continue
		}
		path := option[len("seccomp")+1:]
		if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || !p03SeccompPath(path) {
			continue
		}
		flags = append(flags, "--mount "+EscapeShellValue("type=bind,source="+path+",target="+path+",readonly"))
	}

	return strings.Join(p03Unique(flags), " ")
}

func p03ShellTokens(input string) []string {
	tokens := []string{}
	position := 0
	for position < len(input) {
		for position < len(input) && p03ComposeSpace(input[position]) {
			position++
		}
		if position >= len(input) {
			break
		}
		start := position
		for position < len(input) && !p03ComposeSpace(input[position]) {
			switch input[position] {
			case '\\':
				if position+1 < len(input) {
					position += 2
					continue
				}
				position++
			case '"', '\'':
				position = p03SkipQuoted(input, position)
			default:
				position++
			}
		}
		tokens = append(tokens, input[start:position])
	}

	return tokens
}

func p03ShortInteractiveToken(token string) bool {
	if len(token) < 2 || token[0] != '-' {
		return false
	}
	for i := 1; i < len(token); i++ {
		switch token[i] {
		case 'd', 'i', 't':
		default:
			return false
		}
	}

	return true
}

func p03Digits(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}

	return true
}

func p03DigitsAfterDash(token string) bool {
	return len(token) > 1 && token[0] == '-' && token[1] >= '0' && token[1] <= '9'
}

func p03SeccompPath(path string) bool {
	for i := 0; i < len(path); i++ {
		char := path[i]
		if char == '/' || char == '.' || char == '_' || char == '-' ||
			(char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
			continue
		}

		return false
	}

	return true
}

func p03List(value any) []any {
	list, ok := value.([]any)
	if !ok {
		return nil
	}

	return list
}

func p03NormalizePath(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		return "/"
	}

	return trimmed
}

func p03String(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		if typed {
			return "1"
		}

		return ""
	}

	return ""
}

func p03NumericInt(value string) (int, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}

	return int(number), true
}

func p03PHPInt(value string) int {
	position := 0
	sign := 1
	if position < len(value) && (value[position] == '+' || value[position] == '-') {
		if value[position] == '-' {
			sign = -1
		}
		position++
	}
	start := position
	for position < len(value) && value[position] >= '0' && value[position] <= '9' {
		position++
	}
	if position == start {
		return 0
	}
	number, err := strconv.Atoi(value[start:position])
	if err != nil {
		return 0
	}

	return sign * number
}

func p03Contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func p03Unique(values []string) []string {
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

func p03Blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func p03DecodeJSON(line string, target any) error {
	return json.Unmarshal([]byte(line), target)
}

func p03CollectList(value any) []any {
	if value == nil {
		return nil
	}
	if list, ok := value.([]any); ok {
		return list
	}

	return []any{value}
}
