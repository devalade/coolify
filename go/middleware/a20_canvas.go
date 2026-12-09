package middleware

import (
	"context"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

// a20CanvasAbilities are the abilities an in-memory canvas token can hold, as
// UseSessionTeamApiToken builds them.
var a20CanvasAbilities = []string{"read", "write", "deploy", "read:sensitive"}

// A20CanvasSession lets the deploy canvas call the canvas API with the browser
// session, as App\Http\Middleware\UseSessionTeamApiToken does: the X-Canvas-Team
// header names the team of the open canvas, the session user gets an in-memory
// API token for that team with the abilities a real token of that user could
// have, and the usual API ability checks then run against it.
type A20CanvasSession struct{}

// Handle answers 401 without a session user, 400 without a numeric canvas team,
// and 401 when the user is not a member of that team.
func (A20CanvasSession) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a20CanvasMessage(401, "Unauthenticated.")
	}

	raw := r.Header.Get("X-Canvas-Team")
	if raw == "" || !isDigits(raw) {
		return a20CanvasMessage(400, "Missing canvas team.")
	}
	teamID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return a20CanvasMessage(400, "Missing canvas team.")
	}

	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if role == "" {
		return a20CanvasMessage(401, "Invalid token.")
	}

	abilities := a20CanvasAbilities
	if !role.IsAdmin() {
		member, unrestricted, err := memberGrants(r.Context(), user, teamID)
		if err != nil {
			return web.Fail(err)
		}
		if unrestricted {
			abilities = a20CanvasAbilities
		} else {
			held := teamLevels(member)
			for _, grant := range member {
				for _, level := range grant.levels {
					for _, included := range level.includes() {
						held[included] = true
					}
				}
			}
			abilities = make([]string, 0, len(a20CanvasAbilities))
			for _, ability := range a20CanvasAbilities {
				if held[accessLevel(ability)] {
					abilities = append(abilities, ability)
				}
			}
		}
	}

	token := &models.PersonalAccessToken{
		Name:      "deploy-canvas-session",
		TeamID:    strconv.FormatInt(teamID, 10),
		Abilities: &db.JSON[[]string]{V: abilities},
	}

	ctx := context.WithValue(r.Context(), apiTokenKey{}, token)

	return next(r.WithContext(ctx))
}

// A20CanvasAbility requires one of Abilities on the canvas token. It is
// ApiAbility without the scoped-access rule, which a canvas caller skips.
type A20CanvasAbility struct {
	Abilities []string
}

// Handle answers 401 without a token and 403 when it lacks every ability.
func (m A20CanvasAbility) Handle(r *web.Request, next web.Next) *web.Response {
	token := CurrentAPIToken(r.Context())
	if token == nil || models.CurrentUser(r.Context()) == nil {
		return a20CanvasMessage(401, "Unauthenticated.")
	}
	if token.Can("root") {
		return next(r)
	}
	for _, ability := range m.Abilities {
		if token.Can(ability) {
			return next(r)
		}
	}

	return a20CanvasMessage(403, "Missing required permissions: "+joinAbilities(m.Abilities))
}

// A20TeamWideDeniedMessage is the 403 of EnsureTeamWideAccess.
const A20TeamWideDeniedMessage = "Your access in this team is limited to some projects."

// A20CanvasTeamWide requires the member to cover the whole canvas team, as the
// access.team-wide middleware does for the tags and servers canvases.
type A20CanvasTeamWide struct{}

// Handle answers 403 when the member's grants do not cover the whole team.
func (A20CanvasTeamWide) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r.Context())
	token := CurrentAPIToken(r.Context())
	if user == nil || token == nil {
		return a20CanvasMessage(401, "Unauthenticated.")
	}
	teamID, ok := tokenTeamID(token)
	if !ok {
		return a20CanvasMessage(401, "Invalid token.")
	}

	covers, err := coversWholeTeam(r.Context(), user, token, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !covers {
		return a20CanvasMessage(403, A20TeamWideDeniedMessage)
	}

	return next(r)
}

func a20CanvasMessage(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

func joinAbilities(abilities []string) string {
	joined := ""
	for index, ability := range abilities {
		if index > 0 {
			joined += ", "
		}
		joined += ability
	}

	return joined
}
