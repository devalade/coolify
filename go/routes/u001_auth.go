package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	authhandlers "app/handlers/auth"
)

// U001Auth registers the browser sign-in routes of task U0-01 with the same
// paths and names as Fortify and the PHP controllers, so the login pages,
// password reset links, and email verification links keep working during the
// move.
func U001Auth(route *routing.Router) {
	route.Middleware(laravelauth.RedirectIfAuthenticated{}).Group(func(route *routing.Router) {
		route.Get("/login", authhandlers.LoginShow).Name("login")
		route.Post("/login", authhandlers.LoginStore)

		route.Get("/register", authhandlers.RegisterShow).Name("register")
		route.Post("/register", authhandlers.RegisterStore)

		route.Get("/forgot-password", authhandlers.ForgotPasswordShow).Name("password.request")
		route.Post("/forgot-password", authhandlers.ForgotPasswordStore).Name("password.forgot")

		route.Get("/reset-password/{token}", authhandlers.ResetPasswordShow).Name("password.reset")
		route.Post("/reset-password", authhandlers.ResetPasswordStore)
	})

	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Post("/logout", authhandlers.Logout).Name("logout")

		route.Get("/verify", authhandlers.VerifyEmailNotice).Name("verify.email")
		route.Get("/email/verify/{id}/{hash}", authhandlers.VerifyEmail).Name("verify.verify")
		route.Post("/email/verification-notification", authhandlers.ResendVerification)

		route.Get("/force-password-reset", authhandlers.ForcePasswordResetShow).Name("auth.force-password-reset")
		route.Post("/force-password-reset", authhandlers.ForcePasswordResetStore)

		route.Get("/user/confirm-password", authhandlers.ConfirmPasswordShow).Name("password.confirm")
		route.Post("/user/confirm-password", authhandlers.ConfirmPasswordStore)

		route.Put("/user/password", authhandlers.PasswordUpdate).Name("user-password.update")
	})
}
