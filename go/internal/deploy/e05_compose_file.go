package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"app/internal/compose"
	"app/internal/database"
)

const e05BuildFingerprintLabel = "coolify.build-fingerprint"

// e05Timestamp is the deployment time as the container names of the parser use
// it (Ymd\THis).
const e05TimestampLayout = "20060102T150405"

// e05ParseComposeFile is parseComposeFileForDeployment(): the Compose file the
// deployment deploys.
func (e *Engine) e05ParseComposeFile() (map[string]any, error) {
	document, err := compose.ParseComposeDocument(e.e05State().raw)
	if err != nil {
		return nil, e05NotFound(e.e05State().location)
	}

	parser := compose.NewApplicationParser(compose.ApplicationOptions{
		UUID:                  e.App.UUID,
		Name:                  e.App.Name,
		ProjectName:           e.App.Environment.ProjectName,
		EnvironmentName:       e.App.Environment.Name,
		BuildPack:             "dockercompose",
		GitBranch:             e.App.GitBranch,
		ComposeParsingVersion: e.App.ComposeParsingVersion,
		Raw:                   e.e05State().raw,
		Server:                e05ComposeServer(e.Server),
		Network:               e.Destination.Network,
		Timestamp:             e.Now.Format(e05TimestampLayout),
		Settings:              e05ComposeSettings(e.App.Settings),
		SharedVariables:       map[string]string{},
	})
	if e.Deployment.Commit != "" {
		commit := e.Deployment.Commit
		parser.Commit = &commit
	}

	parsed, err := parser.Parse()
	if err != nil {
		return nil, fmt.Errorf("parse the Compose file %s: %w", e.e05State().location, err)
	}
	services, _ := parsed["services"].(map[string]any)
	if len(services) == 0 {
		return nil, e05NotFound(e.e05State().location)
	}

	e.e05State().services = document.ServiceKeys
	if len(e.e05State().services) == 0 {
		e.e05State().services = sortedKeys(services)
	}
	for _, storage := range parser.PersistentStorages {
		e.e05State().storageNames = append(e.e05State().storageNames, storage.Name)
	}

	return parsed, nil
}

func e05ComposeServer(server Server) *compose.Server {
	proxy := server.Proxy
	if proxy == "" {
		proxy = compose.ProxyTraefik
	}
	parsed := &compose.Server{IP: server.IP, Proxy: proxy}
	parsed.Settings.TraefikCertificateResol = server.Settings.TraefikCertificateResolver
	parsed.Settings.GenerateExactLabels = server.Settings.GenerateExactLabels
	parsed.Settings.IsTrafficAnalyticsEnabl = server.Settings.IsTrafficAnalyticsEnabled

	return parsed
}

func e05ComposeSettings(settings ApplicationSettings) compose.ApplicationSettings {
	parsed := compose.DefaultApplicationSettings()
	parsed.GzipEnabled = settings.Gzip
	parsed.StripprefixEnabled = settings.Stripprefix
	parsed.ForceHTTPSEnabled = settings.ForceHTTPS
	parsed.PermanentRedirectEnabled = settings.PermanentRedirect
	parsed.EscapeContainerLabels = settings.IsContainerLabelEscape
	parsed.ConsistentContainerName = settings.IsConsistentContainerName
	parsed.CustomInternalName = settings.CustomInternalName
	parsed.CustomContainerNamePrefix = settings.CustomContainerNamePrefix

	return parsed
}

// e05WithRepositoryEnvFiles is withRepositoryEnvFiles(): each service gets the
// env files of the user that exist in the repository, then Coolify's .env file.
func (e *Engine) e05WithRepositoryEnvFiles(ctx context.Context, composeFile map[string]any) (map[string]any, error) {
	services, _ := composeFile["services"].(map[string]any)
	set := func(perService map[string][]any) {
		rebuilt := map[string]any{}
		for name, service := range services {
			definition, _ := service.(map[string]any)
			envFiles, exists := perService[name]
			if !exists {
				envFiles = []any{".env"}
			}
			updated := map[string]any{}
			for key, value := range definition {
				updated[key] = value
			}
			updated["env_file"] = envFiles
			rebuilt[name] = updated
		}
		composeFile["services"] = rebuilt
	}

	if e.App.ComposeParsingVersion < 3 {
		perService := map[string][]any{}
		for name := range services {
			perService[name] = []any{".env"}
		}
		set(perService)

		return composeFile, nil
	}

	composeDirectory := e05Directory(e.e05State().location)
	candidates := []string{}
	seen := map[string]bool{}
	for _, service := range services {
		definition, _ := service.(map[string]any)
		for _, entry := range e05EnvFileEntries(definition["env_file"]) {
			if e05IsCoolifyEnvFile(entry) {
				continue
			}
			path := e05EnvFileProjectPath(e05EnvFileEntryPath(entry), composeDirectory)
			if path == "" || seen[path] {
				continue
			}
			seen[path] = true
			candidates = append(candidates, path)
		}
	}

	existing, err := e.e05ExistingRepositoryFiles(ctx, candidates)
	if err != nil {
		return nil, err
	}

	perService := map[string][]any{}
	for name, service := range services {
		definition, _ := service.(map[string]any)
		entries := []any{}
		for _, entry := range e05EnvFileEntries(definition["env_file"]) {
			if e05IsCoolifyEnvFile(entry) {
				continue
			}
			path := e05EnvFileProjectPath(e05EnvFileEntryPath(entry), composeDirectory)
			if path == "" || !e01ContainsString(existing, path) {
				e.logStderr("Warning: the env_file " + e05EnvFileEntryPath(entry) + " of service " + name + " is not a file in the repository. Coolify skips it.")

				continue
			}
			if mapping, ok := entry.(map[string]any); ok {
				updated := map[string]any{}
				for key, value := range mapping {
					updated[key] = value
				}
				updated["path"] = path
				entries = append(entries, updated)

				continue
			}
			entries = append(entries, path)
		}
		perService[name] = e05EnvFilesWithCoolifyEnv(entries)
	}
	set(perService)

	return composeFile, nil
}

// e05ExistingRepositoryFiles is existingRepositoryFiles(): the paths that are
// regular files inside the checkout.
func (e *Engine) e05ExistingRepositoryFiles(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	quoted := make([]string, 0, len(paths))
	for _, path := range paths {
		quoted = append(quoted, e01EscapeShellValue(path))
	}
	script := "wd=$(readlink -f " + e01EscapeShellValue(e.workdir) + "); for p in " + strings.Join(quoted, " ") +
		"; do r=$(readlink -f \"$wd/$p\") && [ -f \"$r\" ] && case \"$r\" in \"$wd\"/*) echo \"$p\";; esac; done; true"
	output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, script))
	if err != nil {
		return nil, nil
	}
	files := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}

	return files, nil
}

func e05Directory(path string) string {
	trimmed := strings.Trim(path, "/")
	if index := strings.LastIndex(trimmed, "/"); index >= 0 {
		return trimmed[:index]
	}

	return ""
}

// e05EnvFileEntries is composeEnvFileEntries().
func e05EnvFileEntries(envFile any) []any {
	if envFile == nil {
		return nil
	}
	if list, ok := envFile.([]any); ok {
		return list
	}

	return []any{envFile}
}

// e05EnvFileEntryPath is composeEnvFileEntryPath().
func e05EnvFileEntryPath(entry any) string {
	if mapping, ok := entry.(map[string]any); ok {
		path, _ := mapping["path"].(string)

		return path
	}
	text, _ := entry.(string)

	return text
}

// e05IsCoolifyEnvFile is isCoolifyComposeEnvFile().
func e05IsCoolifyEnvFile(entry any) bool {
	path := e05EnvFileEntryPath(entry)

	return path == ".env" || path == "./.env"
}

// e05EnvFilesWithCoolifyEnv is composeEnvFilesWithCoolifyEnv().
func e05EnvFilesWithCoolifyEnv(entries []any) []any {
	result := []any{}
	seen := map[string]bool{}
	for _, entry := range entries {
		if e05IsCoolifyEnvFile(entry) {
			continue
		}
		encoded, _ := json.Marshal(entry)
		if seen[string(encoded)] {
			continue
		}
		seen[string(encoded)] = true
		result = append(result, entry)
	}

	// Coolify's .env comes last, so its variables override the user's files.
	return append(result, ".env")
}

// e05EnvFileProjectPath is composeEnvFileProjectPath().
func e05EnvFileProjectPath(path string, composeDirectory string) string {
	if path == "" || strings.HasPrefix(path, "/") {
		return ""
	}
	segments := []string{}
	for _, segment := range strings.Split(strings.Trim(composeDirectory, "/")+"/"+path, "/") {
		switch segment {
		case "", ".":
			continue
		case "..":
			if len(segments) == 0 {
				return ""
			}
			segments = segments[:len(segments)-1]

			continue
		}
		segments = append(segments, segment)
	}
	if len(segments) == 0 {
		return ""
	}

	return strings.Join(segments, "/")
}

// e05AddBuildFingerprint is add_build_fingerprint_to_compose(): every service
// with a build section carries the fingerprint of its inputs on the image.
func (e *Engine) e05AddBuildFingerprint(composeFile map[string]any) map[string]any {
	services, _ := composeFile["services"].(map[string]any)
	for name, service := range services {
		definition, _ := service.(map[string]any)
		build, exists := definition["build"]
		if !exists {
			continue
		}
		buildDefinition := map[string]any{}
		switch value := build.(type) {
		case string:
			buildDefinition["context"] = value
		case map[string]any:
			for key, entry := range value {
				buildDefinition[key] = entry
			}
		}
		label := e05BuildFingerprintLabel + "=" + e.e05State().fingerprint
		switch labels := buildDefinition["labels"].(type) {
		case []any:
			buildDefinition["labels"] = append(labels, label)
		case map[string]any:
			updated := map[string]any{}
			for key, value := range labels {
				updated[key] = value
			}
			updated[e05BuildFingerprintLabel] = e.e05State().fingerprint
			buildDefinition["labels"] = updated
		default:
			buildDefinition["labels"] = []any{label}
		}
		definition["build"] = buildDefinition
		services[name] = definition
	}
	composeFile["services"] = services

	return composeFile
}

// e05BuildFingerprint is docker_compose_build_fingerprint(): the hash of the
// build settings, the build-time variables and the COOLIFY_* variables.
func (e *Engine) e05BuildFingerprint(buildEnvironment []keyValue) string {
	settings := e05BuildSettings(e.App, e.e05State().raw)
	environment := make([]any, 0, len(buildEnvironment))
	for _, pair := range buildEnvironment {
		environment = append(environment, pair.key+"="+pair.value)
	}

	payload := "[" + settings + "," + e05JSON(environment) + "," + e05JSON(e.coolifyVariables) + "]"
	sum := sha256.Sum256([]byte(payload))

	return hex.EncodeToString(sum[:])
}

// e05BuildSettings is the JSON object of the configuration items that change a
// build, in the order of the PHP snapshot sections.
func e05BuildSettings(application Application, dockerComposeRaw string) string {
	settings := application.Settings
	pairs := []struct {
		key   string
		value any
	}{
		{"git_repository", e05Nullable(application.GitRepository)},
		{"git_branch", e05Nullable(application.GitBranch)},
		{"git_commit_sha", "HEAD"},
		{"source_id", nil},
		{"source_type", nil},
		{"private_key_id", nil},
		{"build_pack", e05Nullable(application.BuildPack)},
		{"is_static", settings.IsStatic},
		{"is_spa", settings.IsSPA},
		{"static_image", e05Nullable(application.StaticImage)},
		{"base_directory", e05Nullable(application.BaseDirectory)},
		{"publish_directory", nil},
		{"install_command", e05Nullable(application.InstallCommand)},
		{"build_command", e05Nullable(application.BuildCommand)},
		{"dockerfile", nil},
		{"dockerfile_location", e05Nullable(application.DockerfileLocation)},
		{"dockerfile_target_build", e05Nullable(application.DockerfileTargetBuild)},
		{"docker_compose_location", e05Nullable(application.DockerComposeLocation)},
		{"docker_compose_raw", e05Nullable(dockerComposeRaw)},
		{"docker_compose_custom_build_command", e05Nullable(application.DockerComposeCustomBuildCommand)},
		{"is_git_submodules_enabled", settings.IsGitSubmodules},
		{"is_git_lfs_enabled", settings.IsGitLfs},
		{"is_git_shallow_clone_enabled", settings.IsGitShallowClone},
		{"is_env_sorting_enabled", settings.IsEnvSortingEnabled},
		{"use_build_secrets", settings.UseBuildSecrets},
		{"inject_build_args_to_dockerfile", settings.InjectBuildArgsToDockerfile},
		{"include_source_commit_in_build", settings.IncludeSourceCommitInBuild},
		{"include_network_hosts_in_build", settings.IncludeNetworkHostsInBuild},
		{"disable_build_cache", settings.DisableBuildCache},
		{"is_build_server_enabled", settings.IsBuildServerEnabled},
		{"custom_nginx_configuration", e05Nullable(application.CustomNginxConfiguration)},
	}

	parts := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		parts = append(parts, e05JSON(pair.key)+":"+e05JSON(pair.value))
	}

	return "{" + strings.Join(parts, ",") + "}"
}

// e05Nullable is the PHP snapshot's normalizeValue(): an empty string is null.
func e05Nullable(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// e05JSON is json_encode() for one value: no HTML escaping, and every slash
// escaped, which PHP does by default.
func e05JSON(value any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "null"
	}
	text := strings.TrimSuffix(buffer.String(), "\n")

	return strings.ReplaceAll(text, "/", `\/`)
}

// e05WriteComposeFileToWorkdir writes the Compose file into the checkout of the
// helper container, which `docker compose` reads.
func (e *Engine) e05WriteComposeFileToWorkdir(ctx context.Context) error {
	path := e.e05ComposePath()
	if _, err := e.runOne(ctx, "docker exec "+e.Deployment.UUID+" rm -f "+path); err != nil {
		return err
	}

	return e.writeHelperFile(ctx, path, e.dockerCompose)
}

// e05DumpCompose is Yaml::dump(convertToArray($composeFile), 10): the parser
// output as the Compose file on disk. The dumper keeps insertion order, so the
// maps of the parser become ordered maps with their keys sorted, which is
// stable across runs.
func (e *Engine) e05DumpCompose(composeFile map[string]any) (string, error) {
	dumped, err := database.DumpYAML(e05OrderedValue(composeFile), 4, 10)
	if err != nil {
		return "", fmt.Errorf("render the Compose file: %w", err)
	}

	return dumped, nil
}

// e05OrderedValue turns the maps of the parser into ordered maps, so the YAML
// dumper can render them.
func e05OrderedValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := sortedKeys(typed)
		ordered := make(database.OrderedMap, 0, len(keys))
		for _, key := range keys {
			ordered = append(ordered, database.Entry{Key: key, Value: e05OrderedValue(typed[key])})
		}

		return ordered
	case []any:
		list := make([]any, 0, len(typed))
		for _, item := range typed {
			list = append(list, e05OrderedValue(item))
		}

		return list
	case []string:
		list := make([]any, 0, len(typed))
		for _, item := range typed {
			list = append(list, item)
		}

		return list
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
	case time.Time:
		return typed.Format(time.RFC3339)
	}

	return value
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// e05RegistryImageServices is registry_image_compose_services(): the services
// whose image comes from a registry, not from a build of this deployment.
func (e *Engine) e05RegistryImageServices() []string {
	services, _ := e.e05State().parsed["services"].(map[string]any)
	built := map[string]bool{}
	for _, service := range services {
		definition, _ := service.(map[string]any)
		if definition["build"] == nil {
			continue
		}
		if image, ok := definition["image"].(string); ok && image != "" {
			built[image] = true
		}
	}

	names := []string{}
	for _, name := range e.e05State().services {
		definition, _ := services[name].(map[string]any)
		image, _ := definition["image"].(string)
		if image == "" || definition["build"] != nil || built[image] {
			continue
		}
		names = append(names, name)
	}

	return names
}
