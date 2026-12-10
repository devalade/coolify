package servers

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U13's screens are the server list, the manual "connect a server" form, the
// private key screen and the CA certificate screen of App\Livewire\Server.

// u13SelectedKeySessionKey carries the key that a create or generate action
// made into the next page, so the picker selects it.
const u13SelectedKeySessionKey = "u13_selected_private_key"

// The patterns of Application\Support\ValidationPatterns.
var (
	u13NamePattern        = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	u13DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
	u13UsernamePattern    = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9._-]*$`)
	u13HostLabelPattern   = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// U13Team is the active team of the request.
type U13Team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// U13ServerRow is one row of the server list.
type U13ServerRow struct {
	UUID          string `json:"uuid"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Href          string `json:"href"`
	Status        string `json:"status"`
	StatusType    string `json:"statusType"`
	ResourceCount int    `json:"resourceCount"`
}

// u13TeamID returns the team of the session.
func u13TeamID(r *web.Request) (int64, bool) {
	return teamscope.U006SessionTeamID(r)
}

// u13Team loads the active team.
func u13Team(r *web.Request, teamID int64) (*models.Team, error) {
	return teamscope.U006Team(r, teamID)
}

// u13CanCreate reports whether the user may add a server to the team, which the
// PHP route guards with can:create,Server::class.
func u13CanCreate(r *web.Request, teamID int64) (bool, error) {
	return auth.Can(r.Context(), policies.CreateServer(teamID))
}

// u13CanManage reports whether the user may change the server, which needs a
// team admin or owner.
func u13CanManage(r *web.Request, server *models.Server) (bool, error) {
	return auth.Can(r.Context(), policies.UpdateServer(server))
}

// u13IsTeamAdmin reports whether the user administers the team.
func u13IsTeamAdmin(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return user.IsAdminOfTeam(r.Context(), teamID)
}

// u13RequireCreate answers 403 unless the user may add a server.
func u13RequireCreate(r *web.Request, teamID int64) *web.Response {
	allowed, err := u13CanCreate(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Fail(auth.Deny("You are not allowed to add a server to this team."))
	}

	return nil
}

// u13RequireManage answers 403 unless the user may change the server.
func u13RequireManage(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateServer(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u13FindServer loads a server of the team. A server of another team is not
// found, as the PHP query scopes it to the team.
func u13FindServer(r *web.Request, teamID int64, uuid string) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		With("settings", "private_key").
		First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load server %s of team %d: %w", uuid, teamID, err)
	}

	return &server, nil
}

// u13RequireServer loads the server of the route and answers 404 when it does
// not belong to the team.
func u13RequireServer(r *web.Request, teamID int64) (*models.Server, *web.Response) {
	server, err := u13FindServer(r, teamID, r.PathValue("server_uuid"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if server == nil {
		return nil, web.Abort(http.StatusNotFound)
	}

	return server, nil
}

// u13Servers lists the servers of the team, as
// Server::ownedByCurrentTeamCached() does.
func u13Servers(ctx context.Context, teamID int64) ([]models.Server, error) {
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		With("settings").
		OrderByRaw("lower(name)").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}

	return servers, nil
}

// u13ServerStatus is the status of a server row, as the PHP Index computes it.
func u13ServerStatus(server *models.Server) (string, string) {
	ready := u13ServerReady(server)
	proxyAttention := ready && u13ProxyNeedsAttention(server)

	switch {
	case server.IsTransferredAway():
		return "Transferred away", "error"
	case server.IsForceDisabled():
		return "Disabled", "error"
	case proxyAttention:
		return "Attention required", "warning"
	case ready:
		return "Ready", "success"
	default:
		return "Validation required", "error"
	}
}

// u13ServerReady is the "Ready" condition of the PHP list: reachable, usable,
// not force-disabled, not transferred away.
func u13ServerReady(server *models.Server) bool {
	return server.Settings != nil && server.Settings.IsReachable && server.Settings.IsUsable &&
		!server.Settings.ForceDisabled && !server.IsTransferredAway()
}

// u13ProxyNeedsAttention reports a proxy that is not running, which the PHP
// list flags as "Attention required".
func u13ProxyNeedsAttention(server *models.Server) bool {
	if server.ProxyType() == "" || server.ProxyType() == models.ProxyNone {
		return false
	}
	if server.Proxy == nil {
		return false
	}
	status, _ := server.Proxy.V["status"].(string)

	return status != "running"
}

// u13ResourceCounts counts the resources that run on each server, as
// Server::definedResourceCounts does.
func u13ResourceCounts(ctx context.Context, servers []models.Server) (map[int64]int, error) {
	counts := make(map[int64]int, len(servers))
	if len(servers) == 0 {
		return counts, nil
	}
	ids := make([]int64, 0, len(servers))
	for _, server := range servers {
		ids = append(ids, server.ID)
	}

	destinations := map[string]map[int64]int64{}
	for _, table := range []string{"standalone_dockers", "swarm_dockers"} {
		rows, err := db.Table(table).Select("id", "server_id").WhereIn("server_id", ids).Get[struct {
			ID       int64 `db:"id"`
			ServerID int64 `db:"server_id"`
		}](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the destinations of %s: %w", table, err)
		}
		byID := make(map[int64]int64, len(rows))
		for _, row := range rows {
			byID[row.ID] = row.ServerID
		}
		destinations[table] = byID
	}

	resourceTables := []string{
		"applications",
		"standalone_postgresqls",
		"standalone_redis",
		"standalone_mongodbs",
		"standalone_mysqls",
		"standalone_mariadbs",
		"standalone_keydbs",
		"standalone_dragonflies",
		"standalone_clickhouses",
		"standalone_sqlites",
	}
	for _, table := range resourceTables {
		for destinationType, byID := range map[string]string{
			"standalone_dockers": models.StandaloneDockerMorphName,
			"swarm_dockers":      models.SwarmDockerMorphName,
		} {
			if len(destinations[destinationType]) == 0 {
				continue
			}
			destinationIDs := make([]int64, 0, len(destinations[destinationType]))
			for id := range destinations[destinationType] {
				destinationIDs = append(destinationIDs, id)
			}
			query := db.Table(table).
				Select("destination_id").
				SelectRaw("count(*) as aggregate").
				WhereEq("destination_type", byID).
				WhereIn("destination_id", destinationIDs)
			if table == "standalone_postgresqls" {
				// The instance database (id 0) belongs to the platform.
				query = query.Where("id", "!=", 0)
			}
			rows, err := query.GroupBy("destination_id").Get[struct {
				DestinationID int64 `db:"destination_id"`
				Aggregate     int64 `db:"aggregate"`
			}](ctx)
			if err != nil {
				return nil, fmt.Errorf("count %s on the destinations: %w", table, err)
			}
			for _, row := range rows {
				if serverID, ok := destinations[destinationType][row.DestinationID]; ok {
					counts[serverID] += int(row.Aggregate)
				}
			}
		}
	}

	additional, err := db.Table("additional_destinations").
		Select("server_id", "application_id").
		WhereIn("server_id", ids).
		Get[struct {
		ServerID      int64 `db:"server_id"`
		ApplicationID int64 `db:"application_id"`
	}](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the additional destinations of the servers: %w", err)
	}
	if len(additional) > 0 {
		applicationIDs := make([]int64, 0, len(additional))
		for _, row := range additional {
			applicationIDs = append(applicationIDs, row.ApplicationID)
		}
		existing, err := db.Table("applications").WhereIn("id", applicationIDs).Pluck[int64](ctx, "id")
		if err != nil {
			return nil, fmt.Errorf("list the additional applications: %w", err)
		}
		present := make(map[int64]bool, len(existing))
		for _, id := range existing {
			present[id] = true
		}
		for _, row := range additional {
			if present[row.ApplicationID] {
				counts[row.ServerID]++
			}
		}
	}

	services, err := db.Table("services").
		Select("server_id").
		SelectRaw("count(*) as aggregate").
		WhereIn("server_id", ids).
		GroupBy("server_id").
		Get[struct {
		ServerID  int64 `db:"server_id"`
		Aggregate int64 `db:"aggregate"`
	}](ctx)
	if err != nil {
		return nil, fmt.Errorf("count the services of the servers: %w", err)
	}
	for _, row := range services {
		counts[row.ServerID] += int(row.Aggregate)
	}

	return counts, nil
}

// u13KeysDir is the ssh-keys disk: the storage directory of the app, which is
// /var/www/html/storage/app/ssh/keys in the Coolify image.
func u13KeysDir(ctx context.Context) string {
	return config.From(ctx).App.StoragePath("app", "ssh", "keys")
}

// u13FlashToast shows the one-time toast that the PHP Livewire components
// dispatch as an event.
func u13FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u13ValidServerName reports why a server name is invalid, or "" when it is.
func u13ValidServerName(value string) string {
	name := strings.TrimSpace(value)
	if len([]rune(name)) < 3 {
		return "The name must be at least 3 characters."
	}
	if len(name) > 255 {
		return "The name must not exceed 255 characters."
	}
	if !u13NamePattern.MatchString(name) {
		return "The name may only contain letters, numbers, spaces, and -_.@/&()#,:+."
	}

	return ""
}

// u13ValidDescription reports why a description is invalid, or "" when it is.
func u13ValidDescription(value string) string {
	if value == "" {
		return ""
	}
	if len(value) > 255 {
		return "The description must not exceed 255 characters."
	}
	if !u13DescriptionPattern.MatchString(value) {
		return "The description contains characters that are not allowed."
	}

	return ""
}

// u13ValidUsername reports why an SSH user is invalid, or "" when it is.
func u13ValidUsername(value string) string {
	if !u13UsernamePattern.MatchString(value) {
		return "The user may only contain letters, numbers, dots, hyphens, and underscores."
	}

	return ""
}

// u13ValidServerAddress reports why an address is not an IPv4 address, an IPv6
// address, or an RFC 1123 host name, or "" when it is valid.
func u13ValidServerAddress(value string) string {
	address := strings.TrimSpace(value)
	if address == "" {
		return "The IP address or domain is required."
	}
	if _, err := netip.ParseAddr(address); err == nil {
		return ""
	}
	if strings.HasPrefix(address, "[") && strings.HasSuffix(address, "]") {
		if _, err := netip.ParseAddr(address[1 : len(address)-1]); err == nil {
			return ""
		}
	}

	host := strings.ToLower(address)
	if len(host) > 253 || strings.Contains(host, "..") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return "The IP address or domain must be a valid IPv4 address, IPv6 address, or hostname."
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) < 1 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") ||
			!u13HostLabelPattern.MatchString(label) {
			return "The IP address or domain must be a valid IPv4 address, IPv6 address, or hostname."
		}
	}

	return ""
}
