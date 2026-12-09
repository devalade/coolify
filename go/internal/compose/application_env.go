package compose

import (
	"regexp"
	"strings"
)

// processEnvironment is the normal (non-magic) environment pass of
// applicationParser(): it creates the variables a value references and the
// variables a bare reference declares.
func (p *ApplicationParser) processEnvironment(environment *keyValues, allMagic map[string]bool, passthrough []string, keepsApplicationRows bool) {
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

	isPullRequestMagic := func(key string) bool {
		return p.PullRequestID != 0 && allMagic[key]
	}
	applicationVariable := func(key string, value *string, isRequired bool) *EnvVar {
		if keepsApplicationRows {
			if variable, ok := p.ProductionVariables[key]; ok {
				return variable
			}

			return nil
		}

		return p.FirstOrCreateProductionVariable(key, value, isRequired)
	}

	for _, key := range normal.order {
		valueAny := normal.values[key]
		value := str(valueAny)
		originalValue := value
		parsedValue := replaceVariables(value)

		if value == "" && containsString(passthrough, key) && !isCoolifyProvidedVariable(key) {
			applicationVariable(key, nil, false)

			continue
		}

		for _, reference := range extractEnvironmentReferences(value) {
			if strings.HasPrefix(reference, "SERVICE_") || isCoolifyProvidedVariable(reference) {
				continue
			}
			variable := applicationVariable(reference, nil, false)
			required := dockerComposeEnvironmentVariableIsRequired(p.DockerComposeRaw, reference)
			if variable != nil && !keepsApplicationRows && variable.IsRequired != required {
				variable.IsRequired = required
			}
		}

		if strings.HasPrefix(value, "$SERVICE_") {
			applicationVariable(key, stringPointer(value), false)

			continue
		}

		if !strings.HasPrefix(value, "$") || composeValueReferencesCoolifyProvidedVariable(value) {
			continue
		}

		if key == parsedValue {
			// A simple reference keeps the ${VAR} form; Compose resolves it
			// from the deployment .env file.
			applicationVariable(key, nil, false)

			continue
		}

		content, _, _, ok := extractBalancedBraceContent(value, 0)
		if ok {
			variable, operator, defaultValue, hasOperator := splitOnOperatorOutsideNested(content)
			if hasOperator {
				isRequired := strings.Contains(operator, "?")
				var valuePointer *string
				if !isRequired {
					valuePointer = &defaultValue
				}
				if !isPullRequestMagic(variable) {
					applicationVariable(variable, valuePointer, isRequired)
				}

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
						if !strings.HasPrefix(name, "SERVICE_URL_") && !strings.HasPrefix(name, "SERVICE_FQDN_") && !isPullRequestMagic(name) {
							if nestedSplit {
								valueCopy := nestedDefault
								applicationVariable(nestedVariable, &valueCopy, false)
							} else {
								applicationVariable(nestedContent, nil, false)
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

			if !isPullRequestMagic(content) {
				applicationVariable(content, nil, false)
			}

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
			variable := applicationVariable(parsedKey, nil, false)
			if variable != nil {
				environment.put(parsedKey, stringValue(variable.Value))

				continue
			}
			environment.put(parsedKey, nil)

			continue
		}

		valueCopy := fallback
		applicationVariable(key, &valueCopy, isRequired)
	}
}

// finalEnvironment is the environment of the deployable compose file: the
// SERVICE_FQDN_ declarations are left out, an empty value may read the saved
// row, and shared variable references are resolved.
func (p *ApplicationParser) finalEnvironment(environment *keyValues) *keyValues {
	final := newKeyValues()
	for _, key := range environment.order {
		if strings.HasPrefix(key, "SERVICE_FQDN_") {
			continue
		}
		value := environment.values[key]
		text, isText := value.(string)
		isFromDatabase := false
		if value == nil {
			// A null stays null: the variable is not set in the container.
		} else if isText && text == "" && !(p.PullRequestID != 0 && strings.HasPrefix(key, "SERVICE_URL_")) {
			var row *EnvVar
			if p.PullRequestID != 0 {
				row = p.PreviewVariables[key]
			} else {
				row = p.ProductionVariables[key]
			}
			if row != nil && row.Value != nil && *row.Value != "" {
				value = *row.Value
				isFromDatabase = true
			}
		}

		if text, ok := value.(string); ok && strings.Contains(text, "{{") && (isFromDatabase || !p.isPublicPullRequest()) {
			value = p.resolveSharedEnvironmentVariables(text)
		}
		final.put(key, value)
	}

	return final
}

// resolveSharedEnvironmentVariables replaces {{type.KEY}} references with the
// shared values of the project.
func (p *ApplicationParser) resolveSharedEnvironmentVariables(value string) string {
	return (&ServiceParser{SharedVariables: p.SharedVariables}).resolveSharedEnvironmentVariables(value)
}

// syncComposeServiceURLVariables is syncComposeServiceUrlVariables(): the
// stored SERVICE_URL_/SERVICE_FQDN_ variables of a compose service follow its
// domain.
func (p *ApplicationParser) syncComposeServiceURLVariables(serviceEnvKey string, urlValue *string, host *string) {
	if urlValue != nil {
		p.setProductionValue("SERVICE_URL_"+serviceEnvKey, urlValue)
		p.setProductionValue("SERVICE_FQDN_"+serviceEnvKey, host)
	}

	pattern := regexp.MustCompile(`^SERVICE_(URL|FQDN)_` + regexp.QuoteMeta(serviceEnvKey) + `(?:_(\d+))?$`)
	for key := range p.ProductionVariables {
		match := pattern.FindStringSubmatch(key)
		if match == nil {
			continue
		}
		value := urlValue
		if match[1] == "FQDN" {
			value = host
		}
		if value != nil && match[2] != "" {
			withPort := *value + ":" + match[2]
			value = &withPort
		}
		p.setProductionValue(key, value)
	}
}

// setProductionValue updates the value of a production variable and keeps its
// required flag, as updateOrCreate() with only a value.
func (p *ApplicationParser) setProductionValue(key string, value *string) {
	if variable, ok := p.ProductionVariables[key]; ok {
		variable.Value = value

		return
	}
	p.ProductionVariables[key] = &EnvVar{Key: key, Value: value}
}

// coolifyDefaultEnvironmentVariables is coolifyDefaultEnvironmentVariables() for
// an application.
func (p *ApplicationParser) coolifyDefaultEnvironmentVariables(defined map[string]bool) map[string]string {
	values := map[string]string{}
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
