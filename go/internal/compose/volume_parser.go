package compose

import (
	"fmt"
	"regexp"
	"strings"
)

// parseVolumes handles the volumes of one service: it creates the file and
// volume storages, renames the volumes, and returns the parsed volume list.
func (p *ServiceParser) parseVolumes(serviceName string, service map[string]any, topLevel map[string]any, application *Application, database *Database) ([]any, error) {
	volumes := asList(service["volumes"])
	if len(volumes) == 0 {
		return nil, nil
	}
	topLevelVolumes := asMap(topLevel["volumes"])
	mainDirectory := baseConfigurationDir + "/services/" + p.UUID
	result := make([]any, 0, len(volumes))

	var variables map[string]string

	for _, entry := range volumes {
		var volumeType string
		var source, target *string
		var content any
		var isDirectory *bool
		var parsed parsedVolume

		switch volume := entry.(type) {
		case string:
			if strings.Contains(volume, "${") {
				if variables == nil {
					variables = p.composeVolumeSourceVariables()
				}
			}
			parsedVolume, err := parseDockerVolumeString(volume, variables)
			if err != nil {
				return nil, err
			}
			parsed = parsedVolume
			source = parsed.Source
			target = parsed.Target
			found := p.findLocalFileVolumeConfig(application, database, source, target, &volume, false)
			if source != nil && isLocalVolumeSource(*source) {
				volumeType = "bind"
				if found != nil {
					content = found.Content
					if found.IsDirectory {
						value := true
						isDirectory = &value
					} else {
						value := false
						isDirectory = &value
					}
				} else {
					value := true
					isDirectory = &value
				}
			} else {
				volumeType = "volume"
			}

		case map[string]any:
			mapping := entry.(map[string]any)
			volumeType = deepGetString(mapping, "type")
			sourceText := deepGetString(mapping, "source")
			if sourceText != "" {
				source = &sourceText
			}
			targetText := deepGetString(volume, "target")
			if targetText != "" {
				target = &targetText
			}
			content = mapping["content"]
			if raw, exists := mapping["is_directory"]; exists {
				value := truthy(raw)
				isDirectory = &value
			} else if raw, exists := mapping["isDirectory"]; exists {
				value := truthy(raw)
				isDirectory = &value
			}

			if source != nil && *source != "" {
				if err := validateComposeArrayVolumeSource(*source); err != nil {
					return nil, err
				}
				if volumeType == "bind" {
					resolved := p.resolveComposeLongBindSource(*source)
					source = &resolved
				}
			}
			if err := validateComposeContentVolumeSource(mapping); err != nil {
				return nil, err
			}
			if target != nil && *target != "" {
				if err := validateShellSafePath(*target, "volume target"); err != nil {
					return nil, err
				}
			}

			found := p.findLocalFileVolumeConfig(application, database, source, target, nil, volumeType == "bind")
			if found != nil {
				content = found.Content
				value := found.IsDirectory
				isDirectory = &value
			} else if isDirectory == nil {
				value := content == nil
				isDirectory = &value
			}

		default:
			result = append(result, entry)

			continue
		}

		if volumeType == "bind" && source != nil {
			switch *source {
			case "/var/run/docker.sock", "/tmp", "/tmp/":
				if _, ok := entry.(string); !ok {
					entry = composeLongBindVolume(entry.(map[string]any), *source)
				}
			default:
				renamed := p.findRenamedFileStorage(application, database, target)
				if renamed != nil {
					content = renamed.Content
					value := renamed.IsDirectory
					isDirectory = &value
				}
				resolved, err := resolveComposeBindSource(*source, mainDirectory, foundFSPath(renamed))
				if err != nil {
					return nil, err
				}
				source = &resolved
				if !composeBindKeepsMissingHostPath(entry) {
					storage := findFileStorage(application, database, *target)
					if storage == nil {
						storage = &FileStorage{MountPath: *target}
						addFileStorage(application, database, storage)
					}
					storage.FSPath = *source
					storage.Content = stringPointer(content)
					if isDirectory != nil {
						storage.IsDirectory = *isDirectory
					}
				}
				if _, ok := entry.(string); ok {
					rebuilt := *source + ":" + *target
					if parsed.Mode != nil && *parsed.Mode != "" {
						rebuilt += ":" + *parsed.Mode
					}
					entry = rebuilt
				} else {
					entry = composeLongBindVolume(entry.(map[string]any), *source)
				}
			}
		} else if volumeType == "volume" && source != nil {
			if p.useExternalVolumeAsWritten(topLevelVolumes, *source) {
				result = append(result, entry)

				continue
			}
			declaration := topLevelVolumes[*source]
			if deepGetString(declaration, "driver_opts", "type") == "cifs" || deepGetString(declaration, "driver_opts", "type") == "nfs" {
				result = append(result, entry)

				continue
			}
			name := p.UUID + "_" + p08VolumeSlug(*source)
			if text, ok := entry.(string); ok {
				parsed, err := parseDockerVolumeString(text, nil)
				if err != nil {
					return nil, err
				}
				targetText := ""
				if parsed.Target != nil {
					targetText = *parsed.Target
				}
				rebuilt := name + ":" + targetText
				if parsed.Mode != nil && *parsed.Mode != "" {
					rebuilt += ":" + *parsed.Mode
				}
				entry = rebuilt
				target = &targetText
			} else {
				mapping := entry.(map[string]any)
				deepSet(mapping, []string{"source"}, name)
			}
			mountPath := ""
			if target != nil {
				mountPath = *target
			}
			addPersistentStorage(application, database, &PersistentStorage{Name: name, MountPath: mountPath})
			topLevelVolumes[name] = composeRenamedVolumeDeclaration(declaration, name)
			topLevel["volumes"] = topLevelVolumes
		}

		result = append(result, entry)
	}

	return result, nil
}

func stringPointer(value any) *string {
	switch v := value.(type) {
	case string:
		return &v
	case *string:
		return v
	default:
		return nil
	}
}

func foundFSPath(storage *FileStorage) *string {
	if storage == nil {
		return nil
	}

	return &storage.FSPath
}

// findLocalFileVolumeConfig is findLocalFileVolumeConfig().
func (p *ServiceParser) findLocalFileVolumeConfig(application *Application, database *Database, source *string, target *string, volume *string, isLongFormBind bool) *FileStorage {
	if target == nil {
		return nil
	}
	mainDirectory := baseConfigurationDir + "/services/" + p.UUID

	candidates := []string{}
	if source != nil {
		candidates = append(candidates, *source)
	}
	if volume != nil && strings.Contains(*volume, "${") {
		if parsed, err := parseDockerVolumeString(*volume, nil); err == nil && parsed.Source != nil && (source == nil || *parsed.Source != *source) {
			candidates = append(candidates, *parsed.Source)
		}
	}

	for _, candidate := range candidates {
		if !isLongFormBind && !isLocalVolumeSource(candidate) {
			continue
		}
		for _, storage := range partFileStorages(application, database) {
			if storage.MountPath != *target {
				continue
			}
			expected, err := resolveComposeBindSource(candidate, mainDirectory, &storage.FSPath)
			if err != nil {
				continue
			}
			if storage.FSPath == expected || regexp.MustCompile(`^`+regexp.QuoteMeta(expected)+`-pr-\d+$`).MatchString(storage.FSPath) {
				return storage
			}
		}
	}

	return nil
}

// findRenamedFileStorage is findRenamedComposeFileStorage(): the one storage at
// a mount path that no volume of the compose file uses.
func (p *ServiceParser) findRenamedFileStorage(application *Application, database *Database, target *string) *FileStorage {
	if target == nil {
		return nil
	}
	unused := []*FileStorage{}
	for _, storage := range partFileStorages(application, database) {
		if storage.MountPath == *target && !storage.IsHostFile {
			unused = append(unused, storage)
		}
	}
	if len(unused) != 1 {
		return nil
	}

	return unused[0]
}

// resolveComposeLongBindSource is resolveComposeLongBindSource().
func (p *ServiceParser) resolveComposeLongBindSource(source string) string {
	match := regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*):-[^}]*\}$`).FindStringSubmatch(source)
	if match == nil {
		return resolveVolumeSourceVariables(source, nil)
	}
	var value string
	if variable, ok := p.EnvironmentVariables[match[1]]; ok && variable.Value != nil {
		value = *variable.Value
	}
	if value == "" {
		return resolveVolumeSourceVariables(source, nil)
	}
	if strings.Contains(value, "$") {
		return source
	}
	if err := validateShellSafePath(value, "volume source"); err != nil {
		return source
	}

	return value
}

// validateComposeArrayVolumeSource is validateComposeArrayVolumeSource().
func validateComposeArrayVolumeSource(source string) error {
	if regexp.MustCompile(`[\x00-\x1F\x7F]`).MatchString(source) {
		return fmt.Errorf("Invalid Docker volume definition (array syntax): Invalid volume source: contains a control character. Please use safe path names without shell metacharacters.")
	}
	if regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}[/\w.\-]*$`).MatchString(source) {
		return nil
	}
	if match := regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*:-([^}]*)\}$`).FindStringSubmatch(source); match != nil {
		if err := validateShellSafePath(match[1], "volume source"); err != nil {
			return fmt.Errorf("Invalid Docker volume definition (array syntax): %s Please use safe path names without shell metacharacters.", err.Error())
		}

		return nil
	}
	if err := validateShellSafePath(source, "volume source"); err != nil {
		return fmt.Errorf("Invalid Docker volume definition (array syntax): %s Please use safe path names without shell metacharacters.", err.Error())
	}

	return nil
}

// validateComposeContentVolumeSource is validateComposeContentVolumeSource().
func validateComposeContentVolumeSource(volume map[string]any) error {
	if _, hasContent := volume["content"]; !hasContent {
		return nil
	}
	if deepGetString(volume, "type") != "bind" {
		return nil
	}
	source, ok := volume["source"].(string)
	if !ok || strings.TrimSpace(source) == "" {
		return fmt.Errorf("Invalid Docker volume definition (array syntax): A bind volume with content needs a source path.")
	}

	return validateComposeArrayVolumeSource(source)
}

// isComposeExternalVolume is isComposeExternalVolume().
func isComposeExternalVolume(declaration any) bool {
	mapping, ok := declaration.(map[string]any)
	if !ok {
		return false
	}
	external, exists := mapping["external"]
	if !exists {
		return false
	}
	switch value := external.(type) {
	case map[string]any:
		return true
	case bool:
		return value
	case string:
		return value != "" && value != "0" && value != "false" && value != "no"
	default:
		return truthy(value)
	}
}

// useExternalVolumeAsWritten is useComposeExternalVolumeAsWritten(): an external
// volume gets no storage row, so Coolify never removes it.
func (p *ServiceParser) useExternalVolumeAsWritten(topLevelVolumes map[string]any, source string) bool {
	declaration, exists := topLevelVolumes[source]
	if !exists || !isComposeExternalVolume(declaration) {
		return false
	}
	if err := validateComposeExternalVolume(source, asMap(declaration)); err != nil {
		return false
	}
	// A storage entry with the name the parser gave an external volume before
	// Coolify used external volumes as written would keep that name. The parser
	// state has no such storage, so the volume is always used as written.
	return true
}

// composeRenamedVolumeDeclaration is composeRenamedVolumeDeclaration().
func composeRenamedVolumeDeclaration(declaration any, name string) map[string]any {
	renamed := map[string]any{}
	if mapping, ok := declaration.(map[string]any); ok {
		for key, value := range mapping {
			renamed[key] = value
		}
	}
	delete(renamed, "external")
	delete(renamed, "name")
	renamed["name"] = name

	return renamed
}

// validateComposeExternalVolume is validateComposeExternalVolume().
func validateComposeExternalVolume(key string, declaration map[string]any) error {
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(key) {
		return fmt.Errorf("Invalid external Docker Compose volume. Volume names must start with an alphanumeric character and contain only alphanumeric characters, dots, hyphens, and underscores.")
	}
	names := []any{}
	if name, exists := declaration["name"]; exists {
		names = append(names, name)
	}
	if external, ok := declaration["external"].(map[string]any); ok {
		if name, exists := external["name"]; exists {
			names = append(names, name)
		}
	}
	for _, name := range names {
		text, ok := name.(string)
		if !ok || (!regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(text) && !isComposeVolumeNameWithVariables(text)) {
			return fmt.Errorf("Invalid external Docker Compose volume %s. The name must be a Docker volume name (alphanumeric characters, dots, hyphens, and underscores) and can contain variables such as ${NAME} or ${NAME:-default}.", key)
		}
	}

	return nil
}

// isComposeVolumeNameWithVariables is isComposeVolumeNameWithVariables().
func isComposeVolumeNameWithVariables(name string) bool {
	return strings.Contains(name, "$") && regexp.MustCompile(`^(?:[A-Za-z0-9._-]|\$[A-Za-z_][A-Za-z0-9_]*|\$\{[A-Za-z_][A-Za-z0-9_]*(?::?-[A-Za-z0-9._-]*)?\})+$`).MatchString(name)
}
