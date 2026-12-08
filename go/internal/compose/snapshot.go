package compose

import (
	"errors"
	"strings"
)

// Snapshot is the recorded state of a parse: the parts, their storages, the
// environment variables and the deployable compose file.
func (p *ServiceParser) Snapshot(compose map[string]any) map[string]any {
	applications := map[string]any{}
	for _, application := range p.ApplicationsSorted() {
		entry := map[string]any{}
		if application.FQDN != nil && *application.FQDN != "" {
			entry["fqdn"] = *application.FQDN
		}
		if port := p.applicationRequiredPort(application.Name, map[string]any{}); port != nil {
			entry["required_port"] = *port
		}
		entry["exclude_from_status"] = application.ExcludeFromStatus
		entry["ports"] = stringPointerValue(application.Ports)
		if len(application.PersistentStorages) > 0 {
			entry["volumes"] = volumeStrings(application.PersistentStorages)
		}
		if len(application.FileStorages) > 0 {
			entry["files"] = fileStorageMaps(application.FileStorages)
		}
		applications[application.Name] = entry
	}

	databases := map[string]any{}
	for _, database := range p.DatabasesSorted() {
		entry := map[string]any{}
		entry["exclude_from_status"] = database.ExcludeFromStatus
		if len(database.PersistentStorages) > 0 {
			entry["volumes"] = volumeStrings(database.PersistentStorages)
		}
		if len(database.FileStorages) > 0 {
			entry["files"] = fileStorageMaps(database.FileStorages)
		}
		databases[database.Name] = entry
	}

	environment := map[string]any{}
	for _, key := range p.EnvironmentVariableKeysSorted() {
		variable := p.EnvironmentVariables[key]
		if variable.IsRequired {
			environment[key] = map[string]any{"value": stringValue(variable.Value), "required": true}

			continue
		}
		environment[key] = stringValue(variable.Value)
	}

	return map[string]any{
		"applications":          applications,
		"databases":             databases,
		"environment_variables": environment,
		"compose":               compose,
	}
}

func stringPointerValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func stringValue(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func volumeStrings(storages []*PersistentStorage) []any {
	sorted := sortPersistentStorages(storages)
	volumes := make([]any, 0, len(sorted))
	for _, storage := range sorted {
		volumes = append(volumes, storage.Name+":"+storage.MountPath)
	}

	return volumes
}

func fileStorageMaps(storages []*FileStorage) []any {
	sorted := sortFileStorages(storages)
	files := make([]any, 0, len(sorted))
	for _, storage := range sorted {
		entry := map[string]any{
			"fs_path":      storage.FSPath,
			"mount_path":   storage.MountPath,
			"is_directory": storage.IsDirectory,
		}
		if storage.Content != nil {
			entry["content"] = *storage.Content
		}
		files = append(files, entry)
	}

	return files
}

// SetApplicationFQDN stores a domain list on an application part.
func (p *ServiceParser) SetApplicationFQDN(name string, fqdn string) bool {
	application, ok := p.Applications[name]
	if !ok {
		return false
	}
	application.FQDN = &fqdn

	return true
}

// SetApplicationNoindexFromFQDN flags every stored domain of an application as
// noindexed, as setNoindexDomains(explode(',', $application->fqdn)).
func (p *ServiceParser) SetApplicationNoindexFromFQDN(name string) bool {
	application, ok := p.Applications[name]
	if !ok || application.FQDN == nil {
		return false
	}
	domains := []string{}
	for _, domain := range strings.Split(*application.FQDN, ",") {
		if trimmed := strings.TrimSpace(domain); trimmed != "" {
			domains = append(domains, normalizeDomain(trimmed))
		}
	}
	application.NoindexDomains = domains

	return true
}

// normalizeDomain is ValidationPatterns::normalizeApplicationDomainUrl() for
// the stored domain flags.
func normalizeDomain(domain string) string {
	return domainWithoutPort(domain)
}

// ApplyApplicationSettings fills the columns of an application part.
func (p *ServiceParser) ApplyApplicationSettings(name string, settings map[string]any) bool {
	application, ok := p.Applications[name]
	if !ok {
		return false
	}
	for key, value := range settings {
		switch key {
		case "is_gzip_enabled":
			application.IsGzipEnabled = truthy(value)
		case "is_stripprefix_enabled":
			application.IsStripprefixEnabled = truthy(value)
		case "is_force_https_enabled":
			application.IsForceHTTPSEnabled = truthy(value)
		case "is_permanent_redirect_enabled":
			application.IsPermanentRedirectEnabled = truthy(value)
		case "is_log_drain_enabled":
			application.IsLogDrainEnabled = truthy(value)
		case "redirect":
			application.Redirect = str(value)
		}
	}

	return true
}

// ApplyDatabaseSettings fills the columns of a database part.
func (p *ServiceParser) ApplyDatabaseSettings(name string, settings map[string]any) bool {
	database, ok := p.Databases[name]
	if !ok {
		return false
	}
	for key, value := range settings {
		if key == "is_log_drain_enabled" {
			database.IsLogDrainEnabled = truthy(value)
		}
	}

	return true
}

// UpdateCompose is updateCompose(): saving a domain rewrites the
// SERVICE_URL_/SERVICE_FQDN_ variables of the service from that domain.
func (p *ServiceParser) UpdateCompose(name string) error {
	raw := p.DockerComposeRaw
	if strings.TrimSpace(raw) == "" {
		return errors.New("No compose file found or not a valid YAML file.")
	}
	document, err := ParseComposeDocument(raw)
	if err != nil {
		return err
	}
	services := asMap(document.Root["services"])
	service := asMap(services[name])
	environment := service["environment"]

	seen := map[string]bool{}
	templateNames := []string{}
	appendName := func(candidate string) {
		if candidate == "" || seen[candidate] {
			return
		}
		seen[candidate] = true
		templateNames = append(templateNames, candidate)
	}
	switch value := environment.(type) {
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				continue
			}
			envName := strings.TrimSpace(strings.SplitN(text, "=", 2)[0])
			if isServiceURLKey(envName) {
				appendName(envName)
			}
		}
	case map[string]any:
		for _, key := range document.EnvKeys[name] {
			if isServiceURLKey(key) {
				appendName(key)
			}
		}
	}

	filtered := []string{}
	for _, envName := range templateNames {
		if !p.isCopiedDeclaration(services, name, envName) {
			filtered = append(filtered, envName)
		}
	}

	type serviceProcess struct {
		base  string
		ports []string
	}
	processes := map[string]*serviceProcess{}
	order := []string{}
	for _, envName := range filtered {
		parsed := parseServiceEnvironmentVariable(envName)
		serviceNameInKey := originalServiceNameInKey(envName, parsed.HasPort)
		if serviceNameInKey == "" {
			continue
		}
		key := strings.ToLower(serviceNameInKey)
		if _, exists := processes[key]; !exists {
			processes[key] = &serviceProcess{base: serviceNameInKey}
			order = append(order, key)
		}
		if parsed.HasPort && parsed.Port != "" {
			processes[key].ports = append(processes[key].ports, parsed.Port)
		}
	}

	for _, key := range order {
		process := processes[key]
		p.DeleteEnvironmentVariable("SERVICE_URL_" + process.base)
		p.DeleteEnvironmentVariable("SERVICE_FQDN_" + process.base)
		for _, port := range process.ports {
			p.DeleteEnvironmentVariable("SERVICE_URL_" + process.base + "_" + port)
			p.DeleteEnvironmentVariable("SERVICE_FQDN_" + process.base + "_" + port)
		}
	}

	application, ok := p.Applications[name]
	if !ok || application.FQDN == nil || *application.FQDN == "" {
		return nil
	}
	first := firstDomain(application.FQDN)
	parts := parseURL(first)
	port := parts.Port
	urlValue := fqdnWithoutPort(first)
	fqdnValue := hostWithoutPort(first)

	for _, key := range order {
		process := processes[key]
		serviceNameInKey := process.base
		ports := uniqueStrings(process.ports)
		urlCopy := urlValue
		p.SetEnvironmentVariable("SERVICE_URL_"+serviceNameInKey, &urlCopy, false)
		fqdnCopy := fqdnValue
		p.SetEnvironmentVariable("SERVICE_FQDN_"+serviceNameInKey, &fqdnCopy, false)

		allPorts := append([]string(nil), ports...)
		if port != "" && !containsString(allPorts, port) {
			allPorts = append(allPorts, port)
		}
		for _, portNumber := range allPorts {
			urlWithPort := urlValue + ":" + portNumber
			p.SetEnvironmentVariable("SERVICE_URL_"+serviceNameInKey+"_"+portNumber, &urlWithPort, false)
			fqdnWithPort := fqdnValue + ":" + portNumber
			p.SetEnvironmentVariable("SERVICE_FQDN_"+serviceNameInKey+"_"+portNumber, &fqdnWithPort, false)
		}
	}

	return nil
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	list := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			list = append(list, value)
		}
	}

	return list
}
