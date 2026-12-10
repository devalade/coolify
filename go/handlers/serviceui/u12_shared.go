package serviceui

// U-12: the heading of the service frame for the shared resource screens.

import (
	"go.laravel.com/web"

	"app/models"
)

// U12ServiceView is the heading props of the service frame, the same props that
// every service screen of U-08 receives.
func U12ServiceView(r *web.Request, user *models.User, project *models.Project, environment *models.Environment, service *models.Service) (U08Service, error) {
	applications, databases, err := u08Parts(r, service)
	if err != nil {
		return U08Service{}, err
	}

	return u08ServiceView(r, &u08Page{Project: project, Environment: environment, Service: service, User: user}, applications, databases)
}
