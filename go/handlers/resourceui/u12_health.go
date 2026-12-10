package resourceui

// U-12: the health check screen of an application, ported from
// App\Livewire\Project\Shared\HealthChecks.

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

var (
	u12HealthCommandPattern = regexp.MustCompile(`^[a-zA-Z0-9 \-_./:=@,+]+$`)
	u12HealthPathPattern    = regexp.MustCompile(`^[a-zA-Z0-9/\-_.~%,;]+$`)
	u12HostnamePattern      = regexp.MustCompile(`^[a-zA-Z0-9.\-_]+$`)
	u12HostIPv6Pattern      = regexp.MustCompile(`^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$`)
	u12ControlPattern       = regexp.MustCompile("[\x00-\x1f\x7f]")
)

func u12HealthSupported(resource *u12Resource) bool {
	return resource.Kind == kindApplication && resource.BuildPack != "dockercompose"
}

type u12HealthProps struct {
	Enabled           bool   `json:"healthCheckEnabled"`
	Type              string `json:"healthCheckType"`
	Command           string `json:"healthCheckCommand"`
	Method            string `json:"healthCheckMethod"`
	Scheme            string `json:"healthCheckScheme"`
	Host              string `json:"healthCheckHost"`
	Port              string `json:"healthCheckPort"`
	Path              string `json:"healthCheckPath"`
	ReturnCode        int32  `json:"healthCheckReturnCode"`
	ResponseText      string `json:"healthCheckResponseText"`
	Interval          int32  `json:"healthCheckInterval"`
	Timeout           int32  `json:"healthCheckTimeout"`
	Retries           int32  `json:"healthCheckRetries"`
	StartPeriod       int32  `json:"healthCheckStartPeriod"`
	CustomHealthcheck bool   `json:"customHealthcheckFound"`
	CanUpdate         bool   `json:"canUpdate"`
	IsRunning         bool   `json:"isRunning"`
}

// U12Health answers GET of the health check screen. The command and the
// expected text can embed credentials, so only a user who can update the
// application reads them.
func U12Health(r *web.Request) *web.Response {
	return u12Show(r, u12HealthSupported, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		canUpdate, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		app := page.Resource.Application
		props := u12HealthProps{
			Enabled:           app.HealthCheckEnabled,
			Type:              app.HealthCheckType,
			Method:            app.HealthCheckMethod,
			Scheme:            app.HealthCheckScheme,
			Host:              app.HealthCheckHost,
			Port:              u12String(app.HealthCheckPort),
			Path:              app.HealthCheckPath,
			ReturnCode:        app.HealthCheckReturnCode,
			Interval:          app.HealthCheckInterval,
			Timeout:           app.HealthCheckTimeout,
			Retries:           app.HealthCheckRetries,
			StartPeriod:       app.HealthCheckStartPeriod,
			CustomHealthcheck: app.CustomHealthcheckFound,
			CanUpdate:         canUpdate,
			IsRunning:         strings.HasPrefix(app.Status, "running"),
		}
		if props.Type == "" {
			props.Type = "http"
		}
		if canUpdate {
			props.Command = u12String(app.HealthCheckCommand)
			props.ResponseText = u12String(app.HealthCheckResponseText)
		}

		return "Project/Shared/Resource/Health", inertia.Props{"health": props}, nil
	})
}

type u12HealthForm struct {
	Type         string `json:"health_check_type"`
	Command      string `json:"health_check_command"`
	Method       string `json:"health_check_method"`
	Scheme       string `json:"health_check_scheme"`
	Host         string `json:"health_check_host"`
	Port         string `json:"health_check_port"`
	Path         string `json:"health_check_path"`
	ReturnCode   string `json:"health_check_return_code"`
	ResponseText string `json:"health_check_response_text"`
	Interval     string `json:"health_check_interval"`
	Timeout      string `json:"health_check_timeout"`
	Retries      string `json:"health_check_retries"`
	StartPeriod  string `json:"health_check_start_period"`
}

func u12ValidHealthHost(value string) bool {
	if u12HostnamePattern.MatchString(value) {
		return true
	}
	if !u12HostIPv6Pattern.MatchString(value) {
		return false
	}
	ip := net.ParseIP(strings.Trim(value, "[]"))

	return ip != nil && ip.To4() == nil
}

func u12OneOf(value string, allowed ...string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}

	return false
}

// u12HealthValues validates the form with the rules of the Livewire component.
func u12HealthValues(form u12HealthForm) (db.Values, validation.Errors) {
	var invalid validation.Errors
	form.Type = u12Default(form.Type, "http")
	if !u12OneOf(form.Type, "http", "cmd") {
		invalid.Add("health_check_type", "The selected health check type is invalid.")
	}
	command := strings.TrimSpace(form.Command)
	switch {
	case form.Type == "cmd" && command == "":
		invalid.Add("health_check_command", "The health check command field is required when the type is cmd.")
	case len([]rune(command)) > 1000:
		invalid.Add("health_check_command", "The health check command must not be greater than 1000 characters.")
	case command != "" && !u12HealthCommandPattern.MatchString(command):
		invalid.Add("health_check_command", "The health check command format is invalid.")
	}
	if !u12OneOf(form.Method, "GET", "HEAD", "POST", "OPTIONS") {
		invalid.Add("health_check_method", "The selected health check method is invalid.")
	}
	if !u12OneOf(form.Scheme, "http", "https") {
		invalid.Add("health_check_scheme", "The selected health check scheme is invalid.")
	}
	host := strings.TrimSpace(form.Host)
	if !u12ValidHealthHost(host) {
		invalid.Add("health_check_host", "The health check host must be a hostname, an IPv4 address, or an IPv6 address.")
	}
	path := strings.TrimSpace(form.Path)
	if path == "" || !u12HealthPathPattern.MatchString(path) {
		invalid.Add("health_check_path", "The health check path format is invalid.")
	}

	port := strings.TrimSpace(form.Port)
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			invalid.Add("health_check_port", "The health check port must be between 1 and 65535.")
		}
	}
	returnCode, err := strconv.Atoi(strings.TrimSpace(form.ReturnCode))
	if err != nil || returnCode < 100 || returnCode > 599 {
		invalid.Add("health_check_return_code", "The health check return code must be between 100 and 599.")
	}
	responseText := form.ResponseText
	if len([]rune(responseText)) > 255 {
		invalid.Add("health_check_response_text", "The health check response text must not be greater than 255 characters.")
	} else if u12ControlPattern.MatchString(responseText) {
		invalid.Add("health_check_response_text", "The health check response text format is invalid.")
	}
	minimum := func(field, label, text string) int {
		number, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || number < 1 {
			invalid.Add(field, "The "+label+" must be at least 1.")
		}

		return number
	}
	interval := minimum("health_check_interval", "health check interval", form.Interval)
	timeout := minimum("health_check_timeout", "health check timeout", form.Timeout)
	retries := minimum("health_check_retries", "health check retries", form.Retries)
	startPeriod, err := strconv.Atoi(strings.TrimSpace(form.StartPeriod))
	if err != nil {
		invalid.Add("health_check_start_period", "The health check start period must be an integer.")
	}
	if len(invalid) > 0 {
		return nil, invalid
	}

	values := db.Values{
		"health_check_type":          form.Type,
		"health_check_command":       nil,
		"health_check_method":        form.Method,
		"health_check_scheme":        form.Scheme,
		"health_check_host":          host,
		"health_check_port":          nil,
		"health_check_path":          path,
		"health_check_return_code":   int32(returnCode),
		"health_check_response_text": nil,
		"health_check_interval":      int32(interval),
		"health_check_timeout":       int32(timeout),
		"health_check_retries":       int32(retries),
		"health_check_start_period":  int32(startPeriod),
	}
	if command != "" {
		values["health_check_command"] = command
	}
	if port != "" {
		values["health_check_port"] = port
	}
	if responseText != "" {
		values["health_check_response_text"] = responseText
	}

	return values, nil
}

// U12HealthSave answers the health check form.
func U12HealthSave(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12HealthSupported)
	if failure != nil {
		return failure
	}
	var form u12HealthForm
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	values, invalid := u12HealthValues(form)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	values["updated_at"] = date.Now(r.Context())
	if _, err := db.Table("applications").WhereEq("id", page.Resource.ID).Update(r.Context(), values); err != nil {
		return web.Fail(fmt.Errorf("save the health check of application %s: %w", page.Resource.UUID, err))
	}
	u12Toast(r, "success", "Healthcheck updated.")

	return u12Back(page, "healthcheck")
}

// U12HealthToggle answers the enable and disable button.
func U12HealthToggle(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12HealthSupported)
	if failure != nil {
		return failure
	}
	app := page.Resource.Application
	enabled := !app.HealthCheckEnabled
	if _, err := db.Table("applications").WhereEq("id", app.ID).Update(r.Context(), db.Values{
		"health_check_enabled": enabled,
		"updated_at":           date.Now(r.Context()),
	}); err != nil {
		return web.Fail(fmt.Errorf("toggle the health check of application %s: %w", app.UUID, err))
	}
	switch {
	case enabled && strings.HasPrefix(app.Status, "running"):
		u12Toast(r, "info", "Healthcheck has been enabled. A restart is required to apply the new settings.")
	case enabled:
		u12Toast(r, "success", "Healthcheck enabled.")
	default:
		u12Toast(r, "success", "Healthcheck disabled.")
	}

	return u12Back(page, "healthcheck")
}
