package serveractions

// This file ports StartLogDrain and the Fluent Bit config rule that guards the
// custom log drain. The action writes the drain files through one locked batch
// and replaces the running container only after the image pull.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/model"

	"app/models"
)

// Log drain config version, bumped when the generated files change so the
// server checks restart an older drain.
const (
	E17bLogDrainConfigVersion      = "4"
	E17bLogDrainConfigVersionLabel = "coolify.logDrainConfigVersion"
	E17bDefaultAxiomDomain         = "us-east-1.aws.edge.axiom.co"
	E17bFluentBitImage             = "cr.fluentbit.io/fluent/fluent-bit:5.1"
	E17bLogDrainContainer          = "coolify-log-drain"
)

// E17bLogDrainOptions carry the state that is not on the server row itself.
type E17bLogDrainOptions struct {
	// Networks are the Docker networks of services that send their logs to the
	// drain (Services with connect_to_docker_network). LogDrainNetworks() reads
	// them from the database.
	Networks []string
	// BaseConfigPath is constants.coolify.base_config_path.
	BaseConfigPath string
}

// LogDrainNetworks lists the unique networks of the services on the server that
// connect to the Docker network of the log drain. It returns nil when the
// active drain does not run the Fluent Bit container.
func LogDrainNetworks(ctx context.Context, server *models.Server) ([]string, error) {
	if !e17bFluentBitLogDrainEnabled(server) {
		return nil, nil
	}
	services, err := e17bLogDrainServiceNetworks(ctx, server.ID)
	if err != nil {
		return nil, err
	}
	networks := []string{}
	seen := map[string]bool{}
	for _, network := range services {
		if network == "" || seen[network] {
			continue
		}
		seen[network] = true
		networks = append(networks, network)
	}

	return networks, nil
}

// StartLogDrain writes the log drain files and starts the container. The
// returned message is what the server page shows when no drain runs; an error
// means the remote batch failed.
func StartLogDrain(ctx context.Context, exec Executor, server *models.Server, options E17bLogDrainOptions) (string, error) {
	if server.Settings == nil {
		return "", errors.New("The server has no settings row.")
	}
	drainType := logDrainType(server.Settings)
	if drainType == "cloudwatch" {
		// Containers ship logs directly via Docker's awslogs driver; no Fluent Bit
		// container is needed.
		StopLogDrain(ctx, exec)

		return "Amazon CloudWatch Logs uses the built-in Docker awslogs driver.", nil
	}

	serverName := e17bFluentBitValue(server.Name)
	coolifyFieldsFilter := "[FILTER]\n" +
		"    Name                modify\n" +
		"    Match               *\n" +
		"    Set                 coolify.server_name " + serverName + "\n" +
		"    Rename              COOLIFY_APP_NAME coolify.app_name\n" +
		"    Rename              COOLIFY_PROJECT_NAME coolify.project_name\n" +
		"    Rename              COOLIFY_SERVER_IP coolify.server_ip\n" +
		"    Rename              COOLIFY_ENVIRONMENT_NAME coolify.environment_name\n" +
		"    Rename              coolify.resourceName coolify.app_name\n" +
		"    Rename              coolify.projectName coolify.project_name\n" +
		"    Rename              coolify.environmentName coolify.environment_name\n" +
		"    Rename              coolify.serviceName coolify.service_name\n" +
		"    Remove              coolify.resourceName\n" +
		"    Remove              coolify.projectName\n" +
		"    Remove              coolify.environmentName\n"

	var config, parsers, envContent string
	switch drainType {
	case "none":
		return "No log drain is enabled.", nil
	case "newrelic":
		config = "\n[SERVICE]\n" +
			"    Flush     5\n" +
			"    Daemon    off\n" +
			"    Log_Level warn\n" +
			"    Parsers_File  parsers.conf\n" +
			"[INPUT]\n" +
			"    Name              forward\n" +
			"    Buffer_Chunk_Size 1M\n" +
			"    Buffer_Max_Size   6M\n" +
			"[FILTER]\n" +
			"    Name grep\n" +
			"    Match *\n" +
			"    Exclude log ^127\\.0\\.0\\.1\\s\n" +
			coolifyFieldsFilter +
			"[OUTPUT]\n" +
			"    Name nrlogs\n" +
			"    Match *\n" +
			"    license_key ${LICENSE_KEY}\n" +
			"    # https://log-api.eu.newrelic.com/log/v1 - EU\n" +
			"    # https://log-api.newrelic.com/log/v1 - US\n" +
			"    base_uri ${BASE_URI}\n"
		parsers = "\n[PARSER]\n" +
			"    Name        empty_line_skipper\n" +
			"    Format      regex\n" +
			"    Regex       /^(?!\\s*$).+/\n"
		envContent = "LICENSE_KEY=" + e17bDeref(server.Settings.LogdrainNewrelicLicenseKey) + "\n" +
			"BASE_URI=" + e17bDeref(server.Settings.LogdrainNewrelicBaseURI) + "\n"
	case "axiom":
		config = "\n[SERVICE]\n" +
			"    Flush     5\n" +
			"    Daemon    off\n" +
			"    Log_Level warn\n" +
			"    Parsers_File  parsers.conf\n" +
			"[INPUT]\n" +
			"    Name              forward\n" +
			"    Buffer_Chunk_Size 1M\n" +
			"    Buffer_Max_Size   6M\n" +
			"[FILTER]\n" +
			"    Name grep\n" +
			"    Match *\n" +
			"    Exclude log ^127\\.0\\.0\\.1\\s\n" +
			coolifyFieldsFilter +
			"[OUTPUT]\n" +
			"    Name            http\n" +
			"    Match           *\n" +
			"    Host            ${AXIOM_DOMAIN}\n" +
			"    Port            443\n" +
			"    URI             /v1/ingest/${AXIOM_DATASET_NAME}\n" +
			"    # Authorization Bearer should be an API token\n" +
			"    Header Authorization Bearer ${AXIOM_API_KEY}\n" +
			"    compress gzip\n" +
			"    format json\n" +
			"    json_date_key _time\n" +
			"    json_date_format iso8601\n" +
			"    tls On\n"
		parsers = "\n[PARSER]\n" +
			"    Name        empty_line_skipper\n" +
			"    Format      regex\n" +
			"    Regex       /^(?!\\s*$).+/\n"
		domain := strings.TrimSpace(e17bDeref(server.Settings.LogdrainAxiomDomain))
		if domain == "" {
			domain = E17bDefaultAxiomDomain
		}
		envContent = "AXIOM_DOMAIN=" + domain + "\n" +
			"AXIOM_DATASET_NAME=" + e17bDeref(server.Settings.LogdrainAxiomDatasetName) + "\n" +
			"AXIOM_API_KEY=" + e17bDeref(server.Settings.LogdrainAxiomAPIKey) + "\n"
	case "custom":
		customConfig := ""
		if server.Settings.LogdrainCustomConfig != nil {
			customConfig = server.Settings.LogdrainCustomConfig.Value
		}
		if reason := E17bFluentBitConfigError(customConfig, false); reason != nil {
			return "", errors.New("Custom log drain config is not allowed: " + *reason)
		}
		parsersConfig := e17bDeref(server.Settings.LogdrainCustomConfigParser)
		if reason := E17bFluentBitConfigError(parsersConfig, true); reason != nil {
			return "", errors.New("Custom log drain parser config is not allowed: " + *reason)
		}
		config = customConfig
		parsers = parsersConfig
		envContent = ""
	default:
		return "Unknown log drain type.", nil
	}

	compose := "\nservices:\n" +
		"  coolify-log-drain:\n" +
		"    image: " + E17bFluentBitImage + "\n" +
		"    container_name: " + E17bLogDrainContainer + "\n" +
		"    command: -c /fluent-bit.conf\n" +
		"    env_file:\n" +
		"      - .env\n" +
		"    volumes:\n" +
		"      - ./fluent-bit.conf:/fluent-bit.conf:ro\n" +
		"      - ./parsers.conf:/parsers.conf:ro\n" +
		"      - ./files:/files:ro\n" +
		"    ports:\n" +
		"      - 127.0.0.1:24224:24224\n" +
		"    labels:\n" +
		"      - coolify.managed=true\n" +
		"      - " + E17bLogDrainConfigVersionLabel + "=" + E17bLogDrainConfigVersion + "\n" +
		"    restart: unless-stopped\n"
	providerName := map[string]string{"newrelic": "New Relic", "axiom": "Axiom", "custom": "Custom"}[drainType]
	readme := "# " + providerName + " Log Drain\n" +
		"This log drain is based on [Fluent Bit](https://fluentbit.io/).\n" +
		"\n" +
		"Files:\n" +
		"- `fluent-bit.conf` - configuration file for Fluent Bit\n" +
		"- `docker-compose.yml` - docker-compose file to run Fluent Bit\n" +
		"- `.env` - environment variables for Fluent Bit\n" +
		"- `files/` - your own files, such as credentials or certificates. Coolify does not overwrite them. Fluent Bit reads them at `/files`.\n"

	basePath := options.BaseConfigPath
	if basePath == "" {
		basePath = "/data/coolify"
	}
	configPath := basePath + "/log-drains"
	fluentBitConfig := configPath + "/fluent-bit.conf"
	parsersConfig := configPath + "/parsers.conf"
	composePath := configPath + "/docker-compose.yml"
	readmePath := configPath + "/README.md"

	// The running drain is removed only after the checks above and the image pull,
	// so that an invalid custom config or a slow download does not stop log
	// collection.
	commands := []string{
		"echo 'Saving configuration'",
		"mkdir -p " + configPath,
		"mkdir -p " + configPath + "/files",
		"chmod 700 " + configPath + "/files",
		"echo '" + base64Encode(parsers) + "' | base64 -d | tee " + parsersConfig + " > /dev/null",
		"echo '" + base64Encode(config) + "' | base64 -d | tee " + fluentBitConfig + " > /dev/null",
		"echo '" + base64Encode(compose) + "' | base64 -d | tee " + composePath + " > /dev/null",
		"echo '" + base64Encode(readme) + "' | base64 -d | tee " + readmePath + " > /dev/null",
		"echo '" + base64Encode(envContent) + "' | base64 -d | tee " + configPath + "/.env > /dev/null",
		"echo 'Pulling Fluent Bit'",
		"docker compose -f " + composePath + " pull --quiet --ignore-pull-failures",
		"echo 'Starting Fluent Bit'",
		"docker rm -f " + E17bLogDrainContainer + " >/dev/null 2>&1 || true",
		"docker compose -f " + composePath + " up -d",
	}
	if e17bFluentBitLogDrainEnabled(server) {
		seenNetworks := map[string]bool{}
		for _, network := range options.Networks {
			if network == "" || seenNetworks[network] {
				continue
			}
			seenNetworks[network] = true
			commands = append(commands, "docker network connect "+quote(network)+" "+E17bLogDrainContainer+" >/dev/null 2>&1 || true")
		}
	}

	return exec.Execute(ctx, commands, ExecOptions{})
}

func e17bFluentBitLogDrainEnabled(server *models.Server) bool {
	return server.Settings != nil && (server.Settings.IsLogdrainNewrelicEnabled ||
		server.Settings.IsLogdrainAxiomEnabled || server.Settings.IsLogdrainCustomEnabled)
}

// e17bLogDrainServiceNetworks lists the destination networks of the services
// that connect to the Docker network of the drain.
func e17bLogDrainServiceNetworks(ctx context.Context, serverID int64) ([]string, error) {
	services, err := model.Query[models.Service]().
		WhereEq("server_id", serverID).
		WhereEq("connect_to_docker_network", true).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of server %d: %w", serverID, err)
	}
	networks := make([]string, 0, len(services))
	for index := range services {
		service := &services[index]
		if service.DestinationID == nil {
			continue
		}
		destination, err := model.Query[models.StandaloneDocker]().WhereEq("id", *service.DestinationID).First(ctx)
		if err != nil {
			continue
		}
		networks = append(networks, destination.Network)
	}

	return networks, nil
}

func logDrainType(settings *models.ServerSetting) string {
	switch {
	case settings.IsLogdrainNewrelicEnabled:
		return "newrelic"
	case settings.IsLogdrainAxiomEnabled:
		return "axiom"
	case settings.IsLogdrainCustomEnabled:
		return "custom"
	case settings.IsLogdrainCloudwatchEnabled:
		return "cloudwatch"
	default:
		return "none"
	}
}

func e17bDeref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

var e17bFluentBitWhitespace = regexp.MustCompile(`[\s\x00-\x1F\x7F]+`)

// e17bFluentBitValue keeps a value on one token: Fluent Bit reads its config
// line by line, and the modify filter splits Set on spaces.
func e17bFluentBitValue(value string) string {
	return e17bFluentBitWhitespace.ReplaceAllString(strings.TrimSpace(value), "-")
}

var (
	e17bFluentBitSectionHeader = regexp.MustCompile(`^\[\s*([A-Za-z_]+)\s*\]$`)
	e17bFluentBitKey           = regexp.MustCompile(`^[a-z_][a-z0-9_.\-]*$`)
	e17bFluentBitPlugin        = regexp.MustCompile(`^[a-z0-9_]+$`)
	e17bFluentBitLineBreak     = regexp.MustCompile(`\r\n|\r|\n`)
	e17bFluentBitSpaces        = regexp.MustCompile(`\s+`)
)

// E17bFluentBitConfigError reports the reason a custom Fluent Bit config is not
// allowed, or nil when it is safe. With parsersOnly, only [PARSER] and
// [MULTILINE_PARSER] sections are allowed.
func E17bFluentBitConfigError(value string, parsersOnly bool) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	allowedSections := []string{"SERVICE", "INPUT", "FILTER", "OUTPUT", "PARSER", "MULTILINE_PARSER"}
	if parsersOnly {
		allowedSections = []string{"PARSER", "MULTILINE_PARSER"}
	}
	pluginSections := map[string]bool{"INPUT": true, "FILTER": true, "OUTPUT": true}
	deniedPlugins := map[string]bool{"lua": true, "wasm": true, "exec": true, "exec_wasi": true, "file": true}
	section := ""
	hasForwardInput := false

	fail := func(message string) *string {
		return &message
	}

	for index, rawLine := range e17bFluentBitLineBreak.Split(value, -1) {
		line := strings.TrimSpace(rawLine)
		lineNumber := index + 1
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "@") {
			directive := strings.ToLower(e17bFluentBitSpaces.Split(line, 2)[0])
			if parsersOnly || directive != "@set" {
				return fail(fmt.Sprintf("line %d uses the %s directive.", lineNumber, directive))
			}

			continue
		}
		if strings.HasPrefix(line, "[") {
			match := e17bFluentBitSectionHeader.FindStringSubmatch(line)
			if match == nil {
				return fail(fmt.Sprintf("line %d is not a valid section header.", lineNumber))
			}
			section = strings.ToUpper(match[1])
			allowed := false
			for _, name := range allowedSections {
				if name == section {
					allowed = true

					break
				}
			}
			if !allowed {
				return fail(fmt.Sprintf("line %d uses the [%s] section. Allowed sections: %s.", lineNumber, section, strings.Join(allowedSections, ", ")))
			}

			continue
		}
		if section == "" {
			return fail(fmt.Sprintf("line %d is outside a section.", lineNumber))
		}
		parts := e17bFluentBitSpaces.Split(line, 2)
		key := strings.ToLower(parts[0])
		if !e17bFluentBitKey.MatchString(key) {
			return fail(fmt.Sprintf("line %d has an invalid key.", lineNumber))
		}
		if key == "plugins_file" {
			return fail(fmt.Sprintf("line %d uses the %s key.", lineNumber, key))
		}
		if key == "name" && pluginSections[section] {
			value := ""
			if len(parts) > 1 {
				value = strings.TrimSpace(parts[1])
			}
			plugin := strings.ToLower(strings.SplitN(value, "://", 2)[0])
			if !e17bFluentBitPlugin.MatchString(plugin) {
				return fail(fmt.Sprintf("line %d must name a plugin literally.", lineNumber))
			}
			if deniedPlugins[plugin] {
				return fail(fmt.Sprintf("line %d uses the %s plugin.", lineNumber, plugin))
			}
			if section == "INPUT" && plugin == "forward" {
				hasForwardInput = true
			}
		}
	}

	if !parsersOnly && !hasForwardInput {
		return fail(`it has no [INPUT] section with "Name forward". Containers send their logs to this input on port 24224.`)
	}

	return nil
}
