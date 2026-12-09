package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	authhandlers "app/handlers/auth"
	"app/middleware"
)

// U002TwoFactor registers the two-factor routes of task U0-02 with the paths
// and names Fortify uses, so an account that enabled 2FA on the PHP application
// finishes its sign-in on Go.
func U002TwoFactor(route *routing.Router) {
	// Fortify serves the challenge to a guest: the session only holds the
	// account that passed the password check.
	route.Middleware(laravelauth.RedirectIfAuthenticated{}).Group(func(route *routing.Router) {
		route.Get("/two-factor-challenge", authhandlers.U002ChallengeShow).Name("two-factor.login")
		route.Post("/two-factor-challenge", authhandlers.U002ChallengeStore)
	})

	// Fortify guards the setup endpoints with auth and password.confirm because
	// fortify.features.twoFactorAuthentication.confirmPassword is on.
	route.Middleware(
		laravelauth.Authenticate{},
		middleware.U001RequirePassword{},
	).Group(func(route *routing.Router) {
		route.Post("/user/two-factor-authentication", authhandlers.U002Enable).Name("two-factor.enable")
		route.Delete("/user/two-factor-authentication", authhandlers.U002Disable).Name("two-factor.disable")
		route.Post("/user/confirmed-two-factor-authentication", authhandlers.U002Confirm).Name("two-factor.confirm")
		route.Get("/user/two-factor-qr-code", authhandlers.U002QRCode).Name("two-factor.qr-code")
		route.Get("/user/two-factor-secret-key", authhandlers.U002SecretKey).Name("two-factor.secret-key")
		route.Get("/user/two-factor-recovery-codes", authhandlers.U002RecoveryCodes).Name("two-factor.recovery-codes")
		route.Post("/user/two-factor-recovery-codes", authhandlers.U002RegenerateRecoveryCodes).Name("two-factor.regenerate-recovery-codes")
	})

	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/two-factor-required", authhandlers.U002RequiredShow).Name("two-factor.required")
		route.Post("/two-factor-required/switch-team", authhandlers.U002RequiredSwitchTeam).Name("two-factor.required.switch-team")
	})
}
