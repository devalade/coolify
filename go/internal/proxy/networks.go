package proxy

import (
	"regexp"
	"strings"
)

var dockerNetworkName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// IsDockerPredefinedNetwork reports a Docker system network. Those networks
// cannot be created, modified, or managed by docker network commands.
func IsDockerPredefinedNetwork(network string) bool {
	return network == "default" || network == "host"
}

// IsUsableDockerNetworkName reports a name that may be used for a compose
// network, without a space or a shell character.
func IsUsableDockerNetworkName(network any) bool {
	text, ok := network.(string)

	return ok && text != "" && !IsDockerPredefinedNetwork(text) && dockerNetworkName.MatchString(text)
}

// ShellQuote wraps a value in single quotes the way escapeshellarg does on
// Linux.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// DockerNetworkEnsureCommand creates a Docker network when it does not exist.
// The network name is always a single escaped argument.
func DockerNetworkEnsureCommand(network string, overlay bool, quietCreate bool) string {
	createFlags := "--attachable"
	if overlay {
		createFlags = "--driver overlay --attachable"
	}
	quiet := ""
	if quietCreate {
		quiet = " >/dev/null"
	}

	return "docker network inspect " + ShellQuote(network) + " >/dev/null 2>&1 || docker network create " + createFlags + " " + ShellQuote(network) + quiet
}

// DockerProxyNetworkEnsureCommand creates a bridge network that the proxy
// receives traffic from, with IPv6 when Docker can allocate it.
//
// On an IPv4-only network, Docker forwards IPv6 clients through docker-proxy, so
// the proxy sees the bridge gateway (172.x.0.1) instead of the client address
// (#3436). It falls back to IPv4 only when IPv6 is not available, or when Docker
// reports the IPv6 gateway with a prefix length (Docker 27.0 to 28.0.0,
// moby/moby#49520), which the Docker CLI and Compose in the helper image cannot
// read. An existing network is not changed.
//
// It is one `sh -c` script that always exits 0, so parseCommandsByLineForSudo()
// only puts sudo in front. Do not add a suffix such as `|| true`: then the
// parser adds sudo inside the script.
func DockerProxyNetworkEnsureCommand(network string) string {
	script := "net=" + ShellQuote(network) + "\n" + `docker network inspect "$net" >/dev/null 2>&1 && exit 0
if docker network create --attachable --ipv6 "$net" >/dev/null 2>&1; then
    case "$(docker network inspect --format '{{range .IPAM.Config}}{{.Gateway}} {{end}}' "$net" 2>/dev/null)" in
        */*) docker network rm "$net" >/dev/null 2>&1 && docker network create --attachable "$net" >/dev/null ;;
    esac
else
    docker network create --attachable "$net" >/dev/null
fi
exit 0`

	return "sh -c " + ShellQuote(script)
}

// DockerProxyNetworkConnectCommand connects coolify-proxy to a network without
// making it the default gateway of the proxy.
//
// Docker picks the gateway by name when priorities are equal, and a gateway
// change breaks the open connections of the proxy. Docker < 28 has no
// --gw-priority, so the second command connects without it.
func DockerProxyNetworkConnectCommand(network string) string {
	safe := ShellQuote(network)

	return "docker network connect --gw-priority -1 " + safe + " coolify-proxy >/dev/null 2>&1 || docker network connect " + safe + " coolify-proxy >/dev/null 2>&1 || true"
}

// ResourceNetworks are the compose networks of one resource on a server.
type ResourceNetworks struct {
	Running  bool
	Networks []string
}

// CollectDockerNetworks returns the networks the proxy must reach. networks is
// the list of running resources, allNetworks also holds the stopped ones.
func CollectDockerNetworks(dockerNetworks []string, services []ResourceNetworks, composeApplications []ResourceNetworks, swarm bool) ([]string, []string) {
	networks := append([]string{}, dockerNetworks...)
	allNetworks := append([]string{}, dockerNetworks...)

	for _, service := range services {
		if service.Running {
			networks = append(networks, service.Networks...)
		}
		allNetworks = append(allNetworks, service.Networks...)
	}
	for _, application := range composeApplications {
		if application.Running {
			networks = append(networks, application.Networks...)
		}
		allNetworks = append(allNetworks, application.Networks...)
	}

	networks = usableNetworkNames(networks)
	allNetworks = usableNetworkNames(allNetworks)
	if len(networks) == 0 {
		fallback := "coolify"
		if swarm {
			fallback = "coolify-overlay"
		}
		networks = []string{fallback}
		allNetworks = []string{fallback}
	}

	return networks, allNetworks
}

// ConnectProxyToNetworks returns the commands that connect the proxy to the
// networks of the server's resources.
func ConnectProxyToNetworks(networks []string, swarm bool) []string {
	commands := []string{}
	if swarm {
		for _, network := range uniqueStrings(networks) {
			commands = append(commands,
				DockerNetworkEnsureCommand(network, true, true),
				DockerProxyNetworkConnectCommand(network),
				"echo 'Successfully connected coolify-proxy to "+ShellQuote(network)+" network.'",
			)
		}

		return commands
	}

	return []string{
		`for network in $(docker inspect $(docker ps -a --filter label=coolify.managed=true --format "{{.ID}}") --format='{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' 2>/dev/null | sort -u); do`,
		`    if [ -z "$network" ] || [ "$network" = "bridge" ] || [ "$network" = "host" ] || [ "$network" = "none" ] || [ "$network" = "default" ]; then`,
		`        continue`,
		`    fi`,
		`    if docker network inspect "$network" >/dev/null 2>&1; then`,
		`        docker network connect --gw-priority -1 "$network" coolify-proxy >/dev/null 2>&1 || docker network connect "$network" coolify-proxy >/dev/null 2>&1 || true`,
		`    fi`,
		`done`,
	}
}

// EnsureProxyNetworksExist returns the commands that create the networks the
// proxy declares as external. Run them before docker compose up.
func EnsureProxyNetworksExist(networks []string, swarm bool) []string {
	commands := []string{}
	for _, network := range uniqueStrings(networks) {
		safe := ShellQuote(network)
		commands = append(commands, "echo 'Ensuring network "+safe+" exists...'")
		if swarm {
			commands = append(commands, DockerNetworkEnsureCommand(network, true, false))
		} else {
			commands = append(commands, DockerProxyNetworkEnsureCommand(network))
		}
	}

	return commands
}

func usableNetworkNames(values []string) []string {
	unique := uniqueStrings(values)
	names := make([]string, 0, len(unique))
	for _, value := range unique {
		if IsUsableDockerNetworkName(value) {
			names = append(names, value)
		}
	}

	return names
}
