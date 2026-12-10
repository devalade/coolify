package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	securitypages "app/handlers/security"
)

// U17Security registers the Keys & Tokens pages: API tokens, integration
// tokens, and SSH private keys. The PHP routes use the same names.
func U17Security(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/security/api-tokens", securitypages.U17APITokens).Name("security.api-tokens")
		route.Post("/security/api-tokens", securitypages.U17StoreAPIToken)
		route.Patch("/security/api-tokens/{id}", securitypages.U17UpdateAPIToken)
		route.Post("/security/api-tokens/{id}/pause", securitypages.U17PauseAPIToken)
		route.Post("/security/api-tokens/{id}/resume", securitypages.U17ResumeAPIToken)
		route.Post("/security/api-tokens/{id}/roll", securitypages.U17RollAPIToken)
		route.Delete("/security/api-tokens/{id}", securitypages.U17DestroyAPIToken)

		route.Get("/security/integration-tokens", securitypages.U17IntegrationTokens).Name("security.integration-tokens")
		route.Post("/security/integration-tokens", securitypages.U17StoreIntegrationToken)
		route.Patch("/security/integration-tokens/{uuid}", securitypages.U17UpdateIntegrationToken)
		route.Delete("/security/integration-tokens/{uuid}", securitypages.U17DestroyIntegrationToken)
		route.Post("/security/integration-tokens/{uuid}/sync-zones", securitypages.U17SyncIntegrationZones)

		route.Get("/security/private-key", securitypages.U17PrivateKeys).Name("security.private-key.index")
		route.Post("/security/private-key", securitypages.U17StorePrivateKey)
		route.Post("/security/private-key/generate", securitypages.U17GeneratePrivateKey)
		route.Post("/security/private-key/cleanup", securitypages.U17CleanupPrivateKeys)
		route.Patch("/security/private-key/{uuid}", securitypages.U17UpdatePrivateKey)
		route.Delete("/security/private-key/{uuid}", securitypages.U17DestroyPrivateKey)
		route.Post("/security/private-key/{uuid}/reveal", securitypages.U17RevealPrivateKey)
		route.Post("/security/private-key/{uuid}/rotate", securitypages.U17RotatePrivateKey)
	})
}
