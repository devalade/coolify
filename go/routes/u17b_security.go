package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	securitypages "app/handlers/security"
)

// U17BSecurity registers the Cloud Tokens and Cloud-Init Scripts pages of the
// Keys & Tokens screens. The PHP application serves them from
// App\Livewire\Security\CloudProviderTokens and CloudInitScripts.
func U17BSecurity(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/security/cloud-tokens", securitypages.U17BCloudTokens).Name("security.cloud-tokens")
		route.Get("/security/cloud-tokens/{uuid}", securitypages.U17BCloudTokens).Name("security.cloud-tokens.show")
		route.Post("/security/cloud-tokens", securitypages.U17BStoreCloudToken)
		route.Patch("/security/cloud-tokens/{uuid}", securitypages.U17BUpdateCloudToken)
		route.Post("/security/cloud-tokens/{uuid}/validate", securitypages.U17BValidateCloudToken)
		route.Delete("/security/cloud-tokens/{uuid}", securitypages.U17BDestroyCloudToken)

		route.Get("/security/cloud-init-scripts", securitypages.U17BCloudInitScripts).Name("security.cloud-init-scripts")
		route.Get("/security/cloud-init-scripts/{uuid}", securitypages.U17BCloudInitScripts).Name("security.cloud-init-scripts.show")
		route.Post("/security/cloud-init-scripts", securitypages.U17BStoreCloudInitScript)
		route.Patch("/security/cloud-init-scripts/{uuid}", securitypages.U17BUpdateCloudInitScript)
		route.Delete("/security/cloud-init-scripts/{uuid}", securitypages.U17BDestroyCloudInitScript)
	})
}
