package auth

import (
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// Logout answers POST /logout: the session is invalidated, remember cookies on
// every device stop working, and the browser history no longer shows signed-in
// pages.
func Logout(r *web.Request) *web.Response {
	if err := auth.Logout(r); err != nil {
		return web.Fail(fmt.Errorf("log out: %w", err))
	}

	inertia.ClearHistory(r)

	return web.Redirect(homePath)
}
