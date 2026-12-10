package resourceui

// U-12: the danger zone, ported from App\Livewire\Project\Shared\Danger. The
// delete soft-deletes the resource at once, so the environment page does not
// list it, and queues DeleteResourceJob. Flushing a key-value database needs
// the remote transport of the database actions and is not part of this screen.

import (
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/auth/hash"
	"app/jobs"
	"app/models"
)

type u12DangerProps struct {
	ResourceName      string `json:"resourceName"`
	ResourceLabel     string `json:"resourceLabel"`
	CanDelete         bool   `json:"canDelete"`
	ServerUnreachable bool   `json:"serverUnreachable"`
	NeedsPassword     bool   `json:"needsPassword"`
}

func u12ResourceLabel(resource *u12Resource) string {
	switch resource.Kind {
	case kindApplication:
		return "application"
	case kindService:
		return "service"
	}

	return "database"
}

// U12Danger answers GET of the danger zone.
func U12Danger(r *web.Request) *web.Response {
	return u12Show(r, u12AnyKind, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		frame, err := u12BuildFrame(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		server, _, err := u12ServerOf(r.Context(), page.Resource)
		if err != nil {
			return "", nil, web.Fail(err)
		}

		return "Project/Shared/Resource/Danger", inertia.Props{"danger": u12DangerProps{
			ResourceName:      page.Resource.Name,
			ResourceLabel:     u12ResourceLabel(page.Resource),
			CanDelete:         frame.CanDelete,
			ServerUnreachable: server == nil || !server.IsFunctional(),
			NeedsPassword:     u12NeedsPassword(r),
		}}, nil
	})
}

// u12NeedsPassword reports whether the user must type the password to confirm
// a destructive action, as verifyPasswordConfirmation() decides.
func u12NeedsPassword(r *web.Request) bool {
	settings, err := models.InstanceSettingsFor(r.Context())
	if err == nil && settings.DisableTwoStepConfirmation {
		return false
	}
	user := models.CurrentUser(r.Context())
	if user == nil || !user.HasPassword() {
		return false
	}
	identities, err := model.Query[models.OauthIdentity]().WhereEq("user_id", user.ID).Count(r)
	if err == nil && identities > 0 {
		return false
	}
	if confirmed, ok := r.Session().Get("auth.password_confirmed_at").(int64); ok {
		if time.Since(time.Unix(confirmed, 0)) < 10800*time.Second {
			return false
		}
	}

	return true
}

func u12PasswordConfirmed(r *web.Request, password string) bool {
	if !u12NeedsPassword(r) {
		return true
	}
	user := models.CurrentUser(r.Context())
	if password == "" || user == nil || user.Password == nil {
		return false
	}

	return hash.Verify(password, *user.Password)
}

// U12Delete answers the delete form of the danger zone.
func U12Delete(r *web.Request) *web.Response {
	page, failure := u12Load(r)
	if failure != nil {
		return failure
	}
	var form struct {
		Password                string `json:"password"`
		ConfirmName             string `json:"confirm_name"`
		DeleteVolumes           bool   `json:"delete_volumes"`
		DeleteConnectedNetworks bool   `json:"delete_connected_networks"`
		DeleteConfigurations    bool   `json:"delete_configurations"`
		DockerCleanup           bool   `json:"docker_cleanup"`
		DeleteBackups           bool   `json:"delete_backups"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if failure := u12Authorize(r, page, page.Resource.canDelete); failure != nil {
		return failure
	}
	if strings.TrimSpace(form.ConfirmName) != page.Resource.Name {
		return web.Invalid("confirm_name", "The resource name does not match.")
	}
	if !u12PasswordConfirmed(r, form.Password) {
		return web.Invalid("password", "The provided password is incorrect.")
	}

	if page.Resource.Type == "standalone-sqlite" {
		names, err := db.Select[string](r.Context(),
			`select distinct applications.name from local_persistent_volumes
			 join applications on applications.id = local_persistent_volumes.resource_id
			 where local_persistent_volumes.standalone_sqlite_id = ?
			   and local_persistent_volumes.resource_type = ?`,
			page.Resource.ID, models.ApplicationMorphName)
		if err != nil {
			return web.Fail(fmt.Errorf("list the applications that mount SQLite database %d: %w", page.Resource.ID, err))
		}
		if len(names) > 0 {
			return web.Invalid("confirm_name", "This database volume is mounted by "+strings.Join(names, ", ")+". Remove those mounts before deleting the database.")
		}
	}

	if _, err := db.Table(page.Resource.Table).WhereEq("id", page.Resource.ID).Update(r.Context(), db.Values{
		"deleted_at": date.Now(r.Context()),
	}); err != nil {
		return web.Fail(fmt.Errorf("soft-delete %s %s: %w", page.Resource.Type, page.Resource.UUID, err))
	}
	if _, err := queue.Dispatch(r, jobs.DeleteResource{
		Kind: page.Resource.Type,
		ID:   page.Resource.ID,
		Options: &jobs.DeleteResourceOptions{
			DeleteVolumes:           form.DeleteVolumes,
			DeleteConnectedNetworks: form.DeleteConnectedNetworks,
			DeleteConfigurations:    form.DeleteConfigurations,
			DeleteBackups:           form.DeleteBackups,
		},
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the delete of %s %s: %w", page.Resource.Type, page.Resource.UUID, err))
	}
	u12Audit(r, page, "ui."+page.Resource.Kind+".deleted", nil)
	u12Toast(r, "success", strings.ToUpper(u12ResourceLabel(page.Resource)[:1])+u12ResourceLabel(page.Resource)[1:]+" deletion queued.")

	return web.Redirect(fmt.Sprintf("/project/%s/environment/%s", page.Project.UUID, page.Environment.UUID))
}
