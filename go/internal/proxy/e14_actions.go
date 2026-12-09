package proxy

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// E14Server is the proxy-relevant state of a server row that the proxy actions read.
type E14Server struct {
	ProxyType     string
	Swarm         bool
	NonRoot       bool
	DockerVersion string
	ProxyPath     string
	// Caddyfile is Server.CaddyBaseCaddyfile(); the default is the base file without
	// maintenance resources.
	Caddyfile string
	// Networks are the networks of the running resources, AllNetworks also holds the
	// networks of the stopped ones.
	Networks    []string
	AllNetworks []string
}

// E14ProxyContainer is the container name Coolify manages.
const E14ProxyContainer = "coolify-proxy"

// E14ProxyErrorPageContainer holds the error pages of a stopped resource.
const E14ProxyErrorPageContainer = "coolify-proxy-error-pages"

const e14BaseCaddyfile = "import /dynamic/*.caddy\n"

// E14DockerStopTimeoutOption returns the stop timeout flag of the installed Docker CLI.
// Docker 28 replaced --time with --timeout.
func E14DockerStopTimeoutOption(dockerVersion string) string {
	normalized := e14ParseDockerEngineVersion(dockerVersion)
	if normalized != "" && e14VersionCompare(normalized, "28.0.0") >= 0 {
		return "--timeout"
	}

	return "--time"
}

// E14DockerStopCommand is the docker stop line of the proxy container.
func E14DockerStopCommand(timeout int, containers, dockerVersion string) string {
	flag := "--time"
	if E14DockerStopTimeoutOption(dockerVersion) == "--timeout" {
		flag = "--timeout"
	}

	return fmt.Sprintf("docker stop %s=%d %s", flag, timeout, containers)
}

// E14ServerDockerConfigPrefix makes a pull outside the helper container use the registry
// logins of the SSH user. A non-root command runs with sudo, which resets HOME to /root.
func E14ServerDockerConfigPrefix(nonRoot bool) string {
	if !nonRoot {
		return ""
	}

	return `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
}

func (server E14Server) composeFile() string {
	return strings.TrimSuffix(server.ProxyPath, "/") + "/docker-compose.yml"
}

func (server E14Server) caddyfile() string {
	if server.Caddyfile != "" {
		return server.Caddyfile
	}

	return e14BaseCaddyfile
}

func (server E14Server) networks() []string {
	if len(server.Networks) > 0 {
		return server.Networks
	}
	if server.Swarm {
		return []string{"coolify-overlay"}
	}

	return []string{"coolify"}
}

func (server E14Server) allNetworks() []string {
	if len(server.AllNetworks) > 0 {
		return server.AllNetworks
	}

	return server.networks()
}

// E14StartCommands are the commands that start or restart the proxy. An existing proxy
// container is removed only after the image pull, so a failed pull keeps it running.
func E14StartCommands(server E14Server) []string {
	composeFile := server.composeFile()
	proxyPath := server.ProxyPath

	if server.Swarm {
		return []string{
			"mkdir -p " + proxyPath + "/dynamic",
			"echo 'Creating required Docker Compose file.'",
			"echo 'Starting coolify-proxy.'",
			"docker stack deploy --detach=true -c " + composeFile + " coolify-proxy",
			"echo 'Successfully started coolify-proxy.'",
		}
	}

	caddyfile := base64.StdEncoding.EncodeToString([]byte(server.caddyfile()))
	commands := []string{
		"mkdir -p " + proxyPath + "/dynamic",
		"echo '" + caddyfile + "' | base64 -d | tee " + proxyPath + "/dynamic/Caddyfile > /dev/null",
		"echo 'Creating required Docker Compose file.'",
		"echo 'Pulling docker image.'",
		E14ServerDockerConfigPrefix(server.NonRoot) + "docker compose -f " + composeFile + " pull",
		`if docker ps -a --format "{{.Names}}" | grep -q "^coolify-proxy$"; then`,
		"    echo 'Stopping and removing existing coolify-proxy.'",
		"    " + E14DockerStopCommand(30, E14ProxyContainer, server.DockerVersion) + " 2>/dev/null || true",
		"    docker rm -f " + E14ProxyContainer + " 2>/dev/null || true",
		"    # Wait for container to be fully removed",
		"    for i in {1..10}; do",
		`        if ! docker ps -a --format "{{.Names}}" | grep -q "^coolify-proxy$"; then`,
		"            break",
		"        fi",
		`        echo "Waiting for coolify-proxy to be removed... ($i/10)"`,
		"        sleep 1",
		"    done",
		"    echo 'Successfully stopped and removed existing coolify-proxy.'",
		"fi",
	}
	if server.ProxyType != proxyTypesTraefik {
		// The sidecar belongs to the Traefik compose project, so --remove-orphans of
		// another proxy keeps it.
		commands = append(commands, "docker rm -f "+TraefikLogrotateContainer+" 2>/dev/null || true")
	}

	// The compose file declares the networks as external, so they must exist first.
	commands = append(commands, EnsureProxyNetworksExist(server.allNetworks(), false)...)
	commands = append(commands,
		"echo 'Starting coolify-proxy.'",
		"docker compose -f "+composeFile+" up -d --wait --remove-orphans",
		"echo 'Successfully started coolify-proxy.'",
	)
	commands = append(commands, ConnectProxyToNetworks(server.networks(), false)...)

	return commands
}

// E14StopCommands are the commands that stop the proxy and its sidecars.
func E14StopCommands(server E14Server, timeout int) []string {
	containerName := E14ProxyContainer
	if server.Swarm {
		containerName = "coolify-proxy_traefik"
	}

	commands := []string{
		E14DockerStopCommand(timeout, containerName, server.DockerVersion) + " 2>/dev/null || true",
		"docker rm -f " + containerName + " 2>/dev/null || true",
		"docker rm -f " + TraefikLogrotateContainer + " 2>/dev/null || true",
	}
	if !server.Swarm {
		commands = append(commands, "docker rm -f "+E14ProxyErrorPageContainer+" 2>/dev/null || true")
	}
	commands = append(commands,
		"# Wait for container to be fully removed",
		"for i in {1..10}; do",
		`    if ! docker ps -a --format "{{.Names}}" | grep -q "^`+containerName+`$"; then`,
		"        break",
		"    fi",
		"    sleep 1",
		"done",
	)

	return commands
}

// E14ConfigurationHash is the md5 of the base64 of a configuration, the value that
// last_saved_settings and last_applied_settings store.
func E14ConfigurationHash(configuration string) string {
	return e14MD5Hex(base64.StdEncoding.EncodeToString([]byte(configuration)))
}

// E14SaveConfigurationCommands validates a proxy configuration and returns the commands
// that write it to the server, with a backup when the content changed.
func E14SaveConfigurationCommands(server E14Server, configuration string, now time.Time, storedHash string) ([]string, error) {
	if err := E14ValidateConfiguration(server, configuration); err != nil {
		return nil, err
	}

	newHash := E14ConfigurationHash(configuration)
	configChanged := storedHash != "" && storedHash != newHash

	proxyPath := server.ProxyPath
	commands := []string{"mkdir -p " + proxyPath}
	if configChanged {
		shortHash := storedHash
		if len(shortHash) > 8 {
			shortHash = shortHash[:8]
		}
		backupPath := proxyPath + "/backups"
		backupFile := "docker-compose." + now.Format("2006-01-02_15-04-05") + "." + shortHash + ".yml"
		commands = append(commands,
			"mkdir -p "+backupPath,
			`if [ -z "$(find `+backupPath+` -maxdepth 1 -name 'docker-compose.*.`+shortHash+`.yml')" ]; then`,
			"    cp -f "+proxyPath+"/docker-compose.yml "+backupPath+"/"+backupFile+" 2>/dev/null || true",
			"fi",
			"find "+backupPath+` -maxdepth 1 -name 'docker-compose.*.yml' | sort -r | tail -n +11 | xargs -r rm -f`,
		)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(configuration))
	commands = append(commands, "echo '"+encoded+"' | base64 -d | tee "+proxyPath+"/docker-compose.yml > /dev/null")

	return commands, nil
}

// E14ValidateConfiguration applies the checks of SaveProxyConfiguration: valid compose
// ports, and the proxy service keeps the container name Coolify manages.
func E14ValidateConfiguration(server E14Server, configuration string) error {
	if _, err := PortsFromConfiguration(configuration); err != nil {
		return &E14ValidationError{Message: err.Error()}
	}
	if server.Swarm {
		return nil
	}

	return e14EnsureDefaultContainerName(configuration)
}

func e14EnsureDefaultContainerName(configuration string) error {
	parsed, err := ParseYAML(configuration)
	if err != nil {
		return nil
	}
	services, ok := dataGet(WithoutTags(parsed), "services", nil).(map[string]any)
	if !ok {
		return nil
	}

	for _, service := range []string{"traefik", "caddy"} {
		raw, exists := services[service]
		if !exists {
			continue
		}
		name := dataGet(raw, "container_name", nil)
		if tagged, isTagged := name.(Tagged); isTagged {
			name = tagged.Value
		}
		if name != E14ProxyContainer {
			return &E14ValidationError{Message: fmt.Sprintf("The %s container_name must be coolify-proxy. Coolify uses this name to manage the proxy.", service)}
		}
	}

	return nil
}

// E14ValidationError is the error of a configuration that Coolify refuses to write. Its
// message is what the user sees, like ValidationException::withMessages in PHP.
type E14ValidationError struct {
	Message string
}

func (e *E14ValidationError) Error() string {
	return e.Message
}

// E14ConfigurationMatchesProxyType reports whether a stored compose file belongs to the
// proxy type of the server. An unparseable file is not blocked here.
func E14ConfigurationMatchesProxyType(proxyType, configuration string) bool {
	parsed, err := ParseYAML(configuration)
	if err != nil {
		return true
	}
	services, ok := dataGet(WithoutTags(parsed), "services", nil).(map[string]any)
	if !ok {
		return true
	}
	_, hasTraefik := services["traefik"]
	_, hasCaddy := services["caddy"]
	_, hasNginx := services["nginx"]

	switch proxyType {
	case proxyTypesTraefik:
		return hasTraefik
	case proxyTypesCaddy:
		return hasCaddy
	case "NGINX":
		return hasNginx
	default:
		return true
	}
}

// E14ConfigurationBackfillLimit is the largest stored configuration Coolify reads back
// from a server.
const E14ConfigurationBackfillLimit = 5 * 1024 * 1024

// E14BackfillCommands read docker-compose.yml from the proxy directory, or report that it
// is too large for one answer.
func E14BackfillCommands(proxyPath string) []string {
	path := ShellQuote(proxyPath + "/docker-compose.yml")

	return []string{
		"mkdir -p " + proxyPath,
		"if [ -f " + path + " ]; then",
		"    if [ \"$(stat -c %s " + path + ")\" -gt " + fmt.Sprint(E14ConfigurationBackfillLimit) + " ]; then",
		"        echo '__COOLIFY_PROXY_CONFIG_TOO_LARGE__'",
		"    else",
		"        head -c " + fmt.Sprint(E14ConfigurationBackfillLimit+1) + " " + path,
		"    fi",
		"fi",
	}
}

// E14BackfillResult validates the answer of E14BackfillCommands.
func E14BackfillResult(output string) (string, error) {
	if output == "__COOLIFY_PROXY_CONFIG_TOO_LARGE__" || len(output) > E14ConfigurationBackfillLimit {
		return "", fmt.Errorf("Proxy configuration exceeds the 5 MiB size limit.")
	}

	return output, nil
}

// E14RegenerateConfiguration builds the default configuration of the proxy type. A normal
// regeneration keeps the flags the user added to the existing configuration; a forced one
// starts from the defaults only, like GetProxyConfiguration.
func E14RegenerateConfiguration(server E14Server, existing string, forced bool) (string, error) {
	state := ServerState{
		Type:      server.ProxyType,
		Swarm:     server.Swarm,
		ProxyPath: server.ProxyPath,
		Networks:  server.networks(),
	}
	customCommands := []string{}
	if !forced {
		customCommands = ExtractCustomProxyCommands(&state, existing)
	}
	configuration, err := GenerateDefaultProxyConfiguration(&state, customCommands)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(configuration), nil
}

// E14RemoveLegacyDashboardExposure rewrites a stored configuration without the dashboard
// labels of older Coolify versions and reports whether it changed.
func E14RemoveLegacyDashboardExposure(proxyType, stored string) (string, bool) {
	if proxyType != proxyTypesTraefik || strings.TrimSpace(stored) == "" {
		return stored, false
	}
	fixed := RemoveLegacyTraefikDashboardLabels(stored)

	return fixed, fixed != stored
}
