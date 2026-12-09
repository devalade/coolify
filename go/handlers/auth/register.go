package auth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/mail"
	"app/jobs"
	"app/models"
)

// u001RegisterRequest is the account form.
type u001RegisterRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *u001RegisterRequest) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255), model.Unique[models.User]()),
		u001PasswordValidation(r, &f.Password),
	), nil
}

const (
	u001RootSetupCacheKey = "root-setup-window-closes-at"
	u001RootSetupMinutes  = 10

	u001RegistrationIPLimit     = 3
	u001RegistrationIPWindow    = 10 * time.Minute
	u001RegistrationEmailLimit  = 3
	u001RegistrationEmailWindow = time.Hour
)

// RegisterShow answers GET /register. A locked instance sends the visitor back
// to the login page, as Fortify::registerView does.
func RegisterShow(r *web.Request) *web.Response {
	allowed, err := u001RegistrationAllowed(r)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.RedirectRoute("login")
	}

	count, err := model.Query[models.User]().Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the users: %w", err))
	}

	setup, err := u001RootSetupState(r)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("auth/Register", inertia.Props{
		"firstUser":    count == 0,
		"rootSetup":    setup,
		"setupMinutes": u001RootSetupMinutes,
	})
}

// RegisterStore answers POST /register with the PHP rules: registration must
// be open, the first account is the root user, every other account gets a
// personal team, and a user may register three times from one address in ten
// minutes.
func RegisterStore(r *web.Request) *web.Response {
	allowed, err := u001RegistrationAllowed(r)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return u001Unauthorized()
	}

	count, err := model.Query[models.User]().Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the users: %w", err))
	}
	if count == 0 {
		state, err := u001RootSetupState(r)
		if err != nil {
			return web.Fail(err)
		}
		if state != "open" {
			return web.Invalid("email", u001RootSetupMessage(state))
		}
	}

	if err := u001LimitRegistration(r); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[u001RegisterRequest]()
	if err != nil {
		return web.Fail(err)
	}

	hashed, err := u001HashPassword(r, form.Password)
	if err != nil {
		return web.Fail(err)
	}

	var (
		userID int64
		team   *models.Team
	)
	if count == 0 {
		userID, team, err = u001CreateRootAccount(r, form.Name, form.Email, hashed)
	} else {
		userID, team, err = u001CreateAccount(r, form.Name, form.Email, hashed)
	}
	if err != nil {
		return web.Fail(err)
	}

	user := models.User{ID: userID, Email: form.Email, Password: &hashed}
	if err := auth.Login(r, &user, false); err != nil {
		return web.Fail(fmt.Errorf("log in the registered user %d: %w", userID, err))
	}
	u001RememberTeam(r, team)

	return u001Home(r)
}

// u001CreateAccount creates an ordinary account with its personal team.
func u001CreateAccount(r *web.Request, name, email, hashed string) (int64, *models.Team, error) {
	user := models.User{Name: name, Email: email, Password: &hashed}
	if !u001IsCloud() {
		verified := date.Now(r)
		user.EmailVerifiedAt = &verified
	}
	if err := model.Create(r, &user); err != nil {
		return 0, nil, fmt.Errorf("create the account %q: %w", email, err)
	}

	team, err := u001PersonalTeam(r, name)
	if err != nil {
		return 0, nil, err
	}
	if err := u001AttachTeam(r, user.ID, team.ID); err != nil {
		return 0, nil, err
	}

	if u001IsCloud() {
		if _, err := queue.Dispatch(r, jobs.SendVerificationEmail{UserID: user.ID}); err != nil {
			return 0, nil, fmt.Errorf("queue the verification email of user %d: %w", user.ID, err)
		}
	}

	return user.ID, team, nil
}

// u001CreateRootAccount creates the first account at key 0, joins it to the
// root team, and turns password registration off.
func u001CreateRootAccount(r *web.Request, name, email, hashed string) (int64, *models.Team, error) {
	now := date.Now(r)
	if err := db.Table("users").Insert(r, db.Values{
		"id":         0,
		"name":       name,
		"email":      email,
		"password":   hashed,
		"created_at": now,
		"updated_at": now,
	}); err != nil {
		return 0, nil, fmt.Errorf("create the root account %q: %w", email, err)
	}
	if err := u001EnsureRootTeam(r); err != nil {
		return 0, nil, err
	}
	if err := u001AttachTeam(r, 0, models.RootTeamID); err != nil {
		return 0, nil, err
	}

	settings, err := u001Settings(r)
	if err != nil {
		return 0, nil, err
	}
	if err := settings.Update(r, db.Values{"is_registration_enabled": false}); err != nil {
		return 0, nil, err
	}

	team := models.Team{ID: models.RootTeamID, Name: "Root Team"}

	return 0, &team, nil
}

// u001EnsureRootTeam inserts the instance team when the install seeder has not
// created it.
func u001EnsureRootTeam(r *web.Request) error {
	found, err := model.Query[models.Team]().Where("id", "=", models.RootTeamID).Exists(r)
	if err != nil {
		return fmt.Errorf("look for the root team: %w", err)
	}
	if found {
		return nil
	}

	now := date.Now(r)
	if err := db.Table("teams").Insert(r, db.Values{
		"id":                               models.RootTeamID,
		"name":                             "Root Team",
		"description":                      "The root team",
		"personal_team":                    true,
		"show_boarding":                    true,
		"is_mcp_server_enabled":            true,
		"is_build_server_fallback_enabled": true,
		"created_at":                       now,
		"updated_at":                       now,
	}); err != nil {
		return fmt.Errorf("create the root team: %w", err)
	}

	return nil
}

// u001LimitRegistration counts a registration for the address and for the
// normalized email identity.
func u001LimitRegistration(r *web.Request) error {
	ip := sha1.Sum([]byte(r.IP()))
	if _, err := rate.Attempt(r, "registration:ip:"+hex.EncodeToString(ip[:]), rate.Per(u001RegistrationIPLimit, u001RegistrationIPWindow)); err != nil {
		return err
	}

	form, _ := r.Bind[u001EmailField]()
	identity, ok := mail.NormalizeEmailIdentity(form.Email)
	if !ok {
		return nil
	}
	sum := sha1.Sum([]byte(identity))
	if _, err := rate.Attempt(r, "registration:email-identity:"+hex.EncodeToString(sum[:]), rate.Per(u001RegistrationEmailLimit, u001RegistrationEmailWindow)); err != nil {
		return err
	}

	return nil
}

// u001RootSetupState reads the window of the first, root account: predefined
// when ROOT_USER_* created it at install, pending before the start-up tasks
// opened it, open within its ten minutes, and closed after.
func u001RootSetupState(ctx context.Context) (string, error) {
	if u001RootUserPredefined() {
		return "predefined", nil
	}

	value, ok, err := cache.Get[any](ctx, u001RootSetupCacheKey)
	if err != nil {
		return "", fmt.Errorf("read the root setup window: %w", err)
	}
	if !ok {
		return "pending", nil
	}

	closesAt, ok := u001Timestamp(value)
	if !ok {
		return "pending", nil
	}
	if date.Now(ctx).Unix() < closesAt {
		return "open", nil
	}

	return "closed", nil
}

// u001Timestamp reads a cached Unix timestamp, which a cache store may give
// back as a number or as text.
func u001Timestamp(value any) (int64, bool) {
	switch value := value.(type) {
	case int64:
		return value, true
	case int:
		return int64(value), true
	case float64:
		return int64(value), true
	case string:
		var parsed int64
		if _, err := fmt.Sscan(value, &parsed); err != nil {
			return 0, false
		}

		return parsed, true
	}

	return 0, false
}

// u001RootUserPredefined mirrors RootSetupWindow::isReservedForPredefinedRootUser.
func u001RootUserPredefined() bool {
	return os.Getenv("ROOT_USER_EMAIL") != "" && os.Getenv("ROOT_USER_PASSWORD") != ""
}

// u001RootSetupMessage is the reason a first registration was refused.
func u001RootSetupMessage(state string) string {
	switch state {
	case "predefined":
		return "Coolify creates the root account from the ROOT_USER_* values in /data/coolify/source/.env, but it rejected them. Read the reason in docker logs coolify, then run the installer again with corrected values."
	case "pending":
		return "Coolify has not finished starting. Wait a few seconds, then try again."
	default:
		return "The setup window for the root account is closed. Restart Coolify on the server (docker restart coolify) to open it again."
	}
}
