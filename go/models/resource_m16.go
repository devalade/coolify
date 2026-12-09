package models

// PHP stores a polymorphic type column as the model's class name, because the
// app registers no morph map. Each Go model below reports that name, so rows
// written by either stack resolve to the same model.
//
// ApplicationMorphName, ServiceApplicationMorphName, ServiceDatabaseMorphName,
// StandaloneMongodbMorphName, GithubAppMorphName and UserMorphName are declared
// beside the first model that needed them.
const (
	ServiceMorphName               = `App\Models\Service`
	ApplicationPreviewMorphName    = `App\Models\ApplicationPreview`
	StandalonePostgresqlMorphName  = `App\Models\StandalonePostgresql`
	StandaloneMysqlMorphName       = `App\Models\StandaloneMysql`
	StandaloneMariadbMorphName     = `App\Models\StandaloneMariadb`
	StandaloneRedisMorphName       = `App\Models\StandaloneRedis`
	StandaloneKeydbMorphName       = `App\Models\StandaloneKeydb`
	StandaloneDragonflyMorphName   = `App\Models\StandaloneDragonfly`
	StandaloneClickhouseMorphName  = `App\Models\StandaloneClickhouse`
	StandaloneSqliteMorphName      = `App\Models\StandaloneSqlite`
	LocalFileVolumeMorphName       = `App\Models\LocalFileVolume`
	LocalPersistentVolumeMorphName = `App\Models\LocalPersistentVolume`
	ServerMorphName                = `App\Models\Server`
	TeamMorphName                  = `App\Models\Team`
	StandaloneDockerMorphName      = `App\Models\StandaloneDocker`
	SwarmDockerMorphName           = `App\Models\SwarmDocker`
	GitlabAppMorphName             = `App\Models\GitlabApp`
	GiteaAppMorphName              = `App\Models\GiteaApp`
)

// Resource is a unit of an environment that Coolify deploys and lists: an
// application, a service, or a standalone database. Code that works across
// resources, such as the status sweeper and the resource API, reads it through
// this interface.
type Resource interface {
	// Type is the PHP type(), such as "application" or "standalone-postgresql".
	Type() string
	// MorphName is the PHP class name that polymorphic type columns store.
	MorphName() string
	// ResourceKey is the primary key that a polymorphic id column stores.
	ResourceKey() int64
	ResourceUUID() string
	ResourceName() string
	// ResourceStatus is the status value that lists and status checks read.
	// A service stores no status of its own, so it returns the empty string
	// until its containers are aggregated.
	ResourceStatus() string
	// ResourceEnvironmentID is 0 when the resource belongs to no environment.
	ResourceEnvironmentID() int64
	// Trashed reports whether the resource is soft-deleted.
	Trashed() bool

	m16Resource()
}

var (
	_ Resource = (*Application)(nil)
	_ Resource = (*Service)(nil)
	_ Resource = (*StandalonePostgresql)(nil)
	_ Resource = (*StandaloneMysql)(nil)
	_ Resource = (*StandaloneMariadb)(nil)
	_ Resource = (*StandaloneMongodb)(nil)
	_ Resource = (*StandaloneRedis)(nil)
	_ Resource = (*StandaloneKeydb)(nil)
	_ Resource = (*StandaloneDragonfly)(nil)
	_ Resource = (*StandaloneClickhouse)(nil)
	_ Resource = (*StandaloneSqlite)(nil)
)

// m16MorphTables maps each PHP morph name to the table that stores its model.
// Code that resolves a type column by hand reads it, as the notification
// throttle sweep does.
var m16MorphTables = map[string]string{
	ApplicationMorphName:           "applications",
	ApplicationPreviewMorphName:    "application_previews",
	ServiceMorphName:               "services",
	ServiceApplicationMorphName:    "service_applications",
	ServiceDatabaseMorphName:       "service_databases",
	StandalonePostgresqlMorphName:  "standalone_postgresqls",
	StandaloneMysqlMorphName:       "standalone_mysqls",
	StandaloneMariadbMorphName:     "standalone_mariadbs",
	StandaloneMongodbMorphName:     "standalone_mongodbs",
	StandaloneRedisMorphName:       "standalone_redis",
	StandaloneKeydbMorphName:       "standalone_keydbs",
	StandaloneDragonflyMorphName:   "standalone_dragonflies",
	StandaloneClickhouseMorphName:  "standalone_clickhouses",
	StandaloneSqliteMorphName:      "standalone_sqlites",
	LocalFileVolumeMorphName:       "local_file_volumes",
	LocalPersistentVolumeMorphName: "local_persistent_volumes",
	ServerMorphName:                "servers",
	TeamMorphName:                  "teams",
	UserMorphName:                  "users",
	StandaloneDockerMorphName:      "standalone_dockers",
	SwarmDockerMorphName:           "swarm_dockers",
	GithubAppMorphName:             "github_apps",
	GitlabAppMorphName:             "gitlab_apps",
	GiteaAppMorphName:              "gitea_apps",
}

// M16Morphs is the framework's registry of models that a polymorphic type
// column may name. Each entry is the model's zero value, as laravel.Options
// expects.
func M16Morphs() []any {
	return []any{
		Application{},
		ApplicationPreview{},
		Service{},
		ServiceApplication{},
		ServiceDatabase{},
		StandalonePostgresql{},
		StandaloneMysql{},
		StandaloneMariadb{},
		StandaloneMongodb{},
		StandaloneRedis{},
		StandaloneKeydb{},
		StandaloneDragonfly{},
		StandaloneClickhouse{},
		StandaloneSqlite{},
		LocalFileVolume{},
		LocalPersistentVolume{},
		Server{},
		Team{},
		User{},
		StandaloneDocker{},
		SwarmDocker{},
		GithubApp{},
		GitlabApp{},
		GiteaApp{},
	}
}

// M16MorphTable resolves a PHP morph name to the table that holds its rows.
func M16MorphTable(morphName string) (string, bool) {
	table, ok := m16MorphTables[morphName]

	return table, ok
}

// M16MorphTables returns a copy of the morph name to table map, so a caller
// can hold it without changing the shared map.
func M16MorphTables() map[string]string {
	tables := make(map[string]string, len(m16MorphTables))
	for name, table := range m16MorphTables {
		tables[name] = table
	}

	return tables
}

// MorphName is the class name that application morph columns store.
func (*Application) MorphName() string { return ApplicationMorphName }

func (*Application) m16Resource() {}

// ResourceKey is the id that a polymorphic id column stores.
func (a *Application) ResourceKey() int64 { return a.ID }

func (a *Application) ResourceUUID() string { return a.UUID }

func (a *Application) ResourceName() string { return a.Name }

func (a *Application) ResourceStatus() string { return a.Status }

func (a *Application) ResourceEnvironmentID() int64 { return a.EnvironmentID }

// MorphName is the class name that preview morph columns store.
func (*ApplicationPreview) MorphName() string { return ApplicationPreviewMorphName }

// MorphName is the class name that service morph columns store.
func (*Service) MorphName() string { return ServiceMorphName }

func (*Service) m16Resource() {}

// ResourceKey is the id that a polymorphic id column stores.
func (s *Service) ResourceKey() int64 { return s.ID }

func (s *Service) ResourceUUID() string { return s.UUID }

func (s *Service) ResourceName() string { return s.Name }

func (s *Service) ResourceStatus() string { return "" }

func (s *Service) ResourceEnvironmentID() int64 { return s.EnvironmentID }

// MorphName is the class name that service application morph columns store.
func (*ServiceApplication) MorphName() string { return ServiceApplicationMorphName }

// MorphName is the class name that service database morph columns store.
func (*ServiceDatabase) MorphName() string { return ServiceDatabaseMorphName }

// MorphName is the class name that PostgreSQL morph columns store.
func (*StandalonePostgresql) MorphName() string { return StandalonePostgresqlMorphName }

func (*StandalonePostgresql) m16Resource() {}

func (d *StandalonePostgresql) ResourceKey() int64 { return d.ID }

func (d *StandalonePostgresql) ResourceUUID() string { return d.UUID }

func (d *StandalonePostgresql) ResourceName() string { return d.Name }

func (d *StandalonePostgresql) ResourceStatus() string { return d.Status }

func (d *StandalonePostgresql) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that MySQL morph columns store.
func (*StandaloneMysql) MorphName() string { return StandaloneMysqlMorphName }

func (*StandaloneMysql) m16Resource() {}

func (d *StandaloneMysql) ResourceKey() int64 { return d.ID }

func (d *StandaloneMysql) ResourceUUID() string { return d.UUID }

func (d *StandaloneMysql) ResourceName() string { return d.Name }

func (d *StandaloneMysql) ResourceStatus() string { return d.Status }

func (d *StandaloneMysql) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that MariaDB morph columns store.
func (*StandaloneMariadb) MorphName() string { return StandaloneMariadbMorphName }

func (*StandaloneMariadb) m16Resource() {}

func (d *StandaloneMariadb) ResourceKey() int64 { return d.ID }

func (d *StandaloneMariadb) ResourceUUID() string { return d.UUID }

func (d *StandaloneMariadb) ResourceName() string { return d.Name }

func (d *StandaloneMariadb) ResourceStatus() string { return d.Status }

func (d *StandaloneMariadb) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that MongoDB morph columns store.
func (*StandaloneMongodb) MorphName() string { return StandaloneMongodbMorphName }

func (*StandaloneMongodb) m16Resource() {}

func (d *StandaloneMongodb) ResourceKey() int64 { return d.ID }

func (d *StandaloneMongodb) ResourceUUID() string { return d.UUID }

func (d *StandaloneMongodb) ResourceName() string { return d.Name }

func (d *StandaloneMongodb) ResourceStatus() string { return d.Status }

func (d *StandaloneMongodb) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that Redis morph columns store.
func (*StandaloneRedis) MorphName() string { return StandaloneRedisMorphName }

func (*StandaloneRedis) m16Resource() {}

func (d *StandaloneRedis) ResourceKey() int64 { return d.ID }

func (d *StandaloneRedis) ResourceUUID() string { return d.UUID }

func (d *StandaloneRedis) ResourceName() string { return d.Name }

func (d *StandaloneRedis) ResourceStatus() string { return d.Status }

func (d *StandaloneRedis) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that KeyDB morph columns store.
func (*StandaloneKeydb) MorphName() string { return StandaloneKeydbMorphName }

func (*StandaloneKeydb) m16Resource() {}

func (d *StandaloneKeydb) ResourceKey() int64 { return d.ID }

func (d *StandaloneKeydb) ResourceUUID() string { return d.UUID }

func (d *StandaloneKeydb) ResourceName() string { return d.Name }

func (d *StandaloneKeydb) ResourceStatus() string { return d.Status }

func (d *StandaloneKeydb) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that Dragonfly morph columns store.
func (*StandaloneDragonfly) MorphName() string { return StandaloneDragonflyMorphName }

func (*StandaloneDragonfly) m16Resource() {}

func (d *StandaloneDragonfly) ResourceKey() int64 { return d.ID }

func (d *StandaloneDragonfly) ResourceUUID() string { return d.UUID }

func (d *StandaloneDragonfly) ResourceName() string { return d.Name }

func (d *StandaloneDragonfly) ResourceStatus() string { return d.Status }

func (d *StandaloneDragonfly) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that ClickHouse morph columns store.
func (*StandaloneClickhouse) MorphName() string { return StandaloneClickhouseMorphName }

func (*StandaloneClickhouse) m16Resource() {}

func (d *StandaloneClickhouse) ResourceKey() int64 { return d.ID }

func (d *StandaloneClickhouse) ResourceUUID() string { return d.UUID }

func (d *StandaloneClickhouse) ResourceName() string { return d.Name }

func (d *StandaloneClickhouse) ResourceStatus() string { return d.Status }

func (d *StandaloneClickhouse) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that SQLite morph columns store.
func (*StandaloneSqlite) MorphName() string { return StandaloneSqliteMorphName }

func (*StandaloneSqlite) m16Resource() {}

func (d *StandaloneSqlite) ResourceKey() int64 { return d.ID }

func (d *StandaloneSqlite) ResourceUUID() string { return d.UUID }

func (d *StandaloneSqlite) ResourceName() string { return d.Name }

func (d *StandaloneSqlite) ResourceStatus() string { return d.Status }

func (d *StandaloneSqlite) ResourceEnvironmentID() int64 {
	return m16EnvironmentID(d.EnvironmentID)
}

// MorphName is the class name that a mounted directory morph column stores.
func (*LocalFileVolume) MorphName() string { return LocalFileVolumeMorphName }

// MorphName is the class name that a persistent volume morph column stores.
func (*LocalPersistentVolume) MorphName() string { return LocalPersistentVolumeMorphName }

// MorphName is the class name that a server morph column stores.
func (*Server) MorphName() string { return ServerMorphName }

// MorphName is the class name that a team morph column stores.
func (*Team) MorphName() string { return TeamMorphName }

// MorphName is the class name that a user token or owner column stores.
func (*User) MorphName() string { return UserMorphName }

// MorphName is the class name that a proxy network morph column stores.
func (*StandaloneDocker) MorphName() string { return StandaloneDockerMorphName }

// MorphName is the class name that a Swarm network morph column stores.
func (*SwarmDocker) MorphName() string { return SwarmDockerMorphName }

// MorphName is the class name that a GitLab source column stores.
func (*GitlabApp) MorphName() string { return GitlabAppMorphName }

// MorphName is the class name that a Gitea source column stores.
func (*GiteaApp) MorphName() string { return GiteaAppMorphName }

// MorphName is the class name that a GitHub source column stores.
func (*GithubApp) MorphName() string { return GithubAppMorphName }

func m16EnvironmentID(id *int64) int64 {
	if id == nil {
		return 0
	}

	return *id
}
