package compose

import (
	"net/url"
	"strconv"
	"strings"

	"app/internal/domains"
)

// Snapshot is the recorded state of an application parse: the domain map, the
// previews, the storages, the environment variables and the deployable compose
// file.
func (p *ApplicationParser) Snapshot(compose map[string]any) map[string]any {
	domainsMap := map[string]any{}
	for key, value := range p.DockerComposeDomains {
		domainsMap[key] = value
	}

	// The pull request number is an integer key, as the PHP snapshot records it.
	previews := map[int]any{}
	for _, preview := range p.PreviewsSorted() {
		entry := map[string]any{}
		if preview.FQDN != nil && *preview.FQDN != "" {
			entry["fqdn"] = *preview.FQDN
		}
		if len(preview.DockerComposeDomains) > 0 {
			entry["docker_compose_domains"] = preview.DockerComposeDomains
		}
		previews[preview.PullRequestID] = entry
	}

	var volumes any = map[string]any{}
	if len(p.PersistentStorages) > 0 {
		volumes = volumeStrings(p.PersistentStorages)
	}
	var files any = map[string]any{}
	if len(p.FileStorages) > 0 {
		files = fileStorageMaps(p.FileStorages)
	}

	environment := map[string]any{}
	for _, key := range p.ProductionVariableKeysSorted() {
		variable := p.ProductionVariables[key]
		if variable.IsRequired {
			environment[key] = map[string]any{"value": stringValue(variable.Value), "required": true}

			continue
		}
		environment[key] = stringValue(variable.Value)
	}

	return map[string]any{
		"docker_compose_domains": domainsMap,
		"previews":               previews,
		"volumes":                volumes,
		"files":                  files,
		"environment_variables":  environment,
		"compose":                compose,
	}
}

// PreviewsSorted lists the previews by pull request.
func (p *ApplicationParser) PreviewsSorted() []*ApplicationPreview {
	ids := make([]int, 0, len(p.Previews))
	for id := range p.Previews {
		ids = append(ids, id)
	}
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	list := make([]*ApplicationPreview, 0, len(ids))
	for _, id := range ids {
		list = append(list, p.Previews[id])
	}

	return list
}

// GeneratePreviewDomains is generate_preview_fqdn_compose(): it fills the
// domains and the FQDN of the current preview from the application domains.
func (p *ApplicationParser) GeneratePreviewDomains() {
	preview := p.currentPreview()
	if preview == nil {
		return
	}
	applicationDomains := p.DockerComposeDomains
	previewDomains := preview.DockerComposeDomains
	if previewDomains == nil {
		previewDomains = map[string]any{}
	}

	composeServiceNames := p.nonDatabaseServiceNames()
	domainKeys := p.domainKeysInOrder()
	domainKeys = append(domainKeys, p07MapKeys(previewDomains)...)
	unmapped := []string{}
	for _, key := range domainKeys {
		if _, ok := p07DomainsFindComposeServiceName(key, composeServiceNames); !ok {
			unmapped = append(unmapped, key)
		}
	}
	known := append([]string(nil), composeServiceNames...)
	if len(composeServiceNames) == 0 {
		known = append(known, p07DomainsPreferredComposeServiceNames(domainKeys)...)
	} else {
		known = append(known, p07DomainsPreferredComposeServiceNames(unmapped)...)
	}
	known = uniqueStrings(known)

	applicationDomains = p07DomainsRekey(applicationDomains, known)
	previewDomains = p07DomainsRekey(previewDomains, known)

	for _, serviceName := range composeServiceNames {
		if _, exists := applicationDomains[serviceName]; !exists {
			applicationDomains[serviceName] = map[string]any{"domain": ""}
		}
	}

	serviceNames := []string{}
	for _, key := range p.domainKeysInOrder() {
		if _, exists := applicationDomains[key]; exists {
			serviceNames = append(serviceNames, key)
		}
	}
	serviceNames = append(serviceNames, composeServiceNames...)
	serviceNames = uniqueStrings(serviceNames)

	result := map[string]any{}
	overrides := map[string]int{}
	for _, serviceName := range serviceNames {
		domainString, present := domains.ComposeServiceDomainString(applicationDomains, serviceName)
		if !present || domainString == nil || strings.TrimSpace(*domainString) == "" {
			result = domains.PutComposeServiceDomain(result, serviceName, p07StringPointerValue(""), serviceNames)

			continue
		}

		previewURLs := []string{}
		for _, domain := range strings.Split(*domainString, ",") {
			domain = strings.TrimSpace(domain)
			if domain == "" {
				continue
			}
			previewURL, port := p.generatedPreviewDomain(domain)
			previewURLs = append(previewURLs, previewURL)
			if port != nil {
				overrides[previewURL] = *port
			}
		}
		domainValue := strings.Join(previewURLs, ",")
		result = domains.PutComposeServiceDomain(result, serviceName, &domainValue, serviceNames)
	}

	result = p07DomainsRekey(result, serviceNames)
	preview.DockerComposeDomains = result

	allDomains := []string{}
	for _, key := range serviceNames {
		domain, present := domains.ComposeDomainEntryString(result[key])
		if !present || domain == "" {
			continue
		}
		for _, part := range strings.Split(domain, ",") {
			if part != "" {
				allDomains = append(allDomains, part)
			}
		}
	}
	if len(allDomains) > 0 {
		fqdn := strings.Join(allDomains, ",")
		preview.FQDN = &fqdn
	} else {
		preview.FQDN = nil
	}
	preview.DomainPortOverrides = overrides
}

// nonDatabaseServiceNames lists the compose services whose images are not
// databases.
func (p *ApplicationParser) nonDatabaseServiceNames() []string {
	names := []string{}
	if p.document == nil {
		return names
	}
	services := asMap(p.document.Root["services"])
	for _, name := range p.document.ServiceKeys {
		service := asMap(services[name])
		if p07IsDatabaseImage(deepGetString(service, "image"), service) {
			continue
		}
		names = append(names, name)
	}

	return names
}

// generatedPreviewDomain is ApplicationPreview::generatedPreviewDomain().
func (p *ApplicationParser) generatedPreviewDomain(sourceDomain string) (string, *int) {
	parsed, err := url.Parse(sourceDomain)
	if err != nil {
		return sourceDomain, nil
	}
	host := parsed.Hostname()
	schema := parsed.Scheme
	path := parsed.Path
	if path == "/" {
		path = ""
	}

	random := generatedRandom(24)
	previewFQDN := strings.ReplaceAll(p.PreviewURLTemplate, "{{random}}", random)
	previewFQDN = strings.ReplaceAll(previewFQDN, "{{domain}}", host)
	previewFQDN = strings.ReplaceAll(previewFQDN, "{{pr_id}}", strconv.Itoa(p.PullRequestID))
	if strings.HasPrefix(strings.ToLower(previewFQDN), "http://") || strings.HasPrefix(strings.ToLower(previewFQDN), "https://") {
		if index := strings.Index(previewFQDN, "://"); index >= 0 {
			schema = strings.ToLower(previewFQDN[:index])
			previewFQDN = previewFQDN[index+3:]
		}
	}

	var port *int
	if parsed.Port() != "" {
		if number, err := atoi(parsed.Port()); err == nil {
			port = &number
		}
	} else if override, ok := p.DomainPortOverrides[domainWithoutPort(sourceDomain)]; ok {
		value := override
		port = &value
	}

	return schema + "://" + previewFQDN + path, port
}
