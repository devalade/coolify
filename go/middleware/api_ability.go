package middleware

import (
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/models"
)

const (
	// ScopedAccessDeniedMessage answers a token limited to some projects,
	// environments, or resources on an endpoint that works on the whole team.
	ScopedAccessDeniedMessage = "This API token is limited to selected projects, environments, or resources, so it cannot use this endpoint."
)

// scopedAccessRoutes are the endpoints that work on projects and their
// resources, which a limited token or member may use. Everything else is
// team-level, as ApiAbility::SCOPED_ACCESS_ROUTES lists it.
var scopedAccessRoutes = map[string]bool{
	"applications":    true,
	"services":        true,
	"databases":       true,
	"projects":        true,
	"deploy":          true,
	"deployments":     true,
	"resources":       true,
	"version":         true,
	"vulnerabilities": true,
}

// APIAbility requires one of Abilities, such as read or write. A token with
// the root ability passes every check, and a token limited to some projects,
// environments, or resources may not use a team-level endpoint at all.
type APIAbility struct {
	Abilities []string
}

// Handle answers 401 without a token, 403 when the token may not use the
// endpoint, and 403 when it lacks every required ability.
func (m APIAbility) Handle(r *web.Request, next web.Next) *web.Response {
	if err := requireEndpointAbility(r, m.Abilities...); err != nil {
		return web.Fail(err)
	}

	return next(r)
}

// APINotFound answers a path under /api/v1 that no handler serves yet. It makes
// the decision the endpoint would make for its method before it reports 404,
// so the client learns nothing from a route that is not ported yet. The API
// wave replaces this with the real handlers.
func APINotFound(r *web.Request) *web.Response {
	if err := requireEndpointAbility(r, abilityForMethod(r.Method)); err != nil {
		return web.Fail(err)
	}

	return web.Abort(http.StatusNotFound)
}

// requireEndpointAbility runs the checks of ApiAbility for endpoints, and for
// APINotFound. abilities are the abilities the endpoint accepts; it needs one.
func requireEndpointAbility(r *web.Request, abilities ...string) error {
	user := models.CurrentUser(r.Context())
	token := CurrentAPIToken(r.Context())
	if user == nil || token == nil {
		return auth.ErrUnauthenticated
	}

	teamID, ok := tokenTeamID(token)
	if !ok {
		return invalidToken()
	}

	covers, err := coversWholeTeam(r.Context(), user, token, teamID)
	if err != nil {
		return err
	}
	if !covers && !scopedAccessRoute(r.URL.Path) {
		return &web.Error{Status: 403, Message: ScopedAccessDeniedMessage}
	}

	if token.Can("root") {
		return nil
	}
	for _, ability := range abilities {
		if token.Can(ability) {
			return nil
		}
	}

	return &web.Error{
		Status:  http.StatusForbidden,
		Message: "Missing required permissions: " + strings.Join(abilities, ", "),
	}
}

// scopedAccessRoute reports whether path may be used by a token limited to
// some projects, environments, or resources.
func scopedAccessRoute(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/v1/")
	if !ok {
		return false
	}

	segment, _, _ := strings.Cut(rest, "/")

	return scopedAccessRoutes[segment]
}

func abilityForMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead:
		return "read"
	case http.MethodDelete:
		return "delete"
	}

	return "write"
}
