package deploy

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"app/internal/database"
)

// E-02: the healthcheck that a Dockerfile deployment writes into its Compose
// file. An enabled Coolify healthcheck replaces any HEALTHCHECK of the image.

var (
	e02HealthCheckCmdPattern    = regexp.MustCompile(`\A[a-zA-Z0-9 \-_./:=@,]+\z`)
	e02HealthCheckHostPattern   = regexp.MustCompile(`\A[a-zA-Z0-9.\-_]+\z`)
	e02HealthCheckIPv6Pattern   = regexp.MustCompile(`\A(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)\z`)
	e02HealthCheckMethodPattern = regexp.MustCompile(`\A[A-Z]+\z`)
	e02HealthCheckSchemePattern = regexp.MustCompile(`\Ahttps?\z`)
	e02HealthCheckPathPattern   = regexp.MustCompile(`\A[a-zA-Z0-9/\-_.~%,;]+\z`)
)

// e02Healthcheck is the healthcheck block of the Compose service, nil when the
// application has no port to check.
func (e *Engine) e02Healthcheck() database.OrderedMap {
	command := e.e02HealthcheckCommand()
	if command == "" {
		return nil
	}

	return database.OrderedMap{
		{Key: "test", Value: e01StringList([]string{"CMD-SHELL", command})},
		{Key: "interval", Value: fmt.Sprintf("%ds", e.healthCheckInterval())},
		{Key: "timeout", Value: fmt.Sprintf("%ds", e.e02HealthCheckTimeout())},
		{Key: "retries", Value: e.healthCheckRetries()},
		{Key: "start_period", Value: fmt.Sprintf("%ds", e.healthCheckStartPeriod())},
	}
}

// e02HealthcheckCommand is generate_healthcheck_commands().
func (e *Engine) e02HealthcheckCommand() string {
	if e.App.HealthCheckType == "cmd" && e.App.HealthCheckCommand != "" {
		command := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(e.App.HealthCheckCommand)
		if !e02HealthCheckCmdPattern.MatchString(command) || len(command) > 1000 {
			e.logWarning("Warning: Health check command contains invalid characters or exceeds max length. Falling back to HTTP healthcheck.")
		} else {
			return command
		}
	}

	port := strings.TrimSpace(e.App.HealthCheckPort)
	if port == "" {
		ports := e.mainPorts()
		if len(ports) == 0 {
			return ""
		}
		port = ports[0]
	}
	if e.App.Settings.IsStatic || e.App.BuildPack == "static" {
		port = "80"
	}

	method := e02SanitizeHealthCheckValue(e.App.HealthCheckMethod, e02HealthCheckMethodPattern, "GET")
	scheme := e02SanitizeHealthCheckValue(e.App.HealthCheckScheme, e02HealthCheckSchemePattern, "http")
	host := "localhost"
	if e02IsValidHealthCheckHost(e.App.HealthCheckHost) {
		host = e02FormatHostForURL(e.App.HealthCheckHost)
	}
	path := ""
	if e.App.HealthCheckPath != "" {
		path = e02SanitizeHealthCheckValue(e.App.HealthCheckPath, e02HealthCheckPathPattern, "/")
	}
	if path == "" {
		path = "/"
	}
	url := e01EscapeShellValue(scheme + "://" + host + ":" + port + path)

	curlOptions := " -X " + e01EscapeShellValue(method)
	if method == "HEAD" {
		// curl -X HEAD waits for a response body that never comes.
		curlOptions = " -I"
	}
	wgetOptions := ""
	if scheme == "https" {
		// The check runs inside the container, where apps often use a self-signed certificate.
		curlOptions += " -k"
		wgetOptions += " --no-check-certificate"
	}

	statusCheck := "curl -s" + curlOptions + " -f " + url + " > /dev/null || wget -q" + wgetOptions + " -O- " + url + " > /dev/null"
	errorCode := e.e02ExpectedHealthCheckErrorCode()
	if errorCode != nil {
		// curl does not follow redirects, so its code is the final one. wget follows
		// redirects, so its code must be in the last response.
		pattern := "'[23][0-9][0-9]|" + strconv.Itoa(*errorCode) + "'"
		wgetPattern := "'HTTP/[0-9.]+ (2[0-9][0-9]|" + strconv.Itoa(*errorCode) + ")'"
		statusCheck = "curl -s -o /dev/null -w '%{http_code}'" + curlOptions + " " + url + " | grep -qxE " + pattern +
			" || wget -S" + wgetOptions + " -O /dev/null " + url + " 2>&1 | grep -qE " + wgetPattern
	}

	text, hasText := e.e02ExpectedHealthCheckResponseText(method)
	if !hasText {
		return statusCheck + " || exit 1"
	}
	// Docker Compose interpolates $ in the healthcheck, so $$ keeps a literal $.
	grepText := strings.ReplaceAll(e01EscapeShellValue(text), "$", "$$")
	textCheck := "curl -s" + curlOptions + " " + url + " | grep -qF -- " + grepText +
		" || wget -q" + wgetOptions + " -O- " + url + " 2>/dev/null | grep -qF -- " + grepText
	if errorCode != nil {
		// wget writes the body of a 4xx or 5xx response only with --content-on-error.
		textCheck += " || wget -q" + wgetOptions + " --content-on-error -O- " + url + " 2>/dev/null | grep -qF -- " + grepText
	}

	return "{ " + statusCheck + "; } && { " + textCheck + "; } || exit 1"
}

func e02SanitizeHealthCheckValue(value string, pattern *regexp.Regexp, fallback string) string {
	if pattern.MatchString(value) {
		return value
	}

	return fallback
}

func e02IsValidHealthCheckHost(value string) bool {
	if e02HealthCheckHostPattern.MatchString(value) {
		return true
	}
	if !e02HealthCheckIPv6Pattern.MatchString(value) {
		return false
	}
	normalized := strings.Trim(value, "[]")

	return net.ParseIP(normalized) != nil && strings.Contains(normalized, ":")
}

func e02FormatHostForURL(host string) string {
	normalized := strings.Trim(host, "[]")
	if ip := net.ParseIP(normalized); ip != nil && ip.To4() == nil {
		return "[" + normalized + "]"
	}

	return normalized
}

// e02ExpectedHealthCheckErrorCode is expectedHealthCheckErrorCode(): a 400-599
// code that also passes the check, for example the 401 of a protected endpoint.
func (e *Engine) e02ExpectedHealthCheckErrorCode() *int {
	code := e.App.HealthCheckReturnCode
	if code < 400 || code > 599 {
		return nil
	}

	return &code
}

// e02ExpectedHealthCheckResponseText is expectedHealthCheckResponseText().
func (e *Engine) e02ExpectedHealthCheckResponseText(method string) (string, bool) {
	text := e.App.HealthCheckResponseText
	if text == "" {
		return "", false
	}
	if method == "HEAD" {
		e.logWarning("Warning: A HEAD response has no body, so the healthcheck does not check the expected response text.")

		return "", false
	}
	if len(text) > 255 || e02HasControlCharacters(text) {
		e.logWarning("Warning: The expected response text of the healthcheck contains control characters or is longer than 255 characters, so the healthcheck does not check it.")

		return "", false
	}

	return text, true
}

func e02HasControlCharacters(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7F {
			return true
		}
	}

	return false
}

func (e *Engine) e02HealthCheckTimeout() int {
	if e.App.HealthCheckTimeout > 0 {
		return int(e.App.HealthCheckTimeout)
	}

	return 5
}
