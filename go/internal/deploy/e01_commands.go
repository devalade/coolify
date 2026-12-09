package deploy

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// e01ExecuteInDocker is the PHP e01ExecuteInDocker() helper: run one command inside
// the helper container.
func e01ExecuteInDocker(containerID string, command string) string {
	escaped := strings.ReplaceAll(command, "'", `'\''`)

	return "docker exec " + containerID + " bash -c '" + escaped + "'"
}

// removeContainerWithTimeout is dockerRemoveCommandWithTimeout(): `docker rm -f`
// behind a 60 second timeout whose own timeout marker the caller can read.
func removeContainerWithTimeout(container string) string {
	escaped := e01EscapeShellValue(container)
	script := "if command -v timeout >/dev/null 2>&1; then output=$(timeout -k 10s 60s docker rm -f " + escaped + " 2>&1); exit_code=$?; else output=''; exit_code=124; fi; if [ \"$exit_code\" -eq 124 ]; then echo '" + e01ContainerRemoveTimeout + "'; elif [ \"$exit_code\" -ne 0 ] && printf '%s' \"$output\" | grep -q 'No such container:'; then exit 0; elif [ \"$exit_code\" -ne 0 ]; then printf '%s\\n' \"$output\" >&2; else printf '%s\\n' \"$output\"; fi; exit $exit_code"

	return "bash -c " + e01EscapeShellValue(script)
}

// e01DockerStopCommand is e01DockerStopCommand(): Docker 28 renamed --time to
// --timeout, and an older CLI rejects the new name.
func e01DockerStopCommand(timeout int, container string, dockerVersion string) string {
	flag := "--time=" + strconv.Itoa(timeout)
	if e01DockerVersionAtLeast(dockerVersion, 28, 0) {
		flag = "--timeout=" + strconv.Itoa(timeout)
	}

	return "docker stop " + flag + " " + e01EscapeShellValue(container)
}

// e01DockerVersionAtLeast compares a Docker server version such as 27.0.1.
func e01DockerVersionAtLeast(version string, major int, minor int) bool {
	parts := strings.SplitN(strings.TrimSpace(version), ".", 3)
	if len(parts) == 0 {
		return false
	}
	parsedMajor, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	parsedMinor := 0
	if len(parts) > 1 {
		parsedMinor, _ = strconv.Atoi(parts[1])
	}

	return parsedMajor > major || (parsedMajor == major && parsedMinor >= minor)
}

// e01DockerPsByOwnerCommands is e01DockerPsByOwnerCommands() for an application: the
// running and stopped containers that belong to it, one query per label that
// older deployments wrote.
func e01DockerPsByOwnerCommands(applicationUUID string) []string {
	filter := func(values ...string) string {
		quoted := make([]string, 0, len(values))
		for _, value := range values {
			quoted = append(quoted, "--filter "+e01EscapeShellValue(value))
		}

		return strings.Join(quoted, " ")
	}
	base := "docker ps -a"
	format := "--format " + e01EscapeShellValue("{{json .}}")

	return []string{
		base + " " + filter("label=coolify.applicationUuid="+applicationUUID) + " " + format,
		base + " " + filter("label=coolify.applicationId", "label=com.docker.compose.project="+applicationUUID) + " " + format,
		base + " " + filter("label=coolify.applicationId", "name="+applicationUUID) + " " + format,
	}
}

// e01ProxyConnectCommand is dockerProxyNetworkConnectCommand(): join the proxy to
// the destination network, with the gw-priority flag that Docker 28 added.
func e01ProxyConnectCommand(network string) string {
	safe := e01EscapeShellValue(network)

	return "docker network connect --gw-priority -1 " + safe + " coolify-proxy >/dev/null 2>&1 || docker network connect " + safe + " coolify-proxy >/dev/null 2>&1 || true"
}

// e01EscapeShellValue is escapeshellarg().
func e01EscapeShellValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// e01EscapeDollarSign is the label escaping of the container label setting.
func e01EscapeDollarSign(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

// slug is Str::e01Slug() with the default separator: lowercase ASCII words joined
// by dashes.
func e01Slug(value string) string {
	var builder strings.Builder
	pendingSeparator := false
	for _, char := range value {
		if char >= 'A' && char <= 'Z' {
			char += 'a' - 'A'
		}
		switch {
		case (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9'):
			if pendingSeparator && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			pendingSeparator = false
			builder.WriteRune(char)
		default:
			pendingSeparator = true
		}
	}

	return builder.String()
}

// e01EscapeComposeEnvFileValue quotes a .env value the way Docker Compose reads it.
func e01EscapeComposeEnvFileValue(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(value)

	return `"` + escaped + `"`
}

// e01GenerateReadmeFile is the README that a deployment leaves next to its Compose
// file.
func e01GenerateReadmeFile(name string, updatedAt string) string {
	return "Resource name: " + name + "\nLatest Deployment Date: " + updatedAt
}

func e01Base64Of(value string) string {
	return base64.StdEncoding.EncodeToString([]byte(value))
}

// containerName is generateApplicationContainerName() for the deployment.
func e01ContainerName(application Application, pullRequestID int32, now string) string {
	name := application.UUID
	if application.Settings.IsConsistentContainerName {
		if application.Settings.CustomInternalName != "" {
			name = application.Settings.CustomInternalName
		}
	}
	if pullRequestID != 0 {
		return fmt.Sprintf("%s-pr-%d", name, pullRequestID)
	}
	if application.Settings.IsConsistentContainerName {
		return name
	}
	prefix := application.Settings.CustomContainerNamePrefix
	if prefix == "" {
		prefix = application.UUID
	}

	return prefix + "-" + now
}
