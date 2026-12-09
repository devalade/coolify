package routes

import (
	"go.laravel.com/routing"

	"app/handlers/auditevents"
	dnshandlers "app/handlers/dns"
	"app/handlers/integrationtokens"
	"app/handlers/vulnerabilities"
	"app/middleware"
)

// a19Routes registers the DNS, integration token, audit event, and
// vulnerability endpoints (task A-19).
func a19Routes(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}

	// Audit events.
	v1.Get("/audit-events", auditevents.Index).Middleware(read)

	// Integration tokens.
	v1.Get("/security/integration-tokens", integrationtokens.Index).Middleware(read)
	v1.Post("/security/integration-tokens", integrationtokens.Store).Middleware(write)
	v1.Get("/security/integration-tokens/{uuid}", integrationtokens.Show).Middleware(read)
	v1.Patch("/security/integration-tokens/{uuid}", integrationtokens.Update).Middleware(write)
	v1.Delete("/security/integration-tokens/{uuid}", integrationtokens.Destroy).Middleware(remove)
	v1.Post("/security/integration-tokens/{uuid}/sync-zones", integrationtokens.SyncZones).Middleware(write)

	// DNS zones and the DNS records of applications and services.
	v1.Get("/dns/zones", dnshandlers.Zones).Middleware(read)

	v1.Get("/applications/{uuid}/dns", dnshandlers.ApplicationStatus).Middleware(read)
	v1.Post("/applications/{uuid}/dns", dnshandlers.ApplicationCreate).Middleware(write)
	v1.Post("/applications/{uuid}/dns/replace", dnshandlers.ApplicationReplace).Middleware(write)
	v1.Delete("/applications/{uuid}/dns/{hostname}", dnshandlers.ApplicationRelease).Middleware(remove)

	v1.Get("/services/{uuid}/dns", dnshandlers.ServiceStatus).Middleware(read)
	v1.Post("/services/{uuid}/dns", dnshandlers.ServiceCreate).Middleware(write)
	v1.Post("/services/{uuid}/dns/replace", dnshandlers.ServiceReplace).Middleware(write)
	v1.Delete("/services/{uuid}/dns/{hostname}", dnshandlers.ServiceRelease).Middleware(remove)

	// Image scan results.
	v1.Get("/vulnerabilities", vulnerabilities.Index).Middleware(read)
	v1.Get("/applications/{uuid}/vulnerabilities", vulnerabilities.Application).Middleware(read)
	v1.Get("/services/{uuid}/vulnerabilities", vulnerabilities.Service).Middleware(read)
	v1.Get("/databases/{uuid}/vulnerabilities", vulnerabilities.Database).Middleware(read)
}
