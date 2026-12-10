// Package notificationsettings serves the notification settings pages of a
// team: email, Discord, Telegram, Slack, Pushover, and webhook.
// App\Livewire\Notifications does the same in the PHP application. Every team
// member may read a page, only an admin of the team may change a setting or
// send a test message, as NotificationPolicy decides.
package notificationsettings

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u21Page is what every page and action needs about the request: the user, the
// team of the session, and whether the user may change the team's settings.
type u21Page struct {
	user      *models.User
	team      *models.Team
	canUpdate bool
}

// u21Load reads the user and the session team. A guest goes to the login, a
// session without a team to the team picker, and a user who does not belong to
// the team gets a 403, as authorize('view') refuses them in PHP.
func u21Load(r *web.Request) (*u21Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.RedirectRoute("team.select")
	}
	team, err := teamscope.U006Team(r, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if err := auth.Authorize(r, policies.ViewNotificationSettings(team.ID)); err != nil {
		return nil, web.Fail(err)
	}
	canUpdate, err := auth.Can(r, policies.UpdateNotificationSettings(team.ID))
	if err != nil {
		return nil, web.Fail(fmt.Errorf("read the update ability of team %d: %w", team.ID, err))
	}

	return &u21Page{user: user, team: team, canUpdate: canUpdate}, nil
}

// u21LoadForUpdate is u21Load for an action that changes settings: only an
// admin of the team passes.
func u21LoadForUpdate(r *web.Request) (*u21Page, *web.Response) {
	page, failure := u21Load(r)
	if failure != nil {
		return nil, failure
	}
	if err := auth.Authorize(r, policies.UpdateNotificationSettings(page.team.ID)); err != nil {
		return nil, web.Fail(err)
	}

	return page, nil
}

// u21LoadForTest is u21Load for a test send.
func u21LoadForTest(r *web.Request) (*u21Page, *web.Response) {
	page, failure := u21Load(r)
	if failure != nil {
		return nil, failure
	}
	if err := auth.Authorize(r, policies.SendTestNotification(page.team.ID)); err != nil {
		return nil, web.Fail(err)
	}

	return page, nil
}

func u21Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u21Dev is isDev(): a local environment.
func u21Dev(ctx context.Context) bool {
	return config.From(ctx).App.Env == config.Local
}

// u21Cloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u21Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// u21Row loads the team's settings row of a channel, creating it with the
// column defaults when the team has none, as the Team model does when it is
// created.
func u21Row(ctx context.Context, channel string, teamID int64) (any, error) {
	where := db.Values{"team_id": teamID}

	switch channel {
	case "email":
		row, _, err := model.FirstOrCreate[models.EmailNotificationSettings](ctx, where, db.Values{"use_instance_email_settings": u21Dev(ctx)})

		return &row, err
	case "discord":
		row, _, err := model.FirstOrCreate[models.DiscordNotificationSettings](ctx, where, nil)

		return &row, err
	case "slack":
		row, _, err := model.FirstOrCreate[models.SlackNotificationSettings](ctx, where, nil)

		return &row, err
	case "telegram":
		row, _, err := model.FirstOrCreate[models.TelegramNotificationSettings](ctx, where, nil)

		return &row, err
	case "pushover":
		row, _, err := model.FirstOrCreate[models.PushoverNotificationSettings](ctx, where, nil)

		return &row, err
	case "webhook":
		row, _, err := model.FirstOrCreate[models.WebhookNotificationSettings](ctx, where, nil)

		return &row, err
	}

	return nil, fmt.Errorf("notification settings: unknown channel %q", channel)
}

// u21Update writes columns of a settings row by its key, so a row at id 0 would
// work too.
func u21Update(ctx context.Context, row any, values db.Values) error {
	if len(values) == 0 {
		return nil
	}

	var err error
	switch typed := row.(type) {
	case *models.EmailNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	case *models.DiscordNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	case *models.SlackNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	case *models.TelegramNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	case *models.PushoverNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	case *models.WebhookNotificationSettings:
		err = models.F14Update(ctx, typed, values)
	default:
		return fmt.Errorf("notification settings: unknown row %T", row)
	}
	if err != nil {
		return fmt.Errorf("save the notification settings: %w", err)
	}

	return nil
}

// u21Change collects the columns a form changes and their names for the audit
// event, so a save that changes nothing writes and records nothing.
type u21Change struct {
	values db.Values
	fields []string
}

func newU21Change() *u21Change {
	return &u21Change{values: db.Values{}}
}

func (c *u21Change) add(column string, value any) {
	c.values[column] = value
	if !slices.Contains(c.fields, column) {
		c.fields = append(c.fields, column)
	}
}

func (c *u21Change) bool(column string, current, next bool) {
	if current != next {
		c.add(column, next)
	}
}

// text stores a plain nullable text column. An empty value becomes NULL.
func (c *u21Change) text(column string, current *string, next string) {
	if u21Text(current) == next {
		return
	}
	if next == "" {
		c.add(column, nil)

		return
	}
	c.add(column, next)
}

// encrypted stores an encrypted text column. An empty value becomes NULL.
func (c *u21Change) encrypted(column string, current *crypt.Encrypted[string], next string) {
	if u21Secret(current) == next {
		return
	}
	if next == "" {
		c.add(column, nil)

		return
	}
	c.add(column, next)
}

// secret stores an encrypted column the page never shows: a blank value keeps
// the stored one, unless the form asks to clear it.
func (c *u21Change) secret(column string, current *crypt.Encrypted[string], next string, clear bool) {
	switch {
	case next != "":
		if u21Secret(current) != next {
			c.add(column, next)
		}
	case clear && u21Secret(current) != "":
		c.add(column, nil)
	}
}

func (c *u21Change) audit(r *web.Request, event string, teamID int64, hide ...string) {
	fields := slices.DeleteFunc(slices.Clone(c.fields), func(field string) bool { return slices.Contains(hide, field) })
	if len(c.fields) == 0 {
		return
	}
	slices.Sort(fields)
	audit.LogRequest(r, event, map[string]any{"team_id": teamID, "changed_fields": fields}, "")
}

func u21Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u21Secret(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

// u21PlainOrNil turns an encrypted value into a plain column value for a write.
func u21PlainOrNil(value *crypt.Encrypted[string]) any {
	if value == nil {
		return nil
	}

	return value.Value
}

// u21Field reads a Go field of a settings row by name: the plain value of an
// encrypted text, or "" when the column is NULL.
func u21Field(row any, name string) string {
	field := reflect.ValueOf(row).Elem().FieldByName(name)
	if !field.IsValid() {
		return ""
	}
	if field.Kind() == reflect.Pointer {
		if field.IsNil() {
			return ""
		}
		field = field.Elem()
	}
	if field.Kind() == reflect.Struct {
		field = field.FieldByName("Value")
	}
	if field.Kind() != reflect.String {
		return ""
	}

	return field.String()
}

// u21BoolField reads a boolean Go field of a settings row by name.
func u21BoolField(row any, name string) bool {
	field := reflect.ValueOf(row).Elem().FieldByName(name)

	return field.IsValid() && field.Kind() == reflect.Bool && field.Bool()
}

// u21Pascal turns server_disk_usage into ServerDiskUsage.
func u21Pascal(snake string) string {
	parts := strings.Split(snake, "_")
	for i, part := range parts {
		if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}

	return strings.Join(parts, "")
}

func errUnknownRow(row any) error {
	return fmt.Errorf("notification settings: unknown row %T", row)
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
