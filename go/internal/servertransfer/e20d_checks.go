package servertransfer

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/serverops"
	"app/models"
)

// migrationChecks are the checks that do not need the network: the host, the
// archive flag, queued deployments, and running backups or tasks.
func (m *Migrator) migrationChecks(ctx context.Context, server *models.Server) []e20dCheck {
	activeDeployments, _ := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("server_id", server.ID).
		WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
		Count(ctx)

	checks := []e20dCheck{
		m.check("the server is not the Coolify host", e20dBool(server.ID != models.LocalhostServerID),
			e20dString("The Coolify host (localhost) cannot be transferred between instances.")),
		m.check("this instance manages the server", e20dBool(!server.IsTransferredAway()),
			e20dString("This server was already transferred to another instance.")),
		m.check("no deployment is queued or running on the server", e20dBool(activeDeployments == 0),
			e20dString(fmt.Sprintf("%d deployment(s) on this server are queued or running. Wait until they finish or cancel them, then transfer the server.", activeDeployments))),
	}
	for _, job := range m.runningJobs(ctx, server.ID) {
		checks = append(checks, m.check("no "+job.label+" is running on the server", e20dBool(job.count == 0),
			e20dString(fmt.Sprintf("%d %s(s) on this server are running. Wait until they finish, then transfer the server.", job.count, job.label))))
	}

	return checks
}

// e20dRunningJob is one kind of run that a transfer must not interrupt.
type e20dRunningJob struct {
	label string
	count int
}

// runningJobs counts backups and scheduled tasks that run on the server. A run
// that has been "running" for a day was left by a stopped worker.
func (m *Migrator) runningJobs(ctx context.Context, serverID int64) []e20dRunningJob {
	cutoff := m.now().Add(-24 * time.Hour)

	return []e20dRunningJob{
		{label: "database backup", count: m.runningDatabaseBackups(ctx, serverID, cutoff)},
		{label: "volume backup", count: m.runningVolumeBackups(ctx, serverID, cutoff)},
		{label: "scheduled task", count: m.runningScheduledTasks(ctx, serverID, cutoff)},
	}
}

func (m *Migrator) runningDatabaseBackups(ctx context.Context, serverID int64, cutoff time.Time) int {
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("status", "running").
		WhereGe("created_at", cutoff).
		With("scheduled_database_backup").
		Get(ctx)
	if err != nil {
		return 0
	}
	count := 0
	for _, execution := range executions {
		backup := execution.ScheduledDatabaseBackup
		if backup == nil {
			continue
		}
		if e20dServerOfResource(ctx, backup.DatabaseType, backup.DatabaseID) == serverID {
			count++
		}
	}

	return count
}

func (m *Migrator) runningVolumeBackups(ctx context.Context, serverID int64, cutoff time.Time) int {
	executions, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("status", "running").
		WhereGe("created_at", cutoff).
		With("scheduled_volume_backup").
		Get(ctx)
	if err != nil {
		return 0
	}
	count := 0
	for _, execution := range executions {
		backup := execution.ScheduledVolumeBackup
		if backup == nil {
			continue
		}
		if e20dServerOfVolume(ctx, backup.BackupableType, backup.BackupableID) == serverID {
			count++
		}
	}

	return count
}

func (m *Migrator) runningScheduledTasks(ctx context.Context, serverID int64, cutoff time.Time) int {
	executions, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("status", string(models.ScheduledTaskExecutionRunning)).
		WhereGe("created_at", cutoff).
		With("scheduled_task").
		Get(ctx)
	if err != nil {
		return 0
	}
	count := 0
	for _, execution := range executions {
		task := execution.ScheduledTask
		if task == nil {
			continue
		}
		if task.ApplicationID != nil {
			if e20dServerOfResource(ctx, models.ApplicationMorphName, *task.ApplicationID) == serverID {
				count++
			}

			continue
		}
		if task.ServiceID != nil {
			if e20dServerOfResource(ctx, models.ServiceMorphName, *task.ServiceID) == serverID {
				count++
			}
		}
	}

	return count
}

// sshCheck proves that this instance can reach the server over SSH.
func (m *Migrator) sshCheck(ctx context.Context, server *models.Server) e20dCheck {
	label := "this instance can connect to the server over SSH"
	if m.opts.Exec == nil {
		return m.check(label, e20dBool(false), e20dString("This instance cannot connect to the server over SSH: unknown error. Fix the connection, then transfer again."))
	}
	if err := serverops.ValidateConnection(ctx, m.opts.Exec); err != nil {
		return m.check(label, e20dBool(false), e20dString("This instance cannot connect to the server over SSH: "+strings.TrimRight(err.Error(), ". ")+". Fix the connection, then transfer again."))
	}

	return m.check(label, e20dBool(true), nil)
}

/* ---------------------------------------------------------------- sources */

// e20dSource is a system-wide git source and the applications that lose it.
type e20dSource struct {
	UUID         string
	Name         string
	Applications []string
}

// systemSources lists the system-wide git sources of the server's
// applications, grouped by kind.
func (m *Migrator) systemSources(ctx context.Context, server *models.Server) map[string]map[string]*e20dSource {
	sources := map[string]map[string]*e20dSource{"github": {}, "gitlab": {}}
	for _, application := range e20dApplicationsOfServer(ctx, server.ID) {
		if application.SourceID == nil || application.SourceType == nil {
			continue
		}
		kind := ""
		name := ""
		uuid := ""
		systemWide := false
		switch *application.SourceType {
		case models.GithubAppMorphName:
			source, err := model.Find[models.GithubApp](ctx, *application.SourceID)
			if err != nil {
				continue
			}
			kind, name, uuid, systemWide = "github", source.Name, source.UUID, source.IsSystemWide
		case models.GitlabAppMorphName:
			source, err := model.Find[models.GitlabApp](ctx, *application.SourceID)
			if err != nil {
				continue
			}
			kind, name, uuid, systemWide = "gitlab", source.Name, source.UUID, source.IsSystemWide
		default:
			continue
		}
		if !systemWide {
			continue
		}
		entry := sources[kind][uuid]
		if entry == nil {
			entry = &e20dSource{UUID: uuid, Name: name}
			sources[kind][uuid] = entry
		}
		entry.Applications = append(entry.Applications, application.Name)
	}

	return sources
}

// systemSourceNotes writes one note for every source that the target does not
// have, naming the applications that need a new source there.
func (m *Migrator) systemSourceNotes(ctx context.Context, server *models.Server) []string {
	notes := []string{}
	sources := m.systemSources(ctx, server)
	for _, kind := range []string{"github", "gitlab"} {
		missing := m.missingSystemSources[kind]
		for _, uuid := range e20dSortedKeys(sources[kind]) {
			if !e20dContains(missing, uuid) {
				continue
			}
			source := sources[kind][uuid]
			label := "GitHub App"
			if kind == "gitlab" {
				label = "GitLab App"
			}
			notes = append(notes, "NOTE: the system-wide "+label+" '"+source.Name+"' of this instance is not transferred, and the target has no matching one. "+
				"These applications need a new git source on the target: "+strings.Join(source.Applications, ", ")+". The finish list on the target shows them.")
		}
	}

	return notes
}

/* ---------------------------------------------------------------- project */

// sharedProjectNotes names every project that also has resources on another
// server. Only the resources of this server are transferred.
func (m *Migrator) sharedProjectNotes(ctx context.Context, server *models.Server) []string {
	applications := e20dApplicationsOfServer(ctx, server.ID)
	services, _ := model.Query[models.Service]().WhereEq("server_id", server.ID).Get(ctx)
	databases := e20dDatabasesOfServer(ctx, server.ID)

	onServer := map[string]bool{}
	environmentIDs := map[int64]bool{}
	for _, application := range applications {
		onServer[models.ApplicationMorphName+":"+e20dItoa(application.ID)] = true
		if application.EnvironmentID != 0 {
			environmentIDs[application.EnvironmentID] = true
		}
	}
	for _, service := range services {
		onServer[models.ServiceMorphName+":"+e20dItoa(service.ID)] = true
		if service.EnvironmentID != 0 {
			environmentIDs[service.EnvironmentID] = true
		}
	}
	for _, database := range databases {
		onServer[database.morph+":"+e20dItoa(database.id)] = true
		if database.environmentID != 0 {
			environmentIDs[database.environmentID] = true
		}
	}
	if len(environmentIDs) == 0 {
		return nil
	}

	projectIDs := e20dProjectIDsOfEnvironments(ctx, environmentIDs)
	if len(projectIDs) == 0 {
		return nil
	}
	projectIDByEnvironment := e20dEnvironmentsOfProjects(ctx, projectIDs)
	if len(projectIDByEnvironment) == 0 {
		return nil
	}

	counts := map[int64]int{}
	for _, application := range e20dApplicationsInEnvironments(ctx, projectIDByEnvironment) {
		if !onServer[models.ApplicationMorphName+":"+e20dItoa(application.ID)] {
			counts[projectIDByEnvironment[application.EnvironmentID]]++
		}
	}
	for _, service := range e20dServicesInEnvironments(ctx, projectIDByEnvironment) {
		if !onServer[models.ServiceMorphName+":"+e20dItoa(service.ID)] {
			counts[projectIDByEnvironment[service.EnvironmentID]]++
		}
	}
	for _, database := range e20dDatabasesInEnvironments(ctx, projectIDByEnvironment) {
		if !onServer[database.morph+":"+e20dItoa(database.id)] {
			counts[projectIDByEnvironment[database.environmentID]]++
		}
	}
	if len(counts) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	projects, err := model.Query[models.Project]().WhereIn("id", ids).OrderBy("name").Get(ctx)
	if err != nil {
		return nil
	}
	notes := make([]string, 0, len(projects))
	for _, project := range projects {
		count := counts[project.ID]
		notes = append(notes, "NOTE: project '"+project.Name+"' also has "+e20dItoa(int64(count))+" "+str.Plural("resource", count)+
			" on other servers. They stay on this instance; only the resources of this server are transferred.")
	}

	return notes
}

/* ------------------------------------------------------------- resources */

// e20dResourceRow is the id and environment of a standalone resource.
type e20dResourceRow struct {
	ID            int64  `db:"id"`
	EnvironmentID *int64 `db:"environment_id"`
}

// e20dEnvironmentRow is the project of one environment.
type e20dEnvironmentRow struct {
	ID        int64 `db:"id"`
	ProjectID int64 `db:"project_id"`
}

// e20dDatabase is a standalone database that the server owns.
type e20dDatabase struct {
	id            int64
	morph         string
	environmentID int64
}

// e20dApplicationsOfServer returns the primary applications of the server and
// the applications that use it as an additional destination.
func e20dApplicationsOfServer(ctx context.Context, serverID int64) []models.Application {
	applications := []models.Application{}
	seen := map[int64]bool{}

	dockers, _ := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).Get(ctx)
	if len(dockers) > 0 {
		ids := make([]int64, 0, len(dockers))
		for _, docker := range dockers {
			ids = append(ids, docker.ID)
		}
		primary, err := model.Query[models.Application]().
			WhereEq("destination_type", models.StandaloneDockerMorphName).
			WhereIn("destination_id", ids).
			OrderBy("id").
			Get(ctx)
		if err == nil {
			for _, application := range primary {
				if !seen[application.ID] {
					seen[application.ID] = true
					applications = append(applications, application)
				}
			}
		}
	}
	swarms, _ := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).Get(ctx)
	if len(swarms) > 0 {
		ids := make([]int64, 0, len(swarms))
		for _, swarm := range swarms {
			ids = append(ids, swarm.ID)
		}
		primary, err := model.Query[models.Application]().
			WhereEq("destination_type", models.SwarmDockerMorphName).
			WhereIn("destination_id", ids).
			OrderBy("id").
			Get(ctx)
		if err == nil {
			for _, application := range primary {
				if !seen[application.ID] {
					seen[application.ID] = true
					applications = append(applications, application)
				}
			}
		}
	}

	additionalIDs, err := db.Select[int64](ctx, "select application_id from additional_destinations where server_id = ? order by application_id", serverID)
	if err == nil && len(additionalIDs) > 0 {
		additional, findErr := model.Query[models.Application]().WhereIn("id", additionalIDs).OrderBy("id").Get(ctx)
		if findErr == nil {
			for _, application := range additional {
				if !seen[application.ID] {
					seen[application.ID] = true
					applications = append(applications, application)
				}
			}
		}
	}

	return applications
}

// e20dDatabasesOfServer returns the standalone databases whose destination is
// a network of the server.
func e20dDatabasesOfServer(ctx context.Context, serverID int64) []e20dDatabase {
	out := []e20dDatabase{}
	for morph, table := range models.M16MorphTables() {
		if !e20dStandaloneMorph(morph) {
			continue
		}
		rows, err := db.Select[e20dResourceRow](ctx, "select id, environment_id from "+table+` where deleted_at is null and ((destination_type = ? and destination_id in (select id from standalone_dockers where server_id = ?)) or (destination_type = ? and destination_id in (select id from swarm_dockers where server_id = ?)))`,
			models.StandaloneDockerMorphName, serverID, models.SwarmDockerMorphName, serverID)
		if err != nil {
			continue
		}
		for _, row := range rows {
			environmentID := int64(0)
			if row.EnvironmentID != nil {
				environmentID = *row.EnvironmentID
			}
			out = append(out, e20dDatabase{id: row.ID, morph: morph, environmentID: environmentID})
		}
	}

	return out
}

// e20dServerOfResource resolves the server of a resource by its morph type.
func e20dServerOfResource(ctx context.Context, morph string, id int64) int64 {
	if id == 0 {
		return 0
	}
	switch morph {
	case models.ServiceApplicationMorphName, models.ServiceDatabaseMorphName:
		table, ok := models.M16MorphTable(morph)
		if !ok {
			return 0
		}
		serviceID, err := db.Table(table).Where("id", "=", id).Value[int64](ctx, "service_id")
		if err != nil {
			return 0
		}

		return e20dServerOfResource(ctx, models.ServiceMorphName, serviceID)
	case models.LocalPersistentVolumeMorphName, models.LocalFileVolumeMorphName:
		return e20dServerOfVolume(ctx, morph, id)
	case models.ApplicationMorphName, models.ServiceMorphName, models.StandalonePostgresqlMorphName, models.StandaloneMysqlMorphName,
		models.StandaloneMariadbMorphName, models.StandaloneMongodbMorphName, models.StandaloneRedisMorphName,
		models.StandaloneKeydbMorphName, models.StandaloneDragonflyMorphName, models.StandaloneClickhouseMorphName,
		models.StandaloneSqliteMorphName:
		table, ok := models.M16MorphTable(morph)
		if !ok {
			return 0
		}
		destinationType, typeErr := db.Table(table).Where("id", "=", id).Value[string](ctx, "destination_type")
		if typeErr != nil {
			return 0
		}
		destinationID, idErr := db.Table(table).Where("id", "=", id).Value[int64](ctx, "destination_id")
		if idErr != nil {
			return 0
		}

		return e20dDestinationServer(ctx, destinationType, destinationID)
	}

	return 0
}

// e20dServerOfVolume resolves the server that a backupable volume belongs to.
func e20dServerOfVolume(ctx context.Context, morph string, id int64) int64 {
	table, ok := models.M16MorphTable(morph)
	if !ok {
		return 0
	}
	if morph == models.LocalPersistentVolumeMorphName || morph == models.LocalFileVolumeMorphName {
		resourceType, typeErr := db.Table(table).Where("id", "=", id).Value[string](ctx, "resource_type")
		if typeErr == nil && resourceType != "" {
			resourceID, idErr := db.Table(table).Where("id", "=", id).Value[int64](ctx, "resource_id")
			if idErr == nil {
				return e20dServerOfResource(ctx, resourceType, resourceID)
			}
		}
		if morph == models.LocalPersistentVolumeMorphName {
			sqliteID, sqliteErr := db.Table(table).Where("id", "=", id).Value[int64](ctx, "standalone_sqlite_id")
			if sqliteErr == nil && sqliteID != 0 {
				return e20dServerOfResource(ctx, models.StandaloneSqliteMorphName, sqliteID)
			}
		}
	}

	return 0
}

// e20dDestinationServer resolves a polymorphic docker destination.
func e20dDestinationServer(ctx context.Context, destinationType string, destinationID int64) int64 {
	if destinationID == 0 {
		return 0
	}
	switch destinationType {
	case models.StandaloneDockerMorphName:
		serverID, err := db.Table("standalone_dockers").Where("id", "=", destinationID).Value[int64](ctx, "server_id")
		if err == nil {
			return serverID
		}
	case models.SwarmDockerMorphName:
		serverID, err := db.Table("swarm_dockers").Where("id", "=", destinationID).Value[int64](ctx, "server_id")
		if err == nil {
			return serverID
		}
	}

	return 0
}

func e20dStandaloneMorph(morph string) bool {
	switch morph {
	case models.StandalonePostgresqlMorphName, models.StandaloneMysqlMorphName, models.StandaloneMariadbMorphName,
		models.StandaloneMongodbMorphName, models.StandaloneRedisMorphName, models.StandaloneKeydbMorphName,
		models.StandaloneDragonflyMorphName, models.StandaloneClickhouseMorphName, models.StandaloneSqliteMorphName:
		return true
	}

	return false
}

func e20dProjectIDsOfEnvironments(ctx context.Context, environmentIDs map[int64]bool) []int64 {
	ids := make([]int64, 0, len(environmentIDs))
	for id := range environmentIDs {
		ids = append(ids, id)
	}

	return e20dUniqueInt64(e20dSelectInt64(ctx, "select distinct project_id from environments where id in ("+e20dPlaceholders(len(ids))+")", ids))
}

func e20dEnvironmentsOfProjects(ctx context.Context, projectIDs []int64) map[int64]int64 {
	result := map[int64]int64{}
	rows, err := db.Select[e20dEnvironmentRow](ctx, "select id, project_id from environments where project_id in ("+e20dPlaceholders(len(projectIDs))+")", e20dArgsInt64(projectIDs)...)
	if err != nil {
		return result
	}
	for _, row := range rows {
		result[row.ID] = row.ProjectID
	}

	return result
}

func e20dApplicationsInEnvironments(ctx context.Context, projectIDByEnvironment map[int64]int64) []models.Application {
	environmentIDs := e20dKeysInt64(projectIDByEnvironment)
	if len(environmentIDs) == 0 {
		return nil
	}
	applications, err := model.Query[models.Application]().WhereIn("environment_id", environmentIDs).Get(ctx)
	if err != nil {
		return nil
	}

	return applications
}

func e20dServicesInEnvironments(ctx context.Context, projectIDByEnvironment map[int64]int64) []models.Service {
	environmentIDs := e20dKeysInt64(projectIDByEnvironment)
	if len(environmentIDs) == 0 {
		return nil
	}
	services, err := model.Query[models.Service]().WhereIn("environment_id", environmentIDs).Get(ctx)
	if err != nil {
		return nil
	}

	return services
}

func e20dDatabasesInEnvironments(ctx context.Context, projectIDByEnvironment map[int64]int64) []e20dDatabase {
	environmentIDs := e20dKeysInt64(projectIDByEnvironment)
	if len(environmentIDs) == 0 {
		return nil
	}
	out := []e20dDatabase{}
	for morph, table := range models.M16MorphTables() {
		if !e20dStandaloneMorph(morph) {
			continue
		}
		rows, err := db.Select[e20dResourceRow](ctx, "select id, environment_id from "+table+" where deleted_at is null and environment_id in ("+e20dPlaceholders(len(environmentIDs))+")", e20dArgsInt64(environmentIDs)...)
		if err != nil {
			continue
		}
		for _, row := range rows {
			environmentID := int64(0)
			if row.EnvironmentID != nil {
				environmentID = *row.EnvironmentID
			}
			out = append(out, e20dDatabase{id: row.ID, morph: morph, environmentID: environmentID})
		}
	}

	return out
}

/* ----------------------------------------------------------------- utils */

func e20dPlaceholders(count int) string {
	placeholders := make([]string, count)
	for index := range placeholders {
		placeholders[index] = "?"
	}

	return strings.Join(placeholders, ",")
}

func e20dSelectInt64(ctx context.Context, query string, args []int64) []int64 {
	rows, err := db.Select[int64](ctx, query, e20dArgsInt64(args)...)
	if err != nil {
		return nil
	}

	return rows
}

func e20dUniqueInt64(values []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}

	return out
}

func e20dKeysInt64(values map[int64]int64) []int64 {
	keys := make([]int64, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	return keys
}

func e20dContains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func e20dSortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func e20dStringsFrom(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if strings, okStrings := value.([]string); okStrings {
			return append([]string{}, strings...)
		}

		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}

	return out
}

func e20dUniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}

	return out
}

func e20dJoinOr(values []string, fallback string) string {
	if len(values) == 0 {
		return fallback
	}

	return strings.Join(values, " ")
}

func e20dArgsInt64(values []int64) []any {
	args := make([]any, 0, len(values))
	for _, value := range values {
		args = append(args, value)
	}

	return args
}

func e20dItoa(value int64) string {
	return fmt.Sprintf("%d", value)
}
