package databases

// A-11b: GET /api/v1/databases/{uuid}/logs.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/scheduledjobs"
	"app/internal/ssh"
	"app/models"
)

var a11bAnsiColors = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// A11bLogs answers GET /api/v1/databases/{uuid}/logs with the container logs of
// a running database, with its secrets hidden.
func A11bLogs(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, _ int64) *web.Response {
		server, err := a11ServerOf(r.Context(), database.Row)
		if err != nil {
			return web.Fail(err)
		}
		if server == nil {
			return a11Message(http.StatusBadRequest, "Database is not running.")
		}

		container, err := a11bDatabaseContainer(r, server, database)
		if err != nil {
			return web.Fail(err)
		}
		if container == "" {
			return a11Message(http.StatusBadRequest, "Database is not running.")
		}

		lines := docker.NormalizeLogLines(r.URL.Query().Get("lines"), 100, 10000)
		showTimestamps := docker.ParseLogTimestampFlag(r.URL.Query().Get("show_timestamps"))
		output, err := a11bRunOnServer(r, server, docker.ContainerLogsCommand(false, container, lines, showTimestamps))
		if err != nil {
			return web.Fail(fmt.Errorf("read the logs of database %s: %w", database.Row.UUID, err))
		}

		logs := a11bAnsiColors.ReplaceAllString(output, "")
		secrets, err := a11bLogSecrets(r.Context(), database)
		if err != nil {
			return web.Fail(err)
		}
		logs = secrets.Redact(logs)

		return web.JSON(map[string]any{"logs": logs})
	})
}

// a11bDatabaseContainer is the first container of the database, or the empty
// string when it does not run.
func a11bDatabaseContainer(r *web.Request, server *models.Server, database a11bDatabase) (string, error) {
	if server.IsSwarm() {
		return "", nil
	}
	command, err := a11bRunOnServer(r, server, docker.DockerPsByOwnerCommands("database", database.Row.UUID, nil, "{{json .}}", true, nil)...)
	if err != nil {
		return "", fmt.Errorf("list the containers of database %s: %w", database.Row.UUID, err)
	}
	for _, line := range strings.Split(command, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container struct {
			ID string `json:"ID"`
		}
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return "", nil
		}
		if container.ID != "" {
			return container.ID, nil
		}
	}

	return "", nil
}

// a11bRunOnServer runs one command batch on the server over SSH.
func a11bRunOnServer(r *web.Request, server *models.Server, lines ...string) (string, error) {
	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return "", err
	}
	result, err := ssh.NewRunner(ssh.DefaultOptions()).Run(r.Context(), target, lines, ssh.RunOptions{})
	if err != nil {
		return "", err
	}

	return result.Stdout, nil
}

// a11bLogSecrets are the values that the log output of a database hides: its
// password columns, and its secret environment variables.
func a11bLogSecrets(ctx context.Context, database a11bDatabase) (scheduledjobs.Secrets, error) {
	secrets := scheduledjobs.Secrets{}
	for _, value := range a11bDatabasePasswords(database.Row) {
		secrets.Locked = append(secrets.Locked, value)
	}
	variables, err := a11bEnvironmentVariables(ctx, database)
	if err != nil {
		return secrets, err
	}
	redactAll := a11bRedactsAllEnvValues(database.Row)
	for index := range variables {
		variable := &variables[index]
		value := variable.PlainValue()
		if value == "" {
			continue
		}
		switch {
		case variable.IsShownOnce:
			secrets.Locked = append(secrets.Locked, value)
		case redactAll:
			secrets.Known = append(secrets.Known, value)
		}
	}

	return secrets, nil
}

// a11bRedactsAllEnvValues reports whether a database hides every environment
// value in its logs.
func a11bRedactsAllEnvValues(row a10Row) bool {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneMysql:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneMariadb:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneMongodb:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneRedis:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneKeydb:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneDragonfly:
		return database.RedactsAllEnvValuesInLogs()
	case *models.StandaloneClickhouse:
		return database.RedactsAllEnvValuesInLogs()
	}

	return true
}

// a11bDatabasePasswords reads the stored password columns of a database.
func a11bDatabasePasswords(row a10Row) []string {
	values := make([]string, 0, 4)
	add := func(value string) {
		if value != "" {
			values = append(values, value)
		}
	}
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		add(database.PostgresPassword.Value)
	case *models.StandaloneMysql:
		add(database.MysqlPassword.Value)
		add(database.MysqlRootPassword.Value)
	case *models.StandaloneMariadb:
		add(database.MariadbPassword.Value)
		add(database.MariadbRootPassword.Value)
	case *models.StandaloneMongodb:
		add(database.MongoInitdbRootPassword.Value)
	case *models.StandaloneKeydb:
		add(database.KeydbPassword.Value)
	case *models.StandaloneDragonfly:
		add(database.DragonflyPassword.Value)
	case *models.StandaloneClickhouse:
		add(database.ClickhouseAdminPassword.Value)
	}

	return values
}
