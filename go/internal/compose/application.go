package compose

import (
	"sort"
	"strconv"
	"strings"

	"app/internal/domains"
)

// ApplicationSettings are the columns of the application settings row that the
// parser reads.
type ApplicationSettings struct {
	GzipEnabled                bool
	StripprefixEnabled         bool
	ForceHTTPSEnabled          bool
	PermanentRedirectEnabled   bool
	LogDrainEnabled            bool
	ConnectToDockerNetwork     bool
	EscapeContainerLabels      bool
	ConsistentContainerName    bool
	CustomInternalName         string
	CustomContainerNamePrefix  string
	TraefikCertificateResolver string
}

// DefaultApplicationSettings are the settings of an application that keeps the
// Coolify defaults.
func DefaultApplicationSettings() ApplicationSettings {
	return ApplicationSettings{
		GzipEnabled:           true,
		StripprefixEnabled:    true,
		ForceHTTPSEnabled:     true,
		EscapeContainerLabels: true,
	}
}

// ApplicationOptions are the columns of the application row and the server it
// runs on.
type ApplicationOptions struct {
	UUID                  string
	Name                  string
	ProjectName           string
	EnvironmentName       string
	BuildPack             string
	GitBranch             string
	PreviewURLTemplate    string
	ComposeParsingVersion int
	Raw                   string
	Server                *Server
	// Network is the Docker network of the destination.
	Network string
	// Timestamp is the deployment time of the container name, as Ymd\THis.
	Timestamp       string
	Settings        ApplicationSettings
	SharedVariables map[string]string
}

// ApplicationPreview is one pull request preview of a compose application.
type ApplicationPreview struct {
	PullRequestID        int
	UUID                 string
	FQDN                 *string
	DockerComposeDomains map[string]any
	DomainPortOverrides  map[string]int
}

// ApplicationParser holds the state of a compose application while it parses
// its compose file, in place of the application row and its relationships.
type ApplicationParser struct {
	UUID                  string
	Name                  string
	ProjectName           string
	EnvironmentName       string
	BuildPack             string
	GitBranch             string
	PreviewURLTemplate    string
	ComposeParsingVersion int
	DockerComposeRaw      string
	DockerCompose         *map[string]any
	Server                *Server
	Network               string
	Timestamp             string
	Settings              ApplicationSettings
	SharedVariables       map[string]string

	FQDN                 *string
	NoindexDomains       []string
	DomainPortOverrides  map[string]int
	FileStorages         []*FileStorage
	PersistentStorages   []*PersistentStorage
	ProductionVariables  map[string]*EnvVar
	PreviewVariables     map[string]*EnvVar
	DockerComposeDomains map[string]any
	// DomainOrder lists the compose services of the domain map in the order
	// their entries were added, which the preview FQDN follows.
	DomainOrder []string
	Previews    map[int]*ApplicationPreview

	// PullRequestID selects the preview deployment that the parse writes for,
	// like the pull request argument of applicationParser().
	PullRequestID int
	Commit        *string

	UsesPullRequestComposeFile bool
	// PublicPullRequest tells if the preview deploy comes from a fork, whose
	// content does not read the production values.
	PublicPullRequest bool

	document *Document
}

// NewApplicationParser returns a parser for an application with its first
// parse state.
func NewApplicationParser(options ApplicationOptions) *ApplicationParser {
	if options.BuildPack == "" {
		options.BuildPack = "dockercompose"
	}
	if options.ComposeParsingVersion == 0 {
		options.ComposeParsingVersion = 5
	}
	if options.SharedVariables == nil {
		options.SharedVariables = map[string]string{}
	}

	return &ApplicationParser{
		UUID:                  options.UUID,
		Name:                  options.Name,
		ProjectName:           options.ProjectName,
		EnvironmentName:       options.EnvironmentName,
		BuildPack:             options.BuildPack,
		GitBranch:             options.GitBranch,
		PreviewURLTemplate:    options.PreviewURLTemplate,
		ComposeParsingVersion: options.ComposeParsingVersion,
		DockerComposeRaw:      options.Raw,
		Server:                options.Server,
		Network:               options.Network,
		Timestamp:             options.Timestamp,
		Settings:              options.Settings,
		SharedVariables:       options.SharedVariables,
		DomainPortOverrides:   map[string]int{},
		ProductionVariables:   map[string]*EnvVar{},
		PreviewVariables:      map[string]*EnvVar{},
		DockerComposeDomains:  map[string]any{},
		Previews:              map[int]*ApplicationPreview{},
	}
}

// Parse parses the compose file and returns the compose file that Coolify
// deploys, while updating the domains, storages and environment variables.
func (p *ApplicationParser) Parse() (map[string]any, error) {
	raw := p.DockerComposeRaw
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	document, err := ParseComposeDocument(raw)
	if err != nil {
		// The PHP parser returns an empty result for an invalid compose file.
		return map[string]any{}, nil
	}
	p.document = document
	services := asMap(document.Root["services"])
	if len(services) == 0 {
		return map[string]any{}, nil
	}

	serviceNames := document.ServiceKeys
	if len(serviceNames) == 0 {
		serviceNames = sortedMapKeys(services)
	}

	keepsApplicationRows := p.PullRequestID != 0 && p.UsesPullRequestComposeFile
	renamesServices := p.PullRequestID != 0 && p.renamesPreviewComposeServices()

	topLevel := map[string]any{
		"volumes":  p07CopyMap(asMap(document.Root["volumes"])),
		"networks": p07CopyMap(asMap(document.Root["networks"])),
		"configs":  p07CopyMap(asMap(document.Root["configs"])),
		"secrets":  p07CopyMap(asMap(document.Root["secrets"])),
	}
	if !keepsApplicationRows {
		p.ensureNetworkVariables(topLevel["networks"])
	}
	volumes := asMap(topLevel["volumes"])
	for name, declaration := range volumes {
		if declaration == nil {
			volumes[name] = map[string]any{}
		}
	}
	topLevel["volumes"] = volumes

	baseNetwork := []string{p.UUID}
	if p.PullRequestID != 0 {
		baseNetwork = []string{p.UUID + "-" + strconv.Itoa(p.PullRequestID)}
	}

	allMagic := map[string]bool{}
	magicOrder := []string{}
	for _, serviceName := range serviceNames {
		service := asMap(services[serviceName])
		if err := p07ValidateService(serviceName, service); err != nil {
			return nil, err
		}
		environment := p07ServiceEnvironment(service)
		for _, key := range p.applyDeclarations(serviceName, service, environment, services, serviceNames, keepsApplicationRows) {
			if allMagic[key] {
				continue
			}
			allMagic[key] = true
			magicOrder = append(magicOrder, key)
		}
	}

	serviceNameEnvironments := newKeyValues()
	if p.BuildPack == "dockercompose" {
		serviceNameEnvironments = p07DockerComposeServiceNames(serviceNames, renamesServices, p.PullRequestID)
	}

	previewOwnVolumes := map[string]bool{}
	parsedServices := map[string]any{}
	for _, serviceName := range serviceNames {
		service := asMap(services[serviceName])
		payload, err := p.parseService(serviceName, service, baseNetwork, topLevel, allMagic, serviceNameEnvironments, previewOwnVolumes)
		if err != nil {
			return nil, err
		}
		key := serviceName
		if renamesServices {
			key = p07AddPreviewSuffix(serviceName, p.PullRequestID)
		}
		parsedServices[key] = payload
	}

	volumes = asMap(topLevel["volumes"])
	for source := range previewOwnVolumes {
		delete(volumes, source)
	}
	topLevel["volumes"] = volumes
	topLevel["services"] = parsedServices

	cleaned := orderTopLevel(topLevel)
	if p.PullRequestID == 0 {
		p.DockerCompose = &cleaned
	}
	if !keepsApplicationRows {
		p.syncRequiredState()
	}

	return cleaned, nil
}

// renamesPreviewComposeServices is Application::renamesPreviewComposeServices().
func (p *ApplicationParser) renamesPreviewComposeServices() bool {
	if p.ComposeParsingVersion < 3 || p.Settings.ConnectToDockerNetwork {
		return true
	}
	if p.document == nil {
		return false
	}
	for _, declaration := range asMap(asMap(p.document.Root)["networks"]) {
		if deepGetString(declaration, "name") != "" || truthy(deepGet(declaration, "external")) || isComposeExternalVolume(declaration) {
			return true
		}
	}

	return false
}

// applyDeclarations handles the SERVICE_URL_/SERVICE_FQDN_ declarations of one
// service and its magic variables, and returns the magic keys in file order.
func (p *ApplicationParser) applyDeclarations(serviceName string, service map[string]any, environment *keyValues, services map[string]any, serviceNames []string, keepsApplicationRows bool) []string {
	magic := []string{}
	seen := map[string]bool{}
	addMagic := func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		magic = append(magic, key)
	}

	for _, key := range environment.keys() {
		valueText := str(environment.values[key])
		for _, reference := range magicReferences(valueText) {
			if strings.HasPrefix(reference, "SERVICE_") {
				addMagic(reference)
			}
		}

		if !isServiceURLKey(key) {
			continue
		}
		parsed := parseServiceEnvironmentVariable(key)
		if parsed.ServiceName == "" {
			continue
		}
		if p.isCopiedDeclaration(services, serviceName, key) {
			continue
		}

		if strings.HasPrefix(key, "SERVICE_FQDN_") {
			p.applyFQDNDeclaration(key, valueText, parsed, keepsApplicationRows)
		}

		if p.BuildPack != "dockercompose" {
			continue
		}
		original, ok := domains.FindComposeServiceName(domains.NormalizeComposeServiceName(parsed.ServiceName), serviceNames)
		if !ok || keepsApplicationRows || domains.HasComposeServiceDomainEntry(p.DockerComposeDomains, original) {
			continue
		}
		serviceNameForDomain := strings.ReplaceAll(parsed.ServiceName, "_", "-")
		domainValue := p.generateURL(serviceNameForDomain + "-" + p.UUID)
		if strings.HasPrefix(valueText, "/") && valueText != "/" {
			domainValue += valueText
		}
		if parsed.Port != "" && digitOnly(parsed.Port) {
			domainValue += ":" + parsed.Port
		}
		p.putComposeDomain(original, &domainValue, serviceNames)
	}

	p.applyMagicVariables(magic, serviceNames, keepsApplicationRows)

	return magic
}

// applyFQDNDeclaration is the SERVICE_FQDN_ block of applicationParser(): the
// FQDN of the application and its declaration variables.
func (p *ApplicationParser) applyFQDNDeclaration(key string, valueText string, parsed serviceEnvironmentVariable, keepsApplicationRows bool) {
	var fqdn string
	if p.FQDN != nil && *p.FQDN != "" {
		fqdn = fqdnWithoutPort(firstDomain(p.FQDN))
	} else {
		fqdn = p.generateFQDN(p.UUID)
	}
	if strings.HasPrefix(valueText, "/") && valueText != "/" {
		fqdn += valueText
	}
	fqdnWithPort := fqdn
	if parsed.Port != "" {
		fqdnWithPort += ":" + parsed.Port
	}

	if p.FQDN == nil && !keepsApplicationRows {
		value := fqdnWithPort
		p.FQDN = &value
	}

	if p.PullRequestID != 0 {
		return
	}
	if !parsed.HasPort {
		value := fqdn
		p.UpdateProductionVariable(key, &value, false)

		return
	}
	if parsed.HasPort {
		newKey := key[:strings.LastIndex(key, "_")]
		value := fqdn
		p.UpdateProductionVariable(newKey, &value, false)
	}
}

// applyMagicVariables generates the values of the magic variables a service
// references and the compose domains their names declare.
func (p *ApplicationParser) applyMagicVariables(magic []string, serviceNames []string, keepsApplicationRows bool) {
	for _, key := range magic {
		command := parseCommandFromMagicEnvVariable(key)
		if command == "FQDN" || command == "URL" {
			parsed := parseServiceEnvironmentVariable(key)
			serviceName := parsed.ServiceName
			port := parsed.Port
			serviceNamePreserved := p07ServiceNamePreserved(key, parsed.HasPort)
			originalServiceName := strings.ReplaceAll(serviceName, "_", "-")
			serviceName = domains.NormalizeComposeServiceName(serviceName)

			fqdn := p.generateFQDN(originalServiceName + "-" + p.UUID)
			urlValue := p.generateURL(originalServiceName + "-" + p.UUID)
			fqdnValueForEnv := fqdn
			if index := strings.Index(fqdnValueForEnv, "://"); index >= 0 {
				fqdnValueForEnv = fqdnValueForEnv[index+3:]
			}

			urlWithPort := urlValue
			fqdnValueForEnvWithPort := fqdnValueForEnv
			if port != "" && digitOnly(port) {
				urlWithPort = urlValue + ":" + port
				fqdnValueForEnvWithPort = fqdnValueForEnv + ":" + port
			}

			if p.PullRequestID == 0 {
				fqdnValue := fqdnValueForEnv
				p.FirstOrCreateProductionVariable("SERVICE_FQDN_"+serviceNamePreserved, &fqdnValue, false)
				urlCopy := urlValue
				p.FirstOrCreateProductionVariable("SERVICE_URL_"+serviceNamePreserved, &urlCopy, false)
				if parsed.HasPort && port != "" {
					portFQDN := fqdnValueForEnvWithPort
					p.FirstOrCreateProductionVariable("SERVICE_FQDN_"+serviceNamePreserved+"_"+port, &portFQDN, false)
					portURL := urlWithPort
					p.FirstOrCreateProductionVariable("SERVICE_URL_"+serviceNamePreserved+"_"+port, &portURL, false)
				}
			}

			if p.BuildPack != "dockercompose" {
				continue
			}
			composeServiceName, ok := domains.FindComposeServiceName(serviceName, serviceNames)
			if !ok {
				continue
			}
			domainValue := urlValue
			if port != "" {
				domainValue = urlWithPort
			}
			if keepsApplicationRows || domains.HasComposeServiceDomainEntry(p.DockerComposeDomains, composeServiceName) {
				continue
			}
			p.putComposeDomain(composeServiceName, &domainValue, serviceNames)

			continue
		}

		if p.PullRequestID != 0 {
			p.FirstOrCreatePreviewVariable(key, nil, false)

			continue
		}
		p.FirstOrCreateProductionVariable(key, generateEnvValue(command, nil), false)
	}
}

// isCopiedDeclaration is isCopiedServiceUrlDeclaration(): a declaration that a
// service copies verbatim from the service that owns it.
func (p *ApplicationParser) isCopiedDeclaration(services map[string]any, currentName string, key string) bool {
	parsed := parseServiceEnvironmentVariable(key)
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	owner, ok := domains.FindComposeServiceName(parsed.ServiceName, names)
	if !ok || owner == currentName {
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
	ownerDeclarations := declarationsOf(owner)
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

// ensureNetworkVariables creates the environment variable of a top-level
// network name that is one Compose variable.
func (p *ApplicationParser) ensureNetworkVariables(networks any) {
	mapping, ok := networks.(map[string]any)
	if !ok {
		return
	}
	for _, declaration := range mapping {
		name := deepGetString(declaration, "name")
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
		p.FirstOrCreateProductionVariable(variable, &value, false)
	}
}

// UpdateProductionVariable creates or updates a production environment
// variable, as updateOrCreate().
func (p *ApplicationParser) UpdateProductionVariable(key string, value *string, isRequired bool) {
	p.ProductionVariables[key] = &EnvVar{Key: key, Value: value, IsRequired: isRequired}
}

// FirstOrCreateProductionVariable creates a production variable when its key
// does not exist, as firstOrCreate().
func (p *ApplicationParser) FirstOrCreateProductionVariable(key string, value *string, isRequired bool) *EnvVar {
	if variable, ok := p.ProductionVariables[key]; ok {
		return variable
	}
	variable := &EnvVar{Key: key, Value: value, IsRequired: isRequired}
	p.ProductionVariables[key] = variable

	return variable
}

// FirstOrCreatePreviewVariable creates a preview variable when its key does
// not exist.
func (p *ApplicationParser) FirstOrCreatePreviewVariable(key string, value *string, isRequired bool) *EnvVar {
	if variable, ok := p.PreviewVariables[key]; ok {
		return variable
	}
	variable := &EnvVar{Key: key, Value: value, IsRequired: isRequired}
	p.PreviewVariables[key] = variable

	return variable
}

// AddPreview registers a pull request preview and returns its pull request id.
func (p *ApplicationParser) AddPreview(preview ApplicationPreview) int {
	stored := preview
	if stored.DockerComposeDomains == nil {
		stored.DockerComposeDomains = map[string]any{}
	}
	p.Previews[preview.PullRequestID] = &stored

	return stored.PullRequestID
}

// EnvironmentValues are the stored values of the production and preview
// environment variables, keyed by variable, without the rows that have no
// value.
func (p *ApplicationParser) EnvironmentValues() map[string]string {
	values := map[string]string{}
	for key, variable := range p.ProductionVariables {
		if variable.Value != nil && *variable.Value != "" {
			values[key] = *variable.Value
		}
	}
	for key, variable := range p.PreviewVariables {
		if variable.Value != nil && *variable.Value != "" {
			values[key] = *variable.Value
		}
	}

	return values
}

// syncRequiredState is syncDockerComposeEnvironmentVariableRequiredState().
func (p *ApplicationParser) syncRequiredState() {
	for key, variable := range p.ProductionVariables {
		variable.IsRequired = dockerComposeEnvironmentVariableIsRequired(p.DockerComposeRaw, key)
	}
	for key, variable := range p.PreviewVariables {
		variable.IsRequired = dockerComposeEnvironmentVariableIsRequired(p.DockerComposeRaw, key)
	}
}

// ProductionVariableKeysSorted lists the production variable keys in order.
func (p *ApplicationParser) ProductionVariableKeysSorted() []string {
	keys := make([]string, 0, len(p.ProductionVariables))
	for key := range p.ProductionVariables {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// p07ServiceNamePreserved is the case and underscore form of the service name
// in a magic variable key.
func p07ServiceNamePreserved(key string, hasPort bool) string {
	rest := ""
	switch {
	case strings.HasPrefix(key, "SERVICE_URL_"):
		rest = strings.TrimPrefix(key, "SERVICE_URL_")
	case strings.HasPrefix(key, "SERVICE_FQDN_"):
		rest = strings.TrimPrefix(key, "SERVICE_FQDN_")
	default:
		return ""
	}
	if hasPort {
		if index := strings.LastIndex(rest, "_"); index >= 0 {
			return rest[:index]
		}
	}

	return rest
}

// p07AddPreviewSuffix is addPreviewDeploymentSuffix().
func p07AddPreviewSuffix(name string, pullRequestID int) string {
	if pullRequestID == 0 {
		return name
	}

	return name + "-pr-" + strconv.Itoa(pullRequestID)
}

// p07DockerComposeServiceNames is generateDockerComposeServiceName().
func p07DockerComposeServiceNames(serviceNames []string, suffix bool, pullRequestID int) *keyValues {
	names := newKeyValues()
	for _, name := range serviceNames {
		value := name
		if suffix {
			value = p07AddPreviewSuffix(name, pullRequestID)
		}
		names.put("SERVICE_NAME_"+upperUnderscore(name), value)
	}

	return names
}

// p07ServiceEnvironment is the environment and build args of a service.
func p07ServiceEnvironment(service map[string]any) *keyValues {
	return (&ServiceParser{}).serviceEnvironment(service)
}

// p07IsDatabaseImage is isDatabaseImage().
func p07IsDatabaseImage(image string, service map[string]any) bool {
	return (&ServiceParser{}).isDatabaseImage(image, service)
}

// p07ValidateService is the service name and scale validation.
func p07ValidateService(serviceName string, service map[string]any) error {
	return (&ServiceParser{}).validateService(serviceName, service)
}

// p07FirstComposeServicePort is firstDockerComposeServicePort().
func p07FirstComposeServicePort(service map[string]any) *int {
	return firstComposeServicePort(service)
}

// p07GenerateFQDN is generateFqdn() for the application parser.
func (p *ApplicationParser) generateFQDN(random string) string {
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

// generateURL is generateUrl() for the application parser.
func (p *ApplicationParser) generateURL(random string) string {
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
