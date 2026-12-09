// Package gitsources serves the REST API of the git sources: GitHub Apps,
// GitLab apps, and Gitea apps. It ports App\Http\Controllers\Api\GithubController,
// GitlabController, and GiteaController (task A-17).
package gitsources

import (
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

const (
	a17UnauthorizedMessage = "You are not authorized to perform this action."
	a17UnauthorizedError   = "Unauthorized"
	a17InvalidTokenMessage = "Invalid token."
)

// a17Errors is the field error bag of a validation failure, which the PHP
// controller serializes as an object of field to messages.
type a17Errors map[string][]string

func (e a17Errors) add(field, message string) {
	e[field] = append(e[field], message)
}

func (e a17Errors) empty() bool {
	return len(e) == 0
}

// validationFailed answers 422 with the message the controller sends for a
// create and the error bag.
func (e a17Errors) validationFailed(message string) *web.Response {
	return web.JSON(map[string]any{
		"message": message,
		"errors":  e,
	}).WithStatus(http.StatusUnprocessableEntity)
}

func a17Unauthorized() *web.Response {
	return web.JSON(map[string]string{
		"message": a17UnauthorizedMessage,
		"error":   a17UnauthorizedError,
	}).WithStatus(http.StatusForbidden)
}

func a17InvalidToken() *web.Response {
	return web.JSON(map[string]string{
		"message": a17InvalidTokenMessage,
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}

func a17NotFound(message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusNotFound)
}

func a17Conflict(message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusConflict)
}

// a17BadRequest is the body validateIncomingRequest sends for a request that
// is not a JSON object at all.
func a17BadRequest(reason string) *web.Response {
	return web.JSON(map[string]string{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// a17TeamID returns the team of the API token, which the API middleware has
// already checked against the token owner's teams.
func a17TeamID(r *web.Request) (int64, bool) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, false
	}

	id, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)

	return id, err == nil
}

// a17TeamIDValue is the team of the token as it is stored, which the PHP
// controller keeps on a GitHub App it just created.
func a17TeamIDValue(r *web.Request) string {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return ""
	}

	return token.TeamID
}

// a17Input decodes the JSON body, including keys no field reads, so the
// handler can reject a payload that carries a field it does not allow.
func a17Input(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return nil, a17BadRequest("Content-Type must be application/json.")
	}

	peeked, err := r.PeekBody(1)
	if err != nil {
		return nil, a17BadRequest("Invalid JSON.")
	}
	if len(strings.TrimSpace(string(peeked))) == 0 {
		return nil, a17BadRequest("Empty JSON.")
	}

	input, err := r.JSON[map[string]any]()
	if err != nil {
		return nil, a17BadRequest("Invalid JSON.")
	}
	if len(input) == 0 {
		return nil, a17BadRequest("Empty JSON.")
	}

	return input, nil
}

// a17ModelMap serializes a model into the object the PHP endpoint returns,
// with the json tags of the Go model and without the secrets it hides.
func a17ModelMap(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	payload := map[string]any{}
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return nil, err
	}

	return payload, nil
}

// a17Encrypted wraps a plaintext secret for a model column that the PHP model
// stores encrypted.
func a17Encrypted(value string) *crypt.Encrypted[string] {
	encrypted := crypt.NewEncrypted(value)

	return &encrypted
}

// a17OptionalEncrypted wraps a secret the request sent, or leaves the column
// null when the request left it out or sent an empty value.
func a17OptionalEncrypted(input map[string]any, key string) *crypt.Encrypted[string] {
	value, ok := a17StringValue(input, key)
	if !ok || value == "" {
		return nil
	}

	return a17Encrypted(value)
}

// a17StringValue reads a string input value and reports whether the request
// sent a string there.
func a17StringValue(input map[string]any, key string) (string, bool) {
	value, present := input[key]
	if !present || value == nil {
		return "", false
	}
	text, ok := value.(string)

	return text, ok
}

// a17IntegerValue reads an integer input value. JSON numbers decode as
// float64, so a fractional value is not an integer for the API either.
func a17IntegerValue(input map[string]any, key string) (int64, bool) {
	value, present := input[key]
	if !present || value == nil {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}

		return int64(typed), true
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			return 0, false
		}

		return parsed, true
	}

	return 0, false
}

// a17BoolValue reads a boolean input value the way $request->boolean() does:
// anything truthy that the validator accepted reads as true.
func a17BoolValue(input map[string]any, key string) bool {
	value, present := input[key]
	if !present {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed == 1
	case string:
		return typed == "1" || typed == "true"
	}

	return false
}

// a17Attribute renders the field name in an error message, as Laravel does.
func a17Attribute(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

func a17Required(e a17Errors, field string) {
	e.add(field, "This field is required.")
}

func a17MustBeString(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" field must be a string.")
}

func a17MustNotExceedCharacters(e a17Errors, field string, max int) {
	e.add(field, "The "+a17Attribute(field)+" field must not be greater than "+strconv.Itoa(max)+" characters.")
}

func a17MustBeInteger(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" field must be an integer.")
}

func a17MustBeAtLeast(e a17Errors, field string, min int) {
	e.add(field, "The "+a17Attribute(field)+" field must be at least "+strconv.Itoa(min)+".")
}

func a17MustNotExceedNumber(e a17Errors, field string, max int) {
	e.add(field, "The "+a17Attribute(field)+" field must not be greater than "+strconv.Itoa(max)+".")
}

func a17MustBeURL(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" field must be a valid URL.")
}

// a17MustBeSafeURL is the message of the SafeExternalUrl rule, which names the
// field without "field".
func a17MustBeSafeURL(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" must be a valid URL.")
}

func a17MustBeBoolean(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" field must be true or false.")
}

func a17FormatInvalid(e a17Errors, field string) {
	e.add(field, "The "+a17Attribute(field)+" field format is invalid.")
}

// a17UserIsAdmin reports whether the token owner may create or change a source
// of teamID.
func a17UserIsAdmin(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return user.IsAdminOfTeam(r.Context(), teamID)
}

// a17CanManageSystemSources reports whether the token owner may create or
// change an instance-wide source.
func a17CanManageSystemSources(r *web.Request) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return user.CanAccessSystemResources(r.Context())
}

// a17CanManage reports the update and delete policy of one source: an
// instance-wide source needs an instance admin, a team source an admin of that
// team.
func a17CanManage(r *web.Request, teamID int64, systemWide bool) (bool, error) {
	if systemWide {
		return a17CanManageSystemSources(r)
	}

	return a17UserIsAdmin(r, teamID)
}

// a17NullOrMissing reports whether the request left a field out or sent null,
// which the nullable rules skip and the required rule rejects.
func a17NullOrMissing(input map[string]any, key string) bool {
	value, present := input[key]

	return !present || value == nil
}

// a17EncryptedString returns the plaintext of an encrypted column, or nil when
// the column is empty, as the PHP model serializes it once made visible.
func a17EncryptedString(value *crypt.Encrypted[string]) any {
	if value == nil {
		return nil
	}

	return value.Value
}

// a17IsURL is the url validation rule: a scheme and a host.
func a17IsURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}

	return parsed.Scheme != "" && parsed.Host != ""
}

type a17URLError struct {
	kind string
}

func (e a17URLError) Error() string {
	return e.kind
}

var (
	a17URLInvalid    = a17URLError{kind: "invalid"}
	a17URLPrivate    = a17URLError{kind: "private"}
	a17URLLinkLocal  = a17URLError{kind: "link-local"}
	a17URLUnresolved = a17URLError{kind: "unresolved"}
)

// a17SafeURLMessage records the message of the SafeExternalUrl rule for a git
// source.
func a17SafeURLMessage(r *web.Request, e a17Errors, field string, err error) {
	attribute := a17Attribute(field)
	switch err.Error() {
	case a17URLLinkLocal.kind:
		e.add(field, "The "+attribute+" must not be link-local addresses.")
	case a17URLUnresolved.kind:
		e.add(field, "The "+attribute+" host could not be resolved.")
	case a17URLPrivate.kind:
		settingsURL := strings.TrimRight(os.Getenv("APP_URL"), "/") + "/settings/advanced"
		e.add(field, "The "+attribute+" points to a local or private address that is not allowed. Configure allowed internal targets: "+settingsURL+"#endpoint-section")
	default:
		e.add(field, "The "+attribute+" must be a valid URL.")
	}
}

// a17CheckGitURL applies SafeExternalUrl to a git source URL. A self-hosted
// instance may point a source at a private network, as the PHP rule allows,
// while loopback needs the instance allowlist.
func a17CheckGitURL(r *web.Request, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return a17URLInvalid
	}
	if scheme := strings.ToLower(parsed.Scheme); scheme != "http" && scheme != "https" {
		return a17URLInvalid
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.HasSuffix(host, ".") {
		return a17URLInvalid
	}

	policy := a17URLPolicy{allowPrivate: !a17InstanceIsCloud(r)}
	if settings, err := models.InstanceSettingsFor(r.Context()); err == nil {
		policy.allowLocalhost = settings.WebhookAllowLocalhost
		if settings.WebhookAllowedInternalHosts != nil {
			for _, entry := range settings.WebhookAllowedInternalHosts.V {
				entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
				if entry != "" {
					policy.allowlist = append(policy.allowlist, entry)
				}
			}
		}
	}

	if a17BlockedHostname(host, policy.allowPrivate) && !policy.allowedHostname(host) {
		return a17URLPrivate
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		return policy.check(addr, host)
	}

	addresses, err := net.DefaultResolver.LookupNetIP(r.Context(), "ip", host)
	if err != nil || len(addresses) == 0 {
		return a17URLUnresolved
	}
	for _, addr := range addresses {
		if err := policy.check(addr, host); err != nil {
			return err
		}
	}

	return nil
}

type a17URLPolicy struct {
	allowlist      []string
	allowLocalhost bool
	allowPrivate   bool
}

func (p a17URLPolicy) allowedHostname(host string) bool {
	for _, entry := range p.allowlist {
		if !strings.Contains(entry, "/") && entry == host {
			return true
		}
	}

	return false
}

func (p a17URLPolicy) allowedAddr(addr netip.Addr) bool {
	for _, entry := range p.allowlist {
		if strings.Contains(entry, "/") {
			if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(addr) {
				return true
			}
			continue
		}
		if allowed, err := netip.ParseAddr(entry); err == nil && allowed.Unmap() == addr {
			return true
		}
	}

	return false
}

func (p a17URLPolicy) check(addr netip.Addr, host string) error {
	addr = addr.Unmap()
	allowed := p.allowedAddr(addr) || p.allowedHostname(host)

	if addr.Is4() && a17LinkLocalV4.Contains(addr) || addr.Is6() && a17LinkLocalV6.Contains(addr) {
		return a17URLLinkLocal
	}
	if addr.IsLoopback() {
		if p.allowLocalhost && allowed {
			return nil
		}

		return a17URLPrivate
	}
	if addr.IsPrivate() {
		if p.allowPrivate || allowed {
			return nil
		}

		return a17URLPrivate
	}

	return nil
}

var (
	a17LinkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
	a17LinkLocalV6 = netip.MustParsePrefix("fe80::/10")
)

// a17BlockedHostname reports a name a source may not use. A self-hosted
// instance allows the internal name suffixes, because a git source often runs
// on its private network; the resolved addresses are still checked.
func a17BlockedHostname(host string, allowPrivate bool) bool {
	if host == "localhost" {
		return true
	}
	if allowPrivate {
		return false
	}

	return strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}
