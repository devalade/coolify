package servers

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/numeric"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/imagescan"
	"app/jobs"
	"app/models"
)

// a05ImageScanLimitFields are the scanner limits the API can change.
var a05ImageScanLimitFields = []string{
	"image_scan_memory_mb",
	"image_scan_syft_timeout",
	"image_scan_grype_timeout",
	"image_scan_cpus",
}

// a05ImageScanLimitAudits maps a limit to the audit event of its change.
var a05ImageScanLimitAudits = map[string]string{
	"image_scan_memory_mb":     "api.server.image_scanner_memory_changed",
	"image_scan_syft_timeout":  "api.server.image_scanner_syft_timeout_changed",
	"image_scan_grype_timeout": "api.server.image_scanner_grype_timeout_changed",
	"image_scan_cpus":          "api.server.image_scanner_cpus_changed",
}

// a05ImageScanTimeouts is ServerSetting::IMAGE_SCAN_TIMEOUT_OPTIONS_SECONDS.
var a05ImageScanTimeouts = []int{300, 600, 1200, 1800, 3600}

// a05ImageScanPayload is ServerImageScanningController::transform().
func a05ImageScanPayload(ctx context.Context, server *models.Server, settings *models.ServerSetting) map[string]any {
	state, failedStep := imagescan.E21cScannerState(ctx, server)

	var stateValue any
	if state != "" {
		stateValue = state
	}
	var failedValue any
	if failedStep != "" {
		failedValue = failedStep
	}

	var builtAt any
	if value, ok, _ := cache.Get[string](ctx, imagescan.ScannerBuiltAtKey(server)); ok && value != "" {
		if moment, err := time.Parse(time.RFC3339, value); err == nil {
			builtAt = moment.UTC().Format("2006-01-02T15:04:05+00:00")
		} else {
			builtAt = value
		}
	}

	var diskUsed any
	if bytes := imagescan.E21cScannerDiskUsedBytes(ctx, server); bytes != nil {
		diskUsed = *bytes
	}

	return map[string]any{
		"is_image_scan_enabled":    settings.IsImageScanEnabled,
		"image_scan_memory_mb":     int64(settings.ImageScanMemoryMb),
		"image_scan_syft_timeout":  int64(settings.ImageScanSyftTimeout),
		"image_scan_grype_timeout": int64(settings.ImageScanGrypeTimeout),
		"image_scan_cpus":          settings.ImageScanCPUs.Float64(),
		"scanner_state":            stateValue,
		"scanner_failed_step":      failedValue,
		"scanner_built_at":         builtAt,
		"scanner_disk_used_bytes":  diskUsed,
	}
}

// a05ScannerDeps queues the scanner preparation of the enable path.
//
// The setting is already saved when the job is queued: a queue that refuses the
// job is logged and does not fail the request, as a queued job cannot fail the
// PHP request either.
func a05ScannerDeps() imagescan.Deps {
	return imagescan.Deps{
		DispatchPrepareScanner: func(ctx context.Context, server *models.Server) error {
			if _, err := queue.Dispatch(ctx, jobs.PrepareImageScanner{ServerID: server.ID}); err != nil {
				slog.WarnContext(ctx, "could not queue the scanner preparation", "server_id", server.ID, "error", err)
			}

			return nil
		},
	}
}

// A05ShowImageScanning answers GET /api/v1/servers/{uuid}/image-scanning.
func A05ShowImageScanning(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a05ImageScanPayload(r.Context(), server, settings))
}

// A05UpdateImageScanning answers PATCH /api/v1/servers/{uuid}/image-scanning.
func A05UpdateImageScanning(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	server, notFound := a05FindServer(r, teamID)
	if notFound != nil {
		return notFound
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}

	errors := a05ImageScanErrors(server, input)
	a03RejectUnknownFields(errors, input, a05ImageScanFields)
	if errors.any() {
		return errors.response()
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	auditContext := map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}
	limits := db.Values{}
	for _, field := range a05ImageScanLimitFields {
		if !a05Has(input, field) {
			continue
		}
		switch field {
		case "image_scan_cpus":
			value, _ := a05AddNumeric(a03Errors{}, input, field)
			parsed, err := numeric.Parse(strconv.FormatFloat(value, 'f', -1, 64))
			if err != nil {
				return a03Errors{field: {"The image scan cpus field must be a number."}}.response()
			}
			limits[field] = parsed
		default:
			value, _, _ := a03Int(input, field)
			limits[field] = int32(value)
		}
	}

	if len(limits) > 0 {
		if err := imagescan.EnsureScanningManagedHere(server); err != nil {
			return a05ImageScanRefusal(err)
		}
		if err := a05SaveSettings(r.Context(), settings, limits); err != nil {
			return web.Fail(err)
		}
		for _, field := range a05ImageScanLimitFields {
			if a05Has(input, field) {
				audit.LogRequest(r, a05ImageScanLimitAudits[field], auditContext, "")
			}
		}
	}

	if a05Has(input, "is_image_scan_enabled") {
		enabled := a04TruthyInput(input, "is_image_scan_enabled")
		if err := imagescan.SetServerImageScanning(r.Context(), a05ScannerDeps(), server, enabled); err != nil {
			return a05ImageScanRefusal(err)
		}
		event := "api.server.image_scanning_disabled"
		if enabled {
			event = "api.server.image_scanning_enabled"
		}
		audit.LogRequest(r, event, auditContext, "")
	}

	fresh, freshSettings, err := a05ReloadServerSettings(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a05ImageScanPayload(r.Context(), fresh, freshSettings))
}

// a05ImageScanErrors applies the validator rules of the update endpoint.
func a05ImageScanErrors(server *models.Server, input map[string]any) a03Errors {
	errors := a03Errors{}

	enabledPresent := a05Has(input, "is_image_scan_enabled")
	limitsPresent := false
	for _, field := range a05ImageScanLimitFields {
		limitsPresent = limitsPresent || a05Has(input, field)
	}
	if !enabledPresent && !limitsPresent {
		errors.add("is_image_scan_enabled", "The is image scan enabled field is required when none of "+
			a05Label("image_scan_memory_mb")+" / "+a05Label("image_scan_syft_timeout")+" / "+
			a05Label("image_scan_grype_timeout")+" / "+a05Label("image_scan_cpus")+" are present.")
	}
	a05AddBoolean(errors, input, "is_image_scan_enabled")

	memoryOptions := imagescan.MemoryOptionsMB(server)
	memoryMessage := ""
	if len(memoryOptions) > 0 {
		memoryMessage = "This server allows: " + a05IntsText(memoryOptions) + ". A higher limit is more than the memory of the server."
	}
	a05AddInteger(errors, input, "image_scan_memory_mb", nil, nil)
	a05AddInInt(errors, input, "image_scan_memory_mb", memoryOptions, memoryMessage)

	a05AddInteger(errors, input, "image_scan_syft_timeout", nil, nil)
	a05AddInInt(errors, input, "image_scan_syft_timeout", a05ImageScanTimeouts, "")
	a05AddInteger(errors, input, "image_scan_grype_timeout", nil, nil)
	a05AddInInt(errors, input, "image_scan_grype_timeout", a05ImageScanTimeouts, "")

	cpuOptions := imagescan.CPUOptions(server)
	cpuMessage := ""
	if len(cpuOptions) > 0 {
		cpuMessage = "This server allows: " + a05FloatsText(cpuOptions) + ". A higher limit is more than the CPU count of the server."
	}
	a05AddInFloat(errors, input, "image_scan_cpus", cpuOptions, cpuMessage)

	return errors
}

// a05ImageScanRefusal answers the 409 of a server that another instance
// manages.
func a05ImageScanRefusal(err error) *web.Response {
	var refusal *imagescan.ImageScanningRefused
	if errors.As(err, &refusal) {
		return web.JSON(map[string]any{"message": refusal.Message}).WithStatus(409)
	}

	return web.Fail(err)
}
