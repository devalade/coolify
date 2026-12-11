package terminalui

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/internal/docker"
	"app/internal/serverops"
	"app/internal/terminalsession"
	"app/models"
)

// u16ListTimeout is the 45 second limit of Server::loadAllContainers().
const u16ListTimeout = 45 * time.Second

// U16Server is a server of the terminal picker.
type U16Server struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U16Container is a running container of the terminal picker. Value is the
// server uuid and the container name, as the PHP picker writes it.
type U16Container struct {
	Value      string `json:"value"`
	Name       string `json:"name"`
	Label      string `json:"label"`
	Server     string `json:"server"`
	ServerUUID string `json:"serverUuid"`
}

// u16Servers is Server::isReachable() filtered by isTerminalEnabled(): the
// reachable servers of the team that allow a terminal. A disabled or archived
// server is left out, as no session can start on it.
func u16Servers(r *web.Request, teamID int64) ([]models.Server, error) {
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		With("settings").
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, err
	}

	enabled := make([]models.Server, 0, len(servers))
	for index := range servers {
		server := servers[index]
		if server.Settings != nil && server.Settings.IsReachable && server.IsTerminalEnabled() &&
			!server.IsForceDisabled() && !server.IsTransferredAway() {
			enabled = append(enabled, server)
		}
	}

	return enabled, nil
}

// U16Index answers GET /terminal, the page of App\Livewire\Terminal\Index.
func U16Index(r *web.Request) *web.Response {
	_, teamID, failure := u16Actor(r)
	if failure != nil {
		return web.RedirectRoute("dashboard")
	}
	servers, err := u16Servers(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	rows := make([]U16Server, 0, len(servers))
	for index := range servers {
		rows = append(rows, U16Server{UUID: servers[index].UUID, Name: servers[index].Name})
	}

	return inertia.Render("Terminal/Index", inertia.Props{"servers": rows})
}

// U16Targets answers GET /terminal/targets: the running containers of the
// functional servers (getAllActiveContainers()). The page loads it after it
// renders, because every server answers over SSH.
func U16Targets(r *web.Request) *web.Response {
	_, teamID, failure := u16Actor(r)
	if failure != nil {
		return failure.response()
	}
	servers, err := u16Servers(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	containers := []U16Container{}
	problems := map[string]string{}
	for index := range servers {
		server := &servers[index]
		if !server.IsFunctional() {
			continue
		}
		names, err := u16RunningContainers(r, server)
		if err != nil {
			slog.WarnContext(r, "terminal: list the containers of a server", "server_id", server.ID, "server_uuid", server.UUID, "error", err)
			problems[server.UUID] = "Could not connect to " + server.Name + ". Check that the server is reachable and its SSH key is valid."

			continue
		}
		for _, name := range names {
			containers = append(containers, U16Container{
				Value:      server.UUID + ":" + name,
				Name:       name,
				Label:      server.Name + " · " + name,
				Server:     server.Name,
				ServerUUID: server.UUID,
			})
		}
	}
	sort.SliceStable(containers, func(left, right int) bool { return containers[left].Name < containers[right].Name })

	rows := make([]U16Server, 0, len(servers))
	for index := range servers {
		rows = append(rows, U16Server{UUID: servers[index].UUID, Name: servers[index].Name})
	}

	return web.JSON(map[string]any{"servers": rows, "containers": containers, "errors": problems})
}

// u16RunningContainers lists the names of the running containers of a server.
// A name that is not a plain container name is left out, because it could not
// be opened anyway.
func u16RunningContainers(ctx context.Context, server *models.Server) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, u16ListTimeout)
	defer cancel()

	remote, err := runtimeui.U11RemoteFor(ctx, server)
	if err != nil {
		return nil, err
	}
	output, err := remote.Execute(ctx, []string{
		docker.RemoteCommandWithTimeout("docker ps -a --format '{{json .}}'", 30),
	}, serverops.ExecOptions{})
	if err != nil {
		return nil, err
	}

	names := []string{}
	for _, row := range docker.ParseContainerJSONLines(output) {
		state, _ := row["State"].(string)
		name, _ := row["Names"].(string)
		if strings.Contains(strings.ToLower(state), "running") && terminalsession.IsValidContainerName(name) {
			names = append(names, name)
		}
	}

	return names, nil
}

// U16Config answers GET /terminal/config: where the browser finds the terminal
// server (window.terminalConfig).
func U16Config(*web.Request) *web.Response {
	return web.JSON(u16Config()).WithStatus(http.StatusOK)
}
