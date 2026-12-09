package compose

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"app/internal/domains"
)

// Document is a decoded compose file with the key order that the parser needs
// to process services, labels and environment variables in file order.
type Document struct {
	Root        map[string]any
	ServiceKeys []string
	LabelKeys   map[string][]string
	EnvKeys     map[string][]string
}

// ParseComposeDocument decodes a compose file and records the order of the
// services, the labels and the environment keys of each service.
func ParseComposeDocument(raw string) (*Document, error) {
	trimmed := strings.TrimPrefix(raw, "\uFEFF")

	var root any
	if err := p08UnmarshalCompose([]byte(trimmed), &root); err != nil {
		return nil, err
	}
	tree, ok := root.(map[string]any)
	if !ok {
		return nil, errors.New("compose file is not a mapping")
	}

	document := &Document{Root: tree, LabelKeys: map[string][]string{}, EnvKeys: map[string][]string{}}
	node, err := yamlNode([]byte(trimmed))
	if err != nil {
		return nil, err
	}
	node = documentNode(node)
	services := mappingValue(node, "services")
	if services == nil || services.Kind != yamlNodeMapping {
		return document, nil
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		name := services.Content[i].Value
		document.ServiceKeys = append(document.ServiceKeys, name)
		service := resolveNode(services.Content[i+1])
		if service == nil || service.Kind != yamlNodeMapping {
			continue
		}
		if labels := mappingValue(service, "labels"); labels != nil && labels.Kind == yamlNodeMapping {
			for j := 0; j+1 < len(labels.Content); j += 2 {
				document.LabelKeys[name] = append(document.LabelKeys[name], labels.Content[j].Value)
			}
		}
		document.EnvKeys[name] = sectionKeyOrder(service, "environment")
	}

	return document, nil
}

// sectionKeyOrder is the key order of a mapping section, or the list values of
// the section when it is a list.
func sectionKeyOrder(service *yamlNodeT, section string) []string {
	value := mappingValue(service, section)
	if value == nil {
		return nil
	}
	value = resolveNode(value)
	if value.Kind == yamlNodeMapping {
		keys := make([]string, 0, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			keys = append(keys, value.Content[i].Value)
		}

		return keys
	}

	return nil
}

// Parse parses the compose file and returns the compose file that Coolify
// deploys, while creating the parts and the environment variables.
func (p *ServiceParser) Parse() (map[string]any, error) {
	raw := p.DockerComposeRaw
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}

	document, err := ParseComposeDocument(raw)
	if err != nil {
		return map[string]any{}, nil
	}
	p.document = document
	services := asMap(document.Root["services"])
	if len(services) == 0 {
		return map[string]any{}, nil
	}

	existingKeys := map[string]bool{}
	for key := range p.EnvironmentVariables {
		existingKeys[key] = true
	}

	topLevel := map[string]any{
		"volumes":  asMap(document.Root["volumes"]),
		"networks": asMap(document.Root["networks"]),
		"configs":  asMap(document.Root["configs"]),
		"secrets":  asMap(document.Root["secrets"]),
	}
	p.ensureNetworkNameVariables(topLevel["networks"])
	if volumes, ok := topLevel["volumes"].(map[string]any); ok {
		for name, value := range volumes {
			if value == nil {
				delete(volumes, name)
			}
		}
	}
	baseNetwork := []string{p.UUID}

	serviceNames := document.ServiceKeys
	if len(serviceNames) == 0 {
		serviceNames = sortedMapKeys(services)
	}

	// Presave: create the part of every service so the declaration pass finds
	// all of them, and the type detection stays stable.
	for _, serviceName := range serviceNames {
		service := asMap(services[serviceName])
		if err := p.validateService(serviceName, service); err != nil {
			return nil, err
		}
		image := deepGetString(service, "image")
		application, database := p.resolveServicePart(serviceName, p.isDatabaseImage(image, service))
		if database != nil {
			database.Image = &image
		} else {
			application.Image = &image
		}
	}

	// Declaration pass: SERVICE_URL_/SERVICE_FQDN_ declarations and the magic
	// variables their values reference.
	allMagicEnvironments := map[string]bool{}
	for _, serviceName := range serviceNames {
		service := asMap(services[serviceName])
		image := deepGetString(service, "image")
		environment := p.serviceEnvironment(service)
		application, database := p.resolveServicePart(serviceName, p.isDatabaseImage(image, service))
		p.applyDeclarations(serviceName, service, image, environment, application, database, services, allMagicEnvironments)
	}

	serviceLogDrain := map[string]bool{}
	for _, application := range p.Applications {
		serviceLogDrain[application.Name] = application.IsLogDrainEnabled
	}
	for _, database := range p.Databases {
		serviceLogDrain[database.Name] = database.IsLogDrainEnabled
	}

	parsedServices := map[string]any{}
	for _, serviceName := range serviceNames {
		service := asMap(services[serviceName])
		payload, err := p.parseService(serviceName, service, baseNetwork, topLevel, allMagicEnvironments, serviceLogDrain)
		if err != nil {
			return nil, err
		}
		parsedServices[serviceName] = payload
	}

	topLevel["services"] = parsedServices
	cleaned := orderTopLevel(topLevel)
	p.DockerCompose = &cleaned

	p.DockerComposeRaw = p08StripVolumeContent(p.DockerComposeRaw)
	p.fillBareReferenceDefaults(existingKeys)
	p.syncRequired()

	return cleaned, nil
}

// parseService builds the deployable service of one compose service.
func (p *ServiceParser) parseService(serviceName string, service map[string]any, baseNetwork []string, topLevel map[string]any, allMagicEnvironments map[string]bool, serviceLogDrain map[string]bool) (map[string]any, error) {
	image := deepGetString(service, "image")
	restart := deepGetString(service, "restart")
	if strings.TrimSpace(restart) == "" {
		restart = "unless-stopped"
	}
	logging := deepGet(service, "logging")
	if p.Server != nil && p.Server.IsLogDrainEnabled() && serviceLogDrain[serviceName] {
		logging = generateLogDrainConfiguration(p.Server)
	}
	networks := deepGet(service, "networks")
	useNetworkMode := deepGet(service, "network_mode") != nil
	dependsOn := deepGet(service, "depends_on")
	labels := p.serviceLabels(serviceName, service)
	environmentSource := service["environment"]
	ports := asList(deepGet(service, "ports"))
	environment := p.serviceEnvironment(service)

	application, database := p.resolveServicePart(serviceName, p.isDatabaseImage(image, service))
	if application != nil && strings.Contains(image, "pocketbase") {
		// Pocketbase does not need gzip for SSE.
		application.IsGzipEnabled = false
	}
	isDatabase := false
	if database != nil {
		if database.IsMigrated {
			isDatabase = true
		} else {
			isDatabase = p.isDatabaseImage(image, service)
		}
	} else if application.IsMigrated {
		isDatabase = false
	} else {
		isDatabase = p.isDatabaseImage(image, service)
	}

	containerName := serviceName + "-" + p.UUID

	original := application
	if database != nil {
		original = nil
	}

	parsedVolumes, err := p.parseVolumes(serviceName, service, topLevel, original, database)
	if err != nil {
		return nil, err
	}

	if !useNetworkMode {
		if !containsNetwork(networks, p.UUID) {
			networkTopLevel := asMap(topLevel["networks"])
			networkTopLevel[p.UUID] = map[string]any{"name": p.UUID, "external": true}
			topLevel["networks"] = networkTopLevel
		}
	}

	collectedPorts := []string{}
	for _, port := range ports {
		switch value := port.(type) {
		case string:
			collectedPorts = append(collectedPorts, value)
		case int, int64, float64:
			collectedPorts = append(collectedPorts, str(value))
		case map[string]any:
			protocol := deepGetString(value, "protocol")
			collectedPorts = append(collectedPorts, deepGetString(value, "target")+":"+deepGetString(value, "published")+"/"+protocol)
		}
	}
	portString := strings.Join(collectedPorts, ",")
	if application != nil {
		application.Ports = &portString
	} else {
		database.Ports = &portString
	}

	networkPayload := map[string]any{}
	if !useNetworkMode {
		if list, ok := networks.([]any); ok {
			for _, network := range list {
				if value, ok := network.(string); ok {
					networkPayload[value] = nil
				}
			}
		} else if mapping, ok := networks.(map[string]any); ok {
			for name, value := range mapping {
				networkPayload[name] = value
			}
		}
		for _, network := range baseNetwork {
			networkPayload[network] = nil
		}
	}

	passthrough := extractPassthroughKeys(environmentSource)
	p.processEnvironment(environment, allMagicEnvironments, passthrough)

	coolifyEnvironments := map[string]any{}
	if _, exists := p.EnvironmentVariables["COOLIFY_RESOURCE_UUID"]; !exists {
		coolifyEnvironments["COOLIFY_RESOURCE_UUID"] = p.UUID
	}
	if _, exists := p.EnvironmentVariables["COOLIFY_CONTAINER_NAME"]; !exists {
		coolifyEnvironments["COOLIFY_CONTAINER_NAME"] = containerName
	}

	var fqdns []string
	if application != nil {
		fqdns = p.generateServiceSpecificFqdns(application)
		if fqdns == nil && p08SpecificService(image) == "" && application.FQDN != nil {
			for _, domain := range strings.Split(*application.FQDN, ",") {
				if truthy(domain) {
					fqdns = append(fqdns, domain)
				}
			}
		}
	}

	var noindexDomains []string
	if application != nil {
		noindexDomains = application.NoindexDomains
	}

	labels = append(labels, p.serviceDefaultLabels(serviceName, containerName, application, database)...)

	if !isDatabase && len(fqdns) > 0 {
		hosts := make([]string, 0, len(fqdns))
		urls := make([]string, 0, len(fqdns))
		for _, fqdn := range fqdns {
			hosts = append(hosts, hostWithoutPort(fqdn))
			urls = append(urls, fqdnWithoutPort(fqdn))
		}
		coolifyEnvironments["COOLIFY_FQDN"] = strings.Join(hosts, ",")
		coolifyEnvironments["COOLIFY_URL"] = strings.Join(urls, ",")
	}

	userDefinedKeys := map[string]bool{}
	for key := range p.EnvironmentVariables {
		userDefinedKeys[key] = true
	}
	for _, key := range environment.keys() {
		userDefinedKeys[key] = true
	}
	for key, value := range p.coolifyDefaultEnvironmentVariables(userDefinedKeys) {
		coolifyEnvironments[key] = escapeDollarSign(value)
	}

	finalEnvironment := p.finalEnvironment(environment)

	if len(labels) > 0 && p.isContainerLabelEscapeEnabled() {
		for i, label := range labels {
			labels[i] = escapeDollarSign(label)
		}
	}

	if !isDatabase && len(fqdns) > 0 {
		var onlyPort *int
		if application != nil {
			onlyPort = p.applicationRequiredPort(serviceName, service)
		}
		redirect := "both"
		if application != nil && (application.Redirect == "www" || application.Redirect == "non-www" || application.Redirect == "both") {
			redirect = application.Redirect
		}
		if !useNetworkMode && (p.Server == nil || !p.Server.Settings.GenerateExactLabels || p.Server.ProxyType() == ProxyTraefik) {
			labels = addTraefikNetworkLabel(labels, baseNetwork[0])
		}
		proxyType := ProxyTraefik
		if p.Server != nil {
			proxyType = p.Server.ProxyType()
		}
		exact := p.Server != nil && p.Server.Settings.GenerateExactLabels
		traefik := TraefikLabels{
			UUID:                p.UUID,
			Domains:             fqdns,
			ForceHTTPS:          application != nil && application.IsForceHTTPSEnabled,
			OnlyPort:            onlyPort,
			ServiceLabels:       labels,
			GzipEnabled:         application == nil || application.IsGzipEnabled,
			StripprefixEnabled:  application == nil || application.IsStripprefixEnabled,
			ServiceName:         serviceName,
			Image:               image,
			RedirectDirection:   redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: map[string]int{},
			PermanentRedirect:   application != nil && application.IsPermanentRedirectEnabled,
		}
		caddy := CaddyLabels{
			UUID:                p.UUID,
			Domains:             fqdns,
			ForceHTTPS:          application != nil && application.IsForceHTTPSEnabled,
			OnlyPort:            onlyPort,
			PredefinedPort:      onlyPort,
			ServiceLabels:       labels,
			GzipEnabled:         application == nil || application.IsGzipEnabled,
			StripprefixEnabled:  application == nil || application.IsStripprefixEnabled,
			ServiceName:         serviceName,
			RedirectDirection:   redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: map[string]int{},
			IsTrafficAnalytics:  p.Server != nil && p.Server.Settings.IsTrafficAnalyticsEnabl,
			SupportsLogAppend:   false,
		}
		if application != nil {
			traefik.DomainPortOverrides = application.DomainPortOverrides
			caddy.DomainPortOverrides = application.DomainPortOverrides
		}
		if p.Server != nil {
			resourceResolver := ""
			if application != nil {
				resourceResolver = application.TraefikCertificateResolver
			}
			traefik.CertificateResolver = p.Server.CertificateResolver(resourceResolver)
		}
		if exact {
			switch proxyType {
			case ProxyCaddy:
				labels = append(labels, FQDNLabelsForCaddy(caddy)...)
			default:
				labels = append(labels, FQDNLabelsForTraefik(traefik)...)
			}
		} else {
			labels = append(labels, FQDNLabelsForTraefik(traefik)...)
			labels = append(labels, FQDNLabelsForCaddy(caddy)...)
		}
	}

	if str(deepGet(service, "restart")) == "no" || truthy(deepGet(service, "exclude_from_hc")) {
		if application != nil {
			application.ExcludeFromStatus = true
		} else {
			database.ExcludeFromStatus = true
		}
	}

	payload := map[string]any{}
	for key, value := range service {
		payload[key] = value
	}
	delete(payload, "exclude_from_hc")
	payload["container_name"] = containerName
	payload["restart"] = restart
	payload["labels"] = labels
	if _, exists := payload["stop_grace_period"]; !exists {
		if _, extends := payload["extends"]; !extends {
			payload["stop_grace_period"] = "30s"
		}
	}
	if !useNetworkMode {
		payload["networks"] = networkPayload
	}
	if len(ports) > 0 {
		payload["ports"] = ports
	} else {
		delete(payload, "ports")
	}
	if len(parsedVolumes) > 0 {
		payload["volumes"] = parsedVolumes
	} else {
		delete(payload, "volumes")
	}
	if finalEnvironment.count() > 0 || len(coolifyEnvironments) > 0 {
		merged := newKeyValues()
		merged.merge(finalEnvironment)
		for _, key := range sortedMapKeys(coolifyEnvironments) {
			merged.put(key, coolifyEnvironments[key])
		}
		merged.merge(generateDockerComposeServiceName(p.orderedServiceNames()))
		payload["environment"] = keyValuesMap(merged)
	}
	if logging != nil && truthy(logging) {
		payload["logging"] = logging
	}
	if hasEntries(dependsOn) {
		payload["depends_on"] = dependsOn
	}
	payload["env_file"] = composeEnvFilesWithCoolifyEnv(service["env_file"])

	p.forgetVolumeContent(payload)

	return payload, nil
}

// orderedServiceNames lists the service names in compose file order.
func (p *ServiceParser) orderedServiceNames() []string {
	if p.document == nil {
		return nil
	}

	return p.document.ServiceKeys
}

func keyValuesMap(values *keyValues) map[string]any {
	result := make(map[string]any, values.count())
	for _, key := range values.order {
		result[key] = values.values[key]
	}

	return result
}

func sortedMapKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func hasEntries(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	case string:
		return v != ""
	default:
		return true
	}
}

func containsNetwork(networks any, wanted string) bool {
	switch value := networks.(type) {
	case []any:
		for _, item := range value {
			if str(item) == wanted {
				return true
			}
		}
	case map[string]any:
		_, ok := value[wanted]

		return ok
	}

	return false
}

// validateService is the service name and scale validation.
func (p *ServiceParser) validateService(serviceName string, service map[string]any) error {
	if err := validateShellSafePath(serviceName, "service name"); err != nil {
		return parseError("Invalid Docker Compose service name: %s Service names must not contain shell metacharacters.", err.Error())
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(serviceName) {
		return parseError("Service name %q must start with a letter or a digit and contain only letters, digits, \".\", \"-\", and \"_\". Docker uses the same rule for container names, and Coolify uses the service name at the start of the container name.", serviceName)
	}
	for _, key := range []string{"scale", "deploy.replicas"} {
		value := deepGet(service, strings.Split(key, ".")...)
		if number, ok := toInt(value); ok && number > 1 {
			return parseError("Service %q sets %s to %v. Coolify sets a container_name for each service, and Docker Compose cannot run more than one container with the same container_name. Remove %s, or define each instance as a separate service.", serviceName, key, value, key)
		}
	}

	return nil
}

func toInt(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		number := 0
		for i := 0; i < len(v); i++ {
			if v[i] < '0' || v[i] > '9' {
				return 0, false
			}
			number = number*10 + int(v[i]-'0')
		}

		return number, len(v) > 0
	default:
		return 0, false
	}
}

// serviceEnvironment merges the environment and the build args of a service.
func (p *ServiceParser) serviceEnvironment(service map[string]any) *keyValues {
	environment := convertToKeyValueCollection(service["environment"])
	buildArgs := service["build"]
	if mapping, ok := buildArgs.(map[string]any); ok {
		environment.merge(convertToKeyValueCollection(mapping["args"]))
	}

	return environment
}

// applyDeclarations handles the SERVICE_URL_/SERVICE_FQDN_ declarations and the
// magic variables of one service.
func (p *ServiceParser) applyDeclarations(serviceName string, service map[string]any, image string, environment *keyValues, application *Application, database *Database, services map[string]any, allMagic map[string]bool) {
	// PHP keeps the magic variables in file order; SUPABASEANON and
	// SUPABASESERVICE need SERVICE_PASSWORD_JWT created before them.
	magicEnvironments := map[string]bool{}
	var magicOrder []string

	for _, key := range environment.keys() {
		value := environment.values[key]
		valueText := str(value)
		for _, reference := range magicReferences(valueText) {
			if strings.HasPrefix(reference, "SERVICE_") {
				if !magicEnvironments[reference] {
					magicOrder = append(magicOrder, reference)
				}
				magicEnvironments[reference] = true
			}
		}

		if !isServiceURLKey(key) {
			continue
		}

		parsed := parseServiceEnvironmentVariable(key)
		serviceNameInKey := originalServiceNameInKey(key, parsed.HasPort)
		if serviceNameInKey == "" {
			continue
		}
		if p.isCopiedDeclaration(services, serviceName, key) {
			continue
		}
		port := parsed.Port
		fqdnFor := parsed.ServiceName

		var fqdn, url string
		if application != nil && application.FQDN != nil && *application.FQDN != "" {
			first := firstDomain(application.FQDN)
			fqdn = fqdnWithoutPort(first)
			url = fqdn
		} else {
			fqdn = p.generateFQDN(fqdnFor + "-" + p.UUID)
			url = p.generateURL(fqdnFor + "-" + p.UUID)
		}

		fqdnValueForEnv := fqdn
		if index := strings.Index(fqdn, "://"); index >= 0 {
			fqdnValueForEnv = fqdn[index+3:]
		}

		if valueText != "" && strings.HasPrefix(valueText, "/") {
			path := valueText
			if path != "/" {
				if !strings.HasSuffix(fqdn, path) {
					fqdn += path
				}
				if !strings.HasSuffix(url, path) {
					url += path
				}
				if !strings.HasSuffix(fqdnValueForEnv, path) {
					fqdnValueForEnv += path
				}
			}
		}

		urlWithPort := url
		fqdnValueForEnvWithPort := fqdnValueForEnv
		if fqdn != "" && port != "" {
			fqdnValueForEnvWithPort = fqdnValueForEnv + ":" + port
		}
		if url != "" && port != "" {
			urlWithPort = url + ":" + port
		}

		if application != nil && application.FQDN == nil {
			savedURL := url
			application.FQDN = &savedURL
		}

		fqdnKey := "SERVICE_FQDN_" + serviceNameInKey
		fqdnValue := fqdnValueForEnv
		p.SetEnvironmentVariable(fqdnKey, &fqdnValue, false)

		urlKey := "SERVICE_URL_" + serviceNameInKey
		urlValue := url
		p.SetEnvironmentVariable(urlKey, &urlValue, false)

		if parsed.HasPort && port != "" {
			fqdnPortKey := "SERVICE_FQDN_" + serviceNameInKey + "_" + port
			fqdnPortValue := fqdnValueForEnvWithPort
			p.SetEnvironmentVariable(fqdnPortKey, &fqdnPortValue, false)

			urlPortKey := "SERVICE_URL_" + serviceNameInKey + "_" + port
			urlPortValue := urlWithPort
			p.SetEnvironmentVariable(urlPortKey, &urlPortValue, false)
		}
	}

	for _, key := range magicOrder {
		allMagic[key] = true
		command := parseCommandFromMagicEnvVariable(key)
		switch command {
		case "FQDN":
			fqdnFor := strings.ToLower(strings.TrimPrefix(key, "SERVICE_FQDN_"))
			random := strings.ReplaceAll(fqdnFor, "_", "-") + "-" + p.UUID
			fqdn := p.generateFQDN(random)
			url := p.generateURL(random)

			envExists := p.envVarValue(key) != nil
			portSuffixed := p.hasPortSuffixedVariable(key)
			serviceExists, serviceExistsOK := p.findApplicationForEnvName(fqdnFor)
			fqdnHasPort := serviceExistsOK && serviceExists.FQDN != nil && hasPortSuffix(*serviceExists.FQDN)
			isCurrentService := serviceExistsOK && database == nil && serviceExists == application
			if !envExists && !portSuffixed && !fqdnHasPort && isCurrentService {
				serviceExists.FQDN = &url
			}
			value := fqdn
			p.FirstOrCreateEnvironmentVariable(key, &value, false)
			urlKey := "SERVICE_URL_" + strings.ToUpper(fqdnFor)
			p.FirstOrCreateEnvironmentVariable(urlKey, &url, false)
		case "URL":
			urlFor := strings.ToLower(strings.TrimPrefix(key, "SERVICE_URL_"))
			random := strings.ReplaceAll(urlFor, "_", "-") + "-" + p.UUID
			url := p.generateURL(random)
			fqdn := p.generateFQDN(random)

			envExists := p.envVarValue(key) != nil
			portSuffixed := p.hasPortSuffixedVariable(key)
			serviceExists, serviceExistsOK := p.findApplicationForEnvName(urlFor)
			fqdnHasPort := serviceExistsOK && serviceExists.FQDN != nil && hasPortSuffix(*serviceExists.FQDN)
			isCurrentService := serviceExistsOK && database == nil && serviceExists == application
			if !envExists && !portSuffixed && !fqdnHasPort && isCurrentService {
				serviceExists.FQDN = &url
			}
			value := url
			p.FirstOrCreateEnvironmentVariable(key, &value, false)
			fqdnKey := "SERVICE_FQDN_" + strings.ToUpper(urlFor)
			p.FirstOrCreateEnvironmentVariable(fqdnKey, &fqdn, false)
		default:
			value := generateEnvValue(command, p)
			p.FirstOrCreateEnvironmentVariable(key, value, false)
		}
	}
}

var magicReferencePattern = regexp.MustCompile(`\$(\{?([a-zA-Z_\x80-\xff][a-zA-Z0-9_\x80-\xff]*)\}?)`)

func magicReferences(value string) []string {
	matches := magicReferencePattern.FindAllStringSubmatch(value, -1)
	references := make([]string, 0, len(matches))
	for _, match := range matches {
		references = append(references, match[2])
	}

	return references
}

func originalServiceNameInKey(key string, hasPort bool) string {
	switch {
	case strings.HasPrefix(key, "SERVICE_URL_"):
		rest := strings.TrimPrefix(key, "SERVICE_URL_")
		if hasPort {
			return rest[:strings.LastIndex(rest, "_")]
		}

		return rest
	case strings.HasPrefix(key, "SERVICE_FQDN_"):
		rest := strings.TrimPrefix(key, "SERVICE_FQDN_")
		if hasPort {
			return rest[:strings.LastIndex(rest, "_")]
		}

		return rest
	default:
		return ""
	}
}

func (p *ServiceParser) hasPortSuffixedVariable(key string) bool {
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(key) + `_[0-9]+$`)
	for existing := range p.EnvironmentVariables {
		if pattern.MatchString(existing) {
			return true
		}
	}

	return false
}

func hasPortSuffix(fqdn string) bool {
	index := strings.LastIndex(fqdn, ":")
	if index == -1 {
		return false
	}

	return digitOnly(fqdn[index+1:])
}

// findApplicationForEnvName resolves the application of an env var name.
func (p *ServiceParser) findApplicationForEnvName(name string) (*Application, bool) {
	names := make([]string, 0, len(p.ApplicationsOrder))
	for _, application := range p.ApplicationsSorted() {
		names = append(names, application.Name)
	}
	resolved, ok := domains.FindComposeServiceName(name, names)
	if !ok {
		resolved, ok = domains.FindComposeServiceName(strings.ReplaceAll(name, "_", "-"), names)
	}
	if !ok {
		return nil, false
	}

	application, exists := p.Applications[resolved]

	return application, exists
}

// isCopiedDeclaration is isCopiedServiceUrlDeclaration().
func (p *ServiceParser) isCopiedDeclaration(services map[string]any, currentName string, key string) bool {
	parsed := parseServiceEnvironmentVariable(key)
	owner, ok := p.findApplicationForEnvName(parsed.ServiceName)
	if !ok || owner.Name == currentName {
		return false
	}

	declarationsOf := func(name string) *keyValues {
		service := asMap(services[name])
		merged := convertToKeyValueCollection(service["environment"])
		if build, ok := service["build"].(map[string]any); ok {
			merged.merge(convertToKeyValueCollection(build["args"]))
		}

		return merged
	}
	ownerDeclarations := declarationsOf(owner.Name)
	currentDeclarations := declarationsOf(currentName)
	if !currentDeclarations.has(key) {
		return false
	}

	twinKey := ""
	if strings.HasPrefix(key, "SERVICE_URL_") {
		twinKey = "SERVICE_FQDN_" + strings.TrimPrefix(key, "SERVICE_URL_")
	} else {
		twinKey = "SERVICE_URL_" + strings.TrimPrefix(key, "SERVICE_FQDN_")
	}
	value := str(currentDeclarations.values[key])

	for _, candidate := range []string{key, twinKey} {
		if ownerValue, exists := ownerDeclarations.get(candidate); exists && str(ownerValue) == value {
			return true
		}
	}

	return false
}

// processEnvironment handles the normal (non-magic) environment entries.
func (p *ServiceParser) processEnvironment(environment *keyValues, allMagic map[string]bool, passthrough []string) {
	normal := newKeyValues()
	for _, key := range environment.order {
		if allMagic[key] {
			continue
		}
		if strings.HasPrefix(str(environment.values[key]), "SERVICE_") {
			continue
		}
		normal.put(key, environment.values[key])
	}

	for _, key := range normal.order {
		valueAny := normal.values[key]
		value := str(valueAny)
		originalValue := value
		parsedValue := replaceVariables(value)

		if value == "" && containsString(passthrough, key) && !isCoolifyProvidedVariable(key) {
			p.FirstOrCreateEnvironmentVariable(key, nil, false)

			continue
		}

		referenceContent, _, _, hasReference := extractBalancedBraceContent(value, 0)
		var primaryVariable string
		var primaryOperator string
		if hasReference {
			primaryVariable, primaryOperator, _, _ = splitOnOperatorOutsideNested(referenceContent)
		}
		for _, reference := range extractEnvironmentReferences(value) {
			if strings.HasPrefix(value, "$") && reference == primaryVariable && strings.Contains(primaryOperator, "?") {
				continue
			}
			if strings.HasPrefix(reference, "SERVICE_") || isCoolifyProvidedVariable(reference) {
				continue
			}
			variable := p.FirstOrCreateEnvironmentVariable(reference, nil, false)
			required := dockerComposeEnvironmentVariableIsRequired(p.DockerComposeRaw, reference)
			if variable.IsRequired != required {
				variable.IsRequired = required
			}
		}

		if strings.HasPrefix(parsedValue, "SERVICE_") {
			valueCopy := value
			if variable, exists := p.EnvironmentVariables[key]; exists {
				variable.Value = &valueCopy
			} else {
				p.SetEnvironmentVariable(key, &valueCopy, false)
			}

			continue
		}

		if !strings.HasPrefix(value, "$") || composeValueReferencesCoolifyProvidedVariable(value) {
			continue
		}

		if key == parsedValue {
			p.FirstOrCreateEnvironmentVariable(key, nil, false)
			environment.put(key, value)

			continue
		}

		content, _, _, ok := extractBalancedBraceContent(value, 0)
		if ok {
			variable, operator, defaultValue, hasOperator := splitOnOperatorOutsideNested(content)
			if hasOperator {
				isRequired := strings.Contains(operator, "?")
				var valuePointer *string
				if isRequired {
					valuePointer = &defaultValue
				}
				p.FirstOrCreateEnvironmentVariable(variable, valuePointer, isRequired)

				if strings.Contains(defaultValue, "${") {
					searchPos := 0
					for {
						nestedContent, _, nestedEnd, found := extractBalancedBraceContent(defaultValue, searchPos)
						if !found {
							break
						}
						nestedVariable, _, nestedDefault, nestedSplit := splitOnOperatorOutsideNested(nestedContent)
						name := nestedContent
						if nestedSplit {
							name = nestedVariable
						}
						if !strings.HasPrefix(name, "SERVICE_URL_") && !strings.HasPrefix(name, "SERVICE_FQDN_") {
							if nestedSplit {
								valueCopy := nestedDefault
								p.FirstOrCreateEnvironmentVariable(nestedVariable, &valueCopy, false)
							} else {
								p.FirstOrCreateEnvironmentVariable(nestedContent, nil, false)
							}
						}
						searchPos = nestedEnd + 1
						if searchPos >= len(defaultValue) {
							break
						}
					}
				}

				continue
			}

			p.FirstOrCreateEnvironmentVariable(content, nil, false)

			continue
		}

		fallback := value
		isRequired := false
		switch {
		case strings.Contains(fallback, ":-"):
			fallback = replaceVariables(fallback)
			key = fallback[:strings.Index(fallback, ":")]
			fallback = fallback[strings.Index(fallback, ":-")+len(":-"):]
		case strings.Contains(fallback, "-"):
			fallback = replaceVariables(fallback)
			key = fallback[:strings.Index(fallback, "-")]
			fallback = fallback[strings.Index(fallback, "-")+1:]
		case strings.Contains(fallback, ":?"):
			fallback = replaceVariables(fallback)
			key = fallback[:strings.Index(fallback, ":")]
			fallback = fallback[strings.Index(fallback, ":?")+len(":?"):]
			isRequired = true
		case strings.Contains(fallback, "?"):
			fallback = replaceVariables(fallback)
			key = fallback[:strings.Index(fallback, "?")]
			fallback = fallback[strings.Index(fallback, "?")+1:]
			isRequired = true
		}

		if originalValue == fallback {
			parsedKey := replaceVariables(fallback)
			variable := p.FirstOrCreateEnvironmentVariable(parsedKey, nil, false)
			environment.put(parsedKey, variable.Value)

			continue
		}

		valueCopy := fallback
		p.FirstOrCreateEnvironmentVariable(key, &valueCopy, isRequired)
	}
}

// finalEnvironment is the environment of the deployable compose file: the
// SERVICE_FQDN_ declarations are left out, empty values may read the saved row,
// and shared variable references are resolved.
func (p *ServiceParser) finalEnvironment(environment *keyValues) *keyValues {
	final := newKeyValues()
	for _, key := range environment.order {
		if strings.HasPrefix(key, "SERVICE_FQDN_") {
			continue
		}
		value := environment.values[key]
		if text, ok := value.(string); ok {
			if text == "" {
				if variable, exists := p.EnvironmentVariables[key]; exists && variable.Value != nil && *variable.Value != "" {
					value = *variable.Value
				}
			}
			if strings.Contains(text, "{{") {
				value = p.resolveSharedEnvironmentVariables(text)
			}
		}
		final.put(key, value)
	}

	return final
}

// forgetVolumeContent drops the one-time volume fields from the payload.
func (p *ServiceParser) forgetVolumeContent(payload map[string]any) {
	if volumes, ok := payload["volumes"].([]any); ok {
		for _, volume := range volumes {
			if mapping, ok := volume.(map[string]any); ok {
				delete(mapping, "content")
				delete(mapping, "isDirectory")
				delete(mapping, "is_directory")
			}
		}
	}
}
