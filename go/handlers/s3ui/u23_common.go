// Package s3ui serves the backup storage pages: the list, the create form,
// the general settings of one storage with its connection test, the schedules
// that use it, and its danger zone. App\Livewire\Storage does the same in the
// PHP application.
package s3ui

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/handlers/s3storages"
	"app/internal/filedownload"
	"app/internal/secretmanagers"
	"app/internal/teamscope"
	"app/models"
)

const (
	u23ToastSuccess = "success"
	u23ToastError   = "error"
)

// U23ConnectionTest proves that a saved storage answers. A test replaces it, so
// the handlers run without a network call.
var U23ConnectionTest = s3storages.U23TestConnection

// ValidationPatterns::NAME_PATTERN and DESCRIPTION_PATTERN.
var (
	u23NamePattern        = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	u23DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
	u23KeyPattern         = regexp.MustCompile(`^[^\x00-\x1f\x7f"]+$`)
	u23ControlCharacters  = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	u23BucketPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*[A-Za-z0-9]$`)
	u23DigitalOceanHost   = regexp.MustCompile(`^(.+)\.([^.]+\.digitaloceanspaces\.com)$`)
	u23IPv4Pattern        = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)
)

func u23Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u23TeamID returns the active team of the session. A session without one goes
// back to the team picker.
func u23TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.RedirectRoute("team.select")
	}

	return teamID, nil
}

func u23Authorize(r *web.Request, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r, ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u23Find loads the storage that the route names, when it belongs to the team
// of the session. Another team's storage is a 404, as ownedByCurrentTeam makes
// it in PHP.
func u23Find(ctx context.Context, teamID int64, uuid string) (*models.S3Storage, *web.Response) {
	storage, err := model.Query[models.S3Storage]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(err)
	}

	return &storage, nil
}

func u23Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u23Endpoint is the endpoint of the form: the parts of the URL for S3 and
// WebDAV, the host, port, and directory for SFTP and FTPS.
type u23Endpoint struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   string `json:"port"`
	Path   string `json:"path"`
}

// u23Compose is DomainUrlParts::compose.
func u23Compose(parts u23Endpoint) string {
	scheme := "https"
	if strings.EqualFold(strings.TrimSpace(parts.Scheme), "http") {
		scheme = "http"
	}
	host := strings.TrimSpace(parts.Host)
	port := strings.TrimSpace(parts.Port)
	path := strings.TrimSpace(parts.Path)
	if path != "" && !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "?") && !strings.HasPrefix(path, "#") {
		path = "/" + path
	}
	endpoint := scheme + "://" + host
	if port != "" {
		endpoint += ":" + port
	}

	return endpoint + path
}

// u23Split is DomainUrlParts::split.
func u23Split(endpoint string) u23Endpoint {
	empty := u23Endpoint{Scheme: "https"}
	if strings.TrimSpace(endpoint) == "" {
		return empty
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Hostname() == "" {
		return empty
	}
	path := parsed.EscapedPath()
	if parsed.RawQuery != "" {
		path += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		path += "#" + parsed.Fragment
	}
	scheme := "https"
	if strings.EqualFold(parsed.Scheme, "http") {
		scheme = "http"
	}

	return u23Endpoint{Scheme: scheme, Host: parsed.Hostname(), Port: parsed.Port(), Path: path}
}

// u23NormalizeEndpoint adds the https scheme that a bare host lacks and drops
// the bucket from a DigitalOcean Spaces host, as Create::normalizeEndpoint does.
func u23NormalizeEndpoint(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if !regexp.MustCompile(`(?i)^(?:https?:|[a-z][a-z0-9+.-]*://)`).MatchString(endpoint) {
		endpoint = "https://" + endpoint
	}
	if strings.Contains(endpoint, "digitaloceanspaces.com") {
		if parsed, err := url.Parse(endpoint); err == nil {
			if matches := u23DigitalOceanHost.FindStringSubmatch(parsed.Hostname()); matches != nil {
				return "https://" + matches[2]
			}
		}
	}

	return endpoint
}

// u23Validator collects the field errors of a form.
type u23Validator struct {
	errors validation.Errors
}

func (v *u23Validator) add(field, message string) {
	v.errors.Add(field, message)
}

func (v *u23Validator) failed() bool {
	return len(v.errors) > 0
}

func (v *u23Validator) response() *web.Response {
	return web.InvalidErrors(v.errors)
}

// name checks the name like ValidationPatterns::nameRules.
func (v *u23Validator) name(value string) {
	switch {
	case strings.TrimSpace(value) == "":
		v.add("name", "The Name field is required.")
	case utf8.RuneCountInString(value) < 3:
		v.add("name", "The Name must be at least 3 characters.")
	case utf8.RuneCountInString(value) > 255:
		v.add("name", "The Name may not be greater than 255 characters.")
	case !u23NamePattern.MatchString(value):
		v.add("name", "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
	}
}

func (v *u23Validator) description(value string) {
	switch {
	case value == "":
	case utf8.RuneCountInString(value) > 255:
		v.add("description", "The Description may not be greater than 255 characters.")
	case !u23DescriptionPattern.MatchString(value):
		v.add("description", "The description may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . , ! ? ( ) ' \" + = * @ / &")
	}
}

// endpoint ports connectionRules: the scheme of the type, no credentials, no
// control characters in the path, and the outbound URL policy of SafeWebhookUrl:
// no loopback, private, or link-local address.
func (v *u23Validator) endpoint(ctx context.Context, candidate *models.S3Storage, savedEndpoint, label string) {
	storageType := candidate.StorageType()
	endpoint := u23Text(candidate.Endpoint)
	trimmed := strings.TrimSpace(endpoint)
	if trimmed == "" {
		v.add("endpoint", "The "+label+" field is required.")

		return
	}
	if utf8.RuneCountInString(endpoint) > 255 {
		v.add("endpoint", "The "+label+" may not be greater than 255 characters.")

		return
	}
	parsed, err := url.Parse(trimmed)
	if err == nil && parsed.User != nil && trimmed != strings.TrimSpace(savedEndpoint) {
		v.add("endpoint", "The "+label+" must not contain a username or password. Enter the credentials in their own fields.")

		return
	}
	if err == nil && u23ControlCharacters.MatchString(parsed.Path) {
		v.add("endpoint", "The "+label+" path must not contain control characters.")

		return
	}
	if err != nil || parsed.Hostname() == "" || !u23Contains(storageType.EndpointSchemes(), parsed.Scheme) {
		v.add("endpoint", "The "+label+" must use the "+strings.Join(storageType.EndpointSchemes(), " or ")+" scheme.")

		return
	}
	if _, err := filedownload.U23CheckEndpoint(ctx, candidate); err != nil {
		reason := strings.TrimPrefix(err.Error(), secretmanagers.ErrURLNotAllowed.Error()+": ")
		v.add("endpoint", "The "+label+" is not allowed: "+reason+".")
	}
}

func (v *u23Validator) bucket(value string) {
	if strings.TrimSpace(value) == "" {
		v.add("bucket", "The Bucket field is required.")

		return
	}
	invalid := len(value) < 3 || len(value) > 63 || !u23BucketPattern.MatchString(value) ||
		strings.Contains(value, "..") || strings.Contains(value, ".-") || strings.Contains(value, "-.") ||
		u23IPv4Pattern.MatchString(value)
	if invalid {
		v.add("bucket", "The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format.")
	}
}

func u23Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
