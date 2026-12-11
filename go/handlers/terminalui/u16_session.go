package terminalui

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/internal/docker"
	"app/internal/serverops"
	"app/internal/teamscope"
	"app/internal/terminalsession"
	"app/models"
	"app/policies"
)

// U16NotAllowedMessage is Terminal::NOT_ALLOWED_MESSAGE. A denied and an
// unknown target get the same text, so another team's resources stay hidden.
const U16NotAllowedMessage = runtimeui.U11NotAllowedMessage

// u16Failure is a refusal to start a session. The text is shown to the user.
type u16Failure struct {
	Status  int
	Message string
}

func (f *u16Failure) Error() string { return f.Message }

// RefusalStatus is the HTTP status of the refusal (runtimeui.U16Refusal).
func (f *u16Failure) RefusalStatus() int { return f.Status }

func (f *u16Failure) response() *web.Response {
	return web.JSON(map[string]any{"error": f.Message}).WithStatus(f.Status)
}

// u16Actor is the signed-in user and the team of the browser session.
func u16Actor(r *web.Request) (*models.User, int64, *u16Failure) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, 0, &u16Failure{http.StatusUnauthorized, "Authentication required"}
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, 0, &u16Failure{http.StatusForbidden, U16NotAllowedMessage}
	}

	return user, teamID, nil
}

// u16Authorize is the start of Terminal::sendTerminalCommand(): the user is an
// admin of the team, the server belongs to the team and the user may view it,
// and terminal access is on.
func u16Authorize(r *web.Request, serverUUID string) (*models.User, int64, *models.Server, *u16Failure) {
	user, teamID, failure := u16Actor(r)
	if failure != nil {
		return nil, 0, nil, failure
	}
	admin, err := user.IsAdminOfTeam(r, teamID)
	if err != nil {
		slog.ErrorContext(r, "terminal: read the team role", "user_id", user.ID, "team_id", teamID, "error", err)

		return nil, 0, nil, &u16Failure{http.StatusInternalServerError, "Could not start the terminal session."}
	}
	if !admin {
		return nil, 0, nil, &u16Failure{http.StatusForbidden, U16NotAllowedMessage}
	}

	server, err := terminalsession.OwnedServer(r, teamID, serverUUID)
	if err != nil {
		slog.ErrorContext(r, "terminal: load the server", "server_uuid", serverUUID, "error", err)

		return nil, 0, nil, &u16Failure{http.StatusInternalServerError, "Could not start the terminal session."}
	}
	if server == nil {
		return nil, 0, nil, &u16Failure{http.StatusForbidden, U16NotAllowedMessage}
	}
	if allowed, err := auth.Can(r, policies.ViewServer(server)); err != nil || !allowed {
		return nil, 0, nil, &u16Failure{http.StatusForbidden, U16NotAllowedMessage}
	}
	if !server.IsTerminalEnabled() || server.IsForceDisabled() || server.IsTransferredAway() {
		return nil, 0, nil, &u16Failure{http.StatusForbidden, "Terminal access is disabled on this server."}
	}

	return user, teamID, server, nil
}

// u16Issue stores the token of one target. container is empty for the shell of
// the server.
func u16Issue(r *web.Request, user *models.User, teamID int64, server *models.Server, container, mode string) (string, *u16Failure) {
	var target *string
	if container != "" {
		target = &container
	}
	token, err := u16Service().Issue(r, terminalsession.Request{
		User:       user,
		TeamID:     teamID,
		ServerUUID: server.UUID,
		Container:  target,
		Mode:       mode,
		ClientIP:   r.IP(),
		UserAgent:  r.Header.Get("User-Agent"),
	})
	if err != nil {
		slog.ErrorContext(r, "terminal: issue a token", "server_uuid", server.UUID, "error", err)

		return "", &u16Failure{http.StatusInternalServerError, "Could not start the terminal session."}
	}

	return token, nil
}

// U16IssueForResource is the hook of the resource terminal tabs
// (runtimeui.U11IssueTerminalSession). Those pages have checked the container
// against the resource; the rest of the rules of the terminal run here again.
func U16IssueForResource(r *web.Request, server *models.Server, container, mode string) (string, error) {
	user, teamID, owned, failure := u16Authorize(r, server.UUID)
	if failure != nil {
		return "", failure
	}
	if failure := u16CheckContainer(r, owned, container); failure != nil {
		return "", failure
	}
	token, failure := u16Issue(r, user, teamID, owned, container, mode)
	if failure != nil {
		return "", failure
	}

	return token, nil
}

// u16CheckContainer refuses a container name that is not a plain name or a
// container that is not running.
func u16CheckContainer(r *web.Request, server *models.Server, container string) *u16Failure {
	if !terminalsession.IsValidContainerName(container) {
		return &u16Failure{http.StatusUnprocessableEntity, "The container name is not valid."}
	}
	running, err := U16Backend.ContainerRunning(r, server, container)
	if err != nil {
		slog.WarnContext(r, "terminal: check the container", "server_uuid", server.UUID, "error", err)

		return &u16Failure{http.StatusBadGateway, "Could not reach " + server.Name + "."}
	}
	if !running {
		return &u16Failure{http.StatusUnprocessableEntity, "The container is not running."}
	}

	return nil
}

// U16TokenRequest asks for a session on a server or one of its containers.
type U16TokenRequest struct {
	Server    string `json:"server"`
	Container string `json:"container"`
	Mode      string `json:"mode"`
}

func (f *U16TokenRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Server, rule.Required, rule.Max(64)),
		rule.Field(&f.Container, rule.Max(255)),
		rule.Field(&f.Mode, rule.Max(16)),
	)
}

// U16Token answers POST /terminal/token: Terminal::sendTerminalCommand() for
// the terminal pages. It answers the token and the mode to start.
func U16Token(r *web.Request) *web.Response {
	form, err := r.Validate[U16TokenRequest]()
	if err != nil {
		return web.Fail(err)
	}
	user, teamID, server, failure := u16Authorize(r, form.Server)
	if failure != nil {
		return failure.response()
	}

	mode := terminalsession.ModeHost
	hasShell, attachAvailable := true, false
	if form.Container != "" {
		if failure := u16CheckContainer(r, server, form.Container); failure != nil {
			return failure.response()
		}
		remote, err := runtimeui.U11RemoteFor(r, server)
		if err != nil {
			slog.WarnContext(r, "terminal: open the remote", "server_uuid", server.UUID, "error", err)

			return (&u16Failure{http.StatusBadGateway, "Could not reach " + server.Name + "."}).response()
		}
		hasShell = u16HasShell(r, remote, server, form.Container)
		attachAvailable = u16KeepsStdinOpen(r, remote, server, form.Container)
		mode = runtimeui.U11ResolveTerminalMode(form.Mode, attachAvailable)
		if mode == terminalsession.ModeShell && !hasShell {
			return (&u16Failure{http.StatusUnprocessableEntity, "No shell is available in this container."}).response()
		}
	}

	token, failure := u16Issue(r, user, teamID, server, form.Container, mode)
	if failure != nil {
		return failure.response()
	}

	return web.JSON(map[string]any{
		"token":           token,
		"mode":            mode,
		"hasShell":        hasShell,
		"attachAvailable": attachAvailable,
	})
}

// u16HasShell is Terminal::checkShellAvailability().
func u16HasShell(ctx context.Context, remote runtimeui.U11Remote, server *models.Server, container string) bool {
	escaped := docker.EscapeShellValue(container)
	sudo := u16Sudo(server)
	_, err := remote.Execute(ctx, []string{
		sudo + "docker exec " + escaped + " bash -c 'exit 0' 2>/dev/null || " + sudo + "docker exec " + escaped + " sh -c 'exit 0' 2>/dev/null",
	}, serverops.ExecOptions{NoSudo: true})

	return err == nil
}

// u16KeepsStdinOpen is Terminal::containerKeepsStdinOpen().
func u16KeepsStdinOpen(ctx context.Context, remote runtimeui.U11Remote, server *models.Server, container string) bool {
	output, err := remote.Execute(ctx, []string{
		u16Sudo(server) + "docker inspect --format '{{.Config.OpenStdin}}' " + docker.EscapeShellValue(container) + " 2>/dev/null",
	}, serverops.ExecOptions{NoSudo: true})

	return err == nil && strings.HasPrefix(strings.TrimSpace(output), "true")
}

func u16Sudo(server *models.Server) string {
	if server.IsNonRoot() {
		return "sudo "
	}

	return ""
}

// U16Auth answers POST /terminal/auth. The terminal server calls it with the
// cookie of the browser; reaching this handler through the terminal gate and
// the session is the answer.
func U16Auth(r *web.Request) *web.Response {
	if !auth.Check(r) {
		return web.JSON(map[string]any{"authenticated": false}).WithStatus(http.StatusUnauthorized)
	}

	return web.JSON(map[string]any{"authenticated": true})
}

// U16AuthIPs answers POST /terminal/auth/ips: the addresses of the servers of
// the active team that allow a terminal. The terminal server refuses an SSH
// command to any other host.
func U16AuthIPs(r *web.Request) *web.Response {
	_, teamID, failure := u16Actor(r)
	if failure != nil {
		return web.JSON(map[string]any{"ipAddresses": []string{}}).WithStatus(failure.Status)
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		With("settings").
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	addresses := []string{}
	seen := map[string]bool{}
	for index := range servers {
		address := servers[index].IP
		if servers[index].IsTerminalEnabled() && address != "" && !seen[address] {
			seen[address] = true
			addresses = append(addresses, address)
		}
	}
	if u16IsDev(r) {
		for _, address := range []string{"coolify-testing-host", "host.docker.internal", "localhost", "127.0.0.1"} {
			if !seen[address] {
				seen[address] = true
				addresses = append(addresses, address)
			}
		}
	}

	return web.JSON(map[string]any{"ipAddresses": addresses})
}

// U16SessionRequest redeems a token.
type U16SessionRequest struct {
	Token string `json:"token"`
}

func (f *U16SessionRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Token, rule.Required, rule.Size(64)))
}

// U16Session answers POST /terminal/session: the terminal server redeems a
// token for the SSH command of the session.
func U16Session(r *web.Request) *web.Response {
	form, err := r.Validate[U16SessionRequest]()
	if err != nil {
		return web.Fail(err)
	}
	user, teamID, failure := u16Actor(r)
	if failure != nil {
		return failure.response()
	}

	redeemed, err := u16Service().Redeem(r, user, teamID, form.Token)
	if err != nil {
		return u16ServiceFailure(r, err)
	}

	return web.JSON(redeemed)
}

// U16SessionCheckRequest names a live session.
type U16SessionCheckRequest struct {
	SessionID string `json:"session_id"`
}

func (f *U16SessionCheckRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.SessionID, rule.Required, rule.Size(64)))
}

// U16SessionCheck answers POST /terminal/session/check. It has no page gate:
// the check uses the team of the server, because the user can switch teams in
// another tab.
func U16SessionCheck(r *web.Request) *web.Response {
	form, err := r.Validate[U16SessionCheckRequest]()
	if err != nil {
		return web.Fail(err)
	}
	user := models.CurrentUser(r.Context())
	if user == nil {
		return (&u16Failure{http.StatusUnauthorized, "Authentication required"}).response()
	}

	if err := u16Service().Check(r, user, form.SessionID); err != nil {
		return u16ServiceFailure(r, err)
	}

	return web.JSON(map[string]any{"active": true})
}

// U16SessionEndRequest is the report of the terminal server.
type U16SessionEndRequest struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"`
}

func (f *U16SessionEndRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SessionID, rule.Required, rule.Size(64)),
		rule.Field(&f.Reason, rule.Required, rule.In(terminalsession.EndReasons...)),
	)
}

// U16SessionEnd answers POST /terminal/session/end. The terminal server calls
// it when a PTY ends, also after a logout, so the secret session id is the
// credential and there is no browser session.
func U16SessionEnd(r *web.Request) *web.Response {
	form, err := r.Validate[U16SessionEndRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if err := u16Service().End(r, form.SessionID, form.Reason); err != nil {
		slog.ErrorContext(r, "terminal: end a session", "error", err)

		return web.Fail(err)
	}

	return web.NoContent()
}

// u16ServiceFailure answers a refusal with its text, and any other error with
// a plain failure, keeping the detail in the log.
func u16ServiceFailure(r *web.Request, err error) *web.Response {
	var refused *terminalsession.Denied
	if errors.As(err, &refused) {
		return (&u16Failure{http.StatusForbidden, refused.Message}).response()
	}
	slog.ErrorContext(r, "terminal: session service failed", "error", err)

	return (&u16Failure{http.StatusInternalServerError, "The terminal session could not be checked."}).response()
}

// u16IsDev is isDev(): a local development instance.
func u16IsDev(ctx context.Context) bool {
	return config.From(ctx).App.Env == "local"
}
