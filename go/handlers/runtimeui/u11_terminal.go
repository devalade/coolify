package runtimeui

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"go.laravel.com/web"

	"app/internal/docker"
	"app/internal/serverops"
	"app/models"
)

// U11NotAllowedMessage is Terminal::NOT_ALLOWED_MESSAGE. A denied and an
// unknown target get the same text, so another team's resources stay hidden.
const U11NotAllowedMessage = "You are not allowed to open a terminal for this resource."

// U11IssueTerminalSession mints the one-time token that the terminal server
// redeems. The session service belongs to U-16, which sets this hook; until
// then the endpoint validates the target and answers that sessions are not
// wired.
var U11IssueTerminalSession func(r *web.Request, server *models.Server, container string, mode string) (string, error)

// errU11TerminalNotWired is the answer while U-16 has not set the hook.
var errU11TerminalNotWired = errors.New("Terminal sessions are not available yet.")

// U11TerminalOption is one entry of the container picker.
type U11TerminalOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// U11TerminalServer is one server of the picker.
type U11TerminalServer struct {
	UUID            string `json:"uuid"`
	Name            string `json:"name"`
	TerminalEnabled bool   `json:"terminalEnabled"`
}

// U11TerminalState is the answer of GET /terminal/containers.
type U11TerminalState struct {
	Loaded     bool                `json:"loaded"`
	Servers    []U11TerminalServer `json:"servers"`
	Containers []U11TerminalOption `json:"containers"`
	Errors     map[string]string   `json:"errors"`
}

// terminalContainers is ExecuteContainerCommand::loadContainers(): the running
// containers on the servers that allow a terminal, sorted by name.
func (s *U11Subject) terminalContainers(ctx context.Context) ([]U11Container, map[string]string) {
	containers := []U11Container{}
	errorsByServer := map[string]string{}
	for index, server := range s.functionalServers() {
		if !server.IsTerminalEnabled() {
			continue
		}
		switch s.Kind {
		case U11KindApplication:
			listed, err := s.containersOn(ctx, server, index)
			if err != nil {
				errorsByServer[server.UUID] = u11cPublicError(ctx, server, err)

				continue
			}
			for _, container := range listed {
				if container.State == "running" {
					containers = append(containers, container)
				}
			}
		case U11KindDatabase:
			if strings.HasPrefix(s.Status, "running") {
				containers = append(containers, U11Container{Server: server.UUID, ServerName: server.Name, Name: s.UUID})
			}
		case U11KindService:
			for _, part := range s.Parts {
				if part.Running {
					containers = append(containers, U11Container{Server: server.UUID, ServerName: server.Name, Name: part.Name + "-" + s.UUID})
				}
			}
		}
	}
	sort.SliceStable(containers, func(left, right int) bool { return containers[left].Name < containers[right].Name })

	return containers, errorsByServer
}

// U11TerminalContainers answers GET /terminal/containers.
func U11TerminalContainers(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		state := U11TerminalState{
			Loaded:     true,
			Servers:    []U11TerminalServer{},
			Containers: []U11TerminalOption{},
			Errors:     map[string]string{},
		}
		for _, server := range subject.functionalServers() {
			state.Servers = append(state.Servers, U11TerminalServer{UUID: server.UUID, Name: server.Name, TerminalEnabled: server.IsTerminalEnabled()})
		}
		sort.SliceStable(state.Servers, func(left, right int) bool {
			return state.Servers[left].TerminalEnabled && !state.Servers[right].TerminalEnabled
		})

		containers, errorsByServer := subject.terminalContainers(r.Context())
		state.Errors = errorsByServer
		for _, container := range containers {
			state.Containers = append(state.Containers, U11TerminalOption{
				Value: container.Server + ":" + container.Name,
				Label: container.Name + " · " + container.ServerName,
			})
		}

		return web.JSON(state)
	}
}

// U11TerminalSession answers POST /terminal/session: connectToContainer() and
// Terminal::sendTerminalCommand().
func U11TerminalSession(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		var form struct {
			Container string `json:"container"`
			Mode      string `json:"mode"`
		}
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		if form.Container == "" || form.Container == "default" {
			return u11Error(http.StatusUnprocessableEntity, "Please select a container.")
		}
		serverUUID, name, found := strings.Cut(form.Container, ":")
		if !found || !U11ValidContainerName(name) {
			return u11Error(http.StatusUnprocessableEntity, "Invalid container name format")
		}

		containers, _ := subject.terminalContainers(r.Context())
		var target *U11Container
		for index := range containers {
			if containers[index].Server == serverUUID && containers[index].Name == name {
				target = &containers[index]
			}
		}
		server := subject.serverByUUID(serverUUID)
		if target == nil || server == nil {
			return u11Error(http.StatusForbidden, U11NotAllowedMessage)
		}
		if !server.IsTerminalEnabled() || server.IsForceDisabled() || server.IsTransferredAway() {
			return u11Error(http.StatusForbidden, "Terminal access is disabled on this server.")
		}

		remote, err := U11RemoteFor(r.Context(), server)
		if err != nil {
			return u11Error(http.StatusBadGateway, u11cPublicError(r.Context(), server, err))
		}
		hasShell := u11HasShell(r.Context(), remote, server, name)
		attachAvailable := u11KeepsStdinOpen(r.Context(), remote, server, name)
		mode := U11ResolveTerminalMode(form.Mode, attachAvailable)
		if mode == "shell" && !hasShell {
			return u11Error(http.StatusUnprocessableEntity, "No shell is available in this container.")
		}
		if U11IssueTerminalSession == nil {
			return u11Error(http.StatusNotImplemented, errU11TerminalNotWired.Error())
		}
		token, err := U11IssueTerminalSession(r, server, name, mode)
		var refusal U16Refusal
		if errors.As(err, &refusal) {
			return u11Error(refusal.RefusalStatus(), refusal.Error())
		}
		if err != nil {
			u11cLogError(r.Context(), "terminal session could not start", server, err)

			return u11Error(http.StatusBadGateway, "Could not start the terminal session on "+server.Name+".")
		}

		return web.JSON(map[string]any{
			"token":           token,
			"mode":            mode,
			"hasShell":        hasShell,
			"attachAvailable": attachAvailable,
		})
	}
}

// U11ResolveTerminalMode is Terminal::resolveMode(): attach only when the
// container keeps stdin open.
func U11ResolveTerminalMode(requested string, attachAvailable bool) string {
	switch requested {
	case "attach":
		if attachAvailable {
			return "attach"
		}

		return "shell"
	case "shell":
		return "shell"
	}
	if attachAvailable {
		return "attach"
	}

	return "shell"
}

// u11HasShell is Terminal::checkShellAvailability().
func u11HasShell(ctx context.Context, remote U11Remote, server *models.Server, container string) bool {
	escaped := docker.EscapeShellValue(container)
	sudo := u11Sudo(server)
	_, err := remote.Execute(ctx, []string{
		sudo + "docker exec " + escaped + " bash -c 'exit 0' 2>/dev/null || " + sudo + "docker exec " + escaped + " sh -c 'exit 0' 2>/dev/null",
	}, serverops.ExecOptions{NoSudo: true})

	return err == nil
}

// u11KeepsStdinOpen is Terminal::containerKeepsStdinOpen().
func u11KeepsStdinOpen(ctx context.Context, remote U11Remote, server *models.Server, container string) bool {
	output, err := remote.Execute(ctx, []string{
		u11Sudo(server) + "docker inspect --format '{{.Config.OpenStdin}}' " + docker.EscapeShellValue(container) + " 2>/dev/null",
	}, serverops.ExecOptions{NoSudo: true})

	return err == nil && strings.HasPrefix(strings.TrimSpace(output), "true")
}

func u11Sudo(server *models.Server) string {
	if server.IsNonRoot() {
		return "sudo "
	}

	return ""
}
