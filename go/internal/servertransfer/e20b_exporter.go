package servertransfer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// MaxProjectIconBytes is the largest project icon that travels in a bundle.
// Icons that Coolify stores are small JPEG files.
const MaxProjectIconBytes = 2 * 1024 * 1024

// ExporterOptions carries the instance facts that the bundle payload needs.
type ExporterOptions struct {
	// CoolifyVersion is the version of the exporting instance.
	CoolifyVersion string
	// AppName is config('app.name').
	AppName string
	// AppURL is config('app.url'), which stands in when the instance has no
	// FQDN.
	AppURL string
	// InstanceFQDN is instanceSettings()->fqdn, when it is set.
	InstanceFQDN string
	// InstanceID is config('app.id'), the id in a DNS ownership comment.
	InstanceID string
	// ExportedAt and ExportID stamp the bundle.
	ExportedAt time.Time
	ExportID   string
	// IncludeSensitive must be true: the bundle carries credentials.
	IncludeSensitive bool
	// IconContents reads the stored icon of a project. When it is nil, or it
	// fails, the icon is left out with a warning.
	IconContents func(models.Project) ([]byte, error)
}

// Exporter writes the bundle of a server transfer.
type Exporter struct {
	Options ExporterOptions
}

// NewExporter returns an exporter that writes bundles with options.
func NewExporter(options ExporterOptions) *Exporter {
	return &Exporter{Options: options}
}

// e20bExport is the state of one export.
type e20bExport struct {
	ctx      context.Context
	exporter *Exporter
	server   models.Server

	applications     []models.Application
	databases        []e20bDatabase
	services         []models.Service
	destinationUUIDs map[string]string

	warnings   []string
	leftOut    int
	runner     *models.GithubRunnerConfig
	projects   []models.Project
	dependency e20bDependencies
	managedDNS e20bManagedDNS
}

// e20bDatabase is one standalone database of the server, with the numbers that
// the payload reads without knowing its type.
type e20bDatabase struct {
	Model           models.Resource
	Class           string
	Morph           string
	UUID            string
	EnvironmentID   int64
	DestinationType string
	DestinationID   int64
}

// e20bDependencies are the credentials that the exported resources need.
type e20bDependencies struct {
	privateKeys        []models.PrivateKey
	githubApps         []models.GithubApp
	gitlabApps         []models.GitlabApp
	giteaApps          []models.GiteaApp
	s3Storages         []models.S3Storage
	cloudProviderToken []models.CloudProviderToken
}

// e20bManagedDNS is the managed DNS selection of the export.
type e20bManagedDNS struct {
	records     []models.ManagedDnsRecord
	resourceKey map[string]*e20bResourceRef
	warnings    []string
}

// e20bResourceRef is the kind and uuid of an exported resource.
type e20bResourceRef struct {
	kind string
	uuid string
}

// Export writes the bundle of the server. The caller supplies the bundle
// metadata in ExporterOptions.
func (e *Exporter) Export(ctx context.Context, serverID int64) (map[string]any, error) {
	if serverID == models.LocalhostServerID {
		return nil, errors.New("The Coolify host (localhost) cannot be transferred between instances.")
	}
	if !e.Options.IncludeSensitive {
		return nil, errors.New("Server transfer export requires sensitive data access (read:sensitive).")
	}

	server, err := model.Query[models.Server]().
		With("settings", "private_key", "standalone_dockers", "swarm_dockers", "ssl_certificates").
		Find(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", serverID, err)
	}

	export := &e20bExport{ctx: ctx, exporter: e, server: server}

	if err := export.checkPrivateKey(); err != nil {
		return nil, err
	}
	if err := export.loadResources(); err != nil {
		return nil, err
	}
	if err := export.checkAdditionalDestinations(); err != nil {
		return nil, err
	}
	if err := export.loadProjects(); err != nil {
		return nil, err
	}
	if err := export.loadDestinationUUIDs(); err != nil {
		return nil, err
	}
	export.runner, err = export.loadRunner()
	if err != nil {
		return nil, err
	}
	if export.dependency, err = export.collectDependencies(); err != nil {
		return nil, err
	}
	if export.managedDNS, err = export.collectManagedDNS(); err != nil {
		return nil, err
	}
	integrationTokens, err := export.collectIntegrationTokens()
	if err != nil {
		return nil, err
	}

	payload, err := export.payload(integrationTokens)
	if err != nil {
		return nil, err
	}

	return e20bJSONRoundTrip(WrapBundle(payload, e.Options.CoolifyVersion, e.Options.ExportedAt, e.Options.ExportID))
}

// loadResources loads the applications, databases and services of the server.
func (x *e20bExport) loadResources() error {
	standaloneIDs, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", x.server.ID).
		Pluck[int64](x.ctx, "id")
	if err != nil {
		return fmt.Errorf("load destinations of server %d: %w", x.server.ID, err)
	}
	swarmIDs, err := model.Query[models.SwarmDocker]().
		WhereEq("server_id", x.server.ID).
		Pluck[int64](x.ctx, "id")
	if err != nil {
		return fmt.Errorf("load swarm destinations of server %d: %w", x.server.ID, err)
	}

	applications, err := x.loadApplications(standaloneIDs, swarmIDs)
	if err != nil {
		return err
	}
	x.applications = applications

	x.databases, err = x.loadDatabases(standaloneIDs, swarmIDs)
	if err != nil {
		return err
	}

	x.services, err = e20bList(x.ctx, model.Query[models.Service]().
		WhereEq("server_id", x.server.ID).
		With("applications", "databases").
		OrderBy("id"))
	if err != nil {
		return fmt.Errorf("load services of server %d: %w", x.server.ID, err)
	}

	return nil
}

// loadApplications loads the primary applications and the applications that use
// this server as an additional destination, each once.
func (x *e20bExport) loadApplications(standaloneIDs, swarmIDs []int64) ([]models.Application, error) {
	var primary []models.Application
	if len(standaloneIDs) > 0 || len(swarmIDs) > 0 {
		rows, err := e20bList(x.ctx, model.Query[models.Application]().
			With("settings").
			WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
				return q.WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
					return q.WhereEq("destination_type", models.StandaloneDockerMorphName).WhereIn("destination_id", standaloneIDs)
				}).OrWhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
					return q.WhereEq("destination_type", models.SwarmDockerMorphName).WhereIn("destination_id", swarmIDs)
				})
			}).
			OrderBy("id"))
		if err != nil {
			return nil, fmt.Errorf("load applications of server %d: %w", x.server.ID, err)
		}
		primary = rows
	}

	additionalIDs, err := db.Table("additional_destinations").
		Where("server_id", "=", x.server.ID).
		OrderBy("application_id").
		Pluck[int64](x.ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("load additional destinations of server %d: %w", x.server.ID, err)
	}
	if len(additionalIDs) == 0 {
		return primary, nil
	}

	seen := map[int64]bool{}
	for _, application := range primary {
		seen[application.ID] = true
	}
	missing := make([]int64, 0, len(additionalIDs))
	for _, id := range additionalIDs {
		if !seen[id] {
			missing = append(missing, id)
			seen[id] = true
		}
	}
	if len(missing) == 0 {
		return primary, nil
	}

	additional, err := e20bList(x.ctx, model.Query[models.Application]().With("settings").WhereIn("id", missing).OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load additional applications of server %d: %w", x.server.ID, err)
	}

	return append(primary, additional...), nil
}

// loadDatabases loads every standalone database whose destination is on the
// server, in the order of Server::databases().
func (x *e20bExport) loadDatabases(standaloneIDs, swarmIDs []int64) ([]e20bDatabase, error) {
	var databases []e20bDatabase

	type loader struct {
		run func() ([]e20bDatabase, error)
	}
	loaders := []loader{
		{func() ([]e20bDatabase, error) {
			rows, err := e20bDestinationDatabases[models.StandalonePostgresql](x.ctx, standaloneIDs, swarmIDs)
			if err != nil {
				return nil, err
			}
			filtered := make([]e20bDatabase, 0, len(rows))
			for _, row := range rows {
				if row.Model.ResourceKey() == 0 {
					continue // the instance database stays with this instance
				}
				filtered = append(filtered, row)
			}

			return filtered, nil
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneRedis](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneMongodb](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneMysql](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneMariadb](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneKeydb](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneDragonfly](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneClickhouse](x.ctx, standaloneIDs, swarmIDs)
		}},
		{func() ([]e20bDatabase, error) {
			return e20bDestinationDatabases[models.StandaloneSqlite](x.ctx, standaloneIDs, swarmIDs)
		}},
	}

	for _, databaseLoader := range loaders {
		rows, err := databaseLoader.run()
		if err != nil {
			return nil, err
		}
		databases = append(databases, rows...)
	}

	return databases, nil
}

// e20bDestinationDatabases loads the rows of one standalone database table that
// run on a destination of the server.
func e20bDestinationDatabases[T any](ctx context.Context, standaloneIDs, swarmIDs []int64) ([]e20bDatabase, error) {
	if len(standaloneIDs) == 0 && len(swarmIDs) == 0 {
		return nil, nil
	}

	rows, err := e20bList(ctx, model.Query[T]().
		WhereGroup(func(q *model.Builder[T]) *model.Builder[T] {
			return q.WhereGroup(func(q *model.Builder[T]) *model.Builder[T] {
				return q.WhereEq("destination_type", models.StandaloneDockerMorphName).WhereIn("destination_id", standaloneIDs)
			}).OrWhereGroup(func(q *model.Builder[T]) *model.Builder[T] {
				return q.WhereEq("destination_type", models.SwarmDockerMorphName).WhereIn("destination_id", swarmIDs)
			})
		}).
		OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load standalone databases: %w", err)
	}

	databases := make([]e20bDatabase, 0, len(rows))
	for i := range rows {
		resource, ok := any(&rows[i]).(models.Resource)
		if !ok {
			continue
		}
		node := e20bDatabase{
			Model:         resource,
			Class:         reflect.TypeOf(rows[i]).Name(),
			Morph:         resource.MorphName(),
			UUID:          resource.ResourceUUID(),
			EnvironmentID: resource.ResourceEnvironmentID(),
		}
		value := reflect.ValueOf(rows[i])
		if field := value.FieldByName("DestinationType"); field.IsValid() {
			if text, isString := e20bValue(field).(string); isString {
				node.DestinationType = text
			}
		}
		if field := value.FieldByName("DestinationID"); field.IsValid() {
			switch number := e20bValue(field).(type) {
			case int64:
				node.DestinationID = number
			case int:
				node.DestinationID = int64(number)
			}
		}
		databases = append(databases, node)
	}

	return databases, nil
}

// checkPrivateKey refuses a server whose private key is missing, belongs to
// another team, or cannot be decrypted.
func (x *e20bExport) checkPrivateKey() error {
	key := x.server.PrivateKey
	if key == nil {
		return errors.New("Server has no private key to export.")
	}
	if key.TeamID != x.server.TeamID {
		return errors.New("The server private key does not belong to the server team. Select a private key of this team first.")
	}
	if key.PrivateKey == nil || key.PrivateKey.Value == "" {
		return fmt.Errorf(
			"Cannot decrypt private key %q (uuid=%s). This instance APP_KEY does not match the key that encrypted the data (common after regenerating .dev-instances/*.env). Restore the original APP_KEY or re-save the private key material.",
			key.Name, key.UUID,
		)
	}

	return nil
}

// checkAdditionalDestinations refuses a server whose applications deploy to a
// second destination, because the bundle is per server.
func (x *e20bExport) checkAdditionalDestinations() error {
	involvesServer, err := e20bHasTableRow(x.ctx, "additional_destinations", map[string]any{"server_id": x.server.ID})
	if err != nil {
		return fmt.Errorf("check additional destinations of server %d: %w", x.server.ID, err)
	}
	ids := make([]int64, 0, len(x.applications))
	for _, application := range x.applications {
		ids = append(ids, application.ID)
	}
	involvesApps := false
	if len(ids) > 0 {
		involvesApps, err = db.Table("additional_destinations").WhereIn("application_id", ids).Exists(x.ctx)
		if err != nil {
			return fmt.Errorf("check additional destinations of applications: %w", err)
		}
	}
	if involvesServer || involvesApps {
		return errors.New("This server cannot be transferred because one or more applications use additional destinations (multi-server / multi-destination deploy). Remove all additional destinations from those applications, then retry the export.")
	}

	return nil
}

// loadProjects loads the projects that hold the resources of the server, and
// refuses a resource of another team's project.
func (x *e20bExport) loadProjects() error {
	environmentIDs := map[int64]bool{}
	for _, application := range x.applications {
		environmentIDs[application.EnvironmentID] = true
	}
	for _, database := range x.databases {
		environmentIDs[database.EnvironmentID] = true
	}
	for _, service := range x.services {
		environmentIDs[service.EnvironmentID] = true
	}
	ids := make([]int64, 0, len(environmentIDs))
	for id := range environmentIDs {
		if id != 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		x.projects = nil

		return nil
	}

	projectIDs, err := model.Query[models.Environment]().
		WhereIn("id", ids).
		Pluck[int64](x.ctx, "project_id")
	if err != nil {
		return fmt.Errorf("load projects of the resources: %w", err)
	}
	unique := map[int64]bool{}
	for _, id := range projectIDs {
		unique[id] = true
	}
	if len(unique) == 0 {
		x.projects = nil

		return nil
	}
	projectIDList := make([]int64, 0, len(unique))
	for id := range unique {
		projectIDList = append(projectIDList, id)
	}

	projects, err := e20bList(x.ctx, model.Query[models.Project]().
		WhereEq("team_id", x.server.TeamID).
		WhereIn("id", projectIDList).
		OrderBy("name"))
	if err != nil {
		return fmt.Errorf("load projects of the server: %w", err)
	}
	if len(projects) != len(projectIDList) {
		return errors.New("Some resources on this server belong to a project of another team. Move them to a project of this team first.")
	}
	x.projects = projects

	return nil
}

// loadDestinationUUIDs maps a destination key to its uuid.
func (x *e20bExport) loadDestinationUUIDs() error {
	x.destinationUUIDs = map[string]string{}
	for _, destination := range x.server.StandaloneDockers {
		x.destinationUUIDs[models.StandaloneDockerMorphName+":"+itoa64(destination.ID)] = destination.UUID
	}
	for _, destination := range x.server.SwarmDockers {
		x.destinationUUIDs[models.SwarmDockerMorphName+":"+itoa64(destination.ID)] = destination.UUID
	}

	return nil
}

// loadRunner returns the GitHub runner config of the server with its app.
func (x *e20bExport) loadRunner() (*models.GithubRunnerConfig, error) {
	runner, err := e20bFirst(x.ctx, model.Query[models.GithubRunnerConfig]().
		WhereEq("server_id", x.server.ID).
		With("github_app"))
	if err != nil {
		return nil, fmt.Errorf("load the runner config of server %d: %w", x.server.ID, err)
	}

	return runner, nil
}

// collectDependencies walks the resources and collects every credential they
// use.
func (x *e20bExport) collectDependencies() (e20bDependencies, error) {
	dependencies := e20bDependencies{}
	dependencies.privateKeys = append(dependencies.privateKeys, *x.server.PrivateKey)

	collectGithubApp := func(id int64) error {
		gh, err := e20bFirst(x.ctx, model.Query[models.GithubApp]().WhereEq("id", id))
		if err != nil {
			return err
		}
		if gh == nil || gh.IsSystemWide {
			return nil
		}
		if gh.TeamID != x.server.TeamID {
			return errors.New("A git source used on this server does not belong to the server team. Select a git source of this team first.")
		}
		dependencies.githubApps = e20bAppendOnce(dependencies.githubApps, *gh, func(a models.GithubApp) int64 { return a.ID })
		if gh.PrivateKeyID != nil {
			key, err := x.teamRecord("private_key", *gh.PrivateKeyID, "private key")
			if err != nil {
				return err
			}
			dependencies.privateKeys = e20bAppendOnce(dependencies.privateKeys, key, func(k models.PrivateKey) int64 { return k.ID })
		}

		return nil
	}

	if x.runner != nil {
		if err := collectGithubApp(x.runner.GithubAppID); err != nil {
			return dependencies, err
		}
	}

	for _, application := range x.applications {
		if application.PrivateKeyID != nil {
			key, err := x.teamRecord("private_key", *application.PrivateKeyID, "private key")
			if err != nil {
				return dependencies, err
			}
			dependencies.privateKeys = e20bAppendOnce(dependencies.privateKeys, key, func(k models.PrivateKey) int64 { return k.ID })
		}
		if application.SourceType == nil || application.SourceID == nil {
			continue
		}
		switch *application.SourceType {
		case models.GithubAppMorphName:
			if err := collectGithubApp(*application.SourceID); err != nil {
				return dependencies, err
			}
		case models.GitlabAppMorphName:
			app, err := e20bFirst(x.ctx, model.Query[models.GitlabApp]().WhereEq("id", *application.SourceID))
			if err != nil {
				return dependencies, err
			}
			if app == nil || app.IsSystemWide {
				continue
			}
			if app.TeamID != x.server.TeamID {
				return dependencies, errors.New("A git source used on this server does not belong to the server team. Select a git source of this team first.")
			}
			dependencies.gitlabApps = e20bAppendOnce(dependencies.gitlabApps, *app, func(a models.GitlabApp) int64 { return a.ID })
			if app.PrivateKeyID != nil {
				key, err := x.teamRecord("private_key", *app.PrivateKeyID, "private key")
				if err != nil {
					return dependencies, err
				}
				dependencies.privateKeys = e20bAppendOnce(dependencies.privateKeys, key, func(k models.PrivateKey) int64 { return k.ID })
			}
		case models.GiteaAppMorphName:
			app, err := e20bFirst(x.ctx, model.Query[models.GiteaApp]().WhereEq("id", *application.SourceID))
			if err != nil {
				return dependencies, err
			}
			if app == nil || app.IsSystemWide {
				continue
			}
			if app.TeamID != x.server.TeamID {
				return dependencies, errors.New("A git source used on this server does not belong to the server team. Select a git source of this team first.")
			}
			dependencies.giteaApps = e20bAppendOnce(dependencies.giteaApps, *app, func(a models.GiteaApp) int64 { return a.ID })
			if app.PrivateKeyID != nil {
				key, err := x.teamRecord("private_key", *app.PrivateKeyID, "private key")
				if err != nil {
					return dependencies, err
				}
				dependencies.privateKeys = e20bAppendOnce(dependencies.privateKeys, key, func(k models.PrivateKey) int64 { return k.ID })
			}
		}
	}

	storageIDs, err := x.collectS3StorageIDs()
	if err != nil {
		return dependencies, err
	}
	if len(storageIDs) > 0 {
		storages, err := e20bList(x.ctx, model.Query[models.S3Storage]().
			WhereEq("team_id", x.server.TeamID).
			WhereIn("id", storageIDs).
			OrderBy("id"))
		if err != nil {
			return dependencies, fmt.Errorf("load S3 storages of the server: %w", err)
		}
		if len(storages) != len(storageIDs) {
			return dependencies, errors.New("An S3 storage used by a backup on this server does not belong to the server team. Select an S3 storage of this team first.")
		}
		dependencies.s3Storages = storages
		for _, storage := range storages {
			if storage.PrivateKeyID == nil {
				continue
			}
			key, err := x.teamRecord("private_key", *storage.PrivateKeyID, "private key")
			if err != nil {
				return dependencies, err
			}
			dependencies.privateKeys = e20bAppendOnce(dependencies.privateKeys, key, func(k models.PrivateKey) int64 { return k.ID })
		}
	}

	if x.server.CloudProviderTokenID != nil {
		token, err := e20bFirst(x.ctx, model.Query[models.CloudProviderToken]().
			WhereEq("team_id", x.server.TeamID).
			WhereEq("id", *x.server.CloudProviderTokenID))
		if err != nil {
			return dependencies, err
		}
		if token == nil {
			return dependencies, errors.New("A cloud provider token used on this server does not belong to the server team. Select a cloud provider token of this team first.")
		}
		dependencies.cloudProviderToken = append(dependencies.cloudProviderToken, *token)
	}

	return dependencies, nil
}

// teamRecord loads a private key of the team without collecting it.
func (x *e20bExport) teamRecord(_ string, id int64, label string) (models.PrivateKey, error) {
	key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("team_id", x.server.TeamID).WhereEq("id", id))
	if err != nil {
		return models.PrivateKey{}, err
	}
	if key == nil {
		return models.PrivateKey{}, fmt.Errorf("A %s used on this server does not belong to the server team. Select a %s of this team first.", label, label)
	}

	return *key, nil
}

// collectS3StorageIDs gathers every backup storage of the resources, in the
// order that the PHP collector finds them.
func (x *e20bExport) collectS3StorageIDs() ([]int64, error) {
	ids := []int64{}

	addBackup := func(primary *int64, pivotIDs []int64) {
		if primary != nil {
			ids = append(ids, *primary)
		}
		ids = append(ids, pivotIDs...)
	}

	addStorage := func(morph string, id int64) error {
		volumes, err := e20bPersistentStoragesOf(x.ctx, morph, id)
		if err != nil {
			return err
		}
		for _, volume := range volumes {
			backups, err := e20bVolumeBackupsOfStorage(x.ctx, models.LocalPersistentVolumeMorphName, volume.ID)
			if err != nil {
				return err
			}
			for _, backup := range backups {
				addBackup(backup.S3StorageID, e20bVolumeStorageIDs(backup.S3Storages))
			}
		}
		files, err := e20bFileStoragesOf(x.ctx, morph, id)
		if err != nil {
			return err
		}
		for _, file := range files {
			backups, err := e20bVolumeBackupsOfStorage(x.ctx, models.LocalFileVolumeMorphName, file.ID)
			if err != nil {
				return err
			}
			for _, backup := range backups {
				addBackup(backup.S3StorageID, e20bVolumeStorageIDs(backup.S3Storages))
			}
		}

		return nil
	}

	for _, database := range x.databases {
		backups, err := e20bScheduledBackupsOf(x.ctx, database.Morph, database.Model.ResourceKey())
		if err != nil {
			return nil, err
		}
		for _, backup := range backups {
			addBackup(backup.S3StorageID, e20bDatabaseStorageIDs(backup.S3Storages))
		}
		if err := addStorage(database.Morph, database.Model.ResourceKey()); err != nil {
			return nil, err
		}
	}

	for _, application := range x.applications {
		if err := addStorage(application.MorphName(), application.ID); err != nil {
			return nil, err
		}
		previews, err := e20bList(x.ctx, model.Query[models.ApplicationPreview]().
			WhereEq("application_id", application.ID).
			OrderByDesc("pull_request_id"))
		if err != nil {
			return nil, err
		}
		for _, preview := range previews {
			if err := addStorage(models.ApplicationPreviewMorphName, preview.ID); err != nil {
				return nil, err
			}
		}
	}

	for _, service := range x.services {
		for _, application := range service.Applications {
			if err := addStorage(models.ServiceApplicationMorphName, application.ID); err != nil {
				return nil, err
			}
		}
		for _, database := range service.Databases {
			backups, err := e20bScheduledBackupsOf(x.ctx, models.ServiceDatabaseMorphName, database.ID)
			if err != nil {
				return nil, err
			}
			for _, backup := range backups {
				addBackup(backup.S3StorageID, e20bDatabaseStorageIDs(backup.S3Storages))
			}
			if err := addStorage(models.ServiceDatabaseMorphName, database.ID); err != nil {
				return nil, err
			}
		}
	}

	unique := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}

	return unique, nil
}

// e20bDatabaseStorageIDs reads the ids of the database backup storages.
func e20bDatabaseStorageIDs(rows []models.ScheduledDatabaseBackupS3Storage) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids
}

// e20bVolumeStorageIDs reads the ids of the volume backup storages.
func e20bVolumeStorageIDs(rows []models.ScheduledVolumeBackupS3Storage) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids
}

// collectManagedDNS selects the managed DNS records that only exported
// resources use.
func (x *e20bExport) collectManagedDNS() (e20bManagedDNS, error) {
	keys := map[string]*e20bResourceRef{
		models.ServerMorphName + ":" + itoa64(x.server.ID): {kind: "server", uuid: x.server.UUID},
	}
	for _, application := range x.applications {
		keys[application.MorphName()+":"+itoa64(application.ID)] = &e20bResourceRef{kind: "application", uuid: application.UUID}
		previews, err := e20bList(x.ctx, model.Query[models.ApplicationPreview]().
			WhereEq("application_id", application.ID).
			OrderBy("id"))
		if err != nil {
			return e20bManagedDNS{}, err
		}
		for _, preview := range previews {
			key := models.ApplicationPreviewMorphName + ":" + itoa64(preview.ID)
			if preview.DeletedAt != nil {
				keys[key] = nil
			} else {
				keys[key] = &e20bResourceRef{kind: "preview", uuid: preview.UUID}
			}
		}
	}
	for _, service := range x.services {
		for _, application := range service.Applications {
			keys[models.ServiceApplicationMorphName+":"+itoa64(application.ID)] = &e20bResourceRef{kind: "service_application", uuid: application.UUID}
		}
	}

	recordIDs, err := e20bRecordIDsForKeys(x.ctx, keys)
	if err != nil {
		return e20bManagedDNS{}, err
	}
	selected := e20bManagedDNS{resourceKey: keys}
	if len(recordIDs) == 0 {
		return selected, nil
	}

	records, err := e20bList(x.ctx, model.Query[models.ManagedDnsRecord]().
		WhereIn("id", recordIDs).
		With("references", "zone.integration_token", "integration_token").
		OrderBy("name"))
	if err != nil {
		return e20bManagedDNS{}, fmt.Errorf("load managed DNS records: %w", err)
	}

	for _, record := range records {
		if record.TeamID != x.server.TeamID ||
			record.IntegrationToken == nil || record.IntegrationToken.TeamID != x.server.TeamID ||
			record.Zone == nil || record.Zone.IntegrationToken == nil || record.Zone.IntegrationToken.TeamID != x.server.TeamID {
			selected.warnings = append(selected.warnings,
				"DNS record "+record.Name+" is not transferred, because its DNS provider token belongs to another team. The target instance does not manage it.")

			continue
		}
		shared := false
		live := false
		for _, reference := range record.References {
			key := reference.ResourceType + ":" + itoa64(reference.ResourceID)
			ref, present := keys[key]
			if !present {
				shared = true

				continue
			}
			if ref != nil {
				live = true
			}
		}
		if shared {
			selected.warnings = append(selected.warnings,
				"DNS record "+record.Name+" stays managed by this instance, because a resource that is not transferred also uses it. The target instance does not update or delete it.")

			continue
		}
		if live {
			selected.records = append(selected.records, record)
		}
	}

	return selected, nil
}

// e20bRecordIDsForKeys returns the managed DNS records that any of the keys
// references.
func e20bRecordIDsForKeys(ctx context.Context, keys map[string]*e20bResourceRef) ([]int64, error) {
	if len(keys) == 0 {
		return nil, nil
	}

	ids := []int64{}
	seen := map[int64]bool{}
	for key := range keys {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			continue
		}
		id, err := parseID(parts[1])
		if err != nil {
			continue
		}
		rows, err := db.Table("managed_dns_record_references").
			Where("resource_type", "=", parts[0]).
			Where("resource_id", "=", id).
			Pluck[int64](ctx, "managed_dns_record_id")
		if err != nil {
			return nil, err
		}
		for _, recordID := range rows {
			if !seen[recordID] {
				seen[recordID] = true
				ids = append(ids, recordID)
			}
		}
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	return ids, nil
}

// collectIntegrationTokens gathers the tokens of the tunnel, the secret manager
// links and the managed DNS records.
func (x *e20bExport) collectIntegrationTokens() ([]models.IntegrationToken, error) {
	ids := []int64{}
	seen := map[int64]bool{}
	add := func(id int64) {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	if x.server.Settings != nil && x.server.Settings.CloudflareTunnelIntegrationTokenID != nil {
		add(*x.server.Settings.CloudflareTunnelIntegrationTokenID)
	}
	for _, application := range x.applications {
		if err := x.addSecretManagerToken(application.MorphName(), application.ID, add); err != nil {
			return nil, err
		}
	}
	for _, database := range x.databases {
		if err := x.addSecretManagerToken(database.Morph, database.Model.ResourceKey(), add); err != nil {
			return nil, err
		}
	}
	for _, service := range x.services {
		if err := x.addSecretManagerToken(service.MorphName(), service.ID, add); err != nil {
			return nil, err
		}
	}
	for _, record := range x.managedDNS.records {
		add(record.IntegrationTokenID)
		if record.Zone != nil {
			add(record.Zone.IntegrationTokenID)
		}
	}

	tokens := make([]models.IntegrationToken, 0, len(ids))
	for _, id := range ids {
		token, err := e20bFirst(x.ctx, model.Query[models.IntegrationToken]().
			WhereEq("team_id", x.server.TeamID).
			WhereEq("id", id))
		if err != nil {
			return nil, err
		}
		if token == nil {
			return nil, errors.New("A integration token used on this server does not belong to the server team. Select a integration token of this team first.")
		}
		tokens = append(tokens, *token)
	}

	return tokens, nil
}

// addSecretManagerToken adds the token of the secret manager link of a
// resource, when it has one.
func (x *e20bExport) addSecretManagerToken(morph string, id int64, add func(int64)) error {
	link, err := e20bFirst(x.ctx, model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", id))
	if err != nil {
		return err
	}
	if link != nil {
		add(link.IntegrationTokenID)
	}

	return nil
}

// payload builds the wrapped payload of the bundle.
func (x *e20bExport) payload(integrationTokens []models.IntegrationToken) (map[string]any, error) {
	serverEnv, err := x.serverSharedEnvVars()
	if err != nil {
		return nil, err
	}
	projectPayloads, err := x.projectPayloads()
	if err != nil {
		return nil, err
	}

	warnings, err := x.buildWarnings()
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, x.managedDNS.warnings...)
	warnings = append(warnings, x.projectWarnings()...)
	teamWide, err := db.Table("image_scan_ignores").
		Where("team_id", "=", x.server.TeamID).
		WhereNull("resource_type").
		Exists(x.ctx)
	if err != nil {
		return nil, err
	}
	if teamWide {
		warnings = append(warnings, "Team-wide vulnerability ignores stay on this instance.")
	}
	if x.leftOut > 0 {
		plural := "links"
		verb := "are"
		if x.leftOut == 1 {
			plural = "link"
			verb = "is"
		}
		warnings = append(warnings, itoa64(int64(x.leftOut))+" "+plural+" between resources on the environment canvas "+verb+
			" not transferred, because one of the linked resources stays on this instance.")
	}

	checklist := x.postTransferChecklist()

	volumeBackups, err := x.exportVolumeBackups()
	if err != nil {
		return nil, err
	}
	sslCertificates, err := x.exportSSLCertificates()
	if err != nil {
		return nil, err
	}
	policies, err := x.exportImageScanPolicies()
	if err != nil {
		return nil, err
	}
	ignores, err := x.exportImageScanIgnores()
	if err != nil {
		return nil, err
	}
	teamEnv, err := x.referencedTeamSharedEnvVars(serverEnv, projectPayloads)
	if err != nil {
		return nil, err
	}

	destinationList := []any{}
	for _, destination := range x.server.StandaloneDockers {
		destinationList = append(destinationList, map[string]any{
			"uuid": destination.UUID, "name": destination.Name,
			"network": destination.Network, "type": "standalone",
		})
	}
	for _, destination := range x.server.SwarmDockers {
		destinationList = append(destinationList, map[string]any{
			"uuid": destination.UUID, "name": destination.Name,
			"network": destination.Network, "type": "swarm",
		})
	}

	payload := map[string]any{
		"source_instance": map[string]any{
			"url":  e20bSourceInstanceURL(x.exporter.Options),
			"name": x.exporter.Options.AppName,
		},
		"warnings":                e20bStringList(warnings),
		"post_transfer_checklist": e20bStringList(checklist),
		"private_key":             x.exportPrivateKey(*x.server.PrivateKey),
		"private_keys":            e20bMapList(x.dependency.privateKeys, x.exportPrivateKey),
		"github_apps":             e20bMapList(x.dependency.githubApps, x.exportGithubApp),
		"gitlab_apps":             e20bMapList(x.dependency.gitlabApps, x.exportGitlabApp),
		"gitea_apps":              e20bMapList(x.dependency.giteaApps, x.exportGiteaApp),
		"s3_storages":             e20bMapList(x.dependency.s3Storages, x.exportS3Storage),
		"cloud_provider_tokens":   e20bMapList(x.dependency.cloudProviderToken, x.exportCloudProviderToken),
		"integration_tokens":      e20bMapList(integrationTokens, x.exportIntegrationToken),
		"dns_zones":               x.exportDnsZones(),
		"managed_dns_records":     x.exportManagedDnsRecords(),
		"ssl_certificates":        sslCertificates,
		"image_scan_policies":     policies,
		"image_scan_ignores":      ignores,
		"volume_backups":          volumeBackups,
		"server":                  x.exportServer(),
		"destinations":            destinationList,
		"github_runner_config":    x.exportRunnerConfig(),
		"shared_environment_variables": map[string]any{
			"server": serverEnv,
			"team":   teamEnv,
		},
		"projects": projectPayloads,
	}

	return payload, nil
}

// projectWarnings collects the warnings that the project payloads added while
// they were built (an icon that cannot be read).
func (x *e20bExport) projectWarnings() []string {
	return x.warnings
}

// e20bJSONRoundTrip returns the bundle as JSON values, the way the importer
// reads it from a file: model pointers become their values and a decimal
// becomes a number. The exporter itself works with Go values so that a model
// field can be read without a copy.
func e20bJSONRoundTrip(bundle map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(bundle)
	if err != nil {
		return nil, fmt.Errorf("encode the bundle: %w", err)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode the bundle: %w", err)
	}

	return decoded, nil
}

// e20bMapList renders rows as a JSON list.
func e20bMapList[T any](rows []T, render func(T) map[string]any) []any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, render(row))
	}

	return out
}

// e20bSourceInstanceURL is instanceSettings()->fqdn ?: config('app.url'),
// without a trailing slash.
func e20bSourceInstanceURL(options ExporterOptions) string {
	url := options.InstanceFQDN
	if url == "" {
		url = options.AppURL
	}

	return strings.TrimRight(url, "/")
}

// itoa64 formats an int64 without importing strconv everywhere.
func itoa64(value int64) string {
	return fmt.Sprintf("%d", value)
}

// parseID reads an id from a bundle path segment.
func parseID(text string) (int64, error) {
	var id int64
	_, err := fmt.Sscan(text, &id)

	return id, err
}

// e20bAppendOnce appends row when its key is new, keeping the first occurrence.
func e20bAppendOnce[T any](rows []T, row T, key func(T) int64) []T {
	for _, existing := range rows {
		if key(existing) == key(row) {
			return rows
		}
	}

	return append(rows, row)
}

// e20bMimeOf returns the MIME type of the icon bytes, as finfo reports it.
func e20bMimeOf(contents []byte) string {
	return http.DetectContentType(contents)
}

// e20bIconExtension is the lower-case extension of the stored icon path.
func e20bIconExtension(iconPath string) string {
	extension := strings.TrimPrefix(strings.ToLower(path.Ext(iconPath)), ".")
	if extension == "" {
		return "jpg"
	}

	return extension
}

// exportProjectIcon reads the icon file, which travels base64 encoded.
func (x *e20bExport) exportProjectIcon(project models.Project) any {
	if project.IconPath == nil || strings.TrimSpace(*project.IconPath) == "" {
		return nil
	}
	var contents []byte
	if x.exporter.Options.IconContents != nil {
		read, err := x.exporter.Options.IconContents(project)
		if err == nil {
			contents = read
		}
	}
	if len(contents) == 0 {
		x.warnings = append(x.warnings, "The icon of project "+project.Name+" cannot be read, so it is not transferred. Upload it again on the target instance.")

		return nil
	}
	if len(contents) > MaxProjectIconBytes {
		x.warnings = append(x.warnings, "The icon of project "+project.Name+" is larger than 2 MB, so it is not transferred. Upload it again on the target instance.")

		return nil
	}

	return map[string]any{
		"content_base64": base64.StdEncoding.EncodeToString(contents),
		"extension":      e20bIconExtension(*project.IconPath),
		"mime":           e20bMimeOf(contents),
	}
}

var e20bTeamReferencePattern = regexp.MustCompile(`{{\s*team\.(.+?)\s*}}`)
