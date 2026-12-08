package docker

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// AllLogLines asks docker logs for the complete log.
const AllLogLines = -1

// EscapeShellValue quotes a value for a POSIX shell single-quoted argument.
func EscapeShellValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// DockerStopCommand builds `docker stop`, using the flag that the engine supports.
func DockerStopCommand(timeout int, containers string, version *string) string {
	if StopTimeoutOption(version) == "--timeout" {
		return "docker stop --timeout=" + strconv.Itoa(timeout) + " " + containers
	}

	return "docker stop --time=" + strconv.Itoa(timeout) + " " + containers
}

// RemoveContainerCommand builds `docker rm -f` that treats a missing container as success.
func RemoveContainerCommand(container string) string {
	return IgnoreDockerError("docker rm -f "+EscapeShellValue(container), "No such container:")
}

// RemoveContainerCommandWithTimeout bounds `docker rm -f` with the host timeout tool.
func RemoveContainerCommandWithTimeout(container string, timeout, killAfter int) string {
	container = EscapeShellValue(container)
	script := "if command -v timeout >/dev/null 2>&1; then output=$(timeout -k " + strconv.Itoa(killAfter) + "s " +
		strconv.Itoa(timeout) + "s docker rm -f " + container + " 2>&1); exit_code=$?; else output=''; exit_code=124; fi; " +
		"if [ \"$exit_code\" -eq 124 ]; then echo '__COOLIFY_CONTAINER_REMOVE_TIMEOUT__'; " +
		"elif [ \"$exit_code\" -ne 0 ] && printf '%s' \"$output\" | grep -q 'No such container:'; then exit 0; " +
		"elif [ \"$exit_code\" -ne 0 ]; then printf '%s\\n' \"$output\" >&2; else printf '%s\\n' \"$output\"; fi; exit $exit_code"

	return "bash -c " + EscapeShellValue(script)
}

// RemoveNetworkCommand builds `docker network rm` that treats a missing network as success.
func RemoveNetworkCommand(network string) string {
	return IgnoreDockerError("docker network rm "+EscapeShellValue(network), "network .* not found")
}

// IgnoreDockerError wraps a command so a matching error becomes exit 0.
func IgnoreDockerError(command, ignoredError string) string {
	script := "output=$(" + command + " 2>&1); exit_code=$?; if [ \"$exit_code\" -ne 0 ] && printf '%s' \"$output\" | grep -Eq " +
		EscapeShellValue(ignoredError) + "; then exit 0; fi; if [ \"$exit_code\" -ne 0 ]; then printf '%s\\n' \"$output\" >&2; " +
		"else printf '%s\\n' \"$output\"; fi; exit $exit_code"

	return "bash -c " + EscapeShellValue(script)
}

// ReadOnlyFileMountOption mounts a host file read-only with --mount, which fails
// when the source is missing instead of creating a directory.
func ReadOnlyFileMountOption(source, target string) string {
	return "--mount " + EscapeShellValue("type=bind,source="+source+",target="+target+",readonly")
}

// ComposeProjectMountsCommand lists the containers of a Compose project as JSON lines.
func ComposeProjectMountsCommand(projectName string) string {
	format := `{"name":{{json .Name}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},` +
		`"imageVolumes":{{json .Config.Volumes}},"mounts":{{json .Mounts}}}`

	return "docker ps -aq --filter " + EscapeShellValue("label=com.docker.compose.project="+projectName) +
		" | xargs -r docker inspect --format " + EscapeShellValue(format) + " 2>/dev/null || true"
}

// ExecuteInDocker builds `docker exec` with the command in bash -c.
func ExecuteInDocker(containerID, command string) string {
	return "docker exec " + containerID + " bash -c " + EscapeShellValue(command)
}

// DockerConfigPrefix makes a host Docker command use the SSH user's config, also
// under sudo, which resets HOME to /root.
func DockerConfigPrefix(nonRoot bool) string {
	if !nonRoot {
		return ""
	}

	return `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
}

// RemoteCommandWithTimeout bounds a remote command with the host timeout tool.
func RemoteCommandWithTimeout(command string, seconds int) string {
	return "timeout -k 5s " + strconv.Itoa(seconds) + "s " + command
}

// BuildContainerStatusCommand reads one container, or one service on Swarm.
func BuildContainerStatusCommand(swarm bool, containerID string) string {
	if swarm {
		return RemoteCommandWithTimeout("docker service ls --filter "+EscapeShellValue("name="+containerID)+" --format '{{json .}}' ", 20)
	}

	return RemoteCommandWithTimeout("docker inspect --format '{{json .}}' "+EscapeShellValue(containerID), 20)
}

// ContainerLogsCommand reads container or service logs.
func ContainerLogsCommand(swarm bool, containerID string, lines int, showTimestamps bool) string {
	command := "docker logs -n " + LogLinesArgument(lines)
	if swarm {
		command = "docker service logs -n " + LogLinesArgument(lines)
	}
	if showTimestamps {
		command += " --timestamps"
	}

	return RemoteCommandWithTimeout(command+" "+EscapeShellValue(containerID), 30) + " 2>&1"
}

// LogLinesArgument renders a line count for a docker logs flag.
func LogLinesArgument(lines int) string {
	if lines == AllLogLines {
		return "all"
	}

	return strconv.Itoa(lines)
}

// NormalizeLogLines parses a user-supplied line count. It returns AllLogLines
// for "all" and -1, and the default for an invalid value.
func NormalizeLogLines(value any, def, max int) int {
	if text, ok := value.(string); ok && text == "all" {
		return AllLogLines
	}

	lines, ok := p03FilterInt(value)
	if !ok {
		return def
	}
	if lines == -1 {
		return AllLogLines
	}
	if lines < -1 {
		return def
	}
	if lines > max {
		return max
	}

	return lines
}

// ParseLogTimestampFlag parses a bool-ish query value; an unknown value is false.
func ParseLogTimestampFlag(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case int:
		return typed == 1
	case float64:
		return typed == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

func p03FilterInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case float64:
		if math.IsInf(typed, 0) || math.IsNaN(typed) || typed != math.Trunc(typed) {
			return 0, false
		}
		if typed > math.MaxInt32 || typed < math.MinInt32 {
			return 0, false
		}

		return int(typed), true
	case bool:
		if typed {
			return 1, true
		}

		return 0, false
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false
		}
		digits := trimmed
		if digits[0] == '+' || digits[0] == '-' {
			digits = digits[1:]
		}
		if digits == "" {
			return 0, false
		}
		for _, char := range digits {
			if char < '0' || char > '9' {
				return 0, false
			}
		}
		number, err := strconv.Atoi(trimmed)
		if err != nil {
			return 0, false
		}

		return number, true
	}

	return 0, false
}

// EscapeEnvVariables escapes a value for a docker build argument list.
func EscapeEnvVariables(value string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		"\r", `\r`,
		"\t", `\t`,
		"\x00", `\0`,
		`"`, `\"`,
		`'`, `\'`,
	)

	return replacer.Replace(value)
}

// EscapeDollarSign doubles a dollar sign for Compose interpolation.
func EscapeDollarSign(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

// EscapeBashEnvValue wraps a value in single quotes for a sourced .env file.
func EscapeBashEnvValue(value *string) string {
	if value == nil || *value == "" {
		return "''"
	}

	return "'" + strings.ReplaceAll(*value, "'", `'\''`) + "'"
}

// EscapeComposeEnvFileValue wraps a value in double quotes for a Compose .env file.
func EscapeComposeEnvFileValue(value *string, allowInterpolation bool) string {
	text := ""
	if value != nil {
		text = *value
	}
	text = strings.ReplaceAll(text, `\`, `\\`)
	text = strings.ReplaceAll(text, `"`, `\"`)
	if !allowInterpolation {
		text = strings.ReplaceAll(text, "$", `\$`)
	}

	return `"` + text + `"`
}

// EscapeBashDoubleQuoted wraps a value in double quotes, keeping valid $VAR
// references and escaping the rest.
func EscapeBashDoubleQuoted(value *string) string {
	if value == nil || *value == "" {
		return `""`
	}

	text := strings.ReplaceAll(*value, `\`, `\\`)
	text = strings.ReplaceAll(text, `"`, `\"`)
	text = strings.ReplaceAll(text, "`", "\\`")

	var escaped strings.Builder
	for i := 0; i < len(text); i++ {
		char := text[i]
		if char == '$' && (i+1 == len(text) || !p03ValidDollarStart(text[i+1])) {
			escaped.WriteString(`\$`)
			continue
		}
		escaped.WriteByte(char)
	}

	return `"` + escaped.String() + `"`
}

func p03ValidDollarStart(char byte) bool {
	return char == '_' || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '{'
}

var p03ComposeFileFlagPattern = regexp.MustCompile(`(?:^|\s)(?:-f(?:[=\s]|[.\/~]|$)|--file(?:=|\s))`)
var p03ComposeEnvFileFlagPattern = regexp.MustCompile(`(?:^|\s)--env-file(?:=|\s)`)
var p03DockerComposePattern = regexp.MustCompile(`docker\s+compose`)

// InjectComposeFlags adds -f and --env-file to the first docker compose command
// when they are missing.
func InjectComposeFlags(command, composeFilePath, envFilePath string) string {
	replacement := "docker compose"
	if !p03ComposeFileFlagPattern.MatchString(command) {
		replacement += " -f " + composeFilePath
	}
	if !p03ComposeEnvFileFlagPattern.MatchString(command) {
		replacement += " --env-file " + envFilePath
	}

	location := p03DockerComposePattern.FindStringIndex(command)
	if location == nil {
		return command
	}

	return command[:location[0]] + replacement + command[location[1]:]
}

// InjectComposeBuildArgs adds build arguments after the first build subcommand.
func InjectComposeBuildArgs(command, buildArgsString string) string {
	arguments := strings.TrimSpace(buildArgsString)
	if arguments == "" || arguments == "0" {
		return command
	}

	for i := 0; i < len(command); i++ {
		for _, subcommand := range []string{" builder build", " buildx build", " build"} {
			if !strings.HasPrefix(command[i:], subcommand) {
				continue
			}
			end := i + len(subcommand)
			if end != len(command) && !p03ComposeSpace(command[end]) {
				continue
			}

			return command[:end] + " " + arguments + command[end:]
		}
	}

	return command
}

func p03ComposeSpace(char byte) bool {
	switch char {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}

	return false
}

// RailpackBuilderLockedScript runs a build command and stops an idle BuildKit builder.
func RailpackBuilderLockedScript(command string) string {
	return "exec 9>/root/.docker/buildx/coolify-railpack.lock; if flock -s 9; then :; else exit $?; fi; " +
		command + "; status=$?; " +
		"if flock -n -x 9; then DOCKER_CONFIG=/root/.docker docker buildx stop coolify-railpack >/dev/null 2>&1; fi; " +
		"exit $status"
}

// RailpackBuilderBootstrapScript starts the Railpack builder and waits for BuildKit.
func RailpackBuilderBootstrapScript() string {
	return "exec 8>/root/.docker/buildx/coolify-railpack-bootstrap.lock; flock -x 8; " +
		"DOCKER_CONFIG=/root/.docker docker buildx inspect --bootstrap coolify-railpack >/dev/null 2>&1; " +
		"flock -u 8"
}

// RailpackBuilderPruneScript prunes the Railpack builder cache when the builder exists.
func RailpackBuilderPruneScript() string {
	return "if DOCKER_CONFIG=/root/.docker docker buildx inspect coolify-railpack >/dev/null 2>&1; then " +
		RailpackBuilderBootstrapScript() + "; DOCKER_CONFIG=/root/.docker docker buildx prune --builder coolify-railpack -af; fi"
}

// RailpackBuildxMetadataVolume returns the buildx metadata source for the helper container.
func RailpackBuildxMetadataVolume(isDev, isLocalhost bool) string {
	if isDev && isLocalhost {
		return "coolify-buildx"
	}

	return "$HOME/.docker/buildx"
}

// RailpackBuilderHelperCommand runs a command for the Railpack builder in a helper container.
func RailpackBuilderHelperCommand(buildxMetadataVolume, helperImage, command string) string {
	script := RailpackBuilderLockedScript(command)

	return "docker run --rm -v " + buildxMetadataVolume + ":/root/.docker/buildx -v /var/run/docker.sock:/var/run/docker.sock " +
		helperImage + " bash -c '" + script + "' 2>/dev/null || true"
}
