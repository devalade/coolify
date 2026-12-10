package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/profile"
	"app/middleware"
)

// U19Profile registers the profile pages of task U-19 and the avatar images
// with the paths and names of the PHP application. The password change and the
// passkey ceremonies keep their U0-01 and U0-03 routes.
func U19Profile(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/profile", profile.Show).Name("profile")
		route.Patch("/profile", profile.U19Update).Name("profile.update")
		route.Delete("/profile", profile.U19Destroy).Name("profile.destroy")

		route.Get("/profile/appearance", profile.U19Appearance).Name("profile.appearance")

		route.Get("/profile/avatar", profile.U19Avatar).Name("profile.avatar")
		route.Post("/profile/avatar", profile.U19UploadAvatar).Name("profile.avatar.store")
		route.Delete("/profile/avatar", profile.U19RemoveAvatar).Name("profile.avatar.destroy")
		route.Get("/team/{team_id}/avatar", profile.U19TeamAvatar).Name("team.avatar")
		route.Get("/team/members/{user_id}/avatar", profile.U19MemberAvatar).Name("team.member.avatar")

		route.Post("/profile/email", profile.U19RequestEmailChange).Name("profile.email.request")
		route.Post("/profile/email/verify", profile.U19VerifyEmailChange).Name("profile.email.verify")
		route.Post("/profile/email/resend", profile.U19ResendEmailCode).Name("profile.email.resend")
		route.Delete("/profile/email", profile.U19CancelEmailChange).Name("profile.email.cancel")

		route.Post("/profile/two-factor", profile.U19EnableTwoFactor).Name("profile.two-factor.enable")
		route.Delete("/profile/two-factor", profile.U19DisableTwoFactor).Name("profile.two-factor.disable")
		route.Post("/profile/two-factor/recovery-codes", profile.U19RegenerateRecoveryCodes).Name("profile.two-factor.recovery-codes")
		// Fortify guards the confirmation with password.confirm.
		route.Middleware(middleware.U001RequirePassword{}).Group(func(route *routing.Router) {
			route.Post("/profile/two-factor/confirm", profile.U19ConfirmTwoFactor).Name("profile.two-factor.confirm")
			route.Get("/profile/passkeys/confirm", profile.U19PasskeyConfirm).Name("profile.passkeys.confirm")
		})

		route.Post("/profile/passkeys/start", profile.U19StartPasskey).Name("profile.passkeys.start")
		route.Post("/profile/passkeys/registered", profile.U19PasskeyRegistered).Name("profile.passkeys.registered")
		route.Patch("/profile/passkeys/{passkey}", profile.U19RenamePasskey).Name("profile.passkeys.rename")
		route.Delete("/profile/passkeys/{passkey}", profile.U19DestroyPasskey).Name("profile.passkeys.destroy")
	})
}
