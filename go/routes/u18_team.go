package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/teampages"
	"app/middleware"
)

// U18Team registers the team pages of task U-18 with the names the PHP
// application uses. The team-wide gate keeps a member whose grants cover only
// some projects out, as EnsureTeamWideAccess does for the PHP team routes.
func U18Team(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/team", teampages.U18General).Name("team.index")
			route.Patch("/team", teampages.U18UpdateGeneral).Name("team.update")
			route.Delete("/team", teampages.U18DestroyTeam).Name("team.destroy")

			route.Get("/team/members", teampages.U18Members).Name("team.member.index")
			route.Post("/team/members/{id}/role", teampages.U18UpdateMemberRole).Name("team.member.role")
			route.Put("/team/members/{id}/access", teampages.U18UpdateMemberAccess).Name("team.member.access")
			route.Delete("/team/members/{id}", teampages.U18RemoveMember).Name("team.member.destroy")

			route.Post("/team/invitations", teampages.U18StoreInvitation).Name("team.invitation.store")
			route.Delete("/team/invitations/{id}", teampages.U18DestroyInvitation).Name("team.invitation.destroy")

			route.Get("/team/audit-log", teampages.U18AuditLog).Name("team.audit-log")
			route.Get("/team/admin", teampages.U18Admin).Name("team.admin-view")
			route.Delete("/team/admin/users/{id}", teampages.U18DestroyUser).Name("team.admin-view.user.destroy")
			route.Get("/team/danger", teampages.U18Danger).Name("team.danger-zone")
		})
	})
}
