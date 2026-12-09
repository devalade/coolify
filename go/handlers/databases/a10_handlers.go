package databases

import (
	"fmt"
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// A10Index answers GET /api/v1/databases: every standalone database of the
// projects of the token's team, with its backup configuration and the
// attributes the PHP controller exposes.
func A10Index(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}

	projects, err := model.Query[models.Project]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the projects of team %d: %w", teamID, err))
	}

	databases := make([]map[string]any, 0, 9*len(projects))
	for _, project := range projects {
		rows, err := a10DatabasesOfProject(r, project.ID)
		if err != nil {
			return web.Fail(err)
		}
		for _, row := range rows {
			array, err := a10DatabaseArray(r, row, a10Secrets(r, row))
			if err != nil {
				return web.Fail(err)
			}
			backups, err := a11bBackupConfigs(r.Context(), teamID, a11bFromRow(row), a10Secrets(r, row))
			if err != nil {
				return web.Fail(err)
			}
			array["backup_configs"] = backups
			databases = append(databases, array)
		}
	}

	return web.JSON(databases)
}

// A10Show answers GET /api/v1/databases/{uuid}.
func A10Show(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a10Message(http.StatusNotFound, "UUID is required.")
	}

	row, found, err := a10DatabaseByUUID(r, uuid, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a10Message(http.StatusNotFound, "Database not found.")
	}

	array, err := a10DatabaseArray(r, row, a10Secrets(r, row))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(array)
}
