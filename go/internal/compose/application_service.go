package compose

import (
	"strconv"
	"strings"

	"app/internal/domains"
)

// parseService builds the deployable service of one compose service.
func (p *ApplicationParser) parseService(serviceName string, service map[string]any, baseNetwork []string, topLevel map[string]any, allMagic map[string]bool, serviceNameEnvironments *keyValues, previewOwnVolumes map[string]bool) (map[string]any, error) {
	image := deepGetString(service, "image")
	restart := deepGetString(service, "restart")
	if strings.TrimSpace(restart) == "" {
		restart = "unless-stopped"
	}
	logging := deepGet(service, "logging")
	if p.Server != nil && p.Server.IsLogDrainEnabled() && p.Settings.LogDrainEnabled {
		logging = generateLogDrainConfiguration(p.Server)
	}
	networks := deepGet(service, "networks")
	useNetworkMode := deepGet(service, "network_mode") != nil
	dependsOn := deepGet(service, "depends_on")
	labels := p.serviceLabels(serviceName, service)
	environmentSource := service["environment"]
	ports := asList(deepGet(service, "ports"))
	environment := p07ServiceEnvironment(service)
	isDatabase := p07IsDatabaseImage(image, service)

	containerName := serviceName + "-" + p.containerBaseName()

	parsedVolumes, err := p.parseVolumes(service, topLevel, previewOwnVolumes)
	if err != nil {
		return nil, err
	}

	if !useNetworkMode && !containsNetwork(networks, baseNetwork[0]) {
		networkTopLevel := asMap(topLevel["networks"])
		networkTopLevel[baseNetwork[0]] = map[string]any{"name": baseNetwork[0], "external": true}
		topLevel["networks"] = networkTopLevel
	}

	networkPayload := map[string]any{}
	if !useNetworkMode {
		switch value := networks.(type) {
		case []any:
			for index, network := range value {
				if text, ok := network.(string); ok {
					networkPayload[text] = nil

					continue
				}
				networkPayload[strconv.Itoa(index)] = network
			}
		case map[string]any:
			for name, declaration := range value {
				networkPayload[name] = declaration
			}
		}
		previewAlias := serviceName
		if !p.renamesPreviewComposeServices() {
			previewAlias = p07AddPreviewSuffix(serviceName, p.PullRequestID)
		}
		for _, network := range baseNetwork {
			if p.PullRequestID != 0 {
				networkPayload[network] = map[string]any{"aliases": []any{previewAlias}}

				continue
			}
			networkPayload[network] = nil
		}
		if p.Settings.ConnectToDockerNetwork {
			network := p.Network
			networkPayload[network] = nil
			networkTopLevel := asMap(topLevel["networks"])
			networkTopLevel[network] = map[string]any{"name": network, "external": true}
			topLevel["networks"] = networkTopLevel
		}
	}

	passthrough := extractPassthroughKeys(environmentSource)
	p.processEnvironment(environment, allMagic, passthrough, false)

	coolifyEnvironments := map[string]any{}
	if _, exists := p.ProductionVariables["COOLIFY_BRANCH"]; !exists {
		branch := p.GitBranch
		if p.PullRequestID != 0 {
			branch = "pull/" + strconv.Itoa(p.PullRequestID) + "/head"
		}
		coolifyEnvironments["COOLIFY_BRANCH"] = "\"" + branch + "\""
	}
	if _, exists := p.ProductionVariables["COOLIFY_RESOURCE_UUID"]; !exists {
		coolifyEnvironments["COOLIFY_RESOURCE_UUID"] = p.UUID
	}
	if _, exists := p.ProductionVariables["COOLIFY_CONTAINER_NAME"]; !exists {
		coolifyEnvironments["COOLIFY_CONTAINER_NAME"] = containerName
	}

	domainsMap := p.DockerComposeDomains
	if p.PullRequestID != 0 {
		if preview := p.currentPreview(); preview != nil {
			domainsMap = preview.DockerComposeDomains
		}
	}
	if p.BuildPack != "dockercompose" {
		domainsMap = map[string]any{}
	}

	fqdnPointer, _ := domains.ComposeServiceDomainString(domainsMap, serviceName)
	if p.BuildPack == "dockercompose" {
		for _, forServiceName := range sortedMapKeys(domainsMap) {
			parsedDomain, present := domains.ComposeDomainEntryString(domainsMap[forServiceName])
			serviceEnvKey := strings.ToUpper(domains.NormalizeComposeServiceName(forServiceName))
			if present && filled(parsedDomain) {
				first := strings.TrimSpace(strings.Split(parsedDomain, ",")[0])
				parts := parseURL(first)
				urlValue := parts.Scheme + "://" + parts.Host
				if parts.Path != "/" {
					urlValue += parts.Path
				}
				coolifyEnvironments["SERVICE_URL_"+serviceEnvKey] = urlValue
				coolifyEnvironments["SERVICE_FQDN_"+serviceEnvKey] = parts.Host
				if p.PullRequestID == 0 {
					p.syncComposeServiceURLVariables(serviceEnvKey, &urlValue, &parts.Host)
				}

				continue
			}
			if p.PullRequestID == 0 {
				p.syncComposeServiceURLVariables(serviceEnvKey, nil, nil)
			}
		}
	}

	fqdns := p07DomainList(fqdnPointer)
	if p.PullRequestID != 0 {
		preview := p.currentPreview()
		if preview != nil && len(preview.DockerComposeDomains) > 0 {
			found, _ := domains.ComposeServiceDomainString(preview.DockerComposeDomains, serviceName)
			fqdns = p07DomainList(found)
		} else {
			fqdns = nil
		}
	}

	labels = append(labels, p07ApplicationDefaultLabels(p.UUID, containerName, p.ProjectName, p.Name, p.EnvironmentName, p.PullRequestID)...)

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
	for key := range p.ProductionVariables {
		userDefinedKeys[key] = true
	}
	for _, key := range environment.keys() {
		userDefinedKeys[key] = true
	}
	for key, value := range p.coolifyDefaultEnvironmentVariables(userDefinedKeys) {
		coolifyEnvironments[key] = escapeDollarSign(value)
	}

	finalEnvironment := p.finalEnvironment(environment)

	if len(labels) > 0 && p.Settings.EscapeContainerLabels {
		for i, label := range labels {
			labels[i] = escapeDollarSign(label)
		}
	}

	if !isDatabase && len(fqdns) > 0 {
		onlyPort := p07FirstComposeServicePort(service)
		redirect := "both"
		if domainServiceName, ok := domains.FindComposeServiceName(serviceName, sortedMapKeys(domainsMap)); ok {
			if candidate, isString := asMap(domainsMap[domainServiceName])["redirect"].(string); isString {
				if candidate == "www" || candidate == "non-www" || candidate == "both" {
					redirect = candidate
				}
			}
		}
		noindexDomains := p.NoindexDomains
		labelUUID := p.UUID
		labelNetwork := p.Network
		domainPortOverrides := p.DomainPortOverrides
		if p.PullRequestID != 0 {
			noindexDomains = fqdns
			labelUUID = p.UUID + "-" + strconv.Itoa(p.PullRequestID)
			labelNetwork = p.Network + "-" + strconv.Itoa(p.PullRequestID)
			domainPortOverrides = nil
			if preview := p.currentPreview(); preview != nil {
				domainPortOverrides = preview.DomainPortOverrides
			}
		}
		if domainPortOverrides == nil {
			domainPortOverrides = map[string]int{}
		}
		proxyType := ProxyTraefik
		if p.Server != nil {
			proxyType = p.Server.ProxyType()
		}
		exact := p.Server != nil && p.Server.Settings.GenerateExactLabels
		if !useNetworkMode && (!exact || proxyType == ProxyTraefik) {
			labels = addTraefikNetworkLabel(labels, baseNetwork[0])
		}
		traefik := TraefikLabels{
			UUID:                labelUUID,
			Domains:             fqdns,
			ForceHTTPS:          p.Settings.ForceHTTPSEnabled,
			OnlyPort:            onlyPort,
			ServiceLabels:       labels,
			GzipEnabled:         p.Settings.GzipEnabled,
			StripprefixEnabled:  p.Settings.StripprefixEnabled,
			ServiceName:         serviceName,
			Image:               image,
			RedirectDirection:   redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: domainPortOverrides,
			PermanentRedirect:   p.Settings.PermanentRedirectEnabled,
		}
		caddy := CaddyLabels{
			UUID:                labelUUID,
			Network:             labelNetwork,
			Domains:             fqdns,
			ForceHTTPS:          p.Settings.ForceHTTPSEnabled,
			OnlyPort:            onlyPort,
			ServiceLabels:       labels,
			GzipEnabled:         p.Settings.GzipEnabled,
			StripprefixEnabled:  p.Settings.StripprefixEnabled,
			ServiceName:         serviceName,
			RedirectDirection:   redirect,
			NoindexDomains:      noindexDomains,
			DomainPortOverrides: domainPortOverrides,
			IsTrafficAnalytics:  p.Server != nil && p.Server.Settings.IsTrafficAnalyticsEnabl,
		}
		if p.Server != nil {
			traefik.CertificateResolver = p.Server.CertificateResolver(p.Settings.TraefikCertificateResolver)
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

	payload := map[string]any{}
	for key, value := range service {
		payload[key] = value
	}
	delete(payload, "exclude_from_hc")
	payload["container_name"] = containerName
	payload["restart"] = restart
	payload["labels"] = labels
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
		merged.merge(serviceNameEnvironments)
		payload["environment"] = keyValuesMap(merged)
	}
	if logging != nil && truthy(logging) {
		payload["logging"] = logging
	}
	if p.PullRequestID != 0 && p.renamesPreviewComposeServices() {
		dependsOn = p07PreviewDependsOn(dependsOn, p.PullRequestID)
	}
	if hasEntries(dependsOn) {
		payload["depends_on"] = dependsOn
	}
	payload["env_file"] = composeEnvFilesWithCoolifyEnv(service["env_file"])

	if deepGet(service, "build") != nil && deepGet(service, "image") == nil && p.Commit != nil {
		tag := *p.Commit
		if len(tag) > 128 {
			tag = tag[:128]
		}
		if p.PullRequestID != 0 {
			tag = "pr-" + strconv.Itoa(p.PullRequestID)
		}
		payload["image"] = p.UUID + "_" + serviceName + ":" + tag
	}

	return payload, nil
}

// serviceLabels reads the labels of a service in file order, as "$key=$value"
// strings.
func (p *ApplicationParser) serviceLabels(serviceName string, service map[string]any) []string {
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

// containerBaseName is generateApplicationContainerName().
func (p *ApplicationParser) containerBaseName() string {
	name := p.UUID
	if p.Settings.ConsistentContainerName && p.Settings.CustomInternalName != "" {
		name = p.Settings.CustomInternalName
	}
	if p.PullRequestID != 0 {
		return name + "-pr-" + strconv.Itoa(p.PullRequestID)
	}
	if p.Settings.ConsistentContainerName {
		return name
	}
	prefix := p.UUID
	if p.Settings.CustomContainerNamePrefix != "" {
		prefix = p.Settings.CustomContainerNamePrefix
	}

	return prefix + "-" + p.Timestamp
}

// currentPreview is the preview this parse writes for.
// isPublicPullRequest tells if this parse deploys a preview whose pull request
// came from a fork.
func (p *ApplicationParser) isPublicPullRequest() bool {
	return p.PullRequestID != 0 && p.PublicPullRequest
}

func (p *ApplicationParser) currentPreview() *ApplicationPreview {
	if preview, ok := p.Previews[p.PullRequestID]; ok {
		return preview
	}

	return nil
}

// p07DomainList splits a recorded domain list into its entries.
func p07DomainList(fqdns *string) []string {
	if fqdns == nil || *fqdns == "" {
		return nil
	}
	list := []string{}
	for _, domain := range strings.Split(*fqdns, ",") {
		if trimmed := strings.TrimSpace(domain); trimmed != "" {
			list = append(list, trimmed)
		}
	}

	return list
}

// p07PreviewDependsOn suffixes the services of a preview that renames them.
func p07PreviewDependsOn(dependsOn any, pullRequestID int) any {
	switch value := dependsOn.(type) {
	case []any:
		list := make([]any, 0, len(value))
		for _, dependency := range value {
			list = append(list, p07AddPreviewSuffix(str(dependency), pullRequestID))
		}

		return list
	case map[string]any:
		renamed := make(map[string]any, len(value))
		for name, condition := range value {
			renamed[p07AddPreviewSuffix(name, pullRequestID)] = condition
		}

		return renamed
	default:
		return dependsOn
	}
}
