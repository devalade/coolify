package servers

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	apphash "app/internal/auth/hash"
	"app/internal/imagescan"
	"app/models"
	"app/policies"
)

// u15's screens are the security pages, the Docker registries, the cloud
// provider token, and the remaining server pages of App\Livewire\Server.

// u15PasswordTimeout is config('auth.password_timeout'): three hours.
const u15PasswordTimeout = 3 * time.Hour

// u15RequireUpdate answers 403 unless the user may change the server.
func u15RequireUpdate(r *web.Request, server *models.Server) *web.Response {
	return u13RequireManage(r, server)
}

// u15RequireSecurity answers 403 unless the user may read the security pages,
// which the PHP route guards with can.update.resource and the component with
// viewSecurity.
func u15RequireSecurity(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ViewServerSecurity(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u15RequireView answers 403 unless the user may read the server.
func u15RequireView(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ViewServer(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u15CanManage reports whether the user may change the server, so the page can
// hide actions it would refuse.
func u15CanManage(r *web.Request, server *models.Server) (bool, error) {
	return auth.Can(r.Context(), policies.UpdateServer(server))
}

// u15PasswordConfirmed is verifyPasswordConfirmation(): a password is only
// asked when the instance keeps the second step and the account uses a
// password without an OAuth identity, and an unchanged confirmation in the
// session counts.
func u15PasswordConfirmed(r *web.Request, password string) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, auth.ErrUnauthenticated
	}

	settings, err := models.InstanceSettingsFor(r.Context())
	if err != nil && !db.IsNotFound(err) {
		return false, fmt.Errorf("load the instance settings: %w", err)
	}
	if settings != nil && settings.DisableTwoStepConfirmation {
		return true, nil
	}
	if !user.HasPassword() {
		return true, nil
	}
	linked, err := db.Table("oauth_identities").WhereEq("user_id", user.ID).Exists(r)
	if err != nil {
		return false, fmt.Errorf("read the OAuth identities of user %d: %w", user.ID, err)
	}
	if linked {
		return true, nil
	}

	confirmed, ok := r.Session().Value[float64]("auth.password_confirmed_at")
	if ok && date.Now(r).Sub(time.Unix(int64(confirmed), 0)) < u15PasswordTimeout {
		return true, nil
	}

	hashed := ""
	if user.Password != nil {
		hashed = *user.Password
	}

	return apphash.Verify(password, hashed), nil
}

// u15Settings loads the settings row of the server.
func u15Settings(ctx context.Context, server *models.Server) (*models.ServerSetting, error) {
	return a04Settings(ctx, server)
}

// u15SaveSettings writes the submitted settings and audits the changed field
// names, as auditChangedFields() does.
func u15SaveSettings(r *web.Request, server *models.Server, event string, values db.Values) *web.Response {
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(fmt.Errorf("update the settings of server %d: %w", server.ID, err))
	}

	changed := make([]string, 0, len(values))
	for field := range values {
		if field != "updated_at" {
			changed = append(changed, field)
		}
	}
	if len(changed) > 0 {
		audit.LogRequest(r, event, map[string]any{
			"team_id":        server.TeamID,
			"server_uuid":    server.UUID,
			"server_name":    server.Name,
			"changed_fields": changed,
		}, "")
	}

	return nil
}

// u15HostKeyMode is SshMultiplexingHelper::hostKeyCheckingMode().
func u15HostKeyMode(ctx context.Context, server *models.Server) string {
	_ = ctx
	mode := u15InstanceHostKeyMode()
	if mode != "warn" && mode != "enforce" && mode != "off" {
		mode = "warn"
	}
	if mode == "off" || (server.Settings != nil && server.Settings.IsSSHHostKeyCheckDisabled) {
		return "off"
	}
	if mode == "enforce" || (server.Settings != nil && server.Settings.IsSSHHostKeyCheckEnforced) {
		return "enforce"
	}

	return "warn"
}

// u15String reads a nullable column.
func u15String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u15StringPointer stores a nullable column.
func u15StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// u15PatchResult is the saved result of the last patch check.
func u15PatchResult(settings *models.ServerSetting) map[string]any {
	if settings == nil || settings.PatchCheckResult == nil {
		return nil
	}

	return settings.PatchCheckResult.V
}

// u15PatchString reads a string field of the saved patch result.
func u15PatchString(result map[string]any, key string) string {
	value, _ := result[key].(string)

	return value
}

// u15PatchUpdates is the update list of the saved patch check.
func u15PatchUpdates(result map[string]any) []map[string]any {
	raw, ok := result["updates"].([]any)
	if !ok {
		return nil
	}
	updates := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if update, ok := item.(map[string]any); ok {
			updates = append(updates, update)
		}
	}

	return updates
}

// u15HostFindings reads the findings of the last host scan.
func u15HostFindings(ctx context.Context, server *models.Server) ([]imagescan.Finding, error) {
	scan, err := u15HostScan(ctx, server)
	if err != nil || scan == nil || scan.Findings == nil {
		return nil, err
	}
	findings := make([]imagescan.Finding, 0, len(scan.Findings.V))
	for _, row := range scan.Findings.V {
		findings = append(findings, imagescan.FindingFromArray(row))
	}

	return findings, nil
}

// u15HostScan loads the host scan row of the server.
func u15HostScan(ctx context.Context, server *models.Server) (*models.ServerHostScan, error) {
	if server.HostScan != nil {
		return server.HostScan, nil
	}

	scan, err := model.Query[models.ServerHostScan]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the host scan of server %d: %w", server.ID, err)
	}

	return &scan, nil
}

// u15Audit records one security action of the server.
func u15Audit(r *web.Request, server *models.Server, action string, extra map[string]any, level string) {
	attrs := map[string]any{
		"team_id":     server.TeamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}
	for key, value := range extra {
		attrs[key] = value
	}
	audit.LogRequest(r, action, attrs, level)
}

// u15UniqueStrings keeps the first occurrence of every value.
func u15UniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}

// u15InstanceHostKeyMode is config('constants.ssh.host_key_checking'): the mode
// of the instance, read from SSH_HOST_KEY_CHECKING.
func u15InstanceHostKeyMode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("SSH_HOST_KEY_CHECKING")))
	if mode != "warn" && mode != "enforce" && mode != "off" {
		return "warn"
	}

	return mode
}

// u15ValidSchedule reports a five-part cron expression or one of the presets
// that the schedule fields accept.
func u15ValidSchedule(value string) bool {
	switch value {
	case "every_minute", "every_5_minutes", "every_10_minutes", "every_15_minutes", "every_30_minutes",
		"hourly", "daily", "weekly", "monthly", "yearly":
		return true
	}
	fields := strings.Fields(value)
	if len(fields) != 5 {
		return false
	}
	for _, field := range fields {
		if !a03CronField.MatchString(field) {
			return false
		}
	}

	return true
}
