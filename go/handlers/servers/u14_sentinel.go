package servers

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/jobs"
	"app/models"
)

// U14SentinelPageProps are the props of the Sentinel configuration page.
type U14SentinelPageProps struct {
	Server           U13ServerSummary `json:"server"`
	CanManage        bool             `json:"canManage"`
	IsFunctional     bool             `json:"isFunctional"`
	IsSentinel       bool             `json:"isSentinel"`
	Status           string           `json:"status"`
	StatusLabel      string           `json:"statusLabel"`
	StatusType       string           `json:"statusType"`
	UpdatedAt        string           `json:"updatedAt"`
	PushProblem      string           `json:"pushProblem"`
	IsMetricsEnabled bool             `json:"isMetricsEnabled"`
	SentinelToken    string           `json:"sentinelToken"`
	SentinelURL      string           `json:"sentinelUrl"`
	DebugEnabled     bool             `json:"debugEnabled"`
	IsDev            bool             `json:"isDev"`
	PushURLInsecure  bool             `json:"pushUrlInsecure"`
}

// U14Sentinel answers GET /server/{server_uuid}/sentinel, the screen of
// App\Livewire\Server\Sentinel\Show.
func U14Sentinel(r *web.Request) *web.Response {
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
	props := u14SentinelProps(r, server)

	return inertia.Render("Server/Sentinel", inertia.Props{
		"server":           props.Server,
		"canManage":        props.CanManage,
		"isFunctional":     props.IsFunctional,
		"isSentinel":       props.IsSentinel,
		"status":           props.Status,
		"statusLabel":      props.StatusLabel,
		"statusType":       props.StatusType,
		"updatedAt":        props.UpdatedAt,
		"pushProblem":      props.PushProblem,
		"isMetricsEnabled": props.IsMetricsEnabled,
		"sentinelToken":    props.SentinelToken,
		"sentinelUrl":      props.SentinelURL,
		"debugEnabled":     props.DebugEnabled,
		"isDev":            props.IsDev,
		"pushUrlInsecure":  props.PushURLInsecure,
	})
}

// u14SentinelProps builds the page and poll props.
func u14SentinelProps(r *web.Request, server *models.Server) U14SentinelPageProps {
	status := u14SentinelStatus(server)
	label, statusType := u14SentinelStatusLabel(status)
	settings := server.Settings
	props := U14SentinelPageProps{
		Server:       u13Summary(server),
		IsFunctional: server.IsFunctional(),
		IsSentinel:   server.IsSentinelEnabled(),
		Status:       status,
		StatusLabel:  label,
		StatusType:   statusType,
		PushProblem:  u14SentinelPushProblem(r.Context(), server),
		IsDev:        config.From(r).App.Env == "local",
	}
	if canManage, err := u13CanManage(r, server); err == nil {
		props.CanManage = canManage
	}
	if !server.SentinelUpdatedAt.IsZero() {
		props.UpdatedAt = server.SentinelUpdatedAt.UTC().Format("2006-01-02 15:04:05")
	}
	if settings != nil {
		props.IsMetricsEnabled = settings.IsMetricsEnabled
		props.SentinelURL = u14StringOf(settings.SentinelCustomURL)
		props.DebugEnabled = settings.IsSentinelDebugEnabled
		if settings.SentinelToken != nil {
			props.SentinelToken = settings.SentinelToken.Value
		}
	}
	props.PushURLInsecure = u14SentinelPushURLInsecure(server, props.SentinelURL)

	return props
}

// U14SentinelStatus answers GET /server/{server_uuid}/sentinel/status, the
// poll of the configuration page.
func U14SentinelStatus(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireSentinel(r, server); response != nil {
		return response
	}
	props := u14SentinelProps(r, server)

	return web.JSON(map[string]any{
		"status":      props.Status,
		"statusLabel": props.StatusLabel,
		"statusType":  props.StatusType,
		"updatedAt":   props.UpdatedAt,
		"pushProblem": props.PushProblem,
	})
}

// U14SentinelSaveRequest is the connection form.
type U14SentinelSaveRequest struct {
	SentinelURL      *string `json:"sentinel_url"`
	SentinelToken    *string `json:"sentinel_token"`
	IsMetricsEnabled *string `json:"is_metrics_enabled"`
	DebugEnabled     *string `json:"debug_enabled"`
}

// U14SentinelSave answers POST /server/{server_uuid}/sentinel.
func U14SentinelSave(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageSentinel(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14SentinelSaveRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if server.Settings == nil {
		return web.Invalid("sentinel_url", "The server has no settings row.")
	}

	values := db.Values{}
	if form.SentinelURL != nil {
		value := strings.TrimSpace(*form.SentinelURL)
		if value == "" {
			return web.Invalid("sentinel_url", "The Coolify URL is required.")
		}
		if !a04ValidExternalURL(value) {
			return web.Invalid("sentinel_url", "The Coolify URL must be a valid URL.")
		}
		values["sentinel_custom_url"] = value
	}
	if form.SentinelToken != nil {
		value := strings.TrimSpace(*form.SentinelToken)
		if value == "" {
			return web.Invalid("sentinel_token", "The Sentinel token is required.")
		}
		if len(value) > 500 || !models.IsValidSentinelToken(value) {
			return web.Invalid("sentinel_token", "The Sentinel token may only contain letters, numbers, dots, underscores, dashes, plus, equals, and slashes.")
		}
		values["sentinel_token"] = &crypt.Encrypted[string]{Value: value}
	}
	if form.IsMetricsEnabled != nil {
		values["is_metrics_enabled"] = u14FormBool(form.IsMetricsEnabled)
	}
	if form.DebugEnabled != nil {
		values["is_sentinel_debug_enabled"] = u14FormBool(form.DebugEnabled)
	}
	if err := a04ApplySettings(r.Context(), server.Settings, values); err != nil {
		return web.Fail(fmt.Errorf("save the Sentinel settings of server %d: %w", server.ID, err))
	}

	changed := []string{}
	for field, present := range map[string]bool{
		"is_metrics_enabled":        form.IsMetricsEnabled != nil,
		"sentinel_token":            form.SentinelToken != nil,
		"sentinel_custom_url":       form.SentinelURL != nil,
		"is_sentinel_debug_enabled": form.DebugEnabled != nil,
	} {
		if present {
			changed = append(changed, field)
		}
	}
	u14Audit(r, "ui.server.sentinel.updated", server, map[string]any{"changed_fields": changed})
	if server.Settings.IsSentinelEnabled {
		if response := u14QueueSentinelRestart(r, server, ""); response != nil {
			return response
		}
	}
	u14FlashToast(r, "success", "Sentinel settings updated. Restarting Sentinel.")

	return web.Back()
}

var u14SentinelImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// U14SentinelRestartRequest is the restart form. CustomImage is the Sentinel
// image of the development override.
type U14SentinelRestartRequest struct {
	CustomImage *string `json:"custom_image"`
}

// U14SentinelRestart answers POST /server/{server_uuid}/sentinel/restart.
func U14SentinelRestart(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageSentinel(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14SentinelRestartRequest]()
	if err != nil {
		return web.Fail(err)
	}
	// The override is a development tool: production ignores the field.
	customImage := ""
	if config.From(r).App.Env == "local" {
		customImage = strings.TrimSpace(u14StringOf(form.CustomImage))
		// The image goes into a shell command on the server.
		if customImage != "" && !u14SentinelImagePattern.MatchString(customImage) {
			return web.Invalid("custom_image", "The custom Docker image must be a valid image name.")
		}
	}
	if response := u14QueueSentinelRestart(r, server, customImage); response != nil {
		return response
	}
	u14Audit(r, "ui.server.sentinel.restarted", server, nil)
	u14FlashToast(r, "info", "Restarting Sentinel.")

	return web.Back()
}

// U14SentinelToken answers POST
// /server/{server_uuid}/sentinel/token.
func U14SentinelToken(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageSentinel(r, server); response != nil {
		return response
	}
	if server.Settings == nil {
		return web.Invalid("sentinel_token", "The server has no settings row.")
	}
	if err := server.Settings.GenerateSentinelToken(r.Context()); err != nil {
		return web.Fail(err)
	}
	if err := a04ApplySettings(r.Context(), server.Settings, db.Values{
		"sentinel_token": &crypt.Encrypted[string]{Value: server.Settings.SentinelToken.Value},
	}); err != nil {
		return web.Fail(fmt.Errorf("save the Sentinel token of server %d: %w", server.ID, err))
	}
	if response := u14QueueSentinelRestart(r, server, ""); response != nil {
		return response
	}
	u14Audit(r, "ui.server.sentinel.token_regenerated", server, nil)
	u14FlashToast(r, "success", "Token regenerated. Restarting Sentinel.")

	return web.Back()
}

// U14SentinelDefaults answers POST
// /server/{server_uuid}/sentinel/defaults.
func U14SentinelDefaults(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageSentinel(r, server); response != nil {
		return response
	}
	if server.Settings == nil {
		return web.Invalid("sentinel_url", "The server has no settings row.")
	}
	url, err := server.Settings.GenerateSentinelURL(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	values := db.Values{
		"sentinel_metrics_refresh_rate_seconds": int32(10),
		"sentinel_metrics_history_days":         int32(7),
		"sentinel_push_interval_seconds":        int32(60),
		"is_sentinel_debug_enabled":             false,
	}
	if url == nil || *url == "" {
		// The PHP action falls back to the host of the current request; the
		// page keeps the stored URL when the instance has none.
	} else {
		values["sentinel_custom_url"] = *url
	}
	if err := a04ApplySettings(r.Context(), server.Settings, values); err != nil {
		return web.Fail(fmt.Errorf("restore the Sentinel defaults of server %d: %w", server.ID, err))
	}
	if response := u14QueueSentinelRestart(r, server, ""); response != nil {
		return response
	}
	u14Audit(r, "ui.server.sentinel.defaults_restored", server, nil)
	u14FlashToast(r, "success", "Default Sentinel configuration restored. Restarting Sentinel.")

	return web.Back()
}

// u14QueueSentinelRestart queues the Sentinel restart that the page shows as
// "Restarting".
func u14QueueSentinelRestart(r *web.Request, server *models.Server, customImage string) *web.Response {
	waiting := time.Now()
	if err := models.F14Update(r.Context(), server, db.Values{
		"sentinel_waiting_since": waiting,
		"sentinel_updated_at":    waiting.Add(-6000 * time.Minute),
	}); err != nil {
		return web.Fail(fmt.Errorf("mark the Sentinel restart of server %d: %w", server.ID, err))
	}
	if _, err := queue.Dispatch(r.Context(), jobs.E20eRestartSentinel{Server: *server, CustomImage: customImage}); err != nil {
		return web.Fail(fmt.Errorf("queue the Sentinel restart of server %d: %w", server.ID, err))
	}

	return nil
}

// u14SentinelStatusLabel is the label and badge type of sentinelStatus().
func u14SentinelStatusLabel(status string) (string, string) {
	switch status {
	case "restarting":
		return "Restarting", "neutral"
	case "waiting":
		return "Waiting for first report", "neutral"
	case "in_sync":
		return "In sync", "success"
	default:
		return "Out of sync", "warning"
	}
}

// u14SentinelPushURLInsecure is Server\Sentinel::isPushUrlInsecure().
func u14SentinelPushURLInsecure(server *models.Server, url string) bool {
	if (server.IsLocalhost() && url == "http://coolify:8080") || !strings.HasPrefix(strings.ToLower(url), "http://") {
		return false
	}

	return true
}
