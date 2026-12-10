package services

// U-12: the service clone that the resource operations screen calls.

import (
	"go.laravel.com/web"

	"app/models"
)

// U12Clone is clone_service() for the resource operations screen. An empty
// name gets the generated "-clone-" name.
func U12Clone(r *web.Request, source *models.Service, destination *models.StandaloneDocker, server *models.Server, name string, cloneVolumes bool) (*models.Service, error) {
	uuid := x04cServicePublicID()
	if name == "" {
		name = x04cServiceCloneName(source.Name, uuid)
	}

	return x04cCloneService(r, source, destination, server, uuid, name, cloneVolumes)
}
