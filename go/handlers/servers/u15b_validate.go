package servers

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/serverops"
	"app/models"
)

// U15b's validation page: App\Livewire\Server\ValidateAndInstall.

// u15bValidationSessionKey keeps the checkpoints of the last run for the
// redirect.
const u15bValidationSessionKey = "u15b_validation_checkpoints"

// U15bCheckpoint is one line of the validation list.
type U15bCheckpoint struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// u15bCheckpointTitles are the steps of the list, in order.
var u15bCheckpointTitles = [][2]string{
	{"Server is reachable", "Verify SSH connectivity and key-based authentication"},
	{"Supported OS type", "Confirm a supported Linux distribution"},
	{"Prerequisites are installed", "Install required system packages when missing"},
	{"Docker is installed", "Install or detect Docker Engine"},
	{"Docker Compose is installed", "Install or detect Docker Compose"},
	{"Minimum Docker version", "Require a supported Docker Engine version"},
}

// U15Validate answers GET /server/{server_uuid}/validate: the validation
// checkpoints of the server page dialog.
func U15Validate(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	checkpoints, _ := r.Session().Pull[[]U15bCheckpoint](u15bValidationSessionKey)
	if checkpoints == nil {
		checkpoints = u15bSavedCheckpoints(server)
	}

	return inertia.Render("Server/Validate", inertia.Props{
		"server":      u13Summary(server),
		"canManage":   canManage,
		"checkpoints": checkpoints,
		"logs":        u15bOptionalText(server.ValidationLogs),
		"validating":  server.IsValidating,
	})
}

// u15bSavedCheckpoints fills the list from the stored state: a validated
// server is all success, a validating one is running, and a server with logs
// stopped at its error.
func u15bSavedCheckpoints(server *models.Server) []U15bCheckpoint {
	checkpoints := make([]U15bCheckpoint, 0, len(u15bCheckpointTitles))
	for _, entry := range u15bCheckpointTitles {
		status := "pending"
		switch {
		case server.IsValidating:
			status = "running"
		case server.IsFunctional():
			status = "success"
		case server.ValidationLogs != nil && *server.ValidationLogs != "":
			status = "pending"
		}
		checkpoints = append(checkpoints, U15bCheckpoint{Title: entry[0], Description: entry[1], Status: status})
	}

	return checkpoints
}

// U15ValidateRun answers POST /server/{server_uuid}/validate/run: run the
// checks once and record their checkpoints. The install steps are limited to
// one attempt per run, as each retry is a separate click.
func U15ValidateRun(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	if !server.CanBeValidated() {
		u13FlashToast(r, "error", "This server was transferred to another Coolify instance and cannot be revalidated here.")

		return web.Back()
	}
	exec, err := u15bServeropsExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	checkpoints, message := u15bRunValidation(r.Context(), exec, server)
	r.Session().Put(u15bValidationSessionKey, checkpoints)
	if message != "" {
		u13FlashToast(r, "error", message)
		if err := models.F14Update(r.Context(), server, db.Values{"validation_logs": message, "is_validating": false}); err != nil {
			return web.Fail(fmt.Errorf("record the validation log of server %d: %w", server.ID, err))
		}

		return web.Back()
	}
	if err := models.F14Update(r.Context(), server, db.Values{"validation_logs": nil, "is_validating": false}); err != nil {
		return web.Fail(fmt.Errorf("finish the validation of server %d: %w", server.ID, err))
	}
	u13FlashToast(r, "success", "Server validated.")
	u15bAudit(r, server, "ui.server.validated", nil)

	return web.Back()
}

// u15bRunValidation runs the six checks and returns their checkpoints and the
// message of the step that failed.
func u15bRunValidation(ctx context.Context, exec serverops.Executor, server *models.Server) ([]U15bCheckpoint, string) {
	checkpoints := make([]U15bCheckpoint, 0, len(u15bCheckpointTitles))
	add := func(index int, status string) {
		checkpoints = append(checkpoints, U15bCheckpoint{
			Title:       u15bCheckpointTitles[index][0],
			Description: u15bCheckpointTitles[index][1],
			Status:      status,
		})
	}
	fail := func(index int, message string) ([]U15bCheckpoint, string) {
		add(index, "error")
		for rest := index + 1; rest < len(u15bCheckpointTitles); rest++ {
			add(rest, "pending")
		}

		return checkpoints, message
	}

	if err := serverops.ValidateConnection(ctx, exec); err != nil {
		return fail(0, serverops.ReachabilityMessage(err, ""))
	}
	add(0, "success")

	_, supported, err := serverops.ValidateOS(ctx, exec)
	if err != nil {
		return fail(1, err.Error())
	}
	if !supported {
		return fail(1, "The server runs an unsupported operating system.")
	}
	add(1, "success")

	prerequisites, err := serverops.ValidatePrerequisites(ctx, exec)
	if err != nil {
		return fail(2, err.Error())
	}
	if !prerequisites.Success {
		if err := serverops.InstallPrerequisites(ctx, exec); err != nil {
			return fail(2, err.Error())
		}
		prerequisites, err = serverops.ValidatePrerequisites(ctx, exec)
		if err != nil {
			return fail(2, err.Error())
		}
	}
	if !prerequisites.Success {
		return fail(2, serverops.PrerequisitesNotInstalledMessage(prerequisites.Missing))
	}
	add(2, "success")

	engineInstalled, err := serverops.ValidateDockerEngine(ctx, exec)
	if err != nil {
		return fail(3, err.Error())
	}
	composeInstalled, err := serverops.ValidateDockerCompose(ctx, exec)
	if err != nil {
		return fail(4, err.Error())
	}
	if !engineInstalled || !composeInstalled {
		if err := serverops.InstallDocker(ctx, exec, serverops.DockerInstallHooks{CACertificateExists: true}); err != nil {
			return fail(3, err.Error())
		}
		engineInstalled, err = serverops.ValidateDockerEngine(ctx, exec)
		if err != nil {
			return fail(3, err.Error())
		}
		composeInstalled, err = serverops.ValidateDockerCompose(ctx, exec)
		if err != nil {
			return fail(4, err.Error())
		}
	}
	if !engineInstalled {
		return fail(3, serverops.DockerNotInstalledMessage(""))
	}
	add(3, "success")
	if !composeInstalled {
		return fail(4, "Docker Compose is not installed. Please install Docker manually before continuing: https://docs.docker.com/engine/install/#server.")
	}
	add(4, "success")

	valid, version, _, err := serverops.ValidateDockerEngineVersion(ctx, exec)
	if err != nil {
		return fail(5, err.Error())
	}
	if !valid {
		user := ""
		if server.User != "" {
			user = strings.TrimSpace(server.User)
		}
		return fail(5, serverops.DockerEngineVersionError(version, user, ""))
	}
	add(5, "success")

	return checkpoints, ""
}
