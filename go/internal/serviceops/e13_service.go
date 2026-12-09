// Package serviceops runs the service stack actions (start, stop, restart,
// delete) against a server. It ports app/Actions/Service without the Eloquent
// relationships: the caller loads the service, its parts and its environment
// variables, and the actions produce the remote commands and the files that
// Coolify writes next to the service.
package serviceops

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"

	"app/internal/compose"
	"app/internal/database"
	"app/internal/docker"
	"app/internal/proxy"
)

// BaseConfigurationDir is the root of Coolify's configuration on a server.
const BaseConfigurationDir = "/data/coolify"

// ServiceConfigurationDir holds the configuration directory of every service.
const ServiceConfigurationDir = BaseConfigurationDir + "/services"

// Transport runs the commands and writes the files on a server. Run receives
// the lines of one script and joins them with a newline, as the coolify SSH
// helper does. WriteFile sends the content on stdin.
type Transport interface {
	Run(ctx context.Context, lines []string) (string, error)
	WriteFile(ctx context.Context, path string, content string) error
}

// Server is the SSH target of a service.
type Server struct {
	IP            string
	Name          string
	User          string
	Proxy         string
	Settings      compose.ServerSettings
	DockerVersion *string
	// IsFunctional reports a reachable and usable server. Start does not need
	// it; stop and delete refuse a server that is gone.
	IsFunctional bool
	// Swarm reports a Docker Swarm server, where a service stack does not run.
	Swarm bool
}

// IsNonRoot reports whether Coolify connects as a user other than root.
func (s Server) IsNonRoot() bool {
	return s.User != "root"
}

// IsFluentBitLogDrainEnabled reports whether the server sends container logs
// through Fluent Bit, so the service containers join the drain network.
func (s Server) IsFluentBitLogDrainEnabled() bool {
	return s.Settings.IsLogdrainNewrelic || s.Settings.IsLogdrainAxiom || s.Settings.IsLogdrainCustom
}

// Variable is one environment variable row of the service. The two format
// flags come from the EnvironmentVariable columns and decide the .env line.
type Variable struct {
	Key         string
	Value       *string
	IsLiteral   bool
	IsMultiline bool
}

// PersistentStorage is one Docker volume of a service part.
type PersistentStorage struct {
	Name      string
	MountPath string
}

// Application is one HTTP-facing part of a service stack.
type Application struct {
	UUID               string
	Name               string
	PersistentStorages []PersistentStorage
}

// Database is one database part of a service stack.
type Database struct {
	UUID               string
	Name               string
	PersistentStorages []PersistentStorage
}

// Service is one service stack as the actions see it.
type Service struct {
	UUID                   string
	Name                   string
	ComposeRaw             string
	ConnectToDockerNetwork bool
	ProjectName            string
	EnvironmentName        string
	// Network is the destination network of the server (default coolify).
	Network string
	Server  Server

	EnvironmentVariables []Variable
	Applications         []Application
	Databases            []Database
}

// Workdir is the configuration directory of the service on the server.
func (s *Service) Workdir() string {
	return ServiceConfigurationDir + "/" + s.UUID
}

// ContainerName is the container of one part: <part name>-<service uuid>.
func (s *Service) ContainerName(part string) string {
	return part + "-" + s.UUID
}

// prepared is one service after the compose parse: the deployable Compose file,
// the parts and the environment variables that the parse created.
type prepared struct {
	parser    *compose.ServiceParser
	document  *compose.Document
	parsed    map[string]any
	compose   string
	parts     []string
	partUUIDs []string
	env       []Variable
}

// Error values that the caller shows to the user.
var (
	ErrServerNotFunctional          = errors.New("Server is not functional")
	ErrServerNotFunctionalForDelete = errors.New("Server is not functional.")
)

// e13Parse parses the compose file of the service the way the "Start" button
// does, and returns the deployed Compose file plus the parts it owns.
func e13Parse(service *Service) (*prepared, error) {
	proxyType := service.Server.Proxy
	if proxyType == "" {
		proxyType = compose.ProxyTraefik
	}
	server := &compose.Server{IP: service.Server.IP, Proxy: proxyType}
	parser := compose.NewServiceParser(
		service.UUID,
		service.Name,
		service.ComposeRaw,
		server,
		service.ProjectName,
		service.EnvironmentName,
	)
	for _, variable := range service.EnvironmentVariables {
		parser.SetEnvironmentVariable(variable.Key, variable.Value, false)
	}
	for _, application := range service.Applications {
		part := parser.AddApplication(application.Name, false)
		part.UUID = application.UUID
	}
	for _, databasePart := range service.Databases {
		part := parser.AddDatabase(databasePart.Name, false)
		part.UUID = databasePart.UUID
	}

	parsed, err := parser.Parse()
	if err != nil {
		return nil, fmt.Errorf("parse the compose file of service %s: %w", service.UUID, err)
	}

	document, err := compose.ParseComposeDocument(service.ComposeRaw)
	if err != nil {
		return nil, fmt.Errorf("read the compose file of service %s: %w", service.UUID, err)
	}

	content, err := e13ComposeYAML(parsed, document.ServiceKeys)
	if err != nil {
		return nil, fmt.Errorf("write the compose file of service %s: %w", service.UUID, err)
	}

	result := &prepared{parser: parser, document: document, parsed: parsed, compose: content}
	for _, application := range parser.ApplicationsSorted() {
		result.parts = append(result.parts, application.Name)
		result.partUUIDs = append(result.partUUIDs, application.UUID)
	}
	for _, databasePart := range parser.DatabasesSorted() {
		result.parts = append(result.parts, databasePart.Name)
		result.partUUIDs = append(result.partUUIDs, databasePart.UUID)
	}
	for _, key := range parser.EnvironmentVariableKeysSorted() {
		variable, _ := parser.EnvironmentVariable(key)
		result.env = append(result.env, Variable{Key: variable.Key, Value: variable.Value})
	}

	return result, nil
}

// e13ComposeYAML renders the parse result the way Symfony's Yaml::dump writes
// it. The golden fixtures compare the file as data, so most key order does not
// matter; the services keep the Compose order because the part uuids are
// normalized by their first appearance.
func e13ComposeYAML(value map[string]any, serviceOrder []string) (string, error) {
	ordered := make(database.OrderedMap, 0, 5)
	for _, section := range []string{"services", "volumes", "networks", "configs", "secrets"} {
		raw, exists := value[section]
		if !exists {
			continue
		}
		var sectionValue any = e13Ordered(raw)
		if section == "services" {
			if services, isMap := raw.(map[string]any); isMap {
				sectionValue = e13OrderedServices(services, serviceOrder)
			}
		}
		ordered = append(ordered, database.Entry{Key: section, Value: sectionValue})
	}

	content, err := database.DumpYAML(ordered, 2, 10)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(content, "\n"), nil
}

// e13OrderedServices keeps the Compose order of the services, and adds the ones
// the order does not name.
func e13OrderedServices(services map[string]any, order []string) database.OrderedMap {
	ordered := make(database.OrderedMap, 0, len(services))
	seen := make(map[string]bool, len(services))
	for _, name := range order {
		service, exists := services[name]
		if !exists || seen[name] {
			continue
		}
		ordered = append(ordered, database.Entry{Key: name, Value: e13Ordered(service)})
		seen[name] = true
	}
	outer := make([]string, 0, len(services))
	for name := range services {
		if !seen[name] {
			outer = append(outer, name)
		}
	}
	sort.Strings(outer)
	for _, name := range outer {
		ordered = append(ordered, database.Entry{Key: name, Value: e13Ordered(services[name])})
	}

	return ordered
}

// e13Ordered converts the parser maps and lists to the ordered values that the
// YAML dumper writes.
func e13Ordered(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		ordered := make(database.OrderedMap, 0, len(keys))
		for _, key := range keys {
			ordered = append(ordered, database.Entry{Key: key, Value: e13Ordered(typed[key])})
		}

		return ordered
	case map[string]string:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		ordered := make(database.OrderedMap, 0, len(keys))
		for _, key := range keys {
			ordered = append(ordered, database.Entry{Key: key, Value: typed[key]})
		}

		return ordered
	case []any:
		list := make([]any, len(typed))
		for index, item := range typed {
			list[index] = e13Ordered(item)
		}

		return list
	case []string:
		list := make([]any, len(typed))
		for index, item := range typed {
			list[index] = item
		}

		return list
	}

	return value
}

// e13EnvironmentFile builds the .env file that docker compose reads, as
// saveComposeConfigs() does: one SERVICE_NAME_ line per compose service, the
// resource uuid, then the stored variables.
func e13EnvironmentFile(service *Service, env []Variable) string {
	lines := []string{}
	for _, name := range service.e13ServiceNames() {
		key := strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name))
		lines = append(lines, "SERVICE_NAME_"+key+"="+name)
	}

	hasResourceUUID := false
	for _, variable := range env {
		if variable.Key == "COOLIFY_RESOURCE_UUID" {
			hasResourceUUID = true
		}
	}
	if !hasResourceUUID {
		lines = append(lines, "COOLIFY_RESOURCE_UUID="+service.UUID)
	}

	sort.SliceStable(env, func(i, j int) bool {
		groupI, groupJ := e13EnvGroup(env[i]), e13EnvGroup(env[j])
		if groupI != groupJ {
			return groupI < groupJ
		}

		return env[i].Key < env[j].Key
	})
	for _, variable := range env {
		if variable.Value == nil && e13ComposeReferences(service.ComposeRaw, variable.Key) {
			continue
		}
		lines = append(lines, variable.Key+"="+e13EnvValue(variable))
	}

	return strings.Join(lines, "\n")
}

// e13EnvGroup is the sort group of saveComposeConfigs(): SERVICE_* keys first,
// then values that reference another SERVICE_ value, then the rest.
func e13EnvGroup(variable Variable) int {
	if strings.HasPrefix(variable.Key, "SERVICE_") {
		return 1
	}
	if variable.Value != nil && (strings.HasPrefix(*variable.Value, "$SERVICE_") || strings.HasPrefix(*variable.Value, "${SERVICE_")) {
		return 2
	}

	return 3
}

// e13EnvValue escapes one value for the .env file. Only the exact escaping of
// new rows is ported; the legacy escaping of rows written before 4.5.0 is not.
func e13EnvValue(variable Variable) string {
	if variable.Value == nil {
		return ""
	}
	interpolation := !variable.IsLiteral && !variable.IsMultiline

	return docker.EscapeComposeEnvFileValue(variable.Value, interpolation)
}

// e13ComposeReferences reports whether the compose file reads the key, which
// means a stored null value must not be written to the .env file.
func e13ComposeReferences(composeFile, key string) bool {
	return strings.Contains(composeFile, "${"+key) || strings.Contains(composeFile, "$"+key)
}

// e13ServiceNames lists the compose services in file order.
func (s *Service) e13ServiceNames() []string {
	document, err := compose.ParseComposeDocument(s.ComposeRaw)
	if err != nil {
		return nil
	}

	return document.ServiceKeys
}

// e13HasNetworks reports whether the service declares a network that start must
// create, as getTopLevelNetworks() does: the service uuid is always one of them
// unless every compose service pins another network mode.
func e13HasNetworks(prepared *prepared) bool {
	payload, _ := prepared.parsed["services"].(map[string]any)
	for _, name := range prepared.document.ServiceKeys {
		entry, _ := payload[name].(map[string]any)
		mode, _ := entry["network_mode"].(string)
		if mode == "host" || strings.HasPrefix(mode, "service:") || strings.HasPrefix(mode, "container:") {
			continue
		}

		return true
	}

	return false
}

// e13NewEnvTempName is the random name that saveComposeConfigs() writes before
// it moves the file to .env. The golden transcripts normalize it to <env.tmp>.
func e13NewEnvTempName() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate the environment file name: %w", err)
	}
	for index := range buffer {
		buffer[index] = alphabet[int(buffer[index])%len(alphabet)]
	}

	return string(buffer), nil
}

// e13ProxyPrefix is serverDockerConfigPrefix(): the host Docker config of a
// non-root SSH user, whose HOME changes under sudo.
func e13ProxyPrefix(server Server) string {
	return docker.DockerConfigPrefix(server.IsNonRoot())
}

// e13ComposeCommand is the docker compose command of the service.
func e13ComposeCommand(service *Service, prefix string) string {
	workdir := service.Workdir()

	return prefix + "docker compose --project-directory " + workdir + " -f " + workdir + "/docker-compose.yml --project-name " + service.UUID
}

// e13Containers lists the container of each part, applications then databases.
func e13Containers(service *Service) []string {
	containers := make([]string, 0, len(service.Applications)+len(service.Databases))
	for _, application := range service.Applications {
		containers = append(containers, service.ContainerName(application.Name))
	}
	for _, databasePart := range service.Databases {
		containers = append(containers, service.ContainerName(databasePart.Name))
	}

	return containers
}

// e13StopContainersCommands is StopService::stopContainersCommands().
func e13StopContainersCommands(containers []string, server Server) []string {
	timeout := 30
	if len(containers) > 5 {
		timeout = 10
	}
	quoted := make([]string, len(containers))
	for index, container := range containers {
		quoted[index] = docker.EscapeShellValue(container)
	}
	list := strings.Join(quoted, " ")

	return []string{
		docker.DockerStopCommand(timeout, list, server.DockerVersion),
		"docker rm -f " + list,
	}
}

// e13ProxyNetworkConnect is dockerProxyNetworkConnectCommand().
func e13ProxyNetworkConnect(network string) string {
	return proxy.DockerProxyNetworkConnectCommand(network)
}
