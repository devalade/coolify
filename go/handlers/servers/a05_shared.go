package servers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

// a05SentinelFields are the settings a PATCH /servers/{uuid}/sentinel accepts.
var a05SentinelFields = []string{
	"is_metrics_enabled",
	"is_sentinel_debug_enabled",
	"sentinel_token",
	"sentinel_metrics_refresh_rate_seconds",
	"sentinel_metrics_history_days",
	"sentinel_push_interval_seconds",
	"sentinel_custom_url",
	"traffic_topn",
	"traffic_sample_threshold",
	"traffic_retention_1h_days",
	"traffic_retention_1d_days",
	"is_geoip_enabled",
	"geoip_refresh_days",
	"geoip_maxmind_license_key",
	"traffic_ip_mode",
}

// a05ImageScanFields are the settings a PATCH /servers/{uuid}/image-scanning
// accepts.
var a05ImageScanFields = []string{
	"is_image_scan_enabled",
	"image_scan_memory_mb",
	"image_scan_syft_timeout",
	"image_scan_grype_timeout",
	"image_scan_cpus",
}

// a05Label is the field name the validator messages show.
func a05Label(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

// a05Forbidden is the body the API renders for a policy denial:
// Handler::render() rewrites AuthorizationException for /api/*.
func a05Forbidden() *web.Response {
	return web.JSON(map[string]any{
		"message": "You are not authorized to perform this action.",
		"error":   "Unauthorized",
	}).WithStatus(403)
}

// a05RequireTeamAdmin answers the policy denial of ServerPolicy::update,
// viewSecurity, and the other admin-only checks of these endpoints.
func a05RequireTeamAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a03InvalidToken()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a05Forbidden()
	}

	return nil
}

// a05FindServer loads a server of the token team.
func a05FindServer(r *web.Request, teamID int64) (*models.Server, *web.Response) {
	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if server == nil {
		return nil, a03ServerNotFound()
	}

	return server, nil
}

// a05Has reports whether a body field is present, including with a null value,
// as Laravel's Request::has does.
func a05Has(input map[string]any, field string) bool {
	_, present := input[field]

	return present
}

// a05AddBoolean adds the message of the boolean rule.
func a05AddBoolean(errors a03Errors, input map[string]any, field string) {
	if _, ok, present := a03Boolean(input, field); present && !ok {
		errors.add(field, "The "+a05Label(field)+" field must be true or false.")
	}
}

// a05AddInteger adds the messages of the integer rule and its bounds.
func a05AddInteger(errors a03Errors, input map[string]any, field string, min, max *int64) {
	value, isInt, present := a03Int(input, field)
	if !present {
		return
	}
	label := a05Label(field)
	if !isInt {
		errors.add(field, "The "+label+" field must be an integer.")

		return
	}
	if min != nil && value < *min {
		errors.add(field, fmt.Sprintf("The %s field must be at least %d.", label, *min))
	}
	if max != nil && value > *max {
		errors.add(field, fmt.Sprintf("The %s field must not be greater than %d.", label, *max))
	}
}

// a05AddNumeric adds the message of the numeric rule. It reports the parsed
// value so a caller can check the allowed options as well.
func a05AddNumeric(errors a03Errors, input map[string]any, field string) (value float64, ok bool) {
	raw, present := input[field]
	if !present || raw == nil {
		return 0, true
	}
	switch typed := raw.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			errors.add(field, "The "+a05Label(field)+" field must be a number.")

			return 0, false
		}

		return parsed, true
	case float64:
		return typed, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			errors.add(field, "The "+a05Label(field)+" field must be a number.")

			return 0, false
		}

		return parsed, true
	}
	errors.add(field, "The "+a05Label(field)+" field must be a number.")

	return 0, false
}

// a05AddString adds the messages of the string and max rules of a nullable
// field. isString is false for a value that is not a string.
func a05AddString(errors a03Errors, input map[string]any, field string, max int) (value string, isString bool) {
	raw, present := input[field]
	if !present || raw == nil {
		return "", true
	}
	text, ok := raw.(string)
	if !ok {
		errors.add(field, "The "+a05Label(field)+" field must be a string.")

		return "", false
	}
	if len([]rune(text)) > max {
		errors.add(field, fmt.Sprintf("The %s field must not be greater than %d characters.", a05Label(field), max))
	}

	return text, true
}

// a05AddURL adds the message of the url rule of a nullable field.
func a05AddURL(errors a03Errors, input map[string]any, field string) {
	raw, present := input[field]
	if !present || raw == nil {
		return
	}
	text, ok := raw.(string)
	if !ok {
		errors.add(field, "The "+a05Label(field)+" field must be a string.")

		return
	}
	// ConvertEmptyStringsToNull turns "" into null, which nullable accepts.
	if text == "" {
		return
	}
	if !a03ValidURL(text) {
		errors.add(field, "The "+a05Label(field)+" field must be a valid URL.")
	}
}

// a05AddIn adds the message of the in rule when a value is present and not one
// of the allowed strings.
func a05AddIn(errors a03Errors, input map[string]any, field string, allowed []string) {
	raw, present := input[field]
	if !present || raw == nil {
		return
	}
	text, ok := raw.(string)
	if !ok {
		return
	}
	for _, value := range allowed {
		if text == value {
			return
		}
	}
	errors.add(field, "The selected "+a05Label(field)+" is invalid.")
}

// a05AddInInt adds the message of the in rule for a list of integer options,
// with the custom message of the field when one is given.
func a05AddInInt(errors a03Errors, input map[string]any, field string, allowed []int, message string) {
	value, isInt, present := a03Int(input, field)
	if !present {
		return
	}
	if !isInt {
		if message == "" {
			errors.add(field, "The selected "+a05Label(field)+" is invalid.")
		} else {
			errors.add(field, message)
		}

		return
	}
	for _, option := range allowed {
		if int(value) == option {
			return
		}
	}
	if message == "" {
		errors.add(field, "The selected "+a05Label(field)+" is invalid.")
	} else {
		errors.add(field, message)
	}
}

// a05AddInFloat adds the message of the in rule for a list of numeric options.
func a05AddInFloat(errors a03Errors, input map[string]any, field string, allowed []float64, message string) {
	if !a05Has(input, field) || input[field] == nil {
		return
	}
	value, ok := a05AddNumeric(errors, input, field)
	if !ok {
		if message == "" {
			errors.add(field, "The selected "+a05Label(field)+" is invalid.")
		} else {
			errors.add(field, message)
		}

		return
	}
	for _, option := range allowed {
		if value == option {
			return
		}
	}
	if message == "" {
		errors.add(field, "The selected "+a05Label(field)+" is invalid.")
	} else {
		errors.add(field, message)
	}
}

// a05SentinelTokenPattern is ServerSetting's allowed Sentinel token characters.
var a05SentinelTokenPattern = regexp.MustCompile(`^[a-zA-Z0-9._\-+=\/]+$`)

// a05IntsText is implode(', ', $values) of the option list that the error
// message of an image scanning limit shows.
func a05IntsText(values []int) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.Itoa(value))
	}

	return strings.Join(parts, ", ")
}

// a05FloatsText is implode(', ', $values) of a CPU option list: PHP prints
// 1.0 as "1".
func a05FloatsText(values []float64) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.FormatFloat(value, 'f', -1, 64))
	}

	return strings.Join(parts, ", ")
}
