package appshell

import (
	"go.laravel.com/web"

	"app/handlers/u01"
)

// U00Dashboard answers GET /, the page the shell frames. U-01 owns the
// dashboard content, so this handler hands the request to it.
func U00Dashboard(r *web.Request) *web.Response {
	return u01.U01Dashboard(r)
}
