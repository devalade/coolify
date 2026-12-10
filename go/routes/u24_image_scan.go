package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/imagescanui"
	"app/handlers/resourceui"
	"app/handlers/servers"
	"app/middleware"
)

// U24ImageScan registers the image scan screens: the rules of the instance and
// of the team, and the write endpoints every scan settings panel shares. The
// panels of a server, an application, a database, and a service post to the same
// endpoints, which check the scope on every request as ScanSettings does.
func U24ImageScan(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/settings/image-scanning", imagescanui.U24InstancePage).Name("settings.image-scanning")
			route.Get("/team/image-scanning", imagescanui.U24TeamPage).Name("team.image-scanning")

			// The server page moved here from U-15: it adds the image scanning section.
			route.Get("/server/{server_uuid}/security/vulnerabilities", servers.U24ServerSecurityPage).Name("server.security.vulnerabilities")
			route.Post("/server/{server_uuid}/security/vulnerabilities/image-scanning/enable", servers.U24EnableImageScanning)
			route.Post("/server/{server_uuid}/security/vulnerabilities/image-scanning/disable", servers.U24DisableImageScanning)
			route.Post("/server/{server_uuid}/security/vulnerabilities/image-scanning/prepare", servers.U24PrepareScanner)
			route.Post("/server/{server_uuid}/security/vulnerabilities/image-scanning/delete-data", servers.U24DeleteScannerData)
			route.Patch("/server/{server_uuid}/security/vulnerabilities/image-scanning/limits", servers.U24SaveScannerLimit)
		})

		route.Get("/vulnerabilities", imagescanui.U24FleetPage).Name("vulnerabilities")
		route.Get("/vulnerabilities/export/{format}", imagescanui.U24FleetExport).Name("vulnerabilities.export")

		for _, kind := range []string{"application", "service", "database"} {
			base := "/project/{project_uuid}/environment/{environment_uuid}/" + kind + "/{" + kind + "_uuid}/vulnerabilities"
			name := "project." + kind + ".vulnerabilities"

			route.Get(base, resourceui.U24SecurityPage).Name(name)
			route.Get(base+"/export/{format}", resourceui.U24SecurityExport).Name(name + ".export")
			route.Get(base+"/sbom/{scan_uuid}/{format}", resourceui.U24SecuritySBOM).Name(name + ".sbom")
			route.Post(base+"/scan", resourceui.U24ScanNow).Name(name + ".scan")
			route.Post(base+"/update", resourceui.U24UpdateImage).Name(name + ".update")
			route.Post(base+"/update-images", resourceui.U24UpdateImages).Name(name + ".update-images")
			route.Post(base+"/ignore", resourceui.U24Ignore).Name(name + ".ignore")
			if kind == "application" {
				route.Post(base+"/rebuild", resourceui.U24Rebuild).Name(name + ".rebuild")
				route.Post(base+"/override/remove", resourceui.U24RemoveOverride).Name(name + ".override.remove")
			}
		}

		route.Patch("/image-scan/settings/{scope_type}/{scope_uuid}", imagescanui.U24SaveSetting)
		route.Delete("/image-scan/settings/{scope_type}/{scope_uuid}/ignores/{ignore_uuid}", imagescanui.U24RemoveIgnore)
	})
}
