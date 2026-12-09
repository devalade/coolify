package compose

import (
	"regexp"
	"strings"
)

// parseVolumes handles the volumes of one compose service: it creates the file
// and volume storages, renames the volumes, and returns the parsed volume list.
func (p *ApplicationParser) parseVolumes(service map[string]any, topLevel map[string]any, previewOwnVolumes map[string]bool) ([]any, error) {
	entries := asList(service["volumes"])
	if len(entries) == 0 {
		return nil, nil
	}
	topLevelVolumes := asMap(topLevel["volumes"])
	mainDirectory := baseConfigurationDir + "/applications/" + p.UUID
	result := make([]any, 0, len(entries))
	var variables map[string]string

	for _, entry := range entries {
		var volumeType string
		var source, target *string
		var content any
		var isDirectory *bool
		var parsed parsedVolume

		switch volume := entry.(type) {
		case string:
			var entryVariables map[string]string
			if strings.Contains(volume, "${") {
				if variables == nil {
					variables = p.volumeSourceVariables()
				}
				entryVariables = variables
			}
			keepsSavedVolume := p.keepSavedNamedVolume(volume)
			if keepsSavedVolume {
				entryVariables = nil
			}
			parsedVolume, err := parseDockerVolumeString(volume, entryVariables)
			if err != nil {
				return nil, err
			}
			parsed = parsedVolume
			source = parsed.Source
			target = parsed.Target
			found := p.findLocalFileVolume(source, target, &volume, false, mainDirectory)
			if source != nil && isLocalVolumeSource(*source) {
				volumeType = "bind"
				if found != nil {
					content = stringValue(found.Content)
					value := found.IsDirectory
					isDirectory = &value
				} else {
					value := true
					isDirectory = &value
				}
			} else {
				volumeType = "volume"
			}

		case map[string]any:
			volumeType = deepGetString(entry, "type")
			sourceText := deepGetString(entry, "source")
			if sourceText != "" {
				source = &sourceText
			}
			targetText := deepGetString(entry, "target")
			if targetText != "" {
				target = &targetText
			}
			content = volume["content"]
			if raw, exists := volume["is_directory"]; exists {
				value := truthy(raw)
				isDirectory = &value
			} else if raw, exists := volume["isDirectory"]; exists {
				value := truthy(raw)
				isDirectory = &value
			}

			if source != nil && *source != "" {
				if err := validateComposeArrayVolumeSource(*source); err != nil {
					return nil, err
				}
				if volumeType == "bind" {
					resolved := p.resolveLongBindSource(*source)
					source = &resolved
				}
			}
			if err := validateComposeContentVolumeSource(volume); err != nil {
				return nil, err
			}
			if target != nil && *target != "" {
				if err := validateShellSafePath(*target, "volume target"); err != nil {
					return nil, err
				}
			}

			found := p.findLocalFileVolume(source, target, nil, volumeType == "bind", mainDirectory)
			if found != nil {
				content = stringValue(found.Content)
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
					entry = composeLongBindVolume(asMap(entry), *source)
				}
			default:
				resolved, err := resolveComposeBindSource(*source, mainDirectory, foundFSPath(p.findStorageByMountPath(target)))
				if err != nil {
					return nil, err
				}
				source = &resolved
				storedSource := resolved
				// The file storage keeps the application path; a preview
				// deployment mounts its own copy next to it.
				if p.PullRequestID != 0 {
					suffixed := p07AddPreviewSuffix(resolved, p.PullRequestID)
					source = &suffixed
				}
				if !composeBindKeepsMissingHostPath(entry) {
					p.storeFileStorage(*target, storedSource, content, isDirectory)
				}
				if _, ok := entry.(string); ok {
					rebuilt := *source + ":" + *target
					if parsed.Mode != nil && *parsed.Mode != "" {
						rebuilt += ":" + *parsed.Mode
					}
					entry = rebuilt
				} else {
					entry = composeLongBindVolume(asMap(entry), *source)
				}
			}
		} else if volumeType == "volume" && source != nil {
			declaration := topLevelVolumes[*source]
			if p.PullRequestID == 0 {
				if p.useExternalVolumeAsWritten(topLevelVolumes, *source) || p.isNetworkVolume(declaration) {
					result = append(result, entry)

					continue
				}
			}
			isPreviewOwnVolume := p.PullRequestID != 0 && (p.isNetworkVolume(declaration) || p.isExternalVolume(*source, topLevelVolumes))
			if isPreviewOwnVolume {
				previewOwnVolumes[*source] = true
			}
			name := p.UUID + "_" + p07Slug(*source)
			if p.PullRequestID != 0 {
				name = p07AddPreviewSuffix(name, p.PullRequestID)
			}
			if text, ok := entry.(string); ok {
				parsedVolume, err := parseDockerVolumeString(text, nil)
				if err != nil {
					return nil, err
				}
				targetText := ""
				if parsedVolume.Target != nil {
					targetText = *parsedVolume.Target
				}
				rebuilt := name + ":" + targetText
				if parsedVolume.Mode != nil && *parsedVolume.Mode != "" {
					rebuilt += ":" + *parsedVolume.Mode
				}
				entry = rebuilt
				target = &targetText
			} else {
				deepSet(asMap(entry), []string{"source"}, name)
			}
			mountPath := ""
			if target != nil {
				mountPath = *target
			}
			p.addPersistentStorage(&PersistentStorage{Name: name, MountPath: mountPath})
			if isPreviewOwnVolume {
				topLevelVolumes[name] = map[string]any{"name": name}
			} else {
				topLevelVolumes[name] = p07ComposeRenamedVolumeDeclarationFor(declaration, name, p.PullRequestID != 0)
			}
			topLevel["volumes"] = topLevelVolumes
		}

		result = append(result, entry)
	}

	return result, nil
}

// addPersistentStorage stores a Docker volume of the application, keyed by its
// name.
func (p *ApplicationParser) addPersistentStorage(storage *PersistentStorage) {
	for _, candidate := range p.PersistentStorages {
		if candidate.Name == storage.Name {
			candidate.MountPath = storage.MountPath

			return
		}
	}
	p.PersistentStorages = append(p.PersistentStorages, storage)
}

// storeFileStorage writes the file storage of a bind, keyed by its host path
// and mount path as LocalFileVolume::updateOrCreate() does.
func (p *ApplicationParser) storeFileStorage(mountPath string, fsPath string, content any, isDirectory *bool) {
	for _, storage := range p.FileStorages {
		if storage.MountPath == mountPath && storage.FSPath == fsPath {
			storage.Content = stringPointer(content)
			if isDirectory != nil {
				storage.IsDirectory = *isDirectory
			}

			return
		}
	}
	storage := &FileStorage{FSPath: fsPath, MountPath: mountPath, Content: stringPointer(content)}
	if isDirectory != nil {
		storage.IsDirectory = *isDirectory
	}
	p.FileStorages = append(p.FileStorages, storage)
}

// findStorageByMountPath returns the one storage of a mount path.
func (p *ApplicationParser) findStorageByMountPath(target *string) *FileStorage {
	if target == nil {
		return nil
	}
	for _, storage := range p.FileStorages {
		if storage.MountPath == *target {
			return storage
		}
	}

	return nil
}

// findLocalFileVolume is findLocalFileVolumeConfig() for an application.
func (p *ApplicationParser) findLocalFileVolume(source *string, target *string, volume *string, isLongFormBind bool, mainDirectory string) *FileStorage {
	if target == nil {
		return nil
	}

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
		for _, storage := range p.FileStorages {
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

// volumeSourceVariables are the plain values that a volume source can resolve
// through the .env file of the deployment.
func (p *ApplicationParser) volumeSourceVariables() map[string]string {
	rows := p.ProductionVariables
	if p.PullRequestID != 0 {
		rows = p.PreviewVariables
	}
	variables := map[string]string{}
	for key, variable := range rows {
		if variable.Value == nil || *variable.Value == "" || strings.Contains(*variable.Value, "$") {
			continue
		}
		variables[key] = *variable.Value
	}

	return variables
}

// resolveLongBindSource is resolveComposeLongBindSource() for an application.
func (p *ApplicationParser) resolveLongBindSource(source string) string {
	match := regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*):-[^}]*\}$`).FindStringSubmatch(source)
	if match == nil {
		return resolveVolumeSourceVariables(source, nil)
	}
	rows := p.ProductionVariables
	if p.PullRequestID != 0 {
		rows = p.PreviewVariables
	}
	value := ""
	if variable, ok := rows[match[1]]; ok && variable.Value != nil {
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

// keepSavedNamedVolume is keepSavedComposeNamedVolume(): a short-syntax volume
// that an older parser saved as a Docker volume stays that volume.
func (p *ApplicationParser) keepSavedNamedVolume(volume string) bool {
	name := p07ComposeShortVolumeSavedName(volume, p.UUID)
	if name == nil {
		return false
	}
	for _, storage := range p.PersistentStorages {
		if storage.Name == *name {
			return true
		}
	}

	return false
}

// useExternalVolumeAsWritten is useComposeExternalVolumeAsWritten(): a
// production parse uses an external volume as written.
func (p *ApplicationParser) useExternalVolumeAsWritten(topLevelVolumes map[string]any, source string) bool {
	if !p.isExternalVolume(source, topLevelVolumes) {
		return false
	}
	legacyName := p.UUID + "_" + p07Slug(source)
	if legacyName == source {
		return true
	}
	for _, storage := range p.PersistentStorages {
		if storage.Name == legacyName {
			return false
		}
	}

	return true
}

// isExternalVolume is composeExternalVolumeDeclaration() != nil.
func (p *ApplicationParser) isExternalVolume(source string, topLevelVolumes map[string]any) bool {
	declaration, exists := topLevelVolumes[source]
	if !exists || !isComposeExternalVolume(declaration) {
		return false
	}

	return validateComposeExternalVolume(source, asMap(declaration)) == nil
}

// isNetworkVolume tells if a volume declaration binds a network file system.
func (p *ApplicationParser) isNetworkVolume(declaration any) bool {
	driverType := deepGetString(declaration, "driver_opts", "type")

	return driverType == "cifs" || driverType == "nfs"
}

// p07ComposeShortVolumeSavedName is composeShortVolumeSavedName().
func p07ComposeShortVolumeSavedName(volume string, uuid string) *string {
	if !strings.Contains(volume, "${") {
		return nil
	}
	parsed, err := parseDockerVolumeString(volume, nil)
	if err != nil || parsed.Source == nil || isLocalVolumeSource(*parsed.Source) {
		return nil
	}
	name := uuid + "_" + p07Slug(*parsed.Source)

	return &name
}

// p07ComposeRenamedVolumeDeclarationFor is composeRenamedVolumeDeclarationFor()
// without a saved storage. A preview volume drops driver options that name a
// host device, so it does not mount the data of production.
func p07ComposeRenamedVolumeDeclarationFor(declaration any, name string, isPreview bool) map[string]any {
	renamed := composeRenamedVolumeDeclaration(declaration, name)
	if isPreview && filled(deepGet(renamed, "driver_opts", "device")) && deepGetString(renamed, "driver_opts", "type") != "tmpfs" {
		delete(renamed, "driver_opts")
	}

	return renamed
}
