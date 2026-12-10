package projectui

import (
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/handlers/serviceui"
	"app/models"
)

// U-08 adds the one-click services and the empty Docker Compose stack to the
// new-resource wizard. The service screens own the create and the catalogue;
// this file only maps them onto the U-03 step props.

// u08ServiceTypeCards is the "Services" section of the type step.
func u08ServiceTypeCards(r *web.Request) ([]U03TypeCard, error) {
	cards, err := serviceui.U08ServiceTypes(r)
	if err != nil {
		return nil, fmt.Errorf("list the one-click services: %w", err)
	}
	result := make([]U03TypeCard, 0, len(cards))
	for _, card := range cards {
		result = append(result, U03TypeCard{
			ID:            card.ID,
			Name:          card.Name,
			Description:   card.Description,
			Documentation: card.Documentation,
			Section:       "services",
		})
	}

	return result, nil
}

// u08ServiceTypeCard validates a wizard type that creates a service.
func u08ServiceTypeCard(r *web.Request, resourceType string) (U03TypeCard, bool, error) {
	card, found, err := serviceui.U08ServiceTypeCard(r, resourceType)
	if err != nil {
		return U03TypeCard{}, false, err
	}
	if !found {
		return U03TypeCard{}, false, nil
	}

	return U03TypeCard{
		ID:            card.ID,
		Name:          card.Name,
		Description:   card.Description,
		Documentation: card.Documentation,
		Section:       "services",
	}, true, nil
}

// u08CreateService writes the service of the wizard and redirects to its
// configuration page.
func u08CreateService(r *web.Request, project *models.Project, environment *models.Environment, server *models.Server, destination *U03WizardDestination, form *U03StoreRequest) *web.Response {
	destinationID, err := strconv.ParseInt(destination.DestinationID, 10, 64)
	if err != nil {
		return web.Fail(fmt.Errorf("read destination of server %d: %w", server.ID, err))
	}
	destinationType := models.StandaloneDockerMorphName
	if destination.Swarm {
		destinationType = models.SwarmDockerMorphName
	}

	service, failure := serviceui.U08CreateWizardService(
		r,
		project,
		environment,
		server,
		destinationID,
		destinationType,
		form.Type,
		&serviceui.U08WizardService{
			Name:        strings.TrimSpace(form.Name),
			Description: strings.TrimSpace(form.Description),
			Compose:     form.DockerComposeRaw,
		},
	)
	if failure != nil {
		return failure
	}

	u03FlashToast(r, "success", "The service is created.")

	return web.Redirect(serviceui.U08WizardServiceHref(project.UUID, environment.UUID, service.UUID))
}
