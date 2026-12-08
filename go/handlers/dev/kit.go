// Package dev serves the pages that exist only on a local instance.
package dev

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// Kit renders every UI SDK component once, for visual review (task U-KIT).
func Kit(r *web.Request) *web.Response {
	return inertia.Render("Dev/Kit", inertia.Props{})
}
