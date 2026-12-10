// Package teampages serves the team pages: general settings, members and
// invitations, the audit log, the instance user list, and the danger zone.
// App\Livewire\Team does the same in the PHP application.
package teampages

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

const (
	u18ToastSuccess = "success"
	u18ToastError   = "error"
)

// ValidationPatterns::NAME_PATTERN and DESCRIPTION_PATTERN.
var (
	u18NamePattern        = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	u18DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
)

// U18Nav says which tabs of the team pages the user may open.
type U18Nav struct {
	Audit  bool `json:"audit"`
	Admin  bool `json:"admin"`
	Danger bool `json:"danger"`
}

// u18Page is what every team page needs about the request: the user, the team
// of the session, and the user's role in it.
type u18Page struct {
	user *models.User
	team *models.Team
	role models.Role
}

// u18Load reads the user and the session team. A guest goes to the login, a
// session without a team to the team picker, and a user who does not belong to
// the team gets a 403.
func u18Load(r *web.Request) (*u18Page, *web.Response) {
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
	role, err := user.RoleInTeam(r, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if role == "" {
		return nil, web.Abort(403)
	}

	return &u18Page{user: user, team: team, role: role}, nil
}

func (p *u18Page) nav(r *web.Request) (U18Nav, error) {
	admin, err := p.user.IsInstanceAdmin(r)
	if err != nil {
		return U18Nav{}, fmt.Errorf("read the instance role of user %d: %w", p.user.ID, err)
	}
	canDelete, err := auth.Can(r, policies.DeleteTeam(p.team))
	if err != nil {
		return U18Nav{}, fmt.Errorf("read the delete ability of team %d: %w", p.team.ID, err)
	}

	return U18Nav{Audit: p.role.IsAdmin(), Admin: admin, Danger: canDelete}, nil
}

// render answers an Inertia page with the shared team props.
func (p *u18Page) render(r *web.Request, component string, props inertia.Props) *web.Response {
	nav, err := p.nav(r)
	if err != nil {
		return web.Fail(err)
	}
	props["nav"] = nav

	return inertia.Render(component, props)
}

func (p *u18Page) authorize(r *web.Request, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r, ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u18Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u18Rank is Role::rank().
func u18Rank(role models.Role) int {
	switch role {
	case models.RoleMember:
		return 1
	case models.RoleAdmin:
		return 2
	case models.RoleOwner:
		return 3
	}

	return 0
}

// u18ValidateName applies ValidationPatterns::nameRules().
func u18ValidateName(errs *validation.Errors, field, value string) {
	switch length := utf8.RuneCountInString(value); {
	case strings.TrimSpace(value) == "":
		errs.Add(field, "The Name field is required.")
	case length < 3:
		errs.Add(field, "The name must be at least 3 characters.")
	case length > 255:
		errs.Add(field, "The name may not be greater than 255 characters.")
	case !u18NamePattern.MatchString(value):
		errs.Add(field, "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
	}
}

// u18ValidateDescription applies ValidationPatterns::descriptionRules().
func u18ValidateDescription(errs *validation.Errors, field string, value *string) {
	if value == nil || *value == "" {
		return
	}
	switch {
	case utf8.RuneCountInString(*value) > 255:
		errs.Add(field, "The description may not be greater than 255 characters.")
	case !u18DescriptionPattern.MatchString(*value):
		errs.Add(field, "The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &")
	}
}
