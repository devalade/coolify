package databases

// U-07: the backups page of a standalone database. It shows the schedules,
// the execution history, the schedule editor, and the restore form, as
// App\Livewire\Project\Database\Backup\Index and its child components do.

import (
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// U07Index answers GET .../database/{database}/backups.
func U07Index(r *web.Request) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}
	if !u07BackupAvailable(database) {
		return u07RedirectToDatabase(r)
	}
	project, environment, failure := u06RouteRecords(r)
	if failure != nil {
		return failure
	}

	canUpdate, err := u06CanUpdate(r, database)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u07CanManage(r, database)
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := u07CanDelete(r, database)
	if err != nil {
		return web.Fail(err)
	}

	schedules, err := u07Schedules(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("perPage"))
	history, err := u07ExecutionHistory(r.Context(), database, page, perPage, r.URL.Query().Get("sort"))
	if err != nil {
		return web.Fail(err)
	}
	options, _, err := u07Storages(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}

	var selected *U07ScheduleView
	if uuid := strings.TrimSpace(r.URL.Query().Get("schedule")); uuid != "" {
		for index := range schedules {
			if schedules[index].UUID == uuid {
				selected = &schedules[index]
				break
			}
		}
		if selected == nil {
			schedule, failure := u07ScheduleOf(r, database, uuid)
			if failure != nil {
				return failure
			}
			view, err := u07ScheduleView(r.Context(), schedule)
			if err != nil {
				return web.Fail(err)
			}
			selected = &view
		}
	}

	importView, err := u07ImportView(r, database)
	if err != nil {
		return web.Fail(err)
	}

	server, err := u06Server(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}
	serverName := ""
	if server != nil {
		serverName = server.Name
	}

	return inertia.Render("Project/Database/Backups", inertia.Props{
		"project":     U06Project{UUID: project.UUID, Name: project.Name},
		"environment": U06Environment{UUID: environment.UUID, Name: environment.Name},
		"database": U06DatabaseSummary{
			UUID:        database.UUID,
			Name:        database.Name,
			Type:        database.Type,
			TypeLabel:   database.Label,
			Status:      u06StatusWithHealth(database.Status),
			StatusType:  u06StatusType(database.Status),
			ServerName:  serverName,
			IsExited:    strings.HasPrefix(database.Status, "exited"),
			CanStart:    strings.Contains(database.Status, "exited") || strings.Contains(database.Status, "stopped"),
			Description: u06StringValue(database.Description),
		},
		"stats":      u07Stats(schedules),
		"schedules":  schedules,
		"executions": history,
		"selected":   selected,
		"storages":   options,
		"import":     importView,
		"canUpdate":  canUpdate,
		"canManage":  canManage,
		"canDelete":  canDelete,
		"status":     database.Status,
	})
}

// u07ImportView builds the restore form of the page.
func u07ImportView(r *web.Request, database *u06Database) (U07ImportView, error) {
	resource := u07ImportResource(r.Context(), database)
	view := U07ImportView{
		Supported:    databaseImportSupported(resource),
		Running:      strings.HasPrefix(database.Status, "running"),
		DatabaseType: database.Type,
		SQLiteFiles:  u07SQLiteFiles(database),
		RestoreCommand: databaseRestoreCommand(resource, U07ImportOptions{
			DumpAll:         false,
			ReplaceExisting: false,
			KeepOwners:      false,
			SQLiteDatabase:  u07DefaultSQLiteFile(database),
		}),
	}

	return view, nil
}

// u07CanManage reports whether the user may change the backup schedules.
func u07CanManage(r *web.Request, database *u06Database) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return auth.Allows(r.Context(), user, policies.ManageDatabaseBackups(database.resource()))
}

// u07CanDelete reports whether the user may delete the database and its
// backup executions.
func u07CanDelete(r *web.Request, database *u06Database) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return auth.Allows(r.Context(), user, policies.DeleteDatabase(database.resource()))
}

// u07RedirectToDatabase answers the general page of the database.
func u07RedirectToDatabase(r *web.Request) *web.Response {
	return web.Redirect("/project/" + r.PathValue("project_uuid") + "/environment/" + r.PathValue("environment_uuid") +
		"/database/" + r.PathValue("database_uuid"))
}

// u07BackupsHref is the backups page of the database.
func u07BackupsHref(r *web.Request) string {
	return "/project/" + r.PathValue("project_uuid") + "/environment/" + r.PathValue("environment_uuid") +
		"/database/" + r.PathValue("database_uuid") + "/backups"
}

// u07SQLiteFiles lists the configured files of a SQLite database.
func u07SQLiteFiles(database *u06Database) []string {
	sqlite, ok := database.Model.(*models.StandaloneSqlite)
	if !ok {
		return []string{}
	}

	return sqlite.DatabaseFiles()
}

// u07DefaultSQLiteFile is the first configured file of a SQLite database.
func u07DefaultSQLiteFile(database *u06Database) string {
	files := u07SQLiteFiles(database)
	if len(files) == 0 {
		return ""
	}

	return files[0]
}
