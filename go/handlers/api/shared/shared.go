// Package shared holds the pieces the A-01 REST API handlers share.
package shared

import (
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/middleware"
)

// A01TokenTeam returns the team the request's API token is bound to. The API
// token team middleware already rejected a token without one, but a handler
// keeps the check so it never works on an unknown team.
func A01TokenTeam(r *web.Request) (int64, bool) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, false
	}

	id, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, false
	}

	return id, true
}

// A01InvalidToken is the body OtherController and the controllers behind it
// send when the token names no team of its owner.
func A01InvalidToken() *web.Response {
	return web.JSON(map[string]string{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}

// A01Message answers with a JSON object that holds one message, as the PHP
// controllers do for their 403, 404, and 405 answers.
func A01Message(status int, message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(status)
}

// A01Unauthorized is the answer of a policy that refused the change.
func A01Unauthorized() *web.Response {
	return A01Message(http.StatusForbidden, "This action is unauthorized.")
}

// A01ValidationFailed is the 422 body the PHP API controllers build from a
// validator: a fixed message and the errors per field.
func A01ValidationFailed(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// A01FieldWords names a snake_case field the way a validation message names
// it: "is_build_server_fallback_enabled" reads as "is build server fallback
// enabled".
func A01FieldWords(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}
