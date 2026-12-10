// Package u01 serves the U-01 screens: the dashboard, the fleet metrics page,
// the analytics page, the activity monitor poll, and the two canvases. The PHP
// sources are app/Livewire/Dashboard.php, app/Livewire/Dashboard/,
// app/Livewire/Fleet/Metrics.php, app/Livewire/Analytics.php,
// app/Livewire/ActivityMonitor.php and app/Livewire/DeployCanvas.php.
package u01

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/sentinel"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u01TeamID returns the session team, or false when the session has none.
func u01TeamID(r *web.Request) (int64, bool) {
	return teamscope.U006SessionTeamID(r)
}

// u01CurrentUser returns the signed-in user or redirects a guest to the login.
func u01CurrentUser(r *web.Request) (*models.User, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}

	return user, nil
}

// u01CoversWholeTeam is EnsureTeamWideAccess: a member whose grants cover only
// some projects cannot open the team pages.
func u01CoversWholeTeam(r *web.Request, user *models.User, teamID int64) (bool, error) {
	return policies.NewResolver(r.Context()).CoversWholeTeam(r.Context(), user, teamID)
}

// u01TeamServers lists the live servers of a team with their settings.
func u01TeamServers(ctx context.Context, teamID int64) ([]models.Server, error) {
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

// u01ServerVisible is ServerPolicy::view: the user belongs to the server team.
func u01ServerVisible(ctx context.Context, user *models.User, server *models.Server) (bool, error) {
	role, err := user.RoleInTeam(ctx, server.TeamID)
	if err != nil {
		return false, err
	}

	return role != "", nil
}

// u01CanUpdateServer is ServerPolicy::update: a team admin or owner.
func u01CanUpdateServer(ctx context.Context, user *models.User, server *models.Server) (bool, error) {
	return user.IsAdminOfTeam(ctx, server.TeamID)
}

// u01CanViewResource is the view policy shared by every resource model.
func u01CanViewResource(ctx context.Context, user *models.User, resource models.Resource) (bool, error) {
	return policies.NewResolver(ctx).AllowsResource(ctx, user, policies.LevelRead, resource)
}

// u01CanUpdateResource is the update policy shared by every resource model.
func u01CanUpdateResource(ctx context.Context, user *models.User, resource models.Resource) (bool, error) {
	return policies.NewResolver(ctx).AllowsResource(ctx, user, policies.LevelWrite, resource)
}

// u01String reads an optional text column.
func u01String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u01StringPointer returns nil for an empty value, so JSON stays null.
func u01StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// u01ProxyStatus reads proxy.status from the JSON column.
func u01ProxyStatus(server *models.Server) string {
	if server.Proxy == nil {
		return ""
	}
	status, _ := server.Proxy.V["status"].(string)

	return status
}

// u01ProxySet is Server::proxySet(): a functional server that runs a proxy and
// can host resources.
func u01ProxySet(server *models.Server) bool {
	return server.ProxyType() != "" && server.ProxyType() != models.ProxyNone && server.IsFunctional() && !server.IsSwarmWorker() && server.CanHostResources()
}

// u01TraefikOutdated is Server::hasCurrentTraefikOutdatedInfo().
func u01TraefikOutdated(server *models.Server) bool {
	if server.ProxyType() != models.ProxyTraefik || server.TraefikOutdatedInfo == nil {
		return false
	}
	detected := strings.TrimLeft(strings.TrimSpace(u01String(server.DetectedTraefikVersion)), "v")
	if detected == "" {
		return false
	}
	current, _ := server.TraefikOutdatedInfo.V["current"].(string)
	kind, _ := server.TraefikOutdatedInfo.V["type"].(string)

	return strings.TrimLeft(strings.TrimSpace(current), "v") == detected &&
		(kind == "patch_update" || kind == "minor_upgrade")
}

// u01SentinelStatus is Server::sentinelStatus().
func u01SentinelStatus(server *models.Server) string {
	now := time.Now()
	interval := int32(0)
	if server.Settings != nil {
		interval = server.Settings.SentinelPushIntervalSeconds
	}
	firstTimeout := max(30, interval+30)

	if server.SentinelWaitingSince != nil {
		if server.SentinelWaitingSince.After(now.Add(-time.Duration(firstTimeout) * time.Second)) {
			return "waiting"
		}

		return "out_of_sync"
	}

	live := interval * 3
	if live < 120 {
		live = 120
	}
	if server.SentinelUpdatedAt.After(now.Add(-time.Duration(live) * time.Second)) {
		return "in_sync"
	}

	return "out_of_sync"
}

// u01ServerStatus is the label and badge type of a dashboard server card, as
// App\Livewire\Dashboard::serverStatus().
func u01ServerStatus(server *models.Server) (string, string) {
	settings := server.Settings
	if settings == nil {
		return "Unavailable", "error"
	}
	if settings.ForceDisabled {
		return "Disabled", "error"
	}
	if !settings.IsReachable && !settings.IsUsable {
		return "Unavailable", "error"
	}
	if !settings.IsReachable {
		return "Unreachable", "error"
	}
	if !settings.IsUsable {
		return "Not ready", "warning"
	}
	proxyAttention := u01ProxySet(server) && (u01ProxyStatus(server) != "running" || u01TraefikOutdated(server))
	sentinelAttention := server.IsSentinelEnabled() && u01SentinelStatus(server) == "out_of_sync"
	if proxyAttention || sentinelAttention {
		return "Attention required", "warning"
	}

	return "Ready", "success"
}

// u01ResourceTables are the tables that hold a resource of an environment.
var u01ResourceTables = []string{
	"applications", "services", "standalone_postgresqls", "standalone_redis",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses",
	"standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs", "standalone_sqlites",
}

// u01ProjectCounts returns the number of resources of every project, by project
// id. A table that a narrow fixture does not create is skipped.
func u01ProjectCounts(ctx context.Context, projectIDs []int64) (map[int64]int64, error) {
	counts := map[int64]int64{}
	if len(projectIDs) == 0 {
		return counts, nil
	}
	existing, err := u01ExistingTables(ctx)
	if err != nil {
		return nil, err
	}
	for _, table := range u01ResourceTables {
		if !existing[table] {
			continue
		}
		found, err := u01CountByProject(ctx, table, projectIDs)
		if err != nil {
			return nil, err
		}
		for projectID, total := range found {
			counts[projectID] += total
		}
	}

	return counts, nil
}

// u01ExistingTables lists the tables of the public schema.
func u01ExistingTables(ctx context.Context) (map[string]bool, error) {
	var names []string
	err := db.SelectInto(ctx, &names, "select tablename from pg_tables where schemaname = 'public'")
	if err != nil {
		return nil, fmt.Errorf("list the public tables: %w", err)
	}
	existing := make(map[string]bool, len(names))
	for _, name := range names {
		existing[name] = true
	}

	return existing, nil
}

// u01CountByProject counts the rows of one resource table per project.
func u01CountByProject(ctx context.Context, table string, projectIDs []int64) (map[int64]int64, error) {
	placeholders := make([]string, len(projectIDs))
	args := make([]any, len(projectIDs))
	for index, id := range projectIDs {
		placeholders[index] = "?"
		args[index] = id
	}
	query := "select e.project_id as project_id, count(*) as total from " + table +
		" t join environments e on e.id = t.environment_id where e.project_id in (" +
		strings.Join(placeholders, ",") + ") group by e.project_id"

	var rows []struct {
		ProjectID int64 `db:"project_id"`
		Total     int64 `db:"total"`
	}
	if err := db.SelectInto(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("count %s per project: %w", table, err)
	}
	counts := make(map[int64]int64, len(rows))
	for _, row := range rows {
		counts[row.ProjectID] = row.Total
	}

	return counts, nil
}

// u01SentinelTarget is the Target of one server: its settings token, and
// whether Coolify can reach it.
func u01SentinelTarget(server *models.Server) sentinel.Target {
	target := sentinel.Target{
		ID:          server.ID,
		UUID:        server.UUID,
		Unreachable: !server.IsFunctional(),
	}
	if server.Settings != nil && server.Settings.SentinelToken != nil {
		target.Token = server.Settings.SentinelToken.Value
	}

	return target
}

// u01Remote runs one SSH batch, as P-01 exposes it.
type u01Remote struct {
	runner *ssh.Runner
	target ssh.Target
}

// Execute runs the commands on the server.
func (e u01Remote) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// u01RemoteForServer returns the SSH transport of a server.
func u01RemoteForServer(ctx context.Context, server *models.Server) (u01Remote, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return u01Remote{}, err
	}

	return u01Remote{runner: ssh.NewRunner(ssh.DefaultOptions()), target: target}, nil
}

// u01MetricsClient is the metrics client of a server. A server whose SSH target
// cannot be built gets an unreachable target, so the page shows the no-metrics
// row instead of failing.
func u01MetricsClient(ctx context.Context, server *models.Server) *sentinel.MetricsClient {
	target := u01SentinelTarget(server)
	if !server.IsFunctional() {
		return &sentinel.MetricsClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}
	remote, err := u01RemoteForServer(ctx, server)
	if err != nil {
		target.Unreachable = true

		return &sentinel.MetricsClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}

	return sentinel.NewMetricsClient(target, remote)
}

// u01TrafficClient is the traffic client of a server.
func u01TrafficClient(ctx context.Context, server *models.Server) *sentinel.TrafficClient {
	target := u01SentinelTarget(server)
	if !server.IsFunctional() {
		return &sentinel.TrafficClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}
	remote, err := u01RemoteForServer(ctx, server)
	if err != nil {
		target.Unreachable = true

		return &sentinel.TrafficClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}

	return sentinel.NewTrafficClient(target, remote)
}

// u01Range normalizes a range key.
func u01Range(value string) string {
	switch value {
	case "7d", "30d":
		return value
	}

	return "24h"
}

// u01NotFound is the 404 of a missing or foreign record.
func u01NotFound(message string) *web.Response {
	return web.Fail(&web.Error{Status: 404, Message: message})
}

// u01TrafficMode is TrafficIpMode::forServers.
func u01TrafficMode(servers []models.Server) models.TrafficIPMode {
	if len(servers) == 0 {
		return models.TrafficIPModeFull
	}
	recording := 0
	anonymized := 0
	for _, server := range servers {
		mode := models.TrafficIPModeFull
		if server.Settings != nil {
			mode = server.Settings.TrafficIPMode
		}
		if mode == models.TrafficIPModeOff {
			continue
		}
		recording++
		if mode == models.TrafficIPModeAnonymized {
			anonymized++
		}
	}
	if recording == 0 {
		return models.TrafficIPModeOff
	}
	if anonymized == recording {
		return models.TrafficIPModeAnonymized
	}

	return models.TrafficIPModeFull
}

// u01BreakdownDimensions drops the dimensions that an IP-off server does not
// record.
func u01BreakdownDimensions(mode models.TrafficIPMode, dimensions []string) []string {
	if mode != models.TrafficIPModeOff {
		return dimensions
	}
	kept := make([]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		if dimension == "ip" || dimension == "city" {
			continue
		}
		kept = append(kept, dimension)
	}

	return kept
}

// u01HTTPError is an error that renders with a chosen HTTP status.
type u01HTTPError struct {
	status  int
	message string
}

// Error returns the visitor-facing message.
func (e *u01HTTPError) Error() string { return e.message }

// StatusCode makes web.Fail render the chosen status.
func (e *u01HTTPError) StatusCode() int { return e.status }

// u01ErrMissingTable reports a query that named a table a narrow fixture does
// not create.
func u01ErrMissingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "does not exist")
}
