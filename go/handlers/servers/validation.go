package servers

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/web"

	"app/models"
)

var (
	// a03ControlCharacters matches the bytes that turn a one-line config file
	// into two lines, which a server name must not contain.
	a03ControlCharacters = regexp.MustCompile("[\x00-\x1F\x7F]")

	// a03NamePattern is ValidationPatterns::NAME_PATTERN.
	a03NamePattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)

	// a03DescriptionPattern is ValidationPatterns::DESCRIPTION_PATTERN.
	a03DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)

	// a03ServerUsernamePattern is ValidationPatterns::SERVER_USERNAME_PATTERN.
	a03ServerUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9._-]*$`)

	// a03CronField matches one field of a five-part cron expression.
	a03CronField = regexp.MustCompile(`^[0-9*/,\-]+$`)
)

// a03Errors is the `errors` object of a 422 response.
type a03Errors map[string][]string

// add records one message for a field, as the Laravel validator does.
func (e a03Errors) add(field, message string) {
	e[field] = append(e[field], message)
}

// any reports whether a field has a message.
func (e a03Errors) any() bool {
	return len(e) > 0
}

// response builds the body PHP sends when validation fails.
func (e a03Errors) response() *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  e,
	}).WithStatus(422)
}

// a03InvalidRequest answers a body that is not a non-empty JSON object.
func a03InvalidRequest(message string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   message,
	}).WithStatus(400)
}

// a03JSONBody reads the JSON object of a request, as validateIncomingRequest
// does for the create and update endpoints.
func a03JSONBody(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return nil, a03InvalidRequest("Content-Type must be application/json.")
	}

	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, a03InvalidRequest("Invalid JSON.")
	}
	value, ok := a03DecodeObject(data)
	if !ok {
		return nil, a03InvalidRequest("Invalid JSON.")
	}
	if len(value) == 0 {
		return nil, a03InvalidRequest("Empty JSON.")
	}

	return value, nil
}

// a03ObjectBody reads a JSON object without the content-type and empty-body
// rules of the create and update endpoints.
func a03ObjectBody(r *web.Request) (map[string]any, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read the request body: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return map[string]any{}, nil
	}
	value, ok := a03DecodeObject(data)
	if !ok {
		return nil, fmt.Errorf("the request body is not a JSON object")
	}

	return value, nil
}

// a03DecodeObject decodes a JSON object, keeping numbers exact.
func a03DecodeObject(data []byte) (map[string]any, bool) {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	if value == nil {
		return nil, false
	}

	return value, true
}

// a03String reads a string field. found reports whether the field is present
// and not empty, as Laravel's filled() does.
func a03String(input map[string]any, field string) (value string, isString bool, filled bool) {
	raw, present := input[field]
	if !present || raw == nil {
		return "", false, false
	}
	text, ok := raw.(string)
	if !ok {
		return "", false, true
	}
	if text == "" {
		return "", true, false
	}

	return text, true, true
}

// a03Int reads an integer field, also when JSON or a form sent it as text.
func a03Int(input map[string]any, field string) (value int64, isInt bool, present bool) {
	raw, found := input[field]
	if !found || raw == nil {
		return 0, false, false
	}
	switch typed := raw.(type) {
	case json.Number:
		parsed, err := typed.Int64()
		if err == nil {
			return parsed, true, true
		}
		if number, err := typed.Float64(); err == nil && number == float64(int64(number)) {
			return int64(number), true, true
		}

		return 0, false, true
	case float64:
		if typed == float64(int64(typed)) {
			return int64(typed), true, true
		}

		return 0, false, true
	case string:
		cleaned := strings.TrimSpace(typed)
		if cleaned == "" {
			// The global middleware turns an empty input into null.
			return 0, false, false
		}
		parsed, err := strconv.ParseInt(cleaned, 10, 64)
		if err != nil {
			return 0, false, true
		}

		return parsed, true, true
	}

	return 0, false, true
}

// a03Boolean reads a boolean field, accepting the values Laravel's boolean
// rule accepts.
func a03Boolean(input map[string]any, field string) (value bool, ok bool, present bool) {
	raw, found := input[field]
	if !found || raw == nil {
		return false, true, false
	}
	switch typed := raw.(type) {
	case bool:
		return typed, true, true
	case json.Number:
		switch typed.String() {
		case "1":
			return true, true, true
		case "0":
			return false, true, true
		}
	case string:
		switch typed {
		case "1":
			return true, true, true
		case "0":
			return false, true, true
		}
	}

	return false, false, true
}

// a03ValidServerIP accepts an IPv4 address, an IPv6 address with or without
// brackets, or an RFC 1123 hostname.
func a03ValidServerIP(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if _, err := netip.ParseAddr(trimmed); err == nil {
		return true
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		if _, err := netip.ParseAddr(trimmed[1 : len(trimmed)-1]); err == nil {
			return true
		}
	}
	if len(trimmed) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(trimmed, "."), ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-') {
				return false
			}
		}
	}

	return true
}

// a03ValidateName checks the name rules of a server, in the order PHP declares
// them: the control characters the one-line config files reject, then the
// length and the allowed characters.
func a03ValidateName(errors a03Errors, input map[string]any) {
	raw, present := input["name"]
	if !present || raw == nil {
		return
	}
	value, isString := raw.(string)
	if !isString {
		errors.add("name", "The name field must be a string.")

		return
	}
	if a03ControlCharacters.MatchString(value) {
		errors.add("name", "The name must not contain control characters such as new lines.")

		return
	}
	length := utf8.RuneCountInString(value)
	if length < 3 {
		errors.add("name", "The name must be at least 3 characters.")
	}
	if length > 255 {
		errors.add("name", "The name may not be greater than 255 characters.")
	}
	if !a03NamePattern.MatchString(value) {
		errors.add("name", "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
	}
}

// a03ValidateDescription checks the description rules of a server.
func a03ValidateDescription(errors a03Errors, input map[string]any) {
	value, isString, filled := a03String(input, "description")
	if _, present := input["description"]; !present || input["description"] == nil || !filled {
		return
	}
	if !isString {
		errors.add("description", "The description field must be a string.")

		return
	}
	if utf8.RuneCountInString(value) > 255 {
		errors.add("description", "The description may not be greater than 255 characters.")
	}
	if !a03DescriptionPattern.MatchString(value) {
		errors.add("description", "The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &")
	}
}

// a03ValidateUser checks the SSH username rules.
func a03ValidateUser(errors a03Errors, input map[string]any) {
	value, isString, filled := a03String(input, "user")
	if _, present := input["user"]; !present || input["user"] == nil || !filled {
		return
	}
	if !isString {
		errors.add("user", "The user field must be a string.")

		return
	}
	if !a03ServerUsernamePattern.MatchString(value) {
		errors.add("user", "The User may only contain letters, numbers, dots, hyphens, and underscores.")
	}
}

// a03ValidatePort checks the SSH port range.
func a03ValidatePort(errors a03Errors, input map[string]any) {
	port, isInt, present := a03Int(input, "port")
	if !present {
		return
	}
	if !isInt {
		errors.add("port", "The port field must be an integer.")

		return
	}
	if port < 1 || port > 65535 {
		errors.add("port", "The port field must be between 1 and 65535.")
	}
}

// a03ValidateBooleanField rejects a value the boolean rule cannot read.
func a03ValidateBooleanField(errors a03Errors, input map[string]any, field string) {
	if _, ok, present := a03Boolean(input, field); present && !ok {
		errors.add(field, fmt.Sprintf("The %s field must be true or false.", strings.ReplaceAll(field, "_", " ")))
	}
}

// a03ValidateInteger checks an integer rule and its bounds.
func a03ValidateInteger(errors a03Errors, input map[string]any, field string, min, max *int64) {
	value, isInt, present := a03Int(input, field)
	if !present {
		return
	}
	label := strings.ReplaceAll(field, "_", " ")
	if !isInt {
		errors.add(field, "The "+label+" field must be an integer.")

		return
	}
	if min != nil && value < *min {
		errors.add(field, fmt.Sprintf("The %s field must be at least %d.", label, *min))
	}
	if max != nil && value > *max {
		errors.add(field, fmt.Sprintf("The %s field may not be greater than %d.", label, *max))
	}
}

// a03ValidateServerRole checks the role enum.
func a03ValidateServerRole(errors a03Errors, input map[string]any) {
	value, isString, filled := a03String(input, "server_role")
	if _, present := input["server_role"]; !present || input["server_role"] == nil || !filled {
		return
	}
	if !isString {
		errors.add("server_role", "The server role field must be a string.")

		return
	}
	switch value {
	case "deployment", "build", "both":
		return
	}
	errors.add("server_role", "The selected server role is invalid.")
}

// a03CreateErrors validates the body of POST /servers.
func a03CreateErrors(input map[string]any) a03Errors {
	errors := a03Errors{}

	a03ValidateName(errors, input)
	a03ValidateDescription(errors, input)

	ip, isString, filled := a03String(input, "ip")
	if !filled {
		errors.add("ip", "This field is required.")
	} else if !isString {
		errors.add("ip", "The ip field must be a string.")
	} else if !a03ValidServerIP(ip) {
		errors.add("ip", "The ip must be a valid IPv4 address, IPv6 address, or hostname.")
	}

	a03ValidatePort(errors, input)

	_, isString, filled = a03String(input, "private_key_uuid")
	if !filled {
		errors.add("private_key_uuid", "This field is required.")
	} else if !isString {
		errors.add("private_key_uuid", "The private key uuid field must be a string.")
	}

	a03ValidateUser(errors, input)
	a03ValidateServerRole(errors, input)
	a03ValidateBooleanField(errors, input, "is_build_server")
	a03ValidateBooleanField(errors, input, "instant_validate")

	if raw, present := input["proxy_type"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("proxy_type", "The proxy type field must be a string.")
		}
	}
	a03ValidateSSHHostKey(errors, input)
	if raw, present := input["ssh_host_key"]; present && raw != nil && len(errors["ssh_host_key"]) == 0 {
		if text, ok := raw.(string); ok && text != "" && models.NormalizeSSHHostKeys(&text) == nil {
			errors.add("ssh_host_key", "The SSH host key must contain public key lines (\"type base64\") or known_hosts lines.")
		}
	}

	a03RejectUnknownFields(errors, input, []string{
		"name", "description", "ip", "port", "user", "private_key_uuid", "server_role",
		"is_build_server", "instant_validate", "proxy_type", "ssh_host_key",
	})

	return errors
}

// a03UpdateErrors validates the body of PATCH /servers/{uuid}.
func a03UpdateErrors(input map[string]any) a03Errors {
	errors := a03Errors{}

	a03ValidateName(errors, input)
	a03ValidateDescription(errors, input)

	if value, isString, filled := a03String(input, "ip"); filled {
		if !isString {
			errors.add("ip", "The ip field must be a string.")
		} else if !a03ValidServerIP(value) {
			errors.add("ip", "The ip must be a valid IPv4 address, IPv6 address, or hostname.")
		}
	}

	a03ValidatePort(errors, input)

	if raw, present := input["private_key_uuid"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("private_key_uuid", "The private key uuid field must be a string.")
		}
	}

	a03ValidateUser(errors, input)
	a03ValidateServerRole(errors, input)
	a03ValidateBooleanField(errors, input, "is_build_server")
	a03ValidateBooleanField(errors, input, "instant_validate")
	a03ValidateBooleanField(errors, input, "is_terminal_enabled")

	if raw, present := input["proxy_type"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("proxy_type", "The proxy type field must be a string.")
		}
	}

	one := int64(1)
	hundred := int64(100)
	sevenHundredTwenty := int64(720)
	threeHundred := int64(300)
	a03ValidateInteger(errors, input, "concurrent_builds", &one, nil)
	a03ValidateInteger(errors, input, "dynamic_timeout", &one, nil)
	a03ValidateInteger(errors, input, "deployment_queue_limit", &one, nil)
	a03ValidateInteger(errors, input, "server_disk_usage_notification_threshold", &one, &hundred)
	a03ValidateInteger(errors, input, "server_disk_usage_notification_interval_hours", &one, &sevenHundredTwenty)
	a03ValidateInteger(errors, input, "connection_timeout", &one, &threeHundred)
	a03ValidateInteger(errors, input, "backup_compression_cpu_percentage", nil, nil)

	if value, isInt, present := a03Int(input, "backup_compression_cpu_percentage"); present {
		if isInt && value != 25 && value != 50 && value != 75 && value != 100 {
			errors.add("backup_compression_cpu_percentage", "The selected backup compression cpu percentage is invalid.")
		}
	}

	if raw, present := input["server_disk_usage_check_frequency"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("server_disk_usage_check_frequency", "The server disk usage check frequency field must be a string.")
		}
	}

	if value, isString, filled := a03String(input, "wildcard_domain"); filled {
		if !isString || !a03ValidURL(value) {
			errors.add("wildcard_domain", "The wildcard domain field must be a valid URL.")
		}
	}
	if value, isString, filled := a03String(input, "public_ipv4"); filled {
		if !isString || net.ParseIP(value) == nil || !strings.Contains(value, ".") {
			errors.add("public_ipv4", "The public ipv4 field must be a valid IPv4 address.")
		}
	}
	if value, isString, filled := a03String(input, "public_ipv6"); filled {
		if !isString || net.ParseIP(value) == nil || !strings.Contains(value, ":") {
			errors.add("public_ipv6", "The public ipv6 field must be a valid IPv6 address.")
		}
	}
	if value, isString, filled := a03String(input, "server_timezone"); filled {
		if !isString {
			errors.add("server_timezone", "The server_timezone must be a valid timezone.")
		} else if _, err := time.LoadLocation(value); err != nil {
			errors.add("server_timezone", "The server_timezone must be a valid timezone.")
		}
	}

	a03RejectUnknownFields(errors, input, []string{
		"name", "description", "ip", "port", "user", "private_key_uuid", "server_role",
		"is_build_server", "instant_validate", "proxy_type", "concurrent_builds",
		"dynamic_timeout", "deployment_queue_limit", "server_disk_usage_notification_threshold",
		"server_disk_usage_check_frequency", "server_disk_usage_notification_interval_hours",
		"connection_timeout", "is_terminal_enabled", "wildcard_domain", "public_ipv4",
		"public_ipv6", "server_timezone", "backup_compression_cpu_percentage",
	})

	return errors
}

// a03ValidateSSHHostKey checks the optional host key of a create request.
func a03ValidateSSHHostKey(errors a03Errors, input map[string]any) {
	raw, present := input["ssh_host_key"]
	if !present || raw == nil {
		return
	}
	value, ok := raw.(string)
	if !ok {
		errors.add("ssh_host_key", "The ssh host key field must be a string.")

		return
	}
	if utf8.RuneCountInString(value) > 16384 {
		errors.add("ssh_host_key", "The ssh host key may not be greater than 16384 characters.")
	}
}

// a03RejectUnknownFields reports every field the endpoint does not accept.
func a03RejectUnknownFields(errors a03Errors, input map[string]any, allowed []string) {
	permitted := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		permitted[field] = true
	}
	for field := range input {
		if !permitted[field] {
			errors.add(field, "This field is not allowed.")
		}
	}
}

// a03ValidURL reports whether value parses as an absolute URL with a host.
func a03ValidURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}

	return parsed.Scheme != "" && parsed.Host != ""
}

// a03ValidCron reports whether value is a five-part cron expression or a
// human-readable schedule such as "every day at 23:00". The full expression
// parser is task J-01.
func a03ValidCron(value string) bool {
	fields := strings.Fields(value)
	if len(fields) == 5 {
		for _, field := range fields {
			if !a03CronField.MatchString(field) {
				return false
			}
		}

		return true
	}

	return strings.Contains(strings.ToLower(value), " ") && !strings.ContainsAny(value, ";`$|<>")
}
