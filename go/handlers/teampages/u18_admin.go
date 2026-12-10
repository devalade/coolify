package teampages

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	apphash "app/internal/auth/hash"
	"app/internal/teamadmin"
	"app/models"
)

// u18PasswordTimeout is config('auth.password_timeout'): three hours.
const u18PasswordTimeout = 3 * time.Hour

// U18AdminUserRow is one user of the instance user list.
type U18AdminUserRow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Initial string `json:"initial"`
}

// U18DeleteUserRequest confirms the deletion of a user with the password of the
// instance admin.
type U18DeleteUserRequest struct {
	Password *string `json:"password"`
}

// U18Admin answers GET /team/admin: every user of the instance, for an
// instance admin.
func U18Admin(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	admin, err := page.user.IsInstanceAdmin(r)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return web.RedirectRoute("dashboard")
	}

	query := r.URL.Query()
	search := strings.TrimSpace(query.Get("search"))
	filter := query.Get("teamFilter")
	if filter != "current" && filter != "outside" {
		filter = "all"
	}
	order := query.Get("sort")
	switch order {
	case "name_desc", "email_asc", "email_desc":
	default:
		order = "name_asc"
	}
	perPage := u18PerPage(r, 10, 1, 100)

	users := model.Query[models.User]().Where("id", "!=", page.user.ID)
	if search != "" {
		pattern := "%" + search + "%"
		users = users.WhereGroup(func(q *model.Builder[models.User]) *model.Builder[models.User] {
			return q.WhereLike("name", pattern, false).OrWhereLike("email", pattern, false)
		})
	}
	switch filter {
	case "current":
		users = users.WhereRaw("exists (select 1 from team_user where team_user.user_id = users.id and team_user.team_id = ?)", page.team.ID)
	case "outside":
		users = users.WhereRaw("not exists (select 1 from team_user where team_user.user_id = users.id and team_user.team_id = ?)", page.team.ID)
	}
	switch order {
	case "name_desc":
		users = users.OrderByDesc("name")
	case "email_asc":
		users = users.OrderBy("email")
	case "email_desc":
		users = users.OrderByDesc("email")
	default:
		users = users.OrderBy("name")
	}
	users = users.OrderBy("id")

	paginator, err := users.Paginate(r, r.Page(perPage))
	if err != nil {
		return web.Fail(fmt.Errorf("list the users of the instance: %w", err))
	}
	rows := make([]U18AdminUserRow, 0, len(paginator.Items()))
	for _, user := range paginator.Items() {
		rows = append(rows, U18AdminUserRow{ID: user.ID, Name: user.Name, Email: user.Email, Initial: u18Initial(user.Name, user.Email)})
	}

	return page.render(r, "Team/Admin", inertia.Props{
		"users":      rows,
		"pagination": u18Pagination(paginator),
		"filters":    map[string]any{"search": search, "teamFilter": filter, "sort": order},
	})
}

// U18DestroyUser answers DELETE /team/admin/users/{id}.
func U18DestroyUser(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	admin, err := page.user.IsInstanceAdmin(r)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return web.RedirectRoute("dashboard")
	}

	form, err := r.Validate[U18DeleteUserRequest]()
	if err != nil {
		return web.Fail(err)
	}
	password := ""
	if form.Password != nil {
		password = *form.Password
	}
	confirmed, err := u18PasswordConfirmed(r, password)
	if err != nil {
		return web.Fail(err)
	}
	if !confirmed {
		return web.Invalid("password", "The provided password is incorrect.")
	}

	id, parseErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if parseErr != nil {
		u18Toast(r, u18ToastError, "User not found")

		return web.Back()
	}
	target, err := model.Query[models.User]().WhereEq("id", id).First(r)
	if db.IsNotFound(err) {
		u18Toast(r, u18ToastError, "User not found")

		return web.Back()
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load user %d: %w", id, err))
	}

	message, err := u18DeletionError(r, page.user, &target)
	if err != nil {
		return web.Fail(err)
	}
	if message != "" {
		u18Toast(r, u18ToastError, message)

		return web.Back()
	}

	if err := teamadmin.U18DeleteUser(r, &target); err != nil {
		var refusal teamadmin.U18UserError
		if errors.As(err, &refusal) {
			u18Toast(r, u18ToastError, string(refusal))

			return web.Back()
		}

		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.user.deleted", map[string]any{
		"team_id":         page.team.ID,
		"resource":        "user",
		"deleted_user_id": target.ID,
	}, "")
	u18Toast(r, u18ToastSuccess, "User deleted.")

	return web.Back()
}

// u18DeletionError says why an instance admin may not delete the user: never
// the root user, never themselves, and never a user above them in the root team.
func u18DeletionError(r *web.Request, actor, target *models.User) (string, error) {
	if target.ID == 0 {
		return "The root user cannot be deleted.", nil
	}
	if target.ID == actor.ID {
		return "Delete your own account from your profile.", nil
	}

	actorRole, err := actor.RoleInTeam(r, models.RootTeamID)
	if err != nil {
		return "", err
	}
	targetRole, err := target.RoleInTeam(r, models.RootTeamID)
	if err != nil {
		return "", err
	}
	if actorRole == "" || (targetRole != "" && u18Rank(targetRole) > u18Rank(actorRole)) {
		return "You cannot delete a user with a higher role in the root team.", nil
	}

	return "", nil
}

// u18PasswordConfirmed is verifyPasswordConfirmation(): a password is only
// asked when the instance keeps the second step and the account uses a
// password without an OAuth identity, and a recent confirmation in the session
// counts.
func u18PasswordConfirmed(r *web.Request, password string) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, auth.ErrUnauthenticated
	}

	settings, err := models.InstanceSettingsFor(r.Context())
	if err != nil && !db.IsNotFound(err) {
		return false, fmt.Errorf("load the instance settings: %w", err)
	}
	if settings != nil && settings.DisableTwoStepConfirmation {
		return true, nil
	}
	if !user.HasPassword() {
		return true, nil
	}
	linked, err := db.Table("oauth_identities").WhereEq("user_id", user.ID).Exists(r)
	if err != nil {
		return false, fmt.Errorf("read the OAuth identities of user %d: %w", user.ID, err)
	}
	if linked {
		return true, nil
	}

	confirmed, ok := r.Session().Value[float64]("auth.password_confirmed_at")
	if ok && date.Now(r).Sub(time.Unix(int64(confirmed), 0)) < u18PasswordTimeout {
		return true, nil
	}

	return apphash.Verify(password, *user.Password), nil
}
