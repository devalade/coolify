package apiresponse

import (
	"net/http"

	"go.laravel.com/web"
)

// A19Unauthenticated is the answer of the API middleware to a request without a
// token, as ApiAbility returns it.
func A19Unauthenticated() *web.Response {
	return web.JSON(map[string]any{"message": "Unauthenticated."}).WithStatus(http.StatusUnauthorized)
}

// A19Forbidden answers a failed policy check the way the PHP exception handler
// does: the message of the policy, or the default sentence, with the
// Unauthorized error.
func A19Forbidden(message string) *web.Response {
	if message == "" {
		message = "You are not authorized to perform this action."
	}

	return web.JSON(map[string]any{
		"message": message,
		"error":   "Unauthorized",
	}).WithStatus(http.StatusForbidden)
}

// A19Message answers one plain message with a status.
func A19Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// A19ValidationFailed answers a failed body or query with the API error shape:
// the validation errors under errors, one list of messages per field.
func A19ValidationFailed(errors map[string][]string) *web.Response {
	fields := make(map[string]any, len(errors))
	for field, messages := range errors {
		fields[field] = messages
	}

	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  fields,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// A19AddError adds one message to the list of a field.
func A19AddError(errors map[string][]string, field, message string) {
	errors[field] = append(errors[field], message)
}
