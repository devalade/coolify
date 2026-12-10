package serviceui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/internal/compose"
	"app/models"
)

// U08WizardType is one one-click service card of the new-resource wizard.
type U08WizardType struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Documentation string `json:"documentation"`
	Category      string `json:"category"`
}

// U08ServiceTypes is the one-click catalogue and the empty Docker Compose
// card, for the type step of the wizard.
func U08ServiceTypes(r *web.Request) ([]U08WizardType, error) {
	templates, err := services.U08ServiceTemplates(r.Context())
	if err != nil {
		return nil, err
	}
	cards := make([]U08WizardType, 0, len(templates)+1)
	cards = append(cards, U08WizardType{
		ID:            "docker-compose-empty",
		Name:          "Docker Compose",
		Description:   "Deploy a multi-container application using a Docker Compose file, without a Git repository.",
		Documentation: "https://coolify.io/docs/applications/build-packs/docker-compose",
		Category:      "compose",
	})
	for _, template := range templates {
		cards = append(cards, U08WizardType{
			ID:            "one-click-service-" + template.Key,
			Name:          template.Name,
			Description:   template.Slogan,
			Documentation: template.Documentation,
			Category:      template.Category,
		})
	}

	return cards, nil
}

// U08IsServiceType reports a wizard type that creates a compose service.
func U08IsServiceType(resourceType string) bool {
	return resourceType == "docker-compose-empty" || strings.HasPrefix(resourceType, "one-click-service-")
}

// U08ServiceTypeCard finds the card of a wizard service type.
func U08ServiceTypeCard(r *web.Request, resourceType string) (U08WizardType, bool, error) {
	cards, err := U08ServiceTypes(r)
	if err != nil {
		return U08WizardType{}, false, err
	}
	for _, card := range cards {
		if card.ID == resourceType {
			return card, true, nil
		}
	}

	return U08WizardType{}, false, nil
}

// U08WizardService is the create form of a service type.
type U08WizardService struct {
	Name                   string
	Description            string
	Compose                string
	ConnectToDockerNetwork bool
}

// U08CreateWizardService creates a one-click service or an empty compose stack,
// parses it, and returns the row for the wizard redirect.
func U08CreateWizardService(
	r *web.Request,
	project *models.Project,
	environment *models.Environment,
	server *models.Server,
	destinationID int64,
	destinationType string,
	resourceType string,
	form *U08WizardService,
) (*models.Service, *web.Response) {
	serviceType := ""
	composeRaw := strings.TrimSpace(form.Compose)
	connect := form.ConnectToDockerNetwork

	if strings.HasPrefix(resourceType, "one-click-service-") {
		serviceType = strings.TrimPrefix(resourceType, "one-click-service-")
		templates, err := services.U08ServiceTemplates(r.Context())
		if err != nil {
			return nil, web.Fail(err)
		}
		var found *services.U08ServiceTemplate
		for index := range templates {
			if templates[index].Key == serviceType {
				found = &templates[index]

				break
			}
		}
		if found == nil {
			return nil, u08Invalid("type", "Invalid service type.")
		}
		decoded, err := base64.StdEncoding.DecodeString(found.Compose)
		if err != nil {
			return nil, u08Invalid("type", "The service template is not readable.")
		}
		composeRaw = string(decoded)
		connect = connect || services.U08NeedsPredefinedNetwork(serviceType)
	} else if resourceType != "docker-compose-empty" {
		return nil, u08Invalid("type", "The type field is invalid.")
	}

	if composeRaw == "" {
		return nil, u08Invalid("docker_compose_raw", "The Docker Compose file is required.")
	}
	document, err := compose.ParseComposeDocument(composeRaw)
	if err != nil {
		return nil, u08Invalid("docker_compose_raw", "Invalid YAML format: "+err.Error())
	}
	if servicesSection, ok := document.Root["services"].(map[string]any); !ok || len(servicesSection) == 0 {
		return nil, u08Invalid("docker_compose_raw", `Docker Compose file must contain a "services" section`)
	}

	name := strings.TrimSpace(form.Name)
	if name == "" {
		if serviceType != "" {
			name = serviceType + "-" + strings.ToLower(str.Random(10))
		} else {
			name = "service-" + strings.ToLower(str.Random(10))
		}
	} else if message := u08NameError(name); message != "" {
		return nil, u08Invalid("name", message)
	}
	if utf8.RuneCountInString(name) > 255 {
		return nil, u08Invalid("name", "The name may not be greater than 255 characters.")
	}

	serverID := server.ID
	var typePointer *string
	if serviceType != "" {
		typePointer = &serviceType
	}
	service := models.Service{
		Name:                   name,
		Description:            u08NilString(strings.TrimSpace(form.Description)),
		DockerComposeRaw:       composeRaw,
		EnvironmentID:          environment.ID,
		ServiceType:            typePointer,
		ServerID:               &serverID,
		DestinationID:          &destinationID,
		DestinationType:        &destinationType,
		ConnectToDockerNetwork: connect,
	}
	if err := model.Create(r.Context(), &service); err != nil {
		return nil, web.Fail(fmt.Errorf("create the service of project %s: %w", project.UUID, err))
	}

	if serviceType != "" {
		templates, err := services.U08ServiceTemplates(r.Context())
		if err == nil {
			for index := range templates {
				if templates[index].Key != serviceType {
					continue
				}
				if err := services.U08CreateTemplateEnvs(r.Context(), &service, templates[index].Envs); err != nil {
					return nil, web.Fail(err)
				}

				break
			}
		}
	}
	if err := services.U08ParseService(r.Context(), &service); err != nil {
		return nil, web.Fail(err)
	}
	if serviceType != "" {
		if err := services.U08ApplyPrerequisites(r.Context(), &service, serviceType); err != nil {
			return nil, web.Fail(err)
		}
	}

	return &service, nil
}

// U08WizardServiceHref is the page that a new service opens after the wizard.
func U08WizardServiceHref(projectUUID, environmentUUID, serviceUUID string) string {
	return u08ServiceHref(projectUUID, environmentUUID, serviceUUID)
}
