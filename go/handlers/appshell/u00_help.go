package appshell

import (
	"fmt"
	"html"
	"net/http"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/versions"
	"app/jobs"
	"app/models"
	"app/notifications"
)

// U00HelpRequest is the feedback form of the account menu.
type U00HelpRequest struct {
	Subject     string `json:"subject"`
	Description string `json:"description"`
}

func (f *U00HelpRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Subject, rule.Required, rule.Min(3), rule.Max(600)),
		rule.Field(&f.Description, rule.Required, rule.Min(10), rule.Max(1000)),
	)
}

// U00HelpStore answers POST /help: a feedback email to the team, as
// App\Livewire\Help sends it.
func U00HelpStore(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	form, err := r.Validate[U00HelpRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if _, err := rate.Attempt(r, fmt.Sprintf("u00-help:%d", user.ID), rate.Per(3, 30*time.Minute)); err != nil {
		return web.Fail(err)
	}

	if !u00CanSendHelpEmail(r) {
		u00FlashToast(r, "error", "Feedback could not be sent. Please try again later or contact us on Discord.")

		return web.Back()
	}

	body := fmt.Sprintf("User: %s\n\n%s", user.Email, form.Description)
	message := notifications.EmailMessage{
		Subject: "[HELP]: " + form.Subject,
		HTML:    "<p>" + html.EscapeString(body) + "</p>",
		Text:    body,
	}
	if err := notifications.SendTransactionalEmail(r, "feedback@coollabs.io", message); err != nil {
		u00FlashToast(r, "error", "Feedback could not be sent. Please try again later or contact us on Discord.")

		return web.Back()
	}
	u00FlashToast(r, "success", "Feedback sent. We will get in touch with you as soon as possible.")

	return web.Back()
}

func u00CanSendHelpEmail(r *web.Request) bool {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return false
	}

	return notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) != notifications.EmailProviderNone
}

// U00UpgradeStore answers POST /upgrade: only an instance admin starts the
// update, which the E-17b action runs outside the request.
func U00UpgradeStore(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	admin, err := user.IsInstanceAdmin(r)
	if err != nil {
		return web.Fail(fmt.Errorf("read the instance role of user %d: %w", user.ID, err))
	}
	if !admin {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "This action is unauthorized."})
	}

	if _, err := queue.Dispatch(r, jobs.UpdateCoolify{IsDev: u00IsDev(r)}); err != nil {
		return web.Fail(fmt.Errorf("queue the Coolify update: %w", err))
	}

	audit.LogRequest(r, "ui.instance.upgrade_started", map[string]any{"resource": "instance"}, "info")
	u00FlashToast(r, "success", "The update started. Coolify restarts when it finishes.")

	return web.Back()
}

func u00IsDev(r *web.Request) bool {
	return config.From(r).App.Env == "local"
}

func u00FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// U00WhatsNew is the changelog of the What's New dialog.
type U00WhatsNew struct {
	Entries []u00ChangelogEntry `json:"entries"`
	Unread  int                 `json:"unread"`
}

type u00ChangelogEntry struct {
	TagName     string `json:"tag_name"`
	Title       string `json:"title"`
	ContentHTML string `json:"content_html"`
	PublishedAt string `json:"published_at"`
	IsRead      bool   `json:"is_read"`
}

// U00WhatsNewShow answers GET /whats-new with the changelog entries.
func U00WhatsNewShow(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.JSON(U00WhatsNew{})
	}
	entries, err := u00ChangelogEntries(r, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(entries)
}

// U00WhatsNewRead is the body of the mark-as-read action.
type U00WhatsNewRead struct {
	TagName string `json:"tag_name"`
}

func (f *U00WhatsNewRead) Rules() validation.Rules {
	return validation.For(f)
}

// U00WhatsNewStore answers POST /whats-new/read: an empty tag_name marks every
// entry as read, a tag marks one.
func U00WhatsNewStore(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	form, err := r.Validate[U00WhatsNewRead]()
	if err != nil {
		return web.Fail(err)
	}

	if form.TagName != "" {
		if err := models.MarkChangelogRead(r, user.ID, form.TagName); err != nil {
			return web.Fail(fmt.Errorf("mark changelog %q as read: %w", form.TagName, err))
		}
	} else {
		entries, err := u00ChangelogEntries(r, user)
		if err != nil {
			return web.Fail(err)
		}
		for _, entry := range entries.Entries {
			if err := models.MarkChangelogRead(r, user.ID, entry.TagName); err != nil {
				return web.Fail(fmt.Errorf("mark changelog %q as read: %w", entry.TagName, err))
			}
		}
	}

	return web.Back()
}

func u00ChangelogEntries(r *web.Request, user *models.User) (U00WhatsNew, error) {
	entries, err := versions.AllEntries(config.From(r).App.BasePath, date.Now(r))
	if err != nil {
		return U00WhatsNew{}, fmt.Errorf("read the changelog: %w", err)
	}
	read, err := models.ChangelogReadIdentifiers(r, user.ID)
	if err != nil {
		return U00WhatsNew{}, fmt.Errorf("read the changelog reads of user %d: %w", user.ID, err)
	}
	marked := versions.ForUser(entries, read)

	out := U00WhatsNew{Entries: make([]u00ChangelogEntry, 0, len(marked))}
	for _, entry := range marked {
		if !entry.IsRead {
			out.Unread++
		}
		out.Entries = append(out.Entries, u00ChangelogEntry{
			TagName:     entry.TagName,
			Title:       entry.Title,
			ContentHTML: entry.ContentHTML,
			PublishedAt: entry.PublishedAt.Format(time.RFC3339),
		})
	}

	return out, nil
}
