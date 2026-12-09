package commands

// J-07: app:init is App\Console\Commands\Init. It runs before the workers of a
// boot, so it clears the work a restart interrupted and repairs the legacy
// rows of older installs.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/jobs"
	"app/models"
	"app/services"
)

// j07RootSetupCacheKey is RootSetupWindow::CACHE_KEY.
const j07RootSetupCacheKey = "root-setup-window-closes-at"

// j07InterruptedReason is the message the PHP cleanup writes for the
// executions of scheduled tasks and database backups.
const j07InterruptedReason = "Marked as failed during Coolify startup - job was interrupted"

// j07ResourceInterruptedMessage is ResourceStartActivity::INTERRUPTED_MESSAGE.
const j07ResourceInterruptedMessage = "Interrupted by a Coolify restart."

// j07UppercaseEmail matches the users the PHP updateUserEmails() rewrites.
var j07UppercaseEmail = regexp.MustCompile(`[A-Z]`)

// j07Queues are the seams the tests replace to stay offline. A production boot
// dispatches the same jobs as the PHP command.
var (
	j07DispatchPullTemplates = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.PullTemplatesFromCDN{})

		return err
	}
	j07DispatchPullChangelog = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.PullChangelog{})

		return err
	}
	j07DispatchPullHelperImage = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.CheckHelperImage{})

		return err
	}
	j07SendAliveSignal = j07HTTPAliveSignal
	j07DetectPublicIPs = j07DetectPublicIPsWithCurl
	// GitHub deployment sync belongs to H-01; until it lands the startup keeps
	// the failed status and only reports the deployment.
	j07SyncGithubDeployment = func(ctx context.Context, deployment models.ApplicationDeploymentQueue) error {
		return nil
	}
	// The dashboard dynamic proxy configuration belongs to E-14; the startup
	// does not write it yet.
	j07SetupDynamicProxyConfiguration = func(ctx context.Context, server *models.Server) error {
		return nil
	}
	// The queued stop of a database import belongs to E-12; the startup marks
	// the interrupted import failed and leaves the remote cleanup to the job.
	j07QueueImportStop = func(ctx context.Context, row j07Activity) error {
		return nil
	}
	j07CleanupRedis = func(ctx context.Context, con *console.Console) error {
		return (&CleanupRedis{Restart: true, ClearLocks: true}).Run(ctx, con)
	}
	j07CleanupNames = func(ctx context.Context, con *console.Console) error {
		return (&CleanupNames{}).Run(ctx, con)
	}
	j07CleanupStuckedResources = func(ctx context.Context, con *console.Console) error {
		return (&CleanupStuckedResources{}).Run(ctx, con)
	}
)

// Init is App\Console\Commands\Init.
type Init struct{}

func (*Init) Name() string        { return "app:init" }
func (*Init) Description() string { return "Cleanup instance related stuffs" }

func (c *Init) Run(ctx context.Context, con *console.Console) error {
	// The PHP command rebuilds the compiled config, route, and view caches.
	// Laravel Go reads configuration and views at boot, so there is nothing to
	// compile in this step.

	j07Map(con, "compress the old log file", func() error {
		archive, err := j07CompressLegacyLogFile(j07StoragePath(ctx, "logs"), j07Now())
		if archive != "" {
			con.Linef("Compressed the old log file to %s", archive)
		}

		return err
	})

	j07Map(con, "open the root setup window", func() error {
		return j07OpenRootSetupWindow(ctx)
	})
	j07Map(con, "pull templates from CDN", func() error { return j07DispatchPullTemplates(ctx) })
	j07Map(con, "fetch the changelog from GitHub", func() error {
		if err := j07DispatchPullChangelog(ctx); err != nil {
			return err
		}
		con.Line("Changelog fetch initiated")

		return nil
	})
	j07Map(con, "pull the helper image", func() error { return j07DispatchPullHelperImage(ctx) })

	if services.From(ctx).Billing.IsCloud() {
		return nil
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		if !db.IsNotFound(err) {
			return fmt.Errorf("load the instance settings: %w", err)
		}
		con.Warn("The instance settings row does not exist yet, skipping the instance checks")
	}

	servers, err := model.Query[models.Server]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers: %w", err)
	}

	if settings != nil && !settings.DoNotTrack {
		j07Map(con, "send the alive signal", func() error {
			return j07SendAliveSignal(ctx)
		})
	}
	j07Map(con, "detect the public IP addresses", func() error {
		return j07RefreshPublicIPs(ctx)
	})
	// AutoUpdateNotifier has no Go port yet; the update jobs log their own
	// result, so the startup has nothing to report.
	j07Map(con, "check the automatic update result", func() error { return nil })

	if j07VersionAtLeast("4.0.0-beta.298") {
		j07Map(con, "replace the slashes in the environment names", func() error {
			return j07ReplaceSlashInEnvironmentNames(ctx)
		})
	}
	if j07VersionAtLeast("4.0.0-beta.179") {
		j07Map(con, "restore the coolify database backup", func() error {
			return j07RestoreCoolifyDatabaseBackup(ctx)
		})
	}

	j07Map(con, "update the user emails", func() error {
		return j07LowercaseUserEmails(ctx)
	})
	j07Map(con, "update the Traefik proxy labels", func() error {
		return j07UpdateTraefikLabels(ctx)
	})
	j07Map(con, "clean the unused networks of the coolify proxy", func() error {
		return j07CleanupUnusedProxyNetworks(ctx, servers, con)
	})

	j07Map(con, "clean the Redis bookkeeping", func() error {
		return j07CleanupRedis(ctx, con)
	})
	j07Map(con, "clean the names", func() error {
		return j07CleanupNames(ctx, con)
	})
	j07Map(con, "fail the interrupted deployments", func() error {
		return j07FailStuckDeployments(ctx, con)
	})
	j07Map(con, "clean the stucked resources", func() error {
		return j07CleanupStuckedResources(ctx, con)
	})
	j07Map(con, "fail the interrupted resource starts", func() error {
		return j07FailInterruptedStarts(ctx, con)
	})
	j07Map(con, "fail the stuck scheduled task executions", func() error {
		return j07FailRunningRows(ctx, con, "scheduled_task_executions", "stuck scheduled task executions")
	})
	j07Map(con, "fail the stuck database backup executions", func() error {
		return j07FailRunningRows(ctx, con, "scheduled_database_backup_executions", "stuck database backup executions")
	})

	j07Map(con, "setup the dynamic proxy configuration", func() error {
		for index := range servers {
			if servers[index].ID == 0 {
				return j07SetupDynamicProxyConfiguration(ctx, &servers[index])
			}
		}

		return nil
	})

	if settings == nil {
		return nil
	}

	switch strings.ToLower(j07Env("AUTOUPDATE", "")) {
	case "":
	case "true", "1":
		con.Line("Enabling auto-update")
		if err := settings.Update(ctx, db.Values{"is_auto_update_enabled": true}); err != nil {
			return fmt.Errorf("enable the automatic updates: %w", err)
		}
	default:
		con.Line("Disabling auto-update")
		if err := settings.Update(ctx, db.Values{"is_auto_update_enabled": false}); err != nil {
			return fmt.Errorf("disable the automatic updates: %w", err)
		}
	}

	return nil
}

// j07CompressLegacyLogFile compresses the laravel.log of an install that moved
// to daily files. An empty archive means there was nothing to compress.
func j07CompressLegacyLogFile(directory string, now time.Time) (string, error) {
	legacy := filepath.Join(directory, "laravel.log")
	archive := filepath.Join(directory, "laravel-legacy-"+now.Format("20060102-150405")+".log.gz")

	info, err := os.Lstat(legacy)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil
	}

	if info.Size() > 0 {
		if err := j07GzipFile(legacy, archive); err != nil {
			_ = os.Remove(archive)

			return "", fmt.Errorf("compress %s: %w", legacy, err)
		}
	}

	if err := os.Remove(legacy); err != nil {
		_ = os.Remove(archive)

		return "", fmt.Errorf("remove %s: %w", legacy, err)
	}

	if info.Size() == 0 {
		return "", nil
	}

	return archive, nil
}

// j07GzipFile writes source to target with the compression level the PHP
// command uses.
func j07GzipFile(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()

	output, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	writer, err := gzip.NewWriterLevel(output, 6)
	if err != nil {
		_ = output.Close()

		return err
	}

	if _, err := io.Copy(writer, input); err != nil {
		_ = writer.Close()
		_ = output.Close()

		return err
	}
	if err := writer.Close(); err != nil {
		_ = output.Close()

		return err
	}

	return output.Close()
}

// j07OpenRootSetupWindow allows the first registration for ten minutes after
// a boot of an install that has no user yet.
func j07OpenRootSetupWindow(ctx context.Context) error {
	if j07RootUserPredefined() {
		return nil
	}

	exists, err := db.Table("users").Exists(ctx)
	if err != nil {
		return fmt.Errorf("check for a user: %w", err)
	}
	if exists {
		return nil
	}

	closesAt := j07Now().Add(10 * time.Minute).Unix()
	if err := cache.From(ctx).Put(ctx, j07RootSetupCacheKey, closesAt, 365*24*time.Hour); err != nil {
		return fmt.Errorf("store the root setup window: %w", err)
	}

	return nil
}

// j07RootUserPredefined is constants.seeder.is_root_user_predefined.
func j07RootUserPredefined() bool {
	return os.Getenv("ROOT_USER_EMAIL") != "" && os.Getenv("ROOT_USER_PASSWORD") != ""
}

// j07HTTPAliveSignal is sendAliveSignal().
func j07HTTPAliveSignal(ctx context.Context) error {
	query := url.Values{}
	query.Set("appId", j07Env("APP_ID", ""))
	query.Set("version", j07CoolifyVersion())

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://undead.coolify.io/v4/alive?"+query.Encode(), nil)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)

	return nil
}

// j07RefreshPublicIPs is get_public_ips(): it fills the blank public address
// columns of the instance settings.
func j07RefreshPublicIPs(ctx context.Context) error {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return err
	}

	columns := make([]string, 0, 2)
	if j07Blank(settings.PublicIpv4) {
		columns = append(columns, "public_ipv4")
	}
	if j07Blank(settings.PublicIpv6) {
		columns = append(columns, "public_ipv6")
	}
	if len(columns) == 0 {
		return nil
	}

	detected := j07DetectPublicIPs(ctx, columns)
	if len(detected) == 0 {
		return nil
	}

	values := db.Values{}
	for column, address := range detected {
		values[column] = address
	}

	if err := settings.Update(ctx, values); err != nil {
		return fmt.Errorf("store the public addresses: %w", err)
	}

	return nil
}

func j07Blank(value *string) bool {
	return value == nil || *value == ""
}

// j07DetectPublicIPsWithCurl asks ifconfig.io for each address family, as the
// PHP helper does, so a timeout of one family keeps the other.
func j07DetectPublicIPsWithCurl(ctx context.Context, columns []string) map[string]string {
	detected := map[string]string{}
	for _, column := range columns {
		flag := "-4s"
		want4 := true
		if column == "public_ipv6" {
			flag = "-6s"
			want4 = false
		}

		command := exec.CommandContext(ctx, "curl", flag, "--max-time", "10", "https://ifconfig.io")
		output, err := command.Output()
		if err != nil {
			continue
		}

		address := strings.TrimSpace(string(output))
		parsed := net.ParseIP(address)
		if parsed == nil {
			continue
		}
		if want4 != (parsed.To4() != nil) {
			continue
		}

		detected[column] = address
	}

	return detected
}

// j07ReplaceSlashInEnvironmentNames is replaceSlashInEnvironmentName().
func j07ReplaceSlashInEnvironmentNames(ctx context.Context) error {
	environments, err := db.Table("environments").
		Select("id", "name").
		WhereLike("name", "%/%", true).
		Get[struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the environment names: %w", err)
	}

	for _, environment := range environments {
		name := strings.ReplaceAll(environment.Name, "/", "-")
		if _, err := db.Table("environments").WhereEq("id", environment.ID).Update(ctx, db.Values{"name": name}); err != nil {
			return fmt.Errorf("rename environment %d: %w", environment.ID, err)
		}
	}

	return nil
}

// j07RestoreCoolifyDatabaseBackup restores the soft-deleted instance database
// of an older install and gives it a nightly backup again.
func j07RestoreCoolifyDatabaseBackup(ctx context.Context) error {
	database, err := db.Table("standalone_postgresqls").
		Select("id", "deleted_at").
		WhereEq("id", int64(0)).
		First[struct {
		ID        int64      `db:"id"`
		DeletedAt *time.Time `db:"deleted_at"`
	}](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the instance database: %w", err)
	}
	if database.DeletedAt == nil {
		return nil
	}

	if _, err := db.Table("standalone_postgresqls").WhereEq("id", int64(0)).Update(ctx, db.Values{"deleted_at": nil}); err != nil {
		return fmt.Errorf("restore the instance database: %w", err)
	}

	hasBackup, err := db.Table("scheduled_database_backups").
		WhereEq("database_id", int64(0)).
		WhereEq("database_type", models.StandalonePostgresqlMorphName).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the instance database backups: %w", err)
	}
	if hasBackup {
		return nil
	}

	backup := models.ScheduledDatabaseBackup{
		Enabled:      true,
		SaveS3:       false,
		Frequency:    "0 0 * * *",
		DatabaseID:   0,
		DatabaseType: models.StandalonePostgresqlMorphName,
		TeamID:       0,
	}
	if err := model.Create(ctx, &backup); err != nil {
		return fmt.Errorf("create the instance database backup: %w", err)
	}

	return nil
}

// j07LowercaseUserEmails is updateUserEmails(): the PHP setters lowercase an
// email address, so older rows are written again once.
func j07LowercaseUserEmails(ctx context.Context) error {
	users, err := db.Table("users").
		Select("id", "email").
		WhereRaw(`email ~ '[A-Z]'`).
		Get[struct {
		ID    int64  `db:"id"`
		Email string `db:"email"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the uppercase emails: %w", err)
	}

	for _, user := range users {
		if !j07UppercaseEmail.MatchString(user.Email) {
			continue
		}
		if _, err := db.Table("users").WhereEq("id", user.ID).Update(ctx, db.Values{"email": strings.ToLower(user.Email)}); err != nil {
			return fmt.Errorf("lowercase the email of user %d: %w", user.ID, err)
		}
	}

	return nil
}

// j07UpdateTraefikLabels is updateTraefikLabels(): the proxy type of an older
// install named the protocol version.
func j07UpdateTraefikLabels(ctx context.Context) error {
	servers, err := db.Table("servers").
		Select("id", "proxy").
		WhereNotNull("proxy").
		Get[struct {
		ID    int64                    `db:"id"`
		Proxy *db.JSON[map[string]any] `db:"proxy"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the proxy settings: %w", err)
	}

	for _, server := range servers {
		if server.Proxy == nil {
			continue
		}
		if kind, _ := server.Proxy.V["type"].(string); kind != "TRAEFIK_V2" {
			continue
		}

		proxy := maps.Clone(server.Proxy.V)
		proxy["type"] = "TRAEFIK"
		if _, err := db.Table("servers").WhereEq("id", server.ID).Update(ctx, db.Values{
			"proxy": &db.JSON[map[string]any]{V: proxy},
		}); err != nil {
			return fmt.Errorf("update the proxy labels of server %d: %w", server.ID, err)
		}
	}

	return nil
}

// j07CleanupUnusedProxyNetworks is cleanupUnusedNetworkFromCoolifyProxy(). The
// Docker network helpers of a server belong to E-14, so this startup step logs
// that it is skipped instead of guessing at the remote state.
func j07CleanupUnusedProxyNetworks(ctx context.Context, servers []models.Server, con *console.Console) error {
	for index := range servers {
		server := &servers[index]
		if !server.IsFunctional() || !server.IsProxyShouldRun() {
			continue
		}
		con.Debugf("Skipping the unused network cleanup of server %d until E-14 ports the server network helpers", server.ID)
	}

	return nil
}

// j07FailStuckDeployments is the in-progress and queued deployment cleanup of
// Init::handle().
func j07FailStuckDeployments(ctx context.Context, con *console.Console) error {
	stuck, err := db.Table("application_deployment_queues").
		Select("id", "application_id", "deployment_uuid", "parent_deployment_uuid").
		WhereIn("status", []string{
			string(models.DeploymentInProgress),
			string(models.DeploymentQueued),
		}).
		Get[struct {
		ID                   int64   `db:"id"`
		ApplicationID        string  `db:"application_id"`
		DeploymentUUID       string  `db:"deployment_uuid"`
		ParentDeploymentUUID *string `db:"parent_deployment_uuid"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the stuck deployments: %w", err)
	}
	if len(stuck) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(stuck))
	for _, deployment := range stuck {
		ids = append(ids, deployment.ID)
	}

	updated, err := db.Table("application_deployment_queues").WhereIn("id", ids).Update(ctx, db.Values{
		"status":      string(models.DeploymentFailed),
		"finished_at": j07Now(),
	})
	if err != nil {
		return fmt.Errorf("fail the stuck deployments: %w", err)
	}
	if updated > 0 {
		con.Linef("Marked %d stuck deployments as failed", updated)
	}

	for _, deployment := range stuck {
		// The query update above fires no model event, so GitHub would show the
		// deployments in progress forever without this sync.
		record := models.ApplicationDeploymentQueue{
			ID:                   deployment.ID,
			ApplicationID:        deployment.ApplicationID,
			DeploymentUUID:       deployment.DeploymentUUID,
			ParentDeploymentUUID: deployment.ParentDeploymentUUID,
			Status:               models.DeploymentFailed,
		}
		if err := j07SyncGithubDeployment(ctx, record); err != nil {
			return fmt.Errorf("queue the GitHub deployment sync of %d: %w", deployment.ID, err)
		}
	}

	return nil
}

// j07Activity is one row of the activity log that tracks a resource start.
type j07Activity struct {
	ID          int64                    `db:"id"`
	Description *string                  `db:"description"`
	Properties  *db.JSON[map[string]any] `db:"properties"`
	CreatedAt   *time.Time               `db:"created_at"`
	UpdatedAt   *time.Time               `db:"updated_at"`
}

// j07FailInterruptedStarts is ResourceStartActivity::failInterrupted(): every
// start, import, or service restart that a restart left queued or running is
// marked failed.
func j07FailInterruptedStarts(ctx context.Context, con *console.Console) error {
	activities, err := db.Table("activity_log").
		Select("id", "description", "properties", "created_at", "updated_at").
		WhereRaw(`"properties"->>'status' in (?, ?)`, "queued", "in_progress").
		OrderBy("id").
		Get[j07Activity](ctx)
	if err != nil {
		return fmt.Errorf("list the running activities: %w", err)
	}

	serviceUUIDs, err := j07ServiceUUIDs(ctx, activities)
	if err != nil {
		return err
	}

	failed := 0
	for _, activity := range activities {
		if activity.Properties == nil {
			continue
		}

		operation, _ := activity.Properties.V["operation"].(string)
		typeUUID, _ := activity.Properties.V["type_uuid"].(string)
		if operation != "database-start" && operation != "database_import" && !serviceUUIDs[typeUUID] {
			continue
		}

		reason := j07ResourceInterruptedMessage
		if operation == "database_import" {
			reason += " The database may be partly restored."
			if err := j07QueueImportStop(ctx, activity); err != nil {
				return err
			}
		}

		if err := j07MarkActivityFailed(ctx, activity, reason); err != nil {
			return err
		}
		failed++
	}

	if failed > 0 {
		con.Linef("Marked %d interrupted database/service starts and database imports as failed", failed)
	}

	return nil
}

// j07ServiceUUIDs are the services the running activities name.
func j07ServiceUUIDs(ctx context.Context, activities []j07Activity) (map[string]bool, error) {
	uuids := make([]string, 0, len(activities))
	for _, activity := range activities {
		if activity.Properties == nil {
			continue
		}
		if uuid, _ := activity.Properties.V["type_uuid"].(string); uuid != "" {
			uuids = append(uuids, uuid)
		}
	}

	found := map[string]bool{}
	if len(uuids) == 0 {
		return found, nil
	}

	existing, err := db.Table("services").Select("uuid").WhereIn("uuid", uuids).Pluck[string](ctx, "uuid")
	if err != nil {
		return nil, fmt.Errorf("list the services of the activities: %w", err)
	}
	for _, uuid := range existing {
		found[uuid] = true
	}

	return found, nil
}

// j07MarkActivityFailed is ResourceStartActivity::markFailed().
func j07MarkActivityFailed(ctx context.Context, activity j07Activity, message string) error {
	properties := map[string]any{}
	if activity.Properties != nil {
		properties = maps.Clone(activity.Properties.V)
	}
	properties["status"] = "error"
	properties["error"] = message
	properties["failed_at"] = j07Now().Format("2006-01-02T15:04:05-07:00")
	if exitCode, ok := properties["exitCode"]; !ok || exitCode == nil {
		properties["exitCode"] = 1
	}

	description := ""
	if activity.Description != nil {
		description = *activity.Description
	}
	appended, err := j07AppendActivityOutput(description, message)
	if err != nil {
		return err
	}

	if _, err := db.Table("activity_log").WhereEq("id", activity.ID).Update(ctx, db.Values{
		"properties":  &db.JSON[map[string]any]{V: properties},
		"description": appended,
		"updated_at":  j07Now(),
	}); err != nil {
		return fmt.Errorf("fail activity %d: %w", activity.ID, err)
	}

	return nil
}

// j07AppendActivityOutput adds the failure to the JSON output list of the
// activity, as ResourceStartActivity::appendOutput() does.
func j07AppendActivityOutput(description, message string) (string, error) {
	type entry struct {
		Type      string `json:"type"`
		Output    string `json:"output"`
		Timestamp int64  `json:"timestamp"`
		Batch     int    `json:"batch"`
		Order     int64  `json:"order"`
	}

	entries := []entry{}
	if description != "" {
		if err := json.Unmarshal([]byte(description), &entries); err != nil {
			entries = []entry{}
		}
	}

	var lastOrder int64
	for _, existing := range entries {
		if existing.Order > lastOrder {
			lastOrder = existing.Order
		}
	}

	entries = append(entries, entry{
		Type:      "stderr",
		Output:    "\n" + message + "\n",
		Timestamp: time.Now().UnixNano(),
		Batch:     1,
		Order:     lastOrder + 1,
	})

	encoded, err := json.Marshal(entries)
	if err != nil {
		return "", fmt.Errorf("encode the activity output: %w", err)
	}

	return string(encoded), nil
}

// j07FailRunningRows marks the running rows of one execution table failed.
func j07FailRunningRows(ctx context.Context, con *console.Console, table, label string) error {
	updated, err := db.Table(table).WhereEq("status", "running").Update(ctx, db.Values{
		"status":      "failed",
		"message":     j07InterruptedReason,
		"finished_at": j07Now(),
	})
	if err != nil {
		return fmt.Errorf("fail the %s: %w", label, err)
	}
	if updated > 0 {
		con.Linef("Marked %d %s as failed", updated, label)
	}

	return nil
}
