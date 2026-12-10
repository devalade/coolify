package servers

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/numeric"
	"go.laravel.com/web"

	"app/handlers/imagescanui"
	"app/internal/audit"
	"app/internal/imagescan"
	"app/models"
	"app/policies"
)

// U24ScanRemote runs the commands of the scanner data removal. The tests replace
// it to stay off SSH.
var U24ScanRemote imagescan.ScanRemote

// u24ToolVersions are the versions of config/constants.php image_scan.images.
var u24ToolVersions = []struct{ name, version string }{
	{"Syft", "1.55.0"}, {"Grype", "0.121.0"}, {"regctl", "0.11.7"},
}

// U24ImageScanning is the image scanning section of the server vulnerabilities
// page (App\Livewire\ImageScan\ServerImageScanning).
type U24ImageScanning struct {
	Enabled        bool                     `json:"enabled"`
	CanUpdate      bool                     `json:"canUpdate"`
	PrepareState   string                   `json:"prepareState"`
	FailedStep     string                   `json:"failedStep"`
	BuiltAt        string                   `json:"builtAt"`
	DiskUsed       string                   `json:"diskUsed"`
	HasScannerData bool                     `json:"hasScannerData"`
	ToolVersions   string                   `json:"toolVersions"`
	Registries     string                   `json:"registries"`
	CostText       string                   `json:"costText"`
	SyftTimeout    string                   `json:"syftTimeout"`
	GrypeTimeout   string                   `json:"grypeTimeout"`
	CPUs           string                   `json:"cpus"`
	MemoryMb       string                   `json:"memoryMb"`
	TimeoutOptions []imagescanui.Option     `json:"timeoutOptions"`
	CPUOptions     []imagescanui.Option     `json:"cpuOptions"`
	MemoryOptions  []imagescanui.Option     `json:"memoryOptions"`
	Settings       imagescanui.SettingsView `json:"settings"`
}

func u24Bytes(bytes int64, precision int) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	value, exponent := float64(bytes), 0
	for value >= 1024 && exponent < len(units)-1 {
		value /= 1024
		exponent++
	}
	text := strconv.FormatFloat(value, 'f', precision, 64)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}

	return text + " " + units[exponent]
}

func u24Ago(moment time.Time) string {
	seconds := int(time.Since(moment).Seconds())
	switch {
	case seconds < 60:
		return "a few seconds ago"
	case seconds < 3600:
		return fmt.Sprintf("%d minutes ago", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%d hours ago", seconds/3600)
	}

	return fmt.Sprintf("%d days ago", seconds/86400)
}

func u24Options[T int | float64](allowed []T, current T, label func(T) string) []imagescanui.Option {
	values := slices.Clone(allowed)
	if !slices.Contains(values, current) {
		values = append(values, current)
	}
	slices.Sort(values)
	options := make([]imagescanui.Option, 0, len(values))
	for _, value := range values {
		text := label(value)
		if !slices.Contains(allowed, value) {
			text += " (more than this server has)"
		}
		options = append(options, imagescanui.Option{Value: u24Number(float64(value)), Label: text})
	}

	return options
}

func u24Number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func u24ImageScanning(r *web.Request, server *models.Server, settings *models.ServerSetting) (U24ImageScanning, error) {
	ctx := r.Context()
	canUpdate, err := auth.Can(ctx, policies.UpdateServer(server))
	if err != nil {
		return U24ImageScanning{}, err
	}
	state, failedStep := imagescan.E21cScannerState(ctx, server)
	view := U24ImageScanning{
		Enabled: settings.IsImageScanEnabled, CanUpdate: canUpdate, PrepareState: state, FailedStep: failedStep,
	}
	if value, ok, _ := cache.Get[string](ctx, imagescan.ScannerBuiltAtKey(server)); ok && value != "" {
		if moment, err := time.Parse(time.RFC3339, value); err == nil {
			view.BuiltAt = u24Ago(moment)
		}
	}
	disk := imagescan.E21cScannerDiskUsedBytes(ctx, server)
	if disk != nil {
		view.DiskUsed = u24Bytes(*disk, 1)
	}
	view.HasScannerData = state != "" || disk == nil || *disk != 0

	versions := make([]string, 0, len(u24ToolVersions))
	for _, tool := range u24ToolVersions {
		versions = append(versions, tool.name+" "+tool.version)
	}
	view.ToolVersions = strings.Join(versions, ", ")
	registries := []string{}
	for _, tool := range []string{"syft", "grype", "regctl", "init"} {
		ref, err := imagescan.ParseImageRef(imagescan.DefaultScannerImages[tool].Repo)
		if err == nil && !slices.Contains(registries, ref.Registry) {
			registries = append(registries, ref.Registry)
		}
	}
	view.Registries = strings.Join(registries, ", ")

	memory := imagescan.MemoryOptionsMB(server)
	cpus := (&imagescan.ScannerCommands{Server: server}).CPUs()
	view.CostText = fmt.Sprintf("Scans use up to %s CPU and %s of memory while they run, and about 1.2 GB of disk, plus temporary space for one image.",
		cpus, u24Bytes(int64(settings.ImageScanMemoryMb)*1024*1024, 0))
	view.SyftTimeout = strconv.Itoa(int(settings.ImageScanSyftTimeout))
	view.GrypeTimeout = strconv.Itoa(int(settings.ImageScanGrypeTimeout))
	view.CPUs = u24Number(settings.ImageScanCPUs.Float64())
	view.MemoryMb = strconv.Itoa(int(settings.ImageScanMemoryMb))
	for _, seconds := range a05ImageScanTimeouts {
		view.TimeoutOptions = append(view.TimeoutOptions, imagescanui.Option{Value: strconv.Itoa(seconds), Label: u24Number(float64(seconds)/60) + " minutes"})
	}
	view.MemoryOptions = u24Options(memory, int(settings.ImageScanMemoryMb), func(mb int) string { return u24Bytes(int64(mb)*1024*1024, 0) })
	view.CPUOptions = u24Options(imagescan.CPUOptions(server), settings.ImageScanCPUs.Float64(), func(value float64) string {
		if value > 1 {
			return u24Number(value) + " CPUs"
		}

		return u24Number(value) + " CPU"
	})

	scope := &imagescanui.Scope{Type: imagescanui.ScopeServer, UUID: server.UUID, User: models.CurrentUser(ctx), TeamID: server.TeamID, Server: server}
	view.Settings, err = imagescanui.SettingsFor(r, scope)
	if err != nil {
		return U24ImageScanning{}, err
	}

	return view, nil
}

// U24ServerSecurityPage answers GET /server/{server_uuid}/security/vulnerabilities:
// the image scanning section above the host operating system packages.
func U24ServerSecurityPage(r *web.Request) *web.Response {
	query, err := r.Query[U15VulnerabilitiesQuery]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireSecurity(r, server); failure != nil {
		return failure
	}
	props, err := u15VulnerabilitiesView(r, server, query)
	if err != nil {
		return web.Fail(err)
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	scanning, err := u24ImageScanning(r, server, settings)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/HostVulnerabilities", inertia.Props{
		"server":        props.Server,
		"rows":          props.Rows,
		"total":         props.Total,
		"active":        props.Active,
		"otherKernels":  props.OtherKernels,
		"page":          props.Page,
		"lastPage":      props.LastPage,
		"perPage":       props.PerPage,
		"search":        props.Search,
		"sort":          props.Sort,
		"showOther":     props.ShowOther,
		"runningKernel": props.RunningKernel,
		"bootKernel":    props.BootKernel,
		"scan":          props.Scan,
		"scanAvailable": props.ScanAvailable,
		"canManage":     props.CanManage,
		"imageScanning": scanning,
	})
}

// u24WriteServer finds the server of the team and checks the update ability.
func u24WriteServer(r *web.Request) (*models.Server, *models.ServerSetting, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, nil, web.Abort(http.StatusForbidden)
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return nil, nil, failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateServer(server)); err != nil {
		return nil, nil, web.Fail(err)
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return nil, nil, web.Fail(err)
	}

	return server, settings, nil
}

func u24ServerAudit(r *web.Request, server *models.Server, action string) {
	audit.LogRequest(r, "ui.server."+action, map[string]any{
		"team_id": server.TeamID, "server_uuid": server.UUID, "server_name": server.Name,
	}, "")
}

func u24Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u24Refusal shows a refused change as an error toast.
func u24Refusal(r *web.Request, err error) *web.Response {
	if refused, ok := err.(*imagescan.ImageScanningRefused); ok {
		u24Toast(r, "error", refused.Message)

		return web.Back()
	}

	return web.Fail(err)
}

// U24EnableImageScanning answers POST .../image-scanning/enable.
func U24EnableImageScanning(r *web.Request) *web.Response {
	server, _, failure := u24WriteServer(r)
	if failure != nil {
		return failure
	}
	if err := imagescan.SetServerImageScanning(r.Context(), a05ScannerDeps(), server, true); err != nil {
		return u24Refusal(r, err)
	}
	u24ServerAudit(r, server, "image_scanning_enabled")
	u24Toast(r, "success", "Image scanning turned on. Coolify is getting the scanner.")

	return web.Back()
}

// U24DisableImageScanning answers POST .../image-scanning/disable.
func U24DisableImageScanning(r *web.Request) *web.Response {
	server, _, failure := u24WriteServer(r)
	if failure != nil {
		return failure
	}
	if err := imagescan.SetServerImageScanning(r.Context(), a05ScannerDeps(), server, false); err != nil {
		return u24Refusal(r, err)
	}
	u24ServerAudit(r, server, "image_scanning_disabled")
	u24Toast(r, "success", "Image scanning turned off.")

	return web.Back()
}

// U24PrepareScanner answers POST .../image-scanning/prepare.
func U24PrepareScanner(r *web.Request) *web.Response {
	server, settings, failure := u24WriteServer(r)
	if failure != nil {
		return failure
	}
	if err := imagescan.EnsureScanningManagedHere(server); err != nil {
		return u24Refusal(r, err)
	}
	if !settings.IsImageScanEnabled {
		u24Toast(r, "error", "Turn on image scanning first.")

		return web.Back()
	}
	if err := imagescan.PrepareScanner(r.Context(), a05ScannerDeps(), server); err != nil {
		return web.Fail(err)
	}
	u24Toast(r, "success", "Coolify is getting the scanner.")

	return web.Back()
}

// U24DeleteScannerData answers POST .../image-scanning/delete-data.
func U24DeleteScannerData(r *web.Request) *web.Response {
	server, _, failure := u24WriteServer(r)
	if failure != nil {
		return failure
	}
	ctx := r.Context()
	if err := imagescan.EnsureScanningManagedHere(server); err != nil {
		return u24Refusal(r, err)
	}
	release, acquired, err := imagescan.U24AcquireServerLock(ctx, server)
	if err != nil {
		return web.Fail(err)
	}
	if !acquired {
		u24Toast(r, "error", "A scan or a scanner update is running on this server. Try again when it is complete.")

		return web.Back()
	}
	defer release(ctx)

	commands, err := imagescan.NewScannerCommands(server, u24RunID())
	if err != nil {
		return web.Fail(err)
	}
	remote := U24ScanRemote
	if remote == nil {
		remote = imagescan.NewSSHScanRemote()
	}
	if _, err := remote.Run(ctx, server, commands.DeleteScannerData(), 120*time.Second); err != nil {
		u24Toast(r, "error", "Could not delete the scanner data.")

		return web.Back()
	}
	if err := imagescan.ForgetScannerState(ctx, server); err != nil {
		return web.Fail(err)
	}
	// Records the server as empty, so the page hides the delete action until data comes back.
	if err := cache.Put(ctx, imagescan.ScannerDiskUsedKey(server), int64(0), 7*24*time.Hour); err != nil {
		return web.Fail(err)
	}
	u24ServerAudit(r, server, "image_scanner_data_deleted")
	u24Toast(r, "success", "Scanner data deleted.")

	return web.Back()
}

func u24RunID() string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	id := make([]byte, 24)
	for index := range id {
		id[index] = letters[rand.IntN(len(letters))]
	}

	return string(id)
}

// U24LimitRequest is one scanner limit change.
type U24LimitRequest struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// U24SaveScannerLimit answers PATCH .../image-scanning/limits.
func U24SaveScannerLimit(r *web.Request) *web.Response {
	server, settings, failure := u24WriteServer(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[U24LimitRequest]()
	if err != nil {
		return web.Fail(err)
	}

	type limit struct {
		column, action, message string
		options                 []string
	}
	asStrings := func(values []int) []string {
		result := make([]string, 0, len(values))
		for _, value := range values {
			result = append(result, strconv.Itoa(value))
		}

		return result
	}
	cpus := []string{}
	for _, value := range imagescan.CPUOptions(server) {
		cpus = append(cpus, u24Number(value))
	}
	limits := map[string]limit{
		"memory":       {"image_scan_memory_mb", "image_scanner_memory_changed", "Scanner memory limit saved. It applies to the next scan.", asStrings(imagescan.MemoryOptionsMB(server))},
		"syftTimeout":  {"image_scan_syft_timeout", "image_scanner_syft_timeout_changed", "Syft time limit saved. It applies to the next scan.", asStrings(a05ImageScanTimeouts)},
		"grypeTimeout": {"image_scan_grype_timeout", "image_scanner_grype_timeout_changed", "Grype time limit saved. It applies to the next scan.", asStrings(a05ImageScanTimeouts)},
		"cpus":         {"image_scan_cpus", "image_scanner_cpus_changed", "Scanner CPU limit saved. It applies to the next scan.", cpus},
	}
	chosen, known := limits[form.Field]
	if !known {
		return web.Abort(http.StatusNotFound)
	}
	value := strings.TrimSpace(form.Value)
	if !slices.Contains(chosen.options, value) {
		return web.Invalid("value", "Choose one of the listed values. Values that are more than this server has are not allowed.")
	}
	if err := imagescan.EnsureScanningManagedHere(server); err != nil {
		return u24Refusal(r, err)
	}

	values := db.Values{}
	if form.Field == "cpus" {
		parsed, err := numeric.Parse(value)
		if err != nil {
			return web.Invalid("value", "The scanner cpus must be a number.")
		}
		values[chosen.column] = parsed
	} else {
		number, _ := strconv.Atoi(value)
		values[chosen.column] = int32(number)
	}
	if err := a05SaveSettings(r.Context(), settings, values); err != nil {
		return web.Fail(err)
	}
	u24ServerAudit(r, server, chosen.action)
	u24Toast(r, "success", chosen.message)

	return web.Back()
}
