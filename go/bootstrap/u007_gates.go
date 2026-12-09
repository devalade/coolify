package bootstrap

import (
	"app/middleware"
	"app/policies"
)

// u007InstallGates gives the U0-07 resource gates the policy functions they
// check. The middleware package cannot import policies, because policies
// imports it for the API token of a request.
func u007InstallGates() {
	middleware.U007Policies = middleware.U007PolicySet{
		CreateResourceIn:         policies.CreateResourceIn,
		CreateResource:           policies.CreateResource,
		UpdateApplication:        policies.UpdateApplication,
		UpdateDatabase:           policies.UpdateDatabase,
		UpdateService:            policies.UpdateService,
		UpdateServiceApplication: policies.UpdateServiceApplication,
		UpdateServiceDatabase:    policies.UpdateServiceDatabase,
		UpdateServer:             policies.UpdateServer,
		UpdateEnvironment:        policies.UpdateEnvironment,
		UpdateProject:            policies.UpdateProject,
	}
}
