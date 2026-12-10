package services

// A-12b: the compose parse behind POST /services and the compose reparse of
// PATCH /services/{uuid}. The parser itself is P-06; this file writes its
// result the way app/Models/Service::parse() and serviceParser() do: the
// deployed compose, one row per container, the environment variables, the
// volumes, and the parts the compose no longer uses.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/compose"
	"app/internal/database"
	"app/internal/envvars"
	"app/models"
)

// a12bParseTarget is the service row the parse writes and the parts and
// environment variables that it reads.
type a12bParseTarget struct {
	ServiceID    int64
	Applications []models.ServiceApplication
	Databases    []models.ServiceDatabase
	Variables    []models.EnvironmentVariable
}

// a12bParseService is Service::parse(): it parses docker_compose_raw and stores
// the deployed compose, the parts, the environment variables and the volumes of
// the service, then marks the parts the compose no longer uses.
func a12bParseService(ctx context.Context, service *models.Service) error {
	if strings.TrimSpace(service.DockerComposeRaw) == "" {
		return nil
	}

	target, err := a12bLoadParseTarget(ctx, service.ID)
	if err != nil {
		return err
	}
	server, err := a12bServiceServer(ctx, service)
	if err != nil {
		return err
	}
	projectName, environmentName, err := a12bServiceNames(ctx, service)
	if err != nil {
		return err
	}

	document, err := compose.ParseComposeDocument(service.DockerComposeRaw)
	if err != nil {
		return nil
	}

	parser := a12bBuildParser(ctx, service, server, projectName, environmentName, target)
	parsed, err := parser.Parse()
	if err != nil {
		return fmt.Errorf("parse the compose file of service %s: %w", service.UUID, err)
	}

	// A part reads its uuid and its stored settings while the compose is
	// parsed, so the row of a part the compose adds has to exist first: create
	// it, then parse again with the row in hand.
	created, err := a12bCreateMissingParts(ctx, target, parser, document.ServiceKeys)
	if err != nil {
		return err
	}
	if created {
		target, err = a12bLoadParseTarget(ctx, service.ID)
		if err != nil {
			return err
		}
		parser = a12bBuildParser(ctx, service, server, projectName, environmentName, target)
		parsed, err = parser.Parse()
		if err != nil {
			return fmt.Errorf("parse the compose file of service %s: %w", service.UUID, err)
		}
	}

	used, err := a12bPersistParts(ctx, target, parser, document.ServiceKeys)
	if err != nil {
		return err
	}
	if err := a12bMarkRemovedParts(ctx, target, used); err != nil {
		return err
	}
	if err := a12bPersistVariables(ctx, service, parser, target.Variables); err != nil {
		return err
	}
	if err := a12bPersistVolumes(ctx, target, parser, document.ServiceKeys); err != nil {
		return err
	}

	values := db.Values{}
	if len(parsed) > 0 {
		rendered, err := a12bComposeYAML(parsed, document.ServiceKeys)
		if err != nil {
			return fmt.Errorf("render the compose file of service %s: %w", service.UUID, err)
		}
		values["docker_compose"] = rendered
	}
	if parser.DockerComposeRaw != service.DockerComposeRaw {
		values["docker_compose_raw"] = parser.DockerComposeRaw
	}
	if len(values) > 0 {
		if err := model.Update(ctx, service, values); err != nil {
			return fmt.Errorf("store the parsed compose of service %s: %w", service.UUID, err)
		}
	}

	return nil
}

// a12bLoadParseTarget loads the parts and the environment variables of a
// service, as the parser reads them from the relationships.
func a12bLoadParseTarget(ctx context.Context, serviceID int64) (*a12bParseTarget, error) {
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", serviceID).WhereNull("deleted_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of service %d: %w", serviceID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", serviceID).WhereNull("deleted_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of service %d: %w", serviceID, err)
	}
	serviceMorph := models.ServiceMorphName
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", serviceMorph).
		WhereEq("resourceable_id", serviceID).
		OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of service %d: %w", serviceID, err)
	}

	return &a12bParseTarget{
		ServiceID:    serviceID,
		Applications: applications,
		Databases:    databases,
		Variables:    variables,
	}, nil
}

// a12bBuildParser fills the compose parser with the stored parts, environment
// variables and settings of a service.
func a12bBuildParser(ctx context.Context, service *models.Service, server *models.Server, projectName, environmentName string, target *a12bParseTarget) *compose.ServiceParser {
	parser := compose.NewServiceParser(
		service.UUID,
		service.Name,
		service.DockerComposeRaw,
		a12bComposeServer(server),
		projectName,
		environmentName,
	)
	parser.ComposeParsingVersion = a12bParsingVersion(service.ComposeParsingVersion)
	parser.ServiceType = service.ServiceType
	parser.P08Templates = a12bServiceTemplatePorts(ctx)
	parser.EscapeContainerLabels = service.IsContainerLabelEscapeEnabled
	parser.IncludeCoolifyDefault = service.IncludeCoolifyDefaultVariables
	for _, variable := range target.Variables {
		parser.SetEnvironmentVariable(variable.Key, a12bStoredVariableValue(&variable), variable.IsRequired)
	}
	for index := range target.Applications {
		application := &target.Applications[index]
		part := parser.AddApplication(application.Name, application.IsMigrated)
		a12bSeedApplication(part, application)
	}
	for index := range target.Databases {
		databasePart := &target.Databases[index]
		part := parser.AddDatabase(databasePart.Name, databasePart.IsMigrated)
		a12bSeedDatabase(part, databasePart)
	}

	return parser
}

// a12bCreateMissingParts creates a row for every compose service that has no
// part yet, with the type the parser resolved. It reports whether it created
// one.
func a12bCreateMissingParts(ctx context.Context, target *a12bParseTarget, parser *compose.ServiceParser, order []string) (bool, error) {
	created := false
	for _, name := range order {
		if a12bApplicationByName(target, name) != nil || a12bDatabaseByName(target, name) != nil {
			continue
		}
		if _, ok := parser.Application(name); ok {
			row := &models.ServiceApplication{Name: name, ServiceID: target.ServiceID}
			if err := model.Create(ctx, row); err != nil {
				return false, fmt.Errorf("create the application part %s: %w", name, err)
			}
			target.Applications = append(target.Applications, *row)
			created = true

			continue
		}
		if _, ok := parser.Database(name); ok {
			row := &models.ServiceDatabase{Name: name, ServiceID: target.ServiceID}
			if err := model.Create(ctx, row); err != nil {
				return false, fmt.Errorf("create the database part %s: %w", name, err)
			}
			target.Databases = append(target.Databases, *row)
			created = true
		}
	}

	return created, nil
}

// a12bSeedApplication gives the parser the stored settings of a part, so a
// reparse keeps its domain, proxy flags and restart settings.
func a12bSeedApplication(part *compose.Application, row *models.ServiceApplication) {
	part.UUID = row.UUID
	part.FQDN = row.FQDN
	part.IsMigrated = row.IsMigrated
	part.IsGzipEnabled = row.IsGzipEnabled
	part.IsStripprefixEnabled = row.IsStripprefixEnabled
	part.IsForceHTTPSEnabled = row.IsForceHTTPSEnabled
	part.IsPermanentRedirectEnabled = row.IsPermanentRedirectEnabled
	part.IsLogDrainEnabled = row.IsLogDrainEnabled
	part.ExcludeFromStatus = row.ExcludeFromStatus
	part.Redirect = row.Redirect
	if row.TraefikCertificateResolver != nil {
		part.TraefikCertificateResolver = *row.TraefikCertificateResolver
	}
	if row.NoindexDomains != nil {
		part.NoindexDomains = row.NoindexDomains.V
	}
	part.DomainPortOverrides = row.DomainPortOverrideMap()
}

// a12bSeedDatabase gives the parser the stored settings of a database part.
func a12bSeedDatabase(part *compose.Database, row *models.ServiceDatabase) {
	part.UUID = row.UUID
	part.IsMigrated = row.IsMigrated
	part.IsGzipEnabled = row.IsGzipEnabled
	part.IsStripprefixEnabled = row.IsStripprefixEnabled
	part.IsLogDrainEnabled = row.IsLogDrainEnabled
	part.ExcludeFromStatus = row.ExcludeFromStatus
}

// a12bPersistParts writes the parts that the compose uses, and returns their
// rows so the caller can mark the parts it no longer uses.
func a12bPersistParts(ctx context.Context, target *a12bParseTarget, parser *compose.ServiceParser, order []string) (map[int64]bool, error) {
	used := map[int64]bool{}
	for _, name := range order {
		if application, ok := parser.Application(name); ok {
			row, err := a12bSaveApplication(ctx, target, application)
			if err != nil {
				return nil, err
			}
			used[row.ID] = true

			continue
		}
		if databasePart, ok := parser.Database(name); ok {
			row, err := a12bSaveDatabase(ctx, target, databasePart)
			if err != nil {
				return nil, err
			}
			used[row.ID] = true
		}
	}

	return used, nil
}

// a12bSaveApplication stores one application part. PHP saves the image, the
// ports, the generated domain and the excluded flag of a part; its other
// settings stay as they are.
func a12bSaveApplication(ctx context.Context, target *a12bParseTarget, part *compose.Application) (*models.ServiceApplication, error) {
	row := a12bApplicationByName(target, part.Name)
	if row == nil {
		row = &models.ServiceApplication{Name: part.Name, ServiceID: target.ServiceID}
		if err := model.Create(ctx, row); err != nil {
			return nil, fmt.Errorf("create the application part %s: %w", part.Name, err)
		}
		target.Applications = append(target.Applications, *row)
	}

	values := db.Values{}
	if part.Image != nil && (row.Image == nil || *row.Image != *part.Image) {
		values["image"] = *part.Image
	}
	values["ports"] = a12bStringPointerValue(part.Ports)
	if row.FQDN == nil && part.FQDN != nil {
		values["fqdn"] = *part.FQDN
	}
	if part.ExcludeFromStatus && !row.ExcludeFromStatus {
		values["exclude_from_status"] = true
	}
	if part.IsGzipEnabled == false && row.IsGzipEnabled {
		values["is_gzip_enabled"] = false
	}
	if len(values) > 0 {
		if err := model.Update(ctx, row, values); err != nil {
			return nil, fmt.Errorf("update the application part %s: %w", part.Name, err)
		}
	}

	return row, nil
}

// a12bSaveDatabase stores one database part.
func a12bSaveDatabase(ctx context.Context, target *a12bParseTarget, part *compose.Database) (*models.ServiceDatabase, error) {
	row := a12bDatabaseByName(target, part.Name)
	if row == nil {
		row = &models.ServiceDatabase{Name: part.Name, ServiceID: target.ServiceID}
		if err := model.Create(ctx, row); err != nil {
			return nil, fmt.Errorf("create the database part %s: %w", part.Name, err)
		}
		target.Databases = append(target.Databases, *row)
	}

	values := db.Values{}
	if part.Image != nil && (row.Image == nil || *row.Image != *part.Image) {
		values["image"] = *part.Image
	}
	values["ports"] = a12bStringPointerValue(part.Ports)
	if part.ExcludeFromStatus && !row.ExcludeFromStatus {
		values["exclude_from_status"] = true
	}
	if len(values) > 0 {
		if err := model.Update(ctx, row, values); err != nil {
			return nil, fmt.Errorf("update the database part %s: %w", part.Name, err)
		}
	}

	return row, nil
}

// a12bMarkRemovedParts is markServicePartsRemovedFromCompose(): a part whose
// name the compose no longer uses is marked, so the status ignores it and the
// user can delete it.
func a12bMarkRemovedParts(ctx context.Context, target *a12bParseTarget, used map[int64]bool) error {
	if len(used) == 0 {
		return nil
	}
	for _, application := range target.Applications {
		removed := !used[application.ID]
		if removed == application.IsRemovedFromCompose {
			continue
		}
		if err := model.Update(ctx, &application, db.Values{"is_removed_from_compose": removed}); err != nil {
			return fmt.Errorf("mark the application part %s of service %d: %w", application.Name, application.ServiceID, err)
		}
	}
	for _, databasePart := range target.Databases {
		removed := !used[databasePart.ID]
		if removed == databasePart.IsRemovedFromCompose {
			continue
		}
		if err := model.Update(ctx, &databasePart, db.Values{"is_removed_from_compose": removed}); err != nil {
			return fmt.Errorf("mark the database part %s of service %d: %w", databasePart.Name, databasePart.ServiceID, err)
		}
	}

	return nil
}

// a12bPersistVariables stores the environment variables of the parser, and
// drops the keys a parser bug left behind, as serviceParser() does.
func a12bPersistVariables(ctx context.Context, service *models.Service, parser *compose.ServiceParser, stored []models.EnvironmentVariable) error {
	if _, err := db.Table("environment_variables").
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", service.ID).
		WhereRaw("(key like '$%' or key like '%}')").
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the corrupted environment variables of service %s: %w", service.UUID, err)
	}

	existing := make(map[string]*models.EnvironmentVariable, len(stored))
	for index := range stored {
		variable := &stored[index]
		existing[variable.Key] = variable
	}

	for _, key := range parser.EnvironmentVariableKeysSorted() {
		parsed, _ := parser.EnvironmentVariable(key)
		if parsed == nil {
			continue
		}
		if row, ok := existing[key]; ok {
			values := db.Values{"is_required": parsed.IsRequired}
			if !a12bSameValue(row.Value, parsed.Value) {
				if parsed.Value == nil {
					values["value"] = nil
				} else {
					values["value"] = *parsed.Value
				}
			}
			if err := model.Update(ctx, row, values); err != nil {
				return fmt.Errorf("update the environment variable %s of service %s: %w", key, service.UUID, err)
			}

			continue
		}
		id := service.ID
		morph := models.ServiceMorphName
		row := &models.EnvironmentVariable{
			Key:              key,
			IsRequired:       parsed.IsRequired,
			ResourceableType: &morph,
			ResourceableID:   &id,
		}
		if parsed.Value != nil {
			value := a12bEncryptedValue(parsed.Value)
			row.Value = &value
		}
		if err := model.Create(ctx, row); err != nil {
			return fmt.Errorf("create the environment variable %s of service %s: %w", key, service.UUID, err)
		}
		existing[key] = row
	}

	return nil
}

// a12bPersistVolumes stores the volumes that the parser mounted on a part.
func a12bPersistVolumes(ctx context.Context, target *a12bParseTarget, parser *compose.ServiceParser, order []string) error {
	for _, name := range order {
		if application, ok := parser.Application(name); ok {
			row := a12bApplicationByName(target, name)
			if row == nil {
				continue
			}
			if err := a12bSaveVolumes(ctx, row.ID, models.ServiceApplicationMorphName, application.PersistentStorages, application.FileStorages); err != nil {
				return err
			}

			continue
		}
		if databasePart, ok := parser.Database(name); ok {
			row := a12bDatabaseByName(target, name)
			if row == nil {
				continue
			}
			if err := a12bSaveVolumes(ctx, row.ID, models.ServiceDatabaseMorphName, databasePart.PersistentStorages, databasePart.FileStorages); err != nil {
				return err
			}
		}
	}

	return nil
}

// a12bSaveVolumes is the updateOrCreate() of the parser for the persistent and
// file volumes of one part.
func a12bSaveVolumes(ctx context.Context, partID int64, morph string, persistent []*compose.PersistentStorage, files []*compose.FileStorage) error {
	for _, storage := range persistent {
		resourceType := morph
		resourceID := partID
		volume, _, err := model.FirstOrCreate[models.LocalPersistentVolume](ctx,
			db.Values{"name": storage.Name, "resource_id": partID, "resource_type": morph},
			db.Values{
				"name":          storage.Name,
				"mount_path":    storage.MountPath,
				"resource_id":   resourceID,
				"resource_type": resourceType,
			})
		if err != nil {
			return fmt.Errorf("store the persistent volume %s: %w", storage.Name, err)
		}
		if volume.MountPath != storage.MountPath {
			if err := model.Update(ctx, &volume, db.Values{"mount_path": storage.MountPath}); err != nil {
				return fmt.Errorf("update the persistent volume %s: %w", storage.Name, err)
			}
		}
	}

	for _, storage := range files {
		resourceType := morph
		resourceID := partID
		file, _, err := model.FirstOrCreate[models.LocalFileVolume](ctx,
			db.Values{"fs_path": storage.FSPath, "mount_path": storage.MountPath, "resource_id": partID, "resource_type": morph},
			db.Values{
				"fs_path":       storage.FSPath,
				"mount_path":    storage.MountPath,
				"is_directory":  storage.IsDirectory,
				"resource_id":   resourceID,
				"resource_type": resourceType,
			})
		if err != nil {
			return fmt.Errorf("store the file volume %s: %w", storage.FSPath, err)
		}
		if storage.Content != nil && !a12bSameEncrypted(file.Content, storage.Content) {
			if err := model.Update(ctx, &file, db.Values{"content": *storage.Content, "is_directory": storage.IsDirectory}); err != nil {
				return fmt.Errorf("update the file volume %s: %w", storage.FSPath, err)
			}
		}
	}

	return nil
}

// a12bComposeServer is the parser view of the server a service runs on.
func a12bComposeServer(server *models.Server) *compose.Server {
	if server == nil {
		return nil
	}
	settings := compose.ServerSettings{}
	if server.Settings != nil {
		stored := server.Settings
		if stored.WildcardDomain != nil {
			settings.WildcardDomain = *stored.WildcardDomain
		}
		settings.GenerateExactLabels = stored.GenerateExactLabels
		settings.IsTrafficAnalyticsEnabl = stored.IsTrafficAnalyticsEnabled
		if stored.TraefikCertificateResolver != nil {
			settings.TraefikCertificateResol = *stored.TraefikCertificateResolver
		}
		settings.IsLogdrainCloudwatch = stored.IsLogdrainCloudwatchEnabled
		settings.IsLogdrainNewrelic = stored.IsLogdrainNewrelicEnabled
		settings.IsLogdrainAxiom = stored.IsLogdrainAxiomEnabled
		settings.IsLogdrainCustom = stored.IsLogdrainCustomEnabled
		if stored.LogdrainCloudwatchRegion != nil {
			settings.LogdrainCloudwatchRegion = *stored.LogdrainCloudwatchRegion
		}
		if stored.LogdrainCloudwatchGroup != nil {
			settings.LogdrainCloudwatchGroup = *stored.LogdrainCloudwatchGroup
		}
		if stored.LogdrainCloudwatchStreamPrefix != nil {
			settings.LogdrainCloudwatchPrefix = *stored.LogdrainCloudwatchStreamPrefix
		}
	}

	return &compose.Server{IP: server.IP, Proxy: string(server.ProxyType()), Settings: settings}
}

// a12bServiceServer loads the server of a service with the settings the parser
// reads.
func a12bServiceServer(ctx context.Context, service *models.Service) (*models.Server, error) {
	if service.ServerID == nil {
		return nil, nil
	}
	server, err := model.Query[models.Server]().With("settings").Find(ctx, *service.ServerID)
	if err != nil {
		return nil, fmt.Errorf("load the server %d of service %s: %w", *service.ServerID, service.UUID, err)
	}

	return &server, nil
}

// a12bServiceNames returns the project and environment names that the parser
// writes into the container labels.
func a12bServiceNames(ctx context.Context, service *models.Service) (string, string, error) {
	environment, err := model.Query[models.Environment]().With("project").Find(ctx, service.EnvironmentID)
	if err != nil {
		return "", "", fmt.Errorf("load the environment %d of service %s: %w", service.EnvironmentID, service.UUID, err)
	}
	projectName := ""
	if environment.Project != nil {
		projectName = environment.Project.Name
	}

	return projectName, environment.Name, nil
}

// a12bComposeYAML renders the parse result the way Symfony's Yaml::dump writes
// it: the fixed section order, the compose service order, two-space indent.
func a12bComposeYAML(value map[string]any, serviceOrder []string) (string, error) {
	ordered := make(database.OrderedMap, 0, 5)
	for _, section := range []string{"services", "volumes", "networks", "configs", "secrets"} {
		raw, exists := value[section]
		if !exists {
			continue
		}
		var sectionValue any = a12bOrdered(raw)
		if section == "services" {
			if services, isMap := raw.(map[string]any); isMap {
				sectionValue = a12bOrderedServices(services, serviceOrder)
			}
		}
		ordered = append(ordered, database.Entry{Key: section, Value: sectionValue})
	}

	content, err := database.DumpYAML(ordered, 2, 10)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(content, "\n"), nil
}

// a12bOrderedServices keeps the compose order of the services.
func a12bOrderedServices(services map[string]any, order []string) database.OrderedMap {
	ordered := make(database.OrderedMap, 0, len(services))
	seen := make(map[string]bool, len(services))
	for _, name := range order {
		service, exists := services[name]
		if !exists || seen[name] {
			continue
		}
		ordered = append(ordered, database.Entry{Key: name, Value: a12bOrdered(service)})
		seen[name] = true
	}
	outer := make([]string, 0, len(services))
	for name := range services {
		if !seen[name] {
			outer = append(outer, name)
		}
	}
	sort.Strings(outer)
	for _, name := range outer {
		ordered = append(ordered, database.Entry{Key: name, Value: a12bOrdered(services[name])})
	}

	return ordered
}

// a12bOrdered converts the parser maps and lists to the ordered values that the
// YAML dumper writes.
func a12bOrdered(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		ordered := make(database.OrderedMap, 0, len(keys))
		for _, key := range keys {
			ordered = append(ordered, database.Entry{Key: key, Value: a12bOrdered(typed[key])})
		}

		return ordered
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
	case []any:
		list := make([]any, len(typed))
		for index, item := range typed {
			list[index] = a12bOrdered(item)
		}

		return list
	case []string:
		list := make([]any, len(typed))
		for index, item := range typed {
			list[index] = item
		}

		return list
	}

	return value
}

// a12bParsingVersion reads the stored compose parsing version, falling back to
// the version that a new service records.
func a12bParsingVersion(stored string) int {
	version := 0
	if _, err := fmt.Sscanf(stored, "%d", &version); err != nil || version == 0 {
		return 5
	}

	return version
}

// a12bApplicationByName finds the loaded application part with this name.
func a12bApplicationByName(target *a12bParseTarget, name string) *models.ServiceApplication {
	for index := range target.Applications {
		if target.Applications[index].Name == name {
			return &target.Applications[index]
		}
	}

	return nil
}

// a12bDatabaseByName finds the loaded database part with this name.
func a12bDatabaseByName(target *a12bParseTarget, name string) *models.ServiceDatabase {
	for index := range target.Databases {
		if target.Databases[index].Name == name {
			return &target.Databases[index]
		}
	}

	return nil
}

// a12bStoredVariableValue is the plain value of a stored variable, nil when
// the row has none.
func a12bStoredVariableValue(variable *models.EnvironmentVariable) *string {
	if variable.Value == nil {
		return nil
	}
	plain := variable.PlainValue()

	return &plain
}

// a12bEncryptedValue prepares a parsed value for the value column of a new row.
func a12bEncryptedValue(value *string) crypt.Encrypted[string] {
	if value == nil {
		return crypt.NewEncrypted("")
	}

	return crypt.NewEncrypted(*value)
}

func a12bStringPointerValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func a12bSameValue(stored *crypt.Encrypted[string], value *string) bool {
	if stored == nil || value == nil {
		return stored == nil && value == nil
	}

	return stored.Value == *value
}

func a12bSameEncrypted(stored *crypt.Encrypted[string], value *string) bool {
	if stored == nil || value == nil {
		return stored == nil && value == nil
	}

	return stored.Value == *value
}

// a12bServiceTemplatePorts is get_service_templates(), reduced to the port that
// the parser reads for a one-click template.
func a12bServiceTemplatePorts(ctx context.Context) compose.P08ServiceTemplates {
	path, ok := a12bServiceTemplatesPath(ctx)
	if !ok {
		return compose.P08ServiceTemplates{}
	}
	templates, err := compose.LoadP08ServiceTemplates(path)
	if err != nil {
		return compose.P08ServiceTemplates{}
	}

	return templates
}

// a12bGenerateEnvValue is generateEnvValue(): the value of a SERVICE_* magic
// variable of a template env file.
func a12bGenerateEnvValue(command string) (string, bool) {
	value, ok, err := envvars.Generate(command, envvars.Options{})
	if err != nil || !ok {
		return "", false
	}

	return value, true
}
