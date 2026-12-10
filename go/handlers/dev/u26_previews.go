package dev

import (
	"errors"
	"slices"
	"strconv"

	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// u26GatewayStatuses are the proxy errors the failure preview can return, as
// LivewireRequestFailurePreview::$statuses lists them.
var u26GatewayStatuses = []int{502, 503, 504, 520, 521, 522, 523, 524, 525, 526, 527, 530}

// u26ErrorMessages are the pages of the HTTP error preview.
var u26ErrorMessages = map[int]string{
	400: "The request could not be understood by the server due to malformed syntax.",
	401: "You don't have permission to access this page.",
	402: "A valid subscription or payment is required to continue.",
	403: "You don't have permission to access this page.",
	404: "Sorry, we couldn't find the page you're looking for.",
	419: "Your session has expired. Please log in again to continue.",
	429: "You're making too many requests. Please wait a few seconds before trying again.",
	500: "Example server error: connection to the database timed out.",
	503: "Service unavailable. Be right back. Thanks for your patience.",
}

// U26FailurePreview answers GET /__livewire-request-failure: buttons that send
// a request which a proxy answers with its own error page.
func U26FailurePreview(r *web.Request) *web.Response {
	return inertia.Render("Dev/RequestFailure", inertia.Props{"statuses": u26GatewayStatuses})
}

// U26Fail answers POST /__livewire-request-failure/{status} with the HTML a
// proxy sends when it cannot reach the application.
func U26Fail(r *web.Request) *web.Response {
	status, err := strconv.Atoi(r.PathValue("status"))
	if err != nil || !slices.Contains(u26GatewayStatuses, status) {
		return web.Abort(404)
	}

	return web.HTML("<!doctype html><html><body><h1>Gateway time-out</h1><p>cloudflare proxy error " +
		strconv.Itoa(status) + "</p></body></html>").WithStatus(status)
}

// U26Exception answers GET /__exception with an unhandled error, to see the
// error page of the environment.
func U26Exception(r *web.Request) *web.Response {
	return web.Fail(errors.New("Testing Laravel exception page"))
}

// U26Error answers GET /__error/{code} with one of the HTTP error pages.
func U26Error(r *web.Request) *web.Response {
	code, err := strconv.Atoi(r.PathValue("code"))
	message, allowed := u26ErrorMessages[code]
	if err != nil || !allowed {
		return web.Abort(404)
	}

	return web.Abortf(code, "%s", message)
}
