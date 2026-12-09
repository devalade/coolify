package servers

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

// a04ProxyErrorPageMaxBytes is Server::PROXY_ERROR_PAGE_MAX_BYTES.
const a04ProxyErrorPageMaxBytes = 1048576

// a04TraefikResolverPattern is ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_PATTERN.
var a04TraefikResolverPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// a04CanReadSensitive reports whether the request may read the secrets of the
// server. The PHP controllers read the `can_read_sensitive` attribute, which
// needs a root or read:sensitive token of an admin of the token team.
func a04CanReadSensitive(ctx context.Context) bool {
	flags, ok := middleware.SensitiveFlagsFrom(ctx)

	return ok && flags.CanReadSensitive
}

// a04Settings loads the settings row of a server that a03ServerByUUID already
// eager-loads, with a fallback for a server the caller loaded otherwise.
func a04Settings(ctx context.Context, server *models.Server) (*models.ServerSetting, error) {
	if server.Settings != nil {
		return server.Settings, nil
	}

	return a03SettingsOf(ctx, server.ID)
}

// a04Reload reads a server and its settings again, as `$server->fresh()` does
// after a write.
func a04Reload(ctx context.Context, teamID int64, uuid string) (*models.Server, error) {
	server, err := a03ServerByUUID(ctx, teamID, uuid)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("server %s of team %d disappeared after the update", uuid, teamID)
	}

	return server, nil
}

// a04RequireTeamAdmin answers 403 unless the user is an admin of the team, as
// the ServerPolicy checks of these controllers do. The registry list endpoint
// calls the update policy even though it is a GET.
func a04RequireTeamAdmin(r *web.Request, teamID int64) *web.Response {
	return a03RequireTeamAdmin(r, teamID)
}

// a04RequireDeploy answers the 403 of RequiresDeployAbility: the token needs
// the deploy or root ability, with the reason the endpoint gives.
func a04RequireDeploy(r *web.Request, reason string) *web.Response {
	if a03HasDeployAbility(r) {
		return nil
	}

	return web.JSON(map[string]any{
		"message": "Missing required permissions: deploy. " + reason,
	}).WithStatus(403)
}

// a04Has reports whether a body field is present, including with a null
// value, as Laravel's Request::has does.
func a04Has(input map[string]any, field string) bool {
	_, present := input[field]

	return present
}

// a04StringValue reads a present string field. isString is false for a value
// that is not a string, including null.
func a04StringValue(input map[string]any, field string) (value string, isString bool, present bool) {
	raw, present := input[field]
	if !present || raw == nil {
		return "", false, present
	}
	text, ok := raw.(string)

	return text, ok, true
}

// a04TruthyInput turns an input value into the boolean Laravel stores, using
// the boolean rule's accepted values.
func a04TruthyInput(input map[string]any, field string) bool {
	value, ok, _ := a03Boolean(input, field)

	return ok && value
}

// a04Filled reports whether a string is not null and not blank, as filled()
// and blank() treat it.
func a04Filled(value *string) bool {
	return value != nil && strings.TrimSpace(*value) != ""
}

// a04NullableString applies the nullable|string rules of a field. It returns
// false when it recorded an error.
func a04NullableString(errors a03Errors, input map[string]any, field string) (string, bool) {
	raw, present := input[field]
	if !present || raw == nil {
		return "", true
	}
	text, ok := raw.(string)
	if !ok {
		errors.add(field, "The "+strings.ReplaceAll(field, "_", " ")+" field must be a string.")

		return "", false
	}

	return text, true
}

// a04MaxRule adds the message of the max rule to a string value.
func a04MaxRule(errors a03Errors, field, value string, max int) {
	if utf8.RuneCountInString(value) > max {
		errors.add(field, fmt.Sprintf("The %s may not be greater than %d characters.", strings.ReplaceAll(field, "_", " "), max))
	}
}

// a04RegexRule adds the message of the regex rule to a string value.
func a04RegexRule(errors a03Errors, field, value string, valid bool) {
	if !valid {
		errors.add(field, "The "+strings.ReplaceAll(field, "_", " ")+" field format is invalid.")
	}
}

// a04ValidExternalURL checks the static part of SafeWebhookUrl: a URL that
// filter_var accepts, with an http or https scheme and a public host. The DNS
// resolution of the PHP rule is not repeated here.
func a04ValidExternalURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.HasSuffix(host, ".") {
		return false
	}
	switch host {
	case "localhost", "metadata.google.internal":
		return false
	}
	if address := net.ParseIP(host); address != nil {
		if address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsUnspecified() {
			return false
		}
	}

	return true
}

// a04ApplySettings updates the columns of a settings row and returns the new
// row as the model sees it.
func a04ApplySettings(ctx context.Context, settings *models.ServerSetting, values map[string]any) error {
	if len(values) == 0 {
		return nil
	}

	return model.Update(ctx, settings, values)
}

// a04IsBase64Encoded is isBase64Encoded(): the value is base64 and re-encoding
// it gives the same string.
func a04IsBase64Encoded(value string) bool {
	decoded, err := base64.StdEncoding.DecodeString(value)

	return err == nil && base64.StdEncoding.EncodeToString(decoded) == value
}

// a04DecodeBase64UTF8 decodes a base64 payload and reports whether the result
// is valid UTF-8.
func a04DecodeBase64UTF8(value string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", false
	}

	return string(decoded), utf8.Valid(decoded)
}
