// Package terminalsession ports App\Services\TerminalSessionService. The
// browser terminal talks to a separate terminal server (docker/coolify-terminal)
// that starts the PTY. That server holds no credentials: it forwards the
// browser's session cookie to Coolify, and it only runs an SSH command that
// Coolify handed out for one target.
//
// A session goes through three steps:
//
//  1. Issue: a signed-in team admin asks for a token for one target. The token
//     is 64 random characters, lives 60 seconds, and is bound to the user, the
//     team, the server and the container.
//  2. Redeem: the terminal server posts the token with the browser cookie. The
//     token is consumed, every check runs again, and the answer is the SSH
//     command plus a secret session id. The token cannot be used twice.
//  3. Check and End: while the PTY runs, the terminal server asks every minute
//     whether the user may still hold it, and reports when it ends.
package terminalsession

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/docker"
	"app/models"
)

const (
	// TokenTTL is how long an issued token can be redeemed.
	TokenTTL = 60 * time.Second

	// liveSessionTTL is the 8 hour cap of the terminal server plus a margin.
	liveSessionTTL = 8*time.Hour + 10*time.Minute

	tokenLength = 64
	lockTTL     = 5 * time.Second

	// ModeShell is `docker exec`, ModeAttach is `docker attach`, and ModeHost
	// is the shell of the server itself.
	ModeShell  = "shell"
	ModeAttach = "attach"
	ModeHost   = "host"
)

// EndReasons are the reasons the terminal server may report.
var EndReasons = []string{"exited", "disconnected", "replaced", "rejected", "idle", "max_duration", "revoked"}

// Denied is a refusal. Its text is safe to show: it never names another
// team's data.
type Denied struct{ Message string }

func (d *Denied) Error() string { return d.Message }

func denied(message string) error { return &Denied{Message: message} }

// Backend is everything the service needs from the outside world: the server
// it talks to, the SSH command line, and the billing state.
type Backend interface {
	// ContainerRunning reports whether the container is running on the server.
	ContainerRunning(ctx context.Context, server *models.Server, container string) (bool, error)
	// SSHCommand builds the local ssh command that runs remoteCommand on the
	// server (see ssh.Runner.TerminalCommand). It also makes sure the key file
	// exists.
	SSHCommand(ctx context.Context, server *models.Server, remoteCommand string, timeout time.Duration) (string, error)
	// TeamHasSubscription reports whether the team of the server may use paid
	// features: always on self-hosted, and for the root team.
	TeamHasSubscription(ctx context.Context, server *models.Server) (bool, error)
}

// Service issues, redeems, checks and ends terminal sessions.
type Service struct {
	Backend Backend

	// DetachKeys is config('constants.terminal.detach_keys').
	DetachKeys string
	// HistoryLines is config('constants.terminal.console_history_lines').
	HistoryLines int
	// CommandTimeout is config('constants.terminal.command_timeout').
	CommandTimeout time.Duration
}

// Request describes the browser that asks for a token. Later requests come
// from the terminal server, not the browser.
type Request struct {
	User       *models.User
	TeamID     int64
	ServerUUID string
	// Container is nil for the shell of the server itself.
	Container *string
	Mode      string
	ClientIP  string
	UserAgent string
}

// tokenPayload is what the one-time token stands for.
type tokenPayload struct {
	UserID     int64   `json:"user_id"`
	TeamID     int64   `json:"team_id"`
	ServerUUID string  `json:"server_uuid"`
	Container  *string `json:"container"`
	Mode       string  `json:"mode"`
	ClientIP   string  `json:"client_ip"`
	UserAgent  string  `json:"user_agent"`
}

// liveSession is the record of a running PTY. Its id is a secret of the
// terminal server.
type liveSession struct {
	UserID     int64   `json:"user_id"`
	TeamID     int64   `json:"team_id"`
	ServerUUID string  `json:"server_uuid"`
	ServerName string  `json:"server_name"`
	Container  *string `json:"container"`
	Mode       string  `json:"mode"`
	ClientIP   string  `json:"client_ip"`
	UserAgent  string  `json:"user_agent"`
	StartedAt  int64   `json:"started_at"`
}

// Redeemed is the answer to a redeemed token.
type Redeemed struct {
	Command   string `json:"command"`
	SessionID string `json:"session_id"`
}

// Issue stores a token for one target and returns it. The caller has already
// checked that the user may open the target; Redeem checks it again.
func (s *Service) Issue(ctx context.Context, request Request) (string, error) {
	token, err := randomString(tokenLength)
	if err != nil {
		return "", err
	}

	mode := ModeShell
	if request.Mode == ModeAttach {
		mode = ModeAttach
	}
	payload := tokenPayload{
		UserID:     request.User.ID,
		TeamID:     request.TeamID,
		ServerUUID: request.ServerUUID,
		Container:  request.Container,
		Mode:       mode,
		ClientIP:   request.ClientIP,
		UserAgent:  request.UserAgent,
	}
	if err := cache.Put(ctx, tokenKey(token), payload, TokenTTL); err != nil {
		return "", fmt.Errorf("store the terminal token: %w", err)
	}

	return token, nil
}

// Redeem consumes a token for the signed-in user of teamID and returns the SSH
// command of the session. A token that is unknown, expired, used, or issued to
// someone else is refused alike.
func (s *Service) Redeem(r *web.Request, user *models.User, teamID int64, token string) (*Redeemed, error) {
	payload, err := s.consume(r, token)
	if err != nil {
		return nil, err
	}
	if payload.UserID != user.ID || payload.TeamID != teamID || payload.ServerUUID == "" {
		return nil, denied("Invalid or expired terminal token.")
	}

	server, err := OwnedServer(r, teamID, payload.ServerUUID)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, denied("Terminal target is not authorized.")
	}
	admin, err := user.IsAdminOfTeam(r, teamID)
	if err != nil {
		return nil, fmt.Errorf("read the role of user %d in team %d: %w", user.ID, teamID, err)
	}
	if !admin {
		return nil, denied("Terminal target is not authorized.")
	}
	if err := s.checkServer(r, server); err != nil {
		return nil, err
	}
	if server.PrivateKey == nil || server.PrivateKey.TeamID != teamID {
		return nil, denied("Terminal target is not authorized.")
	}

	remote := ShellCommand()
	mode := ModeHost
	if payload.Container != nil {
		container := *payload.Container
		running := false
		if IsValidContainerName(container) {
			running, err = s.Backend.ContainerRunning(r, server, container)
			if err != nil {
				return nil, fmt.Errorf("check container %q on server %d: %w", container, server.ID, err)
			}
		}
		if !running {
			return nil, denied("Terminal container is not authorized.")
		}
		mode = ModeShell
		if payload.Mode == ModeAttach {
			mode = ModeAttach
		}
		remote = s.ContainerCommand(server, container, mode)
	}

	command, err := s.Backend.SSHCommand(r, server, remote, s.CommandTimeout)
	if err != nil {
		return nil, fmt.Errorf("build the terminal command for server %d: %w", server.ID, err)
	}

	sessionID, err := randomString(tokenLength)
	if err != nil {
		return nil, err
	}
	session := liveSession{
		UserID:     user.ID,
		TeamID:     server.TeamID,
		ServerUUID: server.UUID,
		ServerName: server.Name,
		Container:  payload.Container,
		Mode:       mode,
		ClientIP:   payload.ClientIP,
		UserAgent:  payload.UserAgent,
		StartedAt:  time.Now().Unix(),
	}
	if err := cache.Put(r, liveKey(sessionID), session, liveSessionTTL); err != nil {
		return nil, fmt.Errorf("store the live terminal session: %w", err)
	}
	record(r, user, "terminal.session.started", session, "started", nil)

	return &Redeemed{Command: command, SessionID: sessionID}, nil
}

// Check makes sure that the user may keep a live session open. It uses the
// team of the server, not the team of the browser session, because the user
// can switch teams while the terminal runs. A refusal is a *Denied; a failure
// to read the cache, the database or the billing state is a plain error,
// because the terminal server ends the PTY on a refusal at once and only
// after three failed checks on an error.
func (s *Service) Check(r *web.Request, user *models.User, sessionID string) error {
	session, found, err := cache.Get[liveSession](r, liveKey(sessionID))
	if err != nil {
		return fmt.Errorf("read the live terminal session: %w", err)
	}
	if !found || session.UserID != user.ID {
		return denied("Terminal session is not active.")
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", session.TeamID).
		WhereEq("uuid", session.ServerUUID).
		WhereNull("deleted_at").
		With("settings", "team").
		First(r)
	if db.IsNotFound(err) {
		return denied("Terminal session is no longer authorized.")
	}
	if err != nil {
		return fmt.Errorf("load server %q of a live terminal session: %w", session.ServerUUID, err)
	}

	admin, err := user.IsAdminOfTeam(r, server.TeamID)
	if err != nil {
		return fmt.Errorf("read the role of user %d in team %d: %w", user.ID, server.TeamID, err)
	}
	twoFactorMissing := server.Team != nil && server.Team.IsTwoFactorRequired && user.TwoFactorConfirmedAt == nil
	if !admin || twoFactorMissing {
		return denied("Terminal session is no longer authorized.")
	}
	if err := s.checkServer(r, &server); err != nil {
		var refused *Denied
		if errors.As(err, &refused) {
			return denied("Terminal session is no longer authorized.")
		}

		return err
	}

	return nil
}

// End records the end of a live session. The terminal server calls it, also
// after a logout, so it has no browser session: the secret session id is the
// credential. Unknown or ended sessions are ignored.
func (s *Service) End(r *web.Request, sessionID, reason string) error {
	session, found, err := cache.Pull[liveSession](r, liveKey(sessionID))
	if err != nil {
		return fmt.Errorf("read the live terminal session: %w", err)
	}
	if !found {
		return nil
	}

	user, err := model.Query[models.User]().WhereEq("id", session.UserID).First(r)
	if err != nil && !db.IsNotFound(err) {
		return fmt.Errorf("load user %d of a terminal session: %w", session.UserID, err)
	}
	var actor *models.User
	if err == nil {
		actor = &user
	}
	record(r, actor, "terminal.session.ended", session, "ended", map[string]any{
		"reason":           reason,
		"duration_seconds": max(0, time.Now().Unix()-session.StartedAt),
	})

	return nil
}

// checkServer holds the rules that every step shares: terminal access is on,
// the team has paid, and the server is neither disabled nor an archive.
func (s *Service) checkServer(ctx context.Context, server *models.Server) error {
	subscribed, err := s.Backend.TeamHasSubscription(ctx, server)
	if err != nil {
		return fmt.Errorf("check the subscription of team %d: %w", server.TeamID, err)
	}
	if !server.IsTerminalEnabled() || !subscribed || server.IsForceDisabled() || server.IsTransferredAway() {
		return denied("Terminal target is not authorized.")
	}

	return nil
}

// consume reads a token and deletes it under a lock, so two requests cannot
// redeem the same token.
func (s *Service) consume(ctx context.Context, token string) (tokenPayload, error) {
	var payload tokenPayload
	if len(token) != tokenLength {
		return payload, denied("Invalid or expired terminal token.")
	}

	found := false
	acquired, err := cache.Lock(tokenKey(token)+":lock", lockTTL).Run(ctx, func(ctx context.Context) error {
		value, ok, err := cache.Pull[tokenPayload](ctx, tokenKey(token))
		if err != nil {
			// The value did not decode: drop it and refuse.
			return errors.Join(err, cache.Forget(ctx, tokenKey(token)))
		}
		payload, found = value, ok

		return nil
	})
	if err != nil || !acquired || !found {
		return tokenPayload{}, denied("Invalid or expired terminal token.")
	}

	return payload, nil
}

// OwnedServer is Server::ownedByCurrentTeam()->whereUuid(): a server of the
// team that is not deleted, with its settings, private key and team. It
// returns nil when there is none.
func OwnedServer(ctx context.Context, teamID int64, uuid string) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		With("settings", "private_key", "team").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}

	return &server, nil
}

// record writes an audit event as the session user, even when the request has
// no browser session.
func record(r *web.Request, user *models.User, event string, session liveSession, action string, extra map[string]any) {
	target := "host"
	if session.Container != nil {
		target = *session.Container
	}
	attributes := map[string]any{
		"resource":          "server",
		"team_id":           session.TeamID,
		"user_id":           session.UserID,
		"server_uuid":       session.ServerUUID,
		"server_name":       session.ServerName,
		"container":         session.Container,
		"mode":              session.Mode,
		"actor_ip":          session.ClientIP,
		"actor_user_agent":  session.UserAgent,
		"audit_description": fmt.Sprintf("Terminal session %s on %s (%s)", action, session.ServerName, target),
	}
	for key, value := range extra {
		attributes[key] = value
	}

	ctx := r.Context()
	if user != nil {
		ctx = auth.WithUser(ctx, user)
	}
	entry := audit.Entry{Event: event, Context: attributes, Level: models.AuditLevelInfo, Request: audit.FromRequest(r)}
	if err := audit.Record(ctx, entry); err != nil {
		slog.WarnContext(ctx, "Audit event persistence failed", "event", event, "error", err)
	}
}

// ContainerCommand is TerminalSessionService::containerCommand(): the docker
// command that runs on the server for one container. The container name is
// quoted for the shell; callers have also checked it with IsValidContainerName.
func (s *Service) ContainerCommand(server *models.Server, container, mode string) string {
	escaped := docker.EscapeShellValue(container)
	sudo := ""
	if server.IsNonRoot() {
		sudo = "sudo "
	}

	if mode == ModeAttach {
		history := ""
		if s.HistoryLines > 0 {
			history = fmt.Sprintf("%sdocker logs --tail %d %s 2>&1; ", sudo, s.HistoryLines, escaped)
		}

		return fmt.Sprintf(`%sexec %sdocker attach --detach-keys="%s" --sig-proxy=false %s`, history, sudo, s.DetachKeys, escaped)
	}

	return sudo + "docker exec -it " + escaped + " sh -c " + docker.EscapeShellValue(ShellCommand())
}

// ShellCommand is TerminalSessionService::shellCommand(): start the login
// shell of the user, and fall back to bash or sh when it is unusable.
func ShellCommand() string {
	return `PATH=$PATH:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin && ` +
		`if [ -f ~/.profile ]; then . ~/.profile; fi && ` +
		`if [ -n "$SHELL" ] && [ -x "$SHELL" ] && [ "${SHELL##*/}" != nologin ] && [ "${SHELL##*/}" != false ]; then exec $SHELL; ` +
		`elif command -v bash >/dev/null 2>&1; then exec bash; else sh; fi`
}

// IsValidContainerName is ValidationPatterns::isValidContainerName().
func IsValidContainerName(name string) bool {
	if name == "" || strings.ContainsAny(name[:1], "._-") {
		return false
	}
	for _, character := range name {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z', character >= '0' && character <= '9':
		case character == '.', character == '_', character == '-':
		default:
			return false
		}
	}

	return true
}

func tokenKey(token string) string { return "terminal-session:" + token }

func liveKey(sessionID string) string { return "terminal-live-session:" + sessionID }

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// randomString draws n letters and digits from the system random source,
// without modulo bias.
func randomString(n int) (string, error) {
	out := make([]byte, 0, n)
	buffer := make([]byte, n*2)
	for len(out) < n {
		if _, err := rand.Read(buffer); err != nil {
			return "", fmt.Errorf("draw a random string: %w", err)
		}
		for _, value := range buffer {
			// 248 is the largest multiple of 62 below 256.
			if value < 248 && len(out) < n {
				out = append(out, alphabet[int(value)%len(alphabet)])
			}
		}
	}

	return string(out), nil
}
