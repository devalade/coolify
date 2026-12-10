package applications

// U-12: the parts of the application handlers that the shared resource screens
// (handlers/resourceui) call: the heading of the application frame and the
// clone of the resource operations screen.

import (
	"go.laravel.com/web"

	"app/models"
)

// U12Screen is the heading of the application frame, the same props that every
// application screen of U-04 receives.
func U12Screen(r *web.Request, project *models.Project, environment *models.Environment, application *models.Application) (U04Screen, error) {
	return u04Screen(r, project, environment, application)
}

// U12Clone is clone_application() for the resource operations screen. An empty
// name gets the generated "clone-of-" name.
func U12Clone(r *web.Request, source *models.Application, destination *models.StandaloneDocker, server *models.Server, name string, cloneVolumes bool) (*models.Application, error) {
	return x04cCloneApplication(r.Context(), source, destination, server, x04cCloneOverrides{UUID: x04cNewPublicID(), Name: name}, cloneVolumes)
}
