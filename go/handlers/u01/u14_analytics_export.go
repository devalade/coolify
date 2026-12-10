package u01

import (
	"go.laravel.com/web"

	"app/models"
)

// U14AnalyticsForServer builds the analytics props of one server for the
// server analytics page of task U-14, which wraps the same data in the server
// settings sidebar.
func U14AnalyticsForServer(r *web.Request, teamID int64, uuid string) (U01AnalyticsProps, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return U01AnalyticsProps{}, web.RedirectRoute("login")
	}

	return u01AnalyticsFor(r, user, teamID, uuid)
}
