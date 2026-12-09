package routes

import (
	"go.laravel.com/routing"

	"app/handlers/cloudproviders"
	"app/middleware"
)

// a18CloudProviders registers the cloud provider, cloud-init script, and
// provider catalog endpoints of the REST API (task A-18).
func a18CloudProviders(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}

	v1.Get("/cloud-tokens", cloudproviders.TokensIndex).Middleware(read)
	v1.Post("/cloud-tokens", cloudproviders.TokensStore).Middleware(write)
	v1.Get("/cloud-tokens/{uuid}", cloudproviders.TokensShow).Middleware(read)
	v1.Patch("/cloud-tokens/{uuid}", cloudproviders.TokensUpdate).Middleware(write)
	v1.Delete("/cloud-tokens/{uuid}", cloudproviders.TokensDestroy).Middleware(remove)
	v1.Post("/cloud-tokens/{uuid}/validate", cloudproviders.TokensValidate).Middleware(write)

	v1.Get("/cloud-init-scripts", cloudproviders.InitScriptsIndex).Middleware(read)
	v1.Post("/cloud-init-scripts", cloudproviders.InitScriptsStore).Middleware(write)
	v1.Get("/cloud-init-scripts/{uuid}", cloudproviders.InitScriptsShow).Middleware(read)
	v1.Patch("/cloud-init-scripts/{uuid}", cloudproviders.InitScriptsUpdate).Middleware(write)
	v1.Delete("/cloud-init-scripts/{uuid}", cloudproviders.InitScriptsDestroy).Middleware(remove)

	v1.Get("/hetzner/locations", cloudproviders.HetznerLocations).Middleware(read)
	v1.Get("/hetzner/server-types", cloudproviders.HetznerServerTypes).Middleware(read)
	v1.Get("/hetzner/images", cloudproviders.HetznerImages).Middleware(read)
	v1.Get("/hetzner/ssh-keys", cloudproviders.HetznerSSHKeys).Middleware(read)
	v1.Get("/hetzner/firewalls", cloudproviders.HetznerFirewalls).Middleware(read)
	v1.Get("/hetzner/networks", cloudproviders.HetznerNetworks).Middleware(read)
	v1.Post("/servers/hetzner", cloudproviders.HetznerCreateServer).Middleware(write)

	v1.Get("/digitalocean/regions", cloudproviders.DigitalOceanRegions).Middleware(read)
	v1.Get("/digitalocean/sizes", cloudproviders.DigitalOceanSizes).Middleware(read)
	v1.Get("/digitalocean/images", cloudproviders.DigitalOceanImages).Middleware(read)
	v1.Get("/digitalocean/ssh-keys", cloudproviders.DigitalOceanSSHKeys).Middleware(read)
	v1.Post("/servers/digitalocean", cloudproviders.DigitalOceanCreateServer).Middleware(write)

	v1.Get("/vultr/regions", cloudproviders.VultrRegions).Middleware(read)
	v1.Get("/vultr/plans", cloudproviders.VultrPlans).Middleware(read)
	v1.Get("/vultr/os", cloudproviders.VultrOperatingSystems).Middleware(read)
	v1.Get("/vultr/ssh-keys", cloudproviders.VultrSSHKeys).Middleware(read)
	v1.Post("/servers/vultr", cloudproviders.VultrCreateServer).Middleware(write)

	v1.Get("/hostinger/data-centers", cloudproviders.HostingerDataCenters).Middleware(read)
	v1.Get("/hostinger/catalog", cloudproviders.HostingerCatalog).Middleware(read)
	v1.Get("/hostinger/templates", cloudproviders.HostingerTemplates).Middleware(read)
	v1.Get("/hostinger/ssh-keys", cloudproviders.HostingerSSHKeys).Middleware(read)
	v1.Get("/hostinger/post-install-scripts", cloudproviders.HostingerPostInstallScripts).Middleware(read)
	v1.Post("/servers/hostinger", cloudproviders.HostingerCreateServer).Middleware(write)
}
