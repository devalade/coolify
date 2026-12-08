package proxy

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ServerState is what the proxy configuration functions need from a server row.
// ProxyPath is what Server.ProxyPath() returns; DockerProxyPath is the same path
// as the Docker daemon on the server sees it (the development testing host
// differs), and defaults to ProxyPath.
type ServerState struct {
	Type                     string
	Swarm                    bool
	ProxyPath                string
	DockerProxyPath          string
	Analytics                bool
	Networks                 []string
	UserAccessLogCommands    []string
	UserAccessLogCommandsSet bool
	Development              bool
	CaddyImage               string
}

const (
	// TraefikUserAccessLogCommandsKey remembers the user's own --accesslog flags
	// while traffic analytics replaces them with the managed set.
	TraefikUserAccessLogCommandsKey = "traffic_analytics_user_accesslog_commands"
	// TraefikLogrotateContainer is the access log rotation sidecar of the proxy.
	TraefikLogrotateContainer = "coolify-proxy-logrotate"
	// RestartMode is the restart policy of every proxy container.
	RestartMode = "unless-stopped"
	// RecommendedCaddyProxyImage is the Caddy proxy image of Server.
	RecommendedCaddyProxyImage = "lucaslorentz/caddy-docker-proxy:2.13-alpine"

	proxyTypesTraefik = "TRAEFIK"
	proxyTypesCaddy   = "CADDY"
)

// ErrTraefikCommandsNotList is returned when the Traefik commands are not a YAML list.
var ErrTraefikCommandsNotList = errors.New("Traefik commands must be a YAML list.")

// ErrCaddyVolumesNotList is returned when the Caddy volumes are not a YAML list.
var ErrCaddyVolumesNotList = errors.New("Caddy volumes must be a YAML list.")

// UpdateTaggedProxyComposeList changes a compose list that may have a merge tag.
// The tag is kept when the list is unchanged or the tag is !override. Other tags
// such as !reset make Compose ignore the value, so a changed list is written
// without its tag.
func UpdateTaggedProxyComposeList(value any, update func([]any) []any, notList error) (any, error) {
	tag := ""
	list := value
	if tagged, ok := value.(Tagged); ok {
		tag = tagged.Tag
		list = tagged.Value
	}
	if emptyMap, ok := list.(map[string]any); ok && len(emptyMap) == 0 {
		list = []any{}
	}

	entries, ok := list.([]any)
	if !ok {
		return nil, notList
	}

	updated := update(entries)
	if tag == "" {
		return updated, nil
	}
	if reflect.DeepEqual(updated, entries) {
		return value, nil
	}
	if tag == "!override" {
		return Tagged{Tag: "!override", Value: updated}, nil
	}

	return updated, nil
}

// ApplyTrafficAnalyticsToConfig adds or removes the access log settings of the
// proxy configuration, and reports the remembered user flags in state.
func ApplyTrafficAnalyticsToConfig(config map[string]any, state *ServerState) (map[string]any, error) {
	switch state.Type {
	case proxyTypesTraefik:
		commands, err := UpdateTaggedProxyComposeList(
			dataGet(config, "services.traefik.command", []any{}),
			func(commands []any) []any {
				return ApplyTraefikAccessLogCommands(state, commands, state.Analytics)
			},
			ErrTraefikCommandsNotList,
		)
		if err != nil {
			return nil, err
		}
		dataSet(config, "services.traefik.command", commands)

		services, ok := config["services"].(map[string]any)
		if ok {
			delete(services, "traefik-logrotate")
		}

		if state.Analytics && !state.Swarm {
			proxyPath := state.dockerPath(state.ProxyPath)
			dataSet(config, "services.traefik-logrotate", map[string]any{
				"container_name": TraefikLogrotateContainer,
				"image":          "alpine:3.24",
				"restart":        RestartMode,
				"network_mode":   "none",
				"volumes": []any{
					proxyPath + ":/traefik",
				},
				"labels": []any{
					"coolify.managed=true",
				},
				// Docker Compose interpolates $VAR, so every $ is escaped as $$.
				"entrypoint": []any{
					"/bin/sh",
					"-c",
					strings.ReplaceAll(TraefikAccessLogRotationScript(), "$", "$$"),
				},
			})
		}
	case proxyTypesCaddy:
		trafficVolume := strings.TrimSuffix(state.dockerPath(state.ProxyPath), "/") + ":/traffic"
		volumes, err := UpdateTaggedProxyComposeList(
			dataGet(config, "services.caddy.volumes", []any{}),
			func(volumes []any) []any {
				kept := make([]any, 0, len(volumes)+1)
				for _, volume := range volumes {
					if !IsCaddyTrafficVolume(volume) {
						kept = append(kept, volume)
					}
				}
				if state.Analytics {
					kept = append(kept, trafficVolume)
				}

				return kept
			},
			ErrCaddyVolumesNotList,
		)
		if err != nil {
			return nil, err
		}
		dataSet(config, "services.caddy.volumes", volumes)
	}

	return config, nil
}

// ApplyTrafficAnalyticsToProxyConfiguration writes the traffic analytics changes
// back to a proxy compose file.
func ApplyTrafficAnalyticsToProxyConfiguration(state *ServerState, configuration string) (string, error) {
	config, err := ParseComposeYAML(configuration)
	if err != nil {
		return "", err
	}

	config, err = ApplyTrafficAnalyticsToConfig(config, state)
	if err != nil {
		return "", err
	}

	return DumpYAML(config)
}

func (state *ServerState) dockerPath(path string) string {
	if state.DockerProxyPath != "" {
		return state.DockerProxyPath
	}

	return path
}

// IsCaddyTrafficVolume reports a Caddy volume that mounts the /traffic access
// log directory, in short or long syntax.
func IsCaddyTrafficVolume(volume any) bool {
	switch typed := volume.(type) {
	case map[string]any:
		target, ok := typed["target"].(string)
		if !ok {
			return false
		}

		return strings.TrimSuffix(target, "/") == "/traffic"
	case string:
		parts := strings.Split(typed, ":")
		if len(parts) < 2 {
			return false
		}

		return strings.TrimSuffix(parts[1], "/") == "/traffic"
	default:
		return false
	}
}

var defaultProxyCommandPrefixes = []string{
	"--ping=",
	"--api.",
	"--entrypoints.http.address=",
	"--entrypoints.https.address=",
	"--entrypoints.http.http.encodequerysemicolons=",
	"--entryPoints.http.http2.maxConcurrentStreams=",
	"--entrypoints.https.http.encodequerysemicolons=",
	"--entryPoints.https.http2.maxConcurrentStreams=",
	"--entrypoints.https.http3",
	"--providers.file.",
	"--certificatesresolvers.",
	"--providers.docker",
	"--providers.swarm",
	"--log.level=",
	"--accesslog.",
}

// ExtractCustomProxyCommands returns the Traefik flags of an existing
// configuration that Coolify did not generate itself.
func ExtractCustomProxyCommands(state *ServerState, existing string) []string {
	custom := []string{}
	if state.Type != proxyTypesTraefik || strings.TrimSpace(existing) == "" {
		return custom
	}

	parsed, err := ParseYAML(existing)
	if err != nil {
		return custom
	}
	commands, ok := dataGet(WithoutTags(parsed), "services.traefik.command", nil).([]any)
	if !ok {
		return custom
	}

	for _, command := range commands {
		text, ok := command.(string)
		if !ok {
			continue
		}
		isDefault := false
		for _, prefix := range defaultProxyCommandPrefixes {
			if strings.HasPrefix(text, prefix) {
				isDefault = true
				break
			}
		}
		if !isDefault {
			custom = append(custom, text)
		}
	}

	return custom
}

// GenerateDefaultProxyConfiguration builds the proxy compose file of a server.
func GenerateDefaultProxyConfiguration(state *ServerState, customCommands []string) (string, error) {
	networks := uniqueStrings(state.Networks)
	if len(networks) == 0 {
		if state.Swarm {
			networks = []string{"coolify-overlay"}
		} else {
			networks = []string{"coolify"}
		}
	}

	arrayOfNetworks := map[string]any{}
	filteredNetworks := []any{}
	for _, network := range networks {
		if IsDockerPredefinedNetwork(network) {
			continue
		}
		arrayOfNetworks[network] = map[string]any{"external": true}
		filteredNetworks = append(filteredNetworks, network)
	}
	// Symfony dumps an empty PHP array as an empty mapping without
	// DUMP_EMPTY_ARRAY_AS_SEQUENCE, and Docker Compose reads either shape.
	var networksValue any = filteredNetworks
	if len(filteredNetworks) == 0 {
		networksValue = map[string]any{}
	}

	proxyPath := state.dockerPath(state.ProxyPath)

	var config map[string]any
	switch state.Type {
	case proxyTypesTraefik:
		labels := []any{
			"traefik.enable=false",
			"coolify.managed=true",
			"coolify.proxy=true",
		}
		command := []any{
			"--ping=true",
			"--ping.entrypoint=http",
			"--api.dashboard=true",
			"--entrypoints.http.address=:80",
			"--entrypoints.https.address=:443",
			"--entrypoints.http.http.encodequerysemicolons=true",
			"--entryPoints.http.http2.maxConcurrentStreams=250",
			"--entrypoints.https.http.encodequerysemicolons=true",
			"--entryPoints.https.http2.maxConcurrentStreams=250",
			"--entrypoints.https.http3",
			"--providers.file.directory=/traefik/dynamic/",
			"--providers.file.watch=true",
			"--certificatesresolvers.letsencrypt.acme.httpchallenge=true",
			"--certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=http",
			"--certificatesresolvers.letsencrypt.acme.storage=/traefik/acme.json",
		}
		if state.Development {
			command = append(command,
				"--api.insecure=true",
				"--log.level=debug",
				"--accesslog.bufferingsize=100",
			)
		} else {
			command = append(command, "--api.insecure=false")
		}

		traefik := map[string]any{
			"container_name": "coolify-proxy",
			"image":          "traefik:v3.8",
			"restart":        RestartMode,
			"extra_hosts": []any{
				"host.docker.internal:host-gateway",
			},
			"networks": networksValue,
			"ports": []any{
				"80:80",
				"443:443",
				"443:443/udp",
				"8080:8080",
			},
			"healthcheck": map[string]any{
				"test":     "wget -qO- http://localhost:80/ping || exit 1",
				"interval": "4s",
				"timeout":  "2s",
				"retries":  5,
			},
			"volumes": []any{
				"/var/run/docker.sock:/var/run/docker.sock:ro",
				proxyPath + ":/traefik",
			},
			"command": command,
			"labels":  labels,
		}

		if state.Swarm {
			delete(traefik, "container_name")
			delete(traefik, "restart")
			delete(traefik, "labels")
			traefik["command"] = append(command,
				"--providers.swarm.endpoint=unix:///var/run/docker.sock",
				"--providers.swarm.exposedbydefault=false",
			)
			traefik["deploy"] = map[string]any{
				"labels": labels,
				"placement": map[string]any{
					"constraints": []any{
						"node.role==manager",
					},
				},
			}
		} else {
			traefik["command"] = append(command,
				"--providers.docker=true",
				"--providers.docker.exposedbydefault=false",
			)
		}

		for _, customCommand := range customCommands {
			traefik["command"] = append(traefik["command"].([]any), customCommand)
		}

		config = map[string]any{
			"name":     "coolify-proxy",
			"networks": arrayOfNetworks,
			"services": map[string]any{"traefik": traefik},
		}
	case proxyTypesCaddy:
		caddyImage := state.CaddyImage
		if caddyImage == "" {
			caddyImage = RecommendedCaddyProxyImage
		}
		config = map[string]any{
			"networks": arrayOfNetworks,
			"services": map[string]any{
				"caddy": map[string]any{
					"container_name": "coolify-proxy",
					"image":          caddyImage,
					"restart":        RestartMode,
					"extra_hosts": []any{
						"host.docker.internal:host-gateway",
					},
					"environment": []any{
						"CADDY_DOCKER_POLLING_INTERVAL=5s",
						"CADDY_DOCKER_CADDYFILE_PATH=/dynamic/Caddyfile",
					},
					"networks": networksValue,
					"ports": []any{
						"80:80",
						"443:443",
						"443:443/udp",
					},
					"labels": []any{
						"coolify.managed=true",
						"coolify.proxy=true",
					},
					"volumes": []any{
						"/var/run/docker.sock:/var/run/docker.sock:ro",
						proxyPath + "/dynamic:/dynamic",
						proxyPath + "/config:/config",
						proxyPath + "/data:/data",
					},
				},
			},
		}
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedProxyType, state.Type)
	}

	config, err := ApplyTrafficAnalyticsToConfig(config, state)
	if err != nil {
		return "", err
	}

	return DumpYAML(config)
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}
