package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/invitations"
	"app/middleware"
)

// U18BInvitations registers the invitation acceptance routes of task U-18b with
// the paths and names of the PHP application. The magic login link acts for
// the invited account, so the state of a signed-in user (a forced password
// reset, the team choice, the team's two-factor rule) must not redirect it,
// as the PHP route group's withoutMiddleware does.
func U18BInvitations(route *routing.Router) {
	link := route.Without(
		middleware.U001ForcePasswordReset{},
		middleware.U006DecideWhatToDoWithUser{},
		middleware.U002RequireTeamTwoFactor{},
	)
	link.Get("/auth/link", invitations.U18BLink).Name("auth.link")
	link.Post("/auth/link", invitations.U18BAcceptLink).Name("auth.link.accept")

	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/invitations/{uuid}", invitations.U18BShow).Name("team.invitation.show")
		route.Post("/invitations/{uuid}", invitations.U18BAccept).Name("team.invitation.accept")
	})
}
