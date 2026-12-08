package docker

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// DockerHub is the registry name that Coolify uses for Docker Hub.
const DockerHub = "docker.io"

// RegistryPattern accepts a registry host with an optional port.
const RegistryPattern = `^(?:[a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(:[0-9]{1,5})?$`

var p03RegistryPattern = regexp.MustCompile(RegistryPattern)
var p03RegistrySchemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
var p03Base64Pattern = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

var p03DockerHubAliases = map[string]bool{
	"index.docker.io":         true,
	"registry-1.docker.io":    true,
	"registry.hub.docker.com": true,
	"docker.io":               true,
}

// RegistryLogin is one registry in a server's Docker config.
type RegistryLogin struct {
	Source   string
	Username *string
}

// NormalizeRegistry turns a Docker config key into a registry host.
func NormalizeRegistry(key string) string {
	host := strings.ToLower(strings.TrimSpace(key))
	host = p03RegistrySchemePattern.ReplaceAllString(host, "")
	if slash := strings.Index(host, "/"); slash >= 0 {
		host = host[:slash]
	}
	if p03DockerHubAliases[host] {
		return DockerHub
	}

	return host
}

// RegistryFromImage returns the registry host of an image reference.
func RegistryFromImage(image string) string {
	image = strings.TrimSpace(image)
	if image == "" || !strings.Contains(image, "/") {
		return DockerHub
	}

	first := strings.SplitN(image, "/", 2)[0]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return NormalizeRegistry(first)
	}

	return DockerHub
}

// ParseRegistryConfig reads the logins from a Docker config.json. Only registry
// names and usernames are returned.
func ParseRegistryConfig(config *string) map[string]RegistryLogin {
	var decoded map[string]any
	if config == nil || json.Unmarshal([]byte(*config), &decoded) != nil {
		return nil
	}

	registries := map[string]RegistryLogin{}
	for _, source := range []string{"auths", "credHelpers"} {
		entries, ok := decoded[source].(map[string]any)
		if !ok {
			continue
		}
		for key, entry := range entries {
			registry := NormalizeRegistry(key)
			if !p03RegistryPattern.MatchString(registry) {
				continue
			}
			if _, exists := registries[registry]; exists {
				continue
			}
			login := RegistryLogin{Source: source}
			if source == "auths" {
				if authEntry, ok := entry.(map[string]any); ok {
					login.Username = p03UsernameFromAuth(authEntry)
				}
			}
			registries[registry] = login
		}
	}

	return registries
}

// SingleRegistryAuth is the result of SingleRegistryConfig.
type SingleRegistryAuth struct {
	Status string
	Config *string
}

// SingleRegistryConfig returns a base64 Docker config that holds only the given
// registry. Credential helpers and stores win over auths and report "helper".
func SingleRegistryConfig(config *string, registry string) SingleRegistryAuth {
	registry = NormalizeRegistry(registry)

	var decoded map[string]any
	if config == nil || json.Unmarshal([]byte(*config), &decoded) != nil {
		return SingleRegistryAuth{Status: "none"}
	}

	helpers := map[string]bool{}
	if credHelpers, ok := decoded["credHelpers"].(map[string]any); ok {
		for key := range credHelpers {
			helpers[NormalizeRegistry(key)] = true
		}
	}
	if store, ok := decoded["credsStore"].(string); (ok && store != "") || helpers[registry] {
		return SingleRegistryAuth{Status: "helper"}
	}

	auths, _ := decoded["auths"].(map[string]any)
	for key, entry := range auths {
		if NormalizeRegistry(key) != registry {
			continue
		}
		authEntry, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		auth := p03BasicAuth(authEntry)
		if auth == nil {
			continue
		}
		configKey := registry
		if registry == DockerHub {
			configKey = "https://index.docker.io/v1/"
		}
		encoded, err := json.Marshal(map[string]any{
			"auths": map[string]any{configKey: map[string]string{"auth": *auth}},
		})
		if err != nil {
			continue
		}
		single := base64.StdEncoding.EncodeToString(encoded)

		return SingleRegistryAuth{Status: "ok", Config: &single}
	}

	return SingleRegistryAuth{Status: "none"}
}

// RegistryLoginCommand builds the shell command that logs a server in to a
// registry. The password travels as base64 on stdin and never becomes an
// argument.
func RegistryLoginCommand(registry, username, password string) string {
	secret := base64.StdEncoding.EncodeToString([]byte(password))

	return "echo '" + secret + "' | base64 -d | docker --config \"$HOME/.docker\" login --username " +
		EscapeShellValue(username) + " --password-stdin" + p03RegistryArgument(registry)
}

// RegistryCheckLoginCommand builds the command that checks a saved login.
func RegistryCheckLoginCommand(registry string) string {
	return "docker --config \"$HOME/.docker\" login" + p03RegistryArgument(registry) + " </dev/null"
}

// RegistryLogoutCommand builds the command that removes a saved login.
func RegistryLogoutCommand(registry string) string {
	return "docker --config \"$HOME/.docker\" logout" + p03RegistryArgument(registry)
}

func p03RegistryArgument(registry string) string {
	if registry == DockerHub {
		return ""
	}

	return " " + EscapeShellValue(registry)
}

func p03BasicAuth(entry map[string]any) *string {
	auth, _ := entry["auth"].(string)
	if decoded, ok := p03DecodeBase64(auth); ok && strings.Contains(string(decoded), ":") {
		return &auth
	}

	username, _ := entry["username"].(string)
	password, _ := entry["password"].(string)
	if username != "" && !strings.Contains(username, ":") && password != "" {
		encoded := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))

		return &encoded
	}

	return nil
}

func p03DecodeBase64(value string) ([]byte, bool) {
	if !p03Base64Pattern.MatchString(value) {
		return nil, false
	}
	if remainder := len(value) % 4; remainder != 0 {
		if remainder == 1 {
			return nil, false
		}
		value += strings.Repeat("=", 4-remainder)
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, false
	}

	return decoded, true
}

func p03UsernameFromAuth(entry map[string]any) *string {
	if username, ok := entry["username"].(string); ok && username != "" {
		return &username
	}

	auth, _ := entry["auth"].(string)
	decoded, ok := p03DecodeBase64(auth)
	if !ok || !strings.Contains(string(decoded), ":") {
		return nil
	}
	username := strings.SplitN(string(decoded), ":", 2)[0]
	if username == "" || !utf8.ValidString(username) {
		return nil
	}

	return &username
}
