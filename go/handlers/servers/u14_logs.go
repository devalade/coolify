package servers

import (
	"fmt"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/docker"
	"app/models"
)

// U14ProxyLogs answers GET /server/{server_uuid}/proxy/logs, the screen of
// App\Livewire\Server\Proxy\Logs.
func U14ProxyLogs(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}

	return inertia.Render("Server/ProxyLogs", inertia.Props{
		"server":    u13Summary(server),
		"status":    u14ProxyStatus(server),
		"container": "coolify-proxy",
	})
}

// U14SentinelLogs answers GET /server/{server_uuid}/sentinel/logs, the screen
// of App\Livewire\Server\Sentinel\Logs.
func U14SentinelLogs(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u14RequireSentinel(r, server); response != nil {
		return response
	}
	label, statusType := u14SentinelLogStatus(u14SentinelStatus(server))

	return inertia.Render("Server/SentinelLogs", inertia.Props{
		"server":      u13Summary(server),
		"enabled":     server.IsSentinelEnabled(),
		"statusLabel": label,
		"statusType":  statusType,
		"container":   "coolify-sentinel",
	})
}

// U14ProxyLogsData answers GET /server/{server_uuid}/proxy/logs/data.
func U14ProxyLogsData(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}

	return u14ContainerLogs(r, server, "coolify-proxy")
}

// U14SentinelLogsData answers GET /server/{server_uuid}/sentinel/logs/data.
func U14SentinelLogsData(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireSentinel(r, server); response != nil {
		return response
	}

	return u14ContainerLogs(r, server, "coolify-sentinel")
}

// u14ContainerLogs runs docker logs for one container of the server.
func u14ContainerLogs(r *web.Request, server *models.Server, container string) *web.Response {
	lines := docker.NormalizeLogLines(r.URL.Query().Get("lines"), 100, 50000)
	timestamps := docker.ParseLogTimestampFlag(r.URL.Query().Get("timestamps"))
	command := docker.ContainerLogsCommand(server.IsSwarm(), container, lines, timestamps)
	output, err := u14RunSSH(r.Context(), server, []string{command}, false)
	if err != nil {
		return web.JSON(map[string]any{
			"logs":  output,
			"error": fmt.Sprintf("Could not read the logs of %s: %s", container, err),
		})
	}

	return web.JSON(map[string]any{"logs": output, "error": ""})
}

// u14SentinelLogStatus is the label and badge type of the Sentinel log page.
func u14SentinelLogStatus(status string) (string, string) {
	switch status {
	case "waiting":
		return "Waiting for first report", "warning"
	case "in_sync":
		return "In sync", "success"
	default:
		return "Out of sync", "warning"
	}
}
