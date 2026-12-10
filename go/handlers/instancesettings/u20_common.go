// Package instancesettings serves the instance settings pages: general,
// advanced, updates, authentication, email, and backup. Only an admin of the
// root team may open or change them, as isInstanceAdmin() decides in the PHP
// application. App\Livewire\Settings, SettingsEmail, SettingsOauth, and
// SettingsBackup do the same there.
package instancesettings

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/notifications"
)

// u20Page is what every settings page needs about the request: the instance
// admin who sent it and the settings row.
type u20Page struct {
	user     *models.User
	settings *models.InstanceSettings
}

// u20Load admits an instance admin. A guest goes to the login page. A member
// who is not an instance admin goes to the dashboard when reading a page, as the
// Livewire mount does, and gets a 403 when changing anything.
func u20Load(r *web.Request) (*u20Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	admin, err := user.IsInstanceAdmin(r)
	if err != nil {
		return nil, web.Fail(err)
	}
	if !admin {
		if r.Method == http.MethodGet {
			return nil, web.RedirectRoute("dashboard")
		}

		return nil, web.Abort(http.StatusForbidden)
	}
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return nil, web.Fail(err)
	}

	return &u20Page{user: user, settings: settings}, nil
}

// u20Cloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u20Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

func u20Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u20Change collects the columns a form changes and the names that the audit
// event lists, so a save that changes nothing records nothing.
type u20Change struct {
	values db.Values
	fields []string
}

func newU20Change() *u20Change {
	return &u20Change{values: db.Values{}}
}

func (c *u20Change) add(column string, value any) {
	c.values[column] = value
	if !slices.Contains(c.fields, column) {
		c.fields = append(c.fields, column)
	}
}

// bool stores a boolean column when it differs.
func (c *u20Change) bool(column string, current, next bool) {
	if current != next {
		c.add(column, next)
	}
}

// text stores a nullable text column. An empty value becomes NULL.
func (c *u20Change) text(column string, current *string, next string) {
	if u20Text(current) == next {
		return
	}
	if next == "" {
		c.add(column, nil)

		return
	}
	c.add(column, next)
}

// plain stores a text column that is never NULL.
func (c *u20Change) plain(column, current, next string) {
	if current != next {
		c.add(column, next)
	}
}

// int stores an integer column when it differs.
func (c *u20Change) int(column string, current, next int32) {
	if current != next {
		c.add(column, next)
	}
}

// secret stores an encrypted text column. An empty or missing value keeps the
// stored one, because the page never shows a secret.
func (c *u20Change) secret(column string, current *crypt.Encrypted[string], next *string) {
	if next == nil || *next == "" {
		return
	}
	if current != nil && current.Value == *next {
		return
	}
	c.add(column, *next)
}

// encryptedText stores an encrypted text column that the page does show, such
// as a sender address. An empty value becomes NULL.
func (c *u20Change) encryptedText(column string, current *crypt.Encrypted[string], next string) {
	if u20Secret(current) == next {
		return
	}
	if next == "" {
		c.add(column, nil)

		return
	}
	c.add(column, next)
}

// save writes the collected columns to the instance settings and records one
// audit event with the names of the changed columns, never their values.
func (c *u20Change) save(r *web.Request, settings *models.InstanceSettings, event, section string) error {
	if len(c.values) == 0 {
		return nil
	}
	if err := settings.Update(r, c.values); err != nil {
		return err
	}
	slices.Sort(c.fields)
	audit.LogRequest(r, event, map[string]any{
		"team_id":        nil,
		"resource":       "instance",
		"section":        section,
		"changed_fields": c.fields,
	}, "")

	return nil
}

func u20Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u20Secret(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

func u20Int(value *int32) int32 {
	if value == nil {
		return 0
	}

	return *value
}

// u20Filled is Laravel's filled() for a nullable string.
func u20Filled(value *string) bool {
	return value != nil && strings.TrimSpace(*value) != ""
}

// u20URL is base_url() plus a path: the instance address as the PHP helper
// resolves it, never the host of the request.
func u20URL(ctx context.Context, path string) string {
	return notifications.E19ResourceURL(ctx, path)
}

// u20NewID returns a fresh UUID for a saved SMTP server.
func u20NewID() string {
	return str.UUID()
}
