package services

// U-08: the small surface that the service screens need from the A-12b
// service create and parse. The functions here are exported wrappers around
// the unexported A-12b helpers, so the UI package does not copy the compose
// parser, its environment variables, or its template bundle.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/compose"
	"app/models"
)

// U08ServiceTemplate is one one-click service of the bundle, with the metadata
// that the template picker shows.
type U08ServiceTemplate struct {
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	Slogan        string   `json:"slogan"`
	Documentation string   `json:"documentation"`
	Category      string   `json:"category"`
	Logo          string   `json:"logo"`
	Port          string   `json:"port"`
	Tags          []string `json:"tags"`
	Compose       string   `json:"-"`
	Envs          string   `json:"-"`
}

// u08TemplateBundle is the payload of templates/service-templates-latest.json.
type u08TemplateBundle struct {
	Compose       *string  `json:"compose"`
	Envs          *string  `json:"envs"`
	Slogan        string   `json:"slogan"`
	Documentation string   `json:"documentation"`
	Category      string   `json:"category"`
	Logo          string   `json:"logo"`
	Port          string   `json:"port"`
	Tags          []string `json:"tags"`
}

// U08ServiceTemplates reads the one-click catalogue that the service parser
// already reads, keeping its metadata. A missing bundle yields an empty list,
// as the PHP helper does before the first pull.
func U08ServiceTemplates(ctx context.Context) ([]U08ServiceTemplate, error) {
	path, ok := a12bServiceTemplatesPath(ctx)
	if !ok {
		return []U08ServiceTemplate{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return []U08ServiceTemplate{}, nil
	}

	bundle := map[string]u08TemplateBundle{}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, fmt.Errorf("decode the service template bundle: %w", err)
	}

	templates := make([]U08ServiceTemplate, 0, len(bundle))
	for key, entry := range bundle {
		template := U08ServiceTemplate{
			Key:           key,
			Name:          u08Headline(key),
			Slogan:        entry.Slogan,
			Documentation: entry.Documentation,
			Category:      entry.Category,
			Logo:          entry.Logo,
			Port:          entry.Port,
			Tags:          entry.Tags,
		}
		if entry.Compose != nil {
			template.Compose = *entry.Compose
		}
		if entry.Envs != nil {
			template.Envs = *entry.Envs
		}
		templates = append(templates, template)
	}
	sort.Slice(templates, func(i, j int) bool {
		return strings.ToLower(templates[i].Name) < strings.ToLower(templates[j].Name)
	})

	return templates, nil
}

// U08NeedsPredefinedNetwork reports a template whose containers join the
// predefined Coolify network on create.
func U08NeedsPredefinedNetwork(key string) bool {
	return a12bTemplatesThatNeedThePredefinedNetwork[key]
}

// U08ParseService parses docker_compose_raw into the containers, variables, and
// volumes of a service, as Service::parse() does.
func U08ParseService(ctx context.Context, service *models.Service) error {
	return a12bParseService(ctx, service)
}

// U08CreateTemplateEnvs writes the environment variables of a template.
func U08CreateTemplateEnvs(ctx context.Context, service *models.Service, envs string) error {
	if strings.TrimSpace(envs) == "" {
		return nil
	}
	if response := a12bCreateTemplateEnvs(ctx, service, envs); response != nil {
		return fmt.Errorf("create the environment variables of service %s", service.UUID)
	}

	return nil
}

// U08ApplyPrerequisites applies the gzip and strip-prefix exceptions of a
// template after its first parse.
func U08ApplyPrerequisites(ctx context.Context, service *models.Service, key string) error {
	if response := a12bApplyPrerequisites(ctx, service, key); response != nil {
		return fmt.Errorf("apply the prerequisites of template %s", key)
	}

	return nil
}

// U08ServiceStatus is the aggregate status of a service and its parts, as the
// heading of the service screens shows it.
func U08ServiceStatus(ctx context.Context, service *models.Service, applications []models.ServiceApplication, databases []models.ServiceDatabase) (string, error) {
	return a12ServiceStatus(ctx, service, applications, databases)
}

// U08SyncPartImage stores a changed container image in the raw compose file,
// as updateCompose() does. The other container settings reach the generated
// compose through the parser at the next start, so no full parse runs here: a
// removed container row is not resurrected by a settings save.
func U08SyncPartImage(ctx context.Context, service *models.Service, partName string, image *string) error {
	if image == nil || strings.TrimSpace(*image) == "" || strings.TrimSpace(service.DockerComposeRaw) == "" {
		return nil
	}
	document, err := compose.ParseComposeDocument(service.DockerComposeRaw)
	if err != nil {
		return nil
	}
	servicesSection, ok := document.Root["services"].(map[string]any)
	if !ok {
		return nil
	}
	entry, ok := servicesSection[partName].(map[string]any)
	if !ok {
		return nil
	}
	current, _ := entry["image"].(string)
	if current == strings.TrimSpace(*image) {
		return nil
	}
	entry["image"] = strings.TrimSpace(*image)
	rendered, err := a12bComposeYAML(document.Root, document.ServiceKeys)
	if err != nil {
		return fmt.Errorf("render the compose file of service %s: %w", service.UUID, err)
	}
	if err := model.Update(ctx, service, db.Values{"docker_compose_raw": rendered}); err != nil {
		return fmt.Errorf("store the image of %s in service %s: %w", partName, service.UUID, err)
	}
	service.DockerComposeRaw = rendered

	return nil
}

// U08SetApplicationDomain stores the domains of one service application and
// rewrites the SERVICE_URL_ and SERVICE_FQDN_ variables of its compose service.
func U08SetApplicationDomain(ctx context.Context, service *models.Service, application *models.ServiceApplication, fqdn *string) error {
	values := db.Values{"fqdn": nil}
	if fqdn != nil && strings.TrimSpace(*fqdn) != "" {
		values["fqdn"] = strings.TrimSpace(*fqdn)
	}
	if err := model.Update(ctx, application, values); err != nil {
		return fmt.Errorf("store the domain of service application %s: %w", application.UUID, err)
	}
	application.FQDN = fqdn

	return a12bUpdateComposeDomainVariables(ctx, service, application)
}

// u08Headline turns a template key into a name, as Str::headline does for the
// picker: every hyphen-separated word is capitalized.
func u08Headline(value string) string {
	words := strings.FieldsFunc(value, func(r rune) bool {
		return r == '-' || r == '_' || r == ' '
	})
	for index, word := range words {
		runes := []rune(strings.ToLower(word))
		if len(runes) > 0 {
			runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
		}
		words[index] = string(runes)
	}

	return strings.Join(words, " ")
}
