package compose

import (
	"regexp"
	"sort"
	"strings"
)

// databaseDockerImages are the images that the parser treats as databases.
var databaseDockerImages = []string{
	"bitnami/mariadb", "bitnami/mongodb", "bitnami/redis",
	"bitnamilegacy/mariadb", "bitnamilegacy/mongodb", "bitnamilegacy/redis",
	"bitnamisecure/mariadb", "bitnamisecure/mongodb", "bitnamisecure/redis",
	"mysql", "bitnami/mysql", "bitnamilegacy/mysql", "bitnamisecure/mysql", "mysql/mysql-server",
	"mariadb", "postgis/postgis", "postgres", "bitnami/postgresql", "bitnamilegacy/postgresql",
	"bitnamisecure/postgresql", "supabase/postgres", "elestio/postgres", "mongo", "redis",
	"memcached", "couchdb", "neo4j", "influxdb", "clickhouse/clickhouse-server",
	"timescaledb/timescaledb", "timescaledb", "timescaledb-ha", "pgvector/pgvector",
}

// knownApplicationImages are images that use a database but are not one.
var knownApplicationImages = []string{
	"supertokens/supertokens-mysql", "supertokens/supertokens-postgresql", "supertokens/supertokens-mongodb",
	"registry.supertokens.io/supertokens/supertokens-mysql", "registry.supertokens.io/supertokens/supertokens-postgresql",
	"registry.supertokens.io/supertokens/supertokens-mongodb", "registry.supertokens.io/supertokens",
	"metabase/metabase", "amancevice/superset", "nocodb/nocodb", "ghcr.io/umami-software/umami",
	"infisical/infisical", "postgrest/postgrest", "supabase/postgres-meta", "bluewaveuptime/uptime_redis",
}

// isDatabaseImage is isDatabaseImage(): the image name and the service config
// decide whether a compose service is a database.
func (p *ServiceParser) isDatabaseImage(image string, service map[string]any) bool {
	if image == "" {
		return false
	}
	imageName := image
	if strings.Contains(imageName, ":") {
		imageName = imageName[:strings.Index(imageName, ":")]
	}
	baseImageName := imageName
	if strings.Contains(imageName, "/") {
		baseImageName = imageName[strings.LastIndex(imageName, "/")+1:]
	}

	isKnownDatabase := false
	for _, candidate := range databaseDockerImages {
		base := candidate
		if strings.Contains(candidate, "/") {
			base = candidate[strings.LastIndex(candidate, "/")+1:]
		}
		if baseImageName == base {
			isKnownDatabase = true
			break
		}
	}
	if !isKnownDatabase {
		return false
	}

	for _, pattern := range knownApplicationImages {
		if strings.Contains(imageName, pattern) {
			return false
		}
	}

	databasePorts := []string{"3306", "5432", "27017", "6379", "8086", "9200", "7687", "8123"}
	hasStandardDbPort := false
	for _, port := range asList(deepGet(service, "ports")) {
		text := str(port)
		for _, dbPort := range databasePorts {
			if strings.Contains(text, dbPort) {
				hasStandardDbPort = true
				break
			}
		}
		if hasStandardDbPort {
			break
		}
	}

	hasDbEnvVars := false
	hasAppEnvVars := false
	for _, entry := range environmentEntries(service["environment"]) {
		upper := strings.ToUpper(entry)
		if containsAny(upper, "MYSQL_ROOT_PASSWORD", "POSTGRES_PASSWORD", "MONGO_INITDB_ROOT_PASSWORD", "REDIS_PASSWORD") {
			hasDbEnvVars = true
		}
		if containsAny(upper, "SERVICE_FQDN", "API_KEYS", "APP_", "APPLICATION_") {
			hasAppEnvVars = true
		}
	}

	healthcheck := deepGet(service, "healthcheck", "test")
	var healthcheckText string
	switch value := healthcheck.(type) {
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			parts = append(parts, str(item))
		}
		healthcheckText = strings.Join(parts, " ")
	case string:
		healthcheckText = value
	}
	hasDbHealthcheck := false
	hasAppHealthcheck := false
	if healthcheckText != "" {
		upper := strings.ToUpper(healthcheckText)
		if containsAny(upper, "PG_ISREADY", "MYSQLADMIN PING", "MONGO", "REDIS-CLI PING") {
			hasDbHealthcheck = true
		}
		if containsAny(upper, "CURL", "WGET", "HTTP://", "HTTPS://", "/HEALTH", "/API/", "/HELLO") {
			hasAppHealthcheck = true
		}
	}

	dependsOnDatabases := false
	if dependsOn, ok := service["depends_on"].(map[string]any); ok {
		for name := range dependsOn {
			if containsAny(name, "mysql", "postgres", "mongo", "redis", "mariadb") {
				dependsOnDatabases = true
				break
			}
		}
	} else if list, ok := service["depends_on"].([]any); ok {
		for _, name := range list {
			if containsAny(str(name), "mysql", "postgres", "mongo", "redis", "mariadb") {
				dependsOnDatabases = true
				break
			}
		}
	}

	if hasAppEnvVars && dependsOnDatabases {
		return false
	}
	if hasAppHealthcheck {
		return false
	}
	if hasStandardDbPort && hasDbHealthcheck {
		return true
	}
	if hasDbEnvVars {
		return true
	}
	if dependsOnDatabases {
		return false
	}

	return true
}

// environmentEntries flattens the environment of a service to strings.
func environmentEntries(environment any) []string {
	entries := []string{}
	switch value := environment.(type) {
	case []any:
		for _, item := range value {
			entries = append(entries, str(item))
		}
	case map[string]any:
		for key, item := range value {
			entries = append(entries, key+"="+str(item))
		}
	}

	return entries
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}

	return false
}

// serviceRequiredPort is Service::getRequiredPort(): the port of the one-click
// template of the service. A service type without a matching template has no
// port.
func (p *ServiceParser) serviceRequiredPort() *int {
	if p.ServiceType == nil || strings.TrimSpace(*p.ServiceType) == "" {
		return nil
	}
	key := p08ResolveServiceTemplateKey(*p.ServiceType, p.P08Templates)
	port, ok := p.P08Templates[key]
	if !ok {
		return nil
	}

	return &port
}

// applicationRequiredPort is ServiceApplication::getRequiredPort(): the port of
// the SERVICE_URL_/SERVICE_FQDN_ declaration, else the port of the compose
// service, else the template port.
func (p *ServiceParser) applicationRequiredPort(serviceName string, service map[string]any) *int {
	if strings.TrimSpace(p.DockerComposeRaw) == "" {
		return p.serviceRequiredPort()
	}
	document, err := ParseComposeDocument(p.DockerComposeRaw)
	if err != nil {
		return p.serviceRequiredPort()
	}
	config := asMap(deepGet(document.Root, "services", serviceName))
	if len(config) == 0 {
		return p.serviceRequiredPort()
	}

	declaresHTTPURL := false
	portFound := 0
	environment := config["environment"]
	if _, ok := environment.(map[string]any); ok {
		for _, key := range document.EnvKeys[serviceName] {
			if !isServiceURLKey(key) {
				continue
			}
			declaresHTTPURL = true
			parsed := parseServiceEnvironmentVariable(key)
			if parsed.HasPort && parsed.Port != "" {
				number, _ := atoi(parsed.Port)
				portFound = number
				break
			}
		}
	} else if list, ok := environment.([]any); ok {
		for _, item := range list {
			text := str(item)
			name := strings.TrimSpace(strings.SplitN(text, "=", 2)[0])
			if !isServiceURLKey(name) {
				continue
			}
			declaresHTTPURL = true
			parsed := parseServiceEnvironmentVariable(name)
			if parsed.HasPort && parsed.Port != "" {
				number, _ := atoi(parsed.Port)
				portFound = number
				break
			}
		}
	}
	if portFound > 0 {
		return &portFound
	}
	if port := firstComposeServicePort(config); port != nil {
		return port
	}
	if declaresHTTPURL {
		// A legacy container would keep its saved routing port; the parser has
		// no saved compose yet, so the template port is the fallback.
		return p.serviceRequiredPort()
	}

	return nil
}

// firstComposeServicePort is firstDockerComposeServicePort().
func firstComposeServicePort(service map[string]any) *int {
	ports := append(asList(deepGet(service, "expose")), asList(deepGet(service, "ports"))...)
	for _, definition := range ports {
		protocol := "tcp"
		var port string
		switch value := definition.(type) {
		case map[string]any:
			if p := deepGetString(value, "protocol"); p != "" {
				protocol = p
			}
			port = deepGetString(value, "target")
		case string:
			if strings.Contains(value, "/") {
				protocol = value[strings.LastIndex(value, "/")+1:]
			}
			port = value
			if strings.Contains(port, "/") {
				port = port[:strings.Index(port, "/")]
			}
			if strings.Contains(port, ":") {
				port = port[strings.LastIndex(port, ":")+1:]
			}
		default:
			port = str(value)
		}
		if protocol != "tcp" {
			continue
		}
		number, err := atoi(port)
		if err == nil && number >= 1 && number <= 65535 {
			return &number
		}
	}

	return nil
}

// generateFQDN is generateFqdn(): the host of a generated domain.
func (p *ServiceParser) generateFQDN(random string) string {
	server := p.Server
	if server == nil {
		return random + "localhost"
	}
	parts := parseURL(server.FQDN())
	path := ""
	if parts.Path != "/" {
		path = parts.Path
	}

	return random + "." + parts.Host + path
}

// generateURL is generateUrl(): the generated domain with its scheme.
func (p *ServiceParser) generateURL(random string) string {
	server := p.Server
	if server == nil {
		return "http://" + random + ".localhost"
	}
	parts := parseURL(server.FQDN())
	path := ""
	if parts.Path != "/" {
		path = parts.Path
	}

	return parts.Scheme + "://" + random + "." + parts.Host + path
}

// isContainerLabelEscapeEnabled reports whether the service escapes dollars in
// its labels.
func (p *ServiceParser) isContainerLabelEscapeEnabled() bool {
	return p.EscapeContainerLabels
}

// escapeDollarSign is escapeDollarSign().
func escapeDollarSign(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

// generateServiceSpecificFqdns is generateServiceSpecificFqdns(): the extra
// domains of MinIO, Logto and Garage, which serve more than one port of the same
// container. It fills the empty URL variables of the stack from the generated
// host and returns each domain with the port it serves.
func (p *ServiceParser) generateServiceSpecificFqdns(application *Application) []string {
	return p.p08ServiceSpecificFqdns(application)
}

// serviceLabels reads the labels of a service in file order, as
// "$key=$value" strings.
func (p *ServiceParser) serviceLabels(serviceName string, service map[string]any) []string {
	labels := []string{}
	switch value := service["labels"].(type) {
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok {
				labels = append(labels, text)
			}
		}
	case map[string]any:
		keys := []string{}
		if p.document != nil {
			keys = p.document.LabelKeys[serviceName]
		}
		if len(keys) == 0 {
			keys = sortedMapKeys(value)
		}
		for _, key := range keys {
			labels = append(labels, key+"="+str(value[key]))
		}
	}

	return labels
}

// serviceDefaultLabels is the defaultLabels() call of the service parser.
func (p *ServiceParser) serviceDefaultLabels(serviceName string, containerName string, application *Application, database *Database) []string {
	partNameValue := serviceName
	subType := "application"
	subUUID := ""
	if database != nil {
		subType = "database"
		subUUID = database.UUID
		partNameValue = partName(database.HumanName, database.Name)
	} else if application != nil {
		subUUID = application.UUID
		partNameValue = partName(application.HumanName, application.Name)
	}

	return defaultLabels(p.UUID, containerName, p.ProjectName, p.Name, p.EnvironmentName, 0, "service", subType, subUUID, partNameValue)
}

// coolifyDefaultEnvironmentVariables is coolifyDefaultEnvironmentVariables().
func (p *ServiceParser) coolifyDefaultEnvironmentVariables(defined map[string]bool) map[string]string {
	values := map[string]string{}
	if !p.IncludeCoolifyDefault {
		return values
	}
	if p.Name != "" {
		values["COOLIFY_APP_NAME"] = p.Name
	}
	if p.ProjectName != "" {
		values["COOLIFY_PROJECT_NAME"] = p.ProjectName
	}
	if p.EnvironmentName != "" {
		values["COOLIFY_ENVIRONMENT_NAME"] = p.EnvironmentName
	}
	if p.Server != nil && p.Server.IP != "" {
		values["COOLIFY_SERVER_IP"] = p.Server.IP
	}
	for key := range defined {
		delete(values, key)
	}

	return values
}

// ensureNetworkNameVariables creates the env var of a top-level network name
// that is one Compose variable.
func (p *ServiceParser) ensureNetworkNameVariables(networks any) {
	mapping, ok := networks.(map[string]any)
	if !ok {
		return
	}
	for _, declaration := range mapping {
		name := str(deepGet(declaration, "name"))
		variable, defaultValue, ok := composeNetworkNameVariable(name)
		if !ok || isCoolifyProvidedVariable(variable) {
			continue
		}
		if defaultValue != nil && !isValidDockerNetwork(*defaultValue) {
			continue
		}
		value := ""
		if defaultValue != nil {
			value = *defaultValue
		}
		p.FirstOrCreateEnvironmentVariable(variable, &value, false)
	}
}

var composeNetworkVariablePattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?([-?+])([^}]*))?\}`)

// composeNetworkNameVariable is composeNetworkNameVariable().
func composeNetworkNameVariable(name string) (variable string, defaultValue *string, ok bool) {
	if !composeNetworkVariablePattern.MatchString(name) {
		return "", nil, false
	}
	match := composeNetworkVariablePattern.FindStringSubmatch(name)
	if match[0] != name {
		return "", nil, false
	}
	if match[2] == "-" {
		value := match[3]

		return match[1], &value, true
	}

	return match[1], nil, true
}

// isValidDockerNetwork is ValidationPatterns::isValidDockerNetwork().
func isValidDockerNetwork(name string) bool {
	return regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(name)
}

// orderTopLevel keeps the parse() result in the section order of Compose and
// drops the empty ones.
func orderTopLevel(topLevel map[string]any) map[string]any {
	ordered := map[string]any{}
	for _, section := range []string{"services", "volumes", "networks", "configs", "secrets"} {
		value, exists := topLevel[section]
		if !exists {
			continue
		}
		collection, ok := value.(map[string]any)
		if ok && len(collection) == 0 && section != "services" {
			continue
		}
		if collection == nil && section != "services" {
			continue
		}
		ordered[section] = value
	}

	return ordered
}

// partFileStorage returns the file storage of a mount path of a part.
func partFileStorages(application *Application, database *Database) []*FileStorage {
	if application != nil {
		return application.FileStorages
	}
	if database != nil {
		return database.FileStorages
	}

	return nil
}

func addFileStorage(application *Application, database *Database, storage *FileStorage) {
	if application != nil {
		application.FileStorages = append(application.FileStorages, storage)

		return
	}
	if database != nil {
		database.FileStorages = append(database.FileStorages, storage)
	}
}

func addPersistentStorage(application *Application, database *Database, storage *PersistentStorage) {
	existing := partPersistentStorages(application, database)
	for _, candidate := range existing {
		if candidate.Name == storage.Name {
			candidate.MountPath = storage.MountPath

			return
		}
	}
	if application != nil {
		application.PersistentStorages = append(application.PersistentStorages, storage)

		return
	}
	if database != nil {
		database.PersistentStorages = append(database.PersistentStorages, storage)
	}
}

func partPersistentStorages(application *Application, database *Database) []*PersistentStorage {
	if application != nil {
		return application.PersistentStorages
	}
	if database != nil {
		return database.PersistentStorages
	}

	return nil
}

func findFileStorage(application *Application, database *Database, mountPath string) *FileStorage {
	for _, storage := range partFileStorages(application, database) {
		if storage.MountPath == mountPath {
			return storage
		}
	}

	return nil
}

// sortPersistentStorages sorts a part's volumes by name, as the snapshot does.
func sortPersistentStorages(storages []*PersistentStorage) []*PersistentStorage {
	sorted := append([]*PersistentStorage(nil), storages...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	return sorted
}

// sortFileStorages sorts a part's files by mount path, as the snapshot does.
func sortFileStorages(storages []*FileStorage) []*FileStorage {
	sorted := append([]*FileStorage(nil), storages...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].MountPath < sorted[j].MountPath })

	return sorted
}

// PartUUIDs are the generated uuids of the parts, keyed by part name.
func (p *ServiceParser) PartUUIDs() map[string]string {
	uuids := map[string]string{}
	for name, application := range p.Applications {
		uuids[name] = application.UUID
	}
	for name, database := range p.Databases {
		uuids[name] = database.UUID
	}

	return uuids
}

// EnvironmentValues are the stored values of the environment variables, keyed
// by variable, without the rows that have no value.
func (p *ServiceParser) EnvironmentValues() map[string]string {
	values := map[string]string{}
	for key, variable := range p.EnvironmentVariables {
		if variable.Value != nil && *variable.Value != "" {
			values[key] = *variable.Value
		}
	}

	return values
}
