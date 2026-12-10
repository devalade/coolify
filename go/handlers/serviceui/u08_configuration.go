package serviceui

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/internal/compose"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U08ConfigurationProps are the props of the service configuration page.
type U08ConfigurationProps struct {
	Project     U08Project     `json:"project"`
	Environment U08Environment `json:"environment"`
	Service     U08Service     `json:"service"`
	Parts       []U08Part      `json:"parts"`
}

// U08Configuration answers GET /project/{project}/environment/{environment}/service/{service},
// the configuration page of App\Livewire\Project\Service\Configuration.
func U08Configuration(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}
	service, err := u08ServiceView(r, page, applications, databases)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Service/Configuration", inertia.Props{
		"project":     u08ProjectView(page.Project),
		"environment": u08EnvironmentView(page.Environment),
		"service":     service,
		"parts":       u08PartViews(page.Project, page.Environment, page.Service, applications, databases),
	})
}

// u08StackRequest is the "Service details" form of the configuration page.
type u08StackRequest struct {
	Name                   string  `json:"name"`
	Description            *string `json:"description"`
	ConnectToDockerNetwork string  `json:"connect_to_docker_network"`
}

// U08StackUpdate answers POST .../service/{service}: save the identity and the
// network of the stack, as StackForm::submit does.
func U08StackUpdate(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form u08StackRequest
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	form.Name = strings.TrimSpace(form.Name)
	if message := u08NameError(form.Name); message != "" {
		return u08Invalid("name", message)
	}
	description := ""
	if form.Description != nil {
		description = strings.TrimSpace(*form.Description)
	}
	if len([]rune(description)) > 255 {
		return u08Invalid("description", "The description may not be greater than 255 characters.")
	}

	values := db.Values{
		"name":                      form.Name,
		"description":               u08NilString(description),
		"connect_to_docker_network": u08Bool(form.ConnectToDockerNetwork),
	}
	if err := model.Update(r.Context(), page.Service, values); err != nil {
		return web.Fail(fmt.Errorf("save service %s: %w", page.Service.UUID, err))
	}
	page.Service.Name = form.Name
	page.Service.Description = u08NilString(description)
	page.Service.ConnectToDockerNetwork = u08Bool(form.ConnectToDockerNetwork)
	if err := services.U08ParseService(r.Context(), page.Service); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Service saved.")

	return web.Back()
}

// U08Start answers POST .../service/{service}/start: deploy the stack, pulling
// the latest images as StartService::run does.
func U08Start(r *web.Request) *web.Response {
	return u08Lifecycle(r, "start", true, false, "Service starting request queued.")
}

// U08Stop answers POST .../service/{service}/stop: stop the stack, optionally
// cleaning the Docker disk of the server.
func U08Stop(r *web.Request) *web.Response {
	var form struct {
		DockerCleanup string `json:"docker_cleanup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	cleanup := true
	if strings.TrimSpace(form.DockerCleanup) != "" {
		cleanup = u08Bool(form.DockerCleanup)
	}

	return u08Lifecycle(r, "stop", false, cleanup, "Service stopping request queued.")
}

// U08Restart answers POST .../service/{service}/restart: restart the current
// images, or pull the latest ones first when the form asks for it.
func U08Restart(r *web.Request) *web.Response {
	var form struct {
		PullLatest string `json:"pull_latest"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	return u08Lifecycle(r, "restart", u08Bool(form.PullLatest), false, "Service restarting request queued.")
}

// U08ForceDeploy answers POST .../service/{service}/force-deploy: restart the
// stack and pull the latest images, as Header::forceDeploy does.
func U08ForceDeploy(r *web.Request) *web.Response {
	return u08Lifecycle(r, "restart", true, false, "Service restart request queued.")
}

// u08Lifecycle dispatches the E-13 lifecycle job of a service.
func u08Lifecycle(r *web.Request, action string, pullLatest, dockerCleanup bool, message string) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireDeploy(r, page); failure != nil {
		return failure
	}
	if _, err := queue.Dispatch(r, jobs.A12bServiceLifecycle{
		ServiceID:     page.Service.ID,
		Action:        action,
		PullLatest:    pullLatest,
		DockerCleanup: dockerCleanup,
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the %s of service %s: %w", action, page.Service.UUID, err))
	}
	u08FlashToast(r, "success", message)

	return web.Back()
}

// U08DeleteService answers POST .../service/{service}/delete: queue
// DeleteResourceJob, which removes the remote resources and then the rows.
func U08DeleteService(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	if err := u08AuthorizeDeleteService(r, page); err != nil {
		return web.Fail(err)
	}
	var form struct {
		ConfirmName string `json:"confirm_name"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if strings.TrimSpace(form.ConfirmName) != page.Service.Name {
		u08FlashToast(r, "error", "The service name does not match.")

		return web.Back()
	}

	options := jobs.DefaultDeleteResourceOptions()
	if _, err := queue.Dispatch(r, jobs.DeleteResource{
		Kind:    "service",
		ID:      page.Service.ID,
		Options: &options,
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the delete of service %s: %w", page.Service.UUID, err))
	}
	u08FlashToast(r, "success", "Service deletion queued.")

	return web.Redirect(u08EnvironmentHref(page.Project.UUID, page.Environment.UUID))
}

// U08Compose answers GET .../service/{service}/compose: the compose editor of
// the service, the screen behind "Edit Compose file".
func U08Compose(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	canUpdate, err := auth.Allows(r.Context(), page.User, policies.UpdateService(page.Service))
	if err != nil {
		return web.Fail(err)
	}

	service := u08ServiceHeader(page.Service)
	service.CanUpdate = canUpdate
	raw := ""
	generated := ""
	if canUpdate {
		raw = page.Service.DockerComposeRaw
		generated = u08String(page.Service.DockerCompose)
	}

	return inertia.Render("Service/Compose", inertia.Props{
		"project":     u08ProjectView(page.Project),
		"environment": u08EnvironmentView(page.Environment),
		"service":     service,
		"raw":         raw,
		"generated":   generated,
	})
}

// u08ComposeRequest is the compose editor form.
type u08ComposeRequest struct {
	DockerComposeRaw string `json:"docker_compose_raw"`
}

// U08ComposeUpdate answers POST .../service/{service}/compose: store the raw
// compose file, parse it, and answer the rejection of the PHP validator.
func U08ComposeUpdate(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form u08ComposeRequest
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if strings.TrimSpace(form.DockerComposeRaw) == "" {
		return u08Invalid("docker_compose_raw", "The Docker Compose Raw field is required.")
	}
	document, err := compose.ParseComposeDocument(form.DockerComposeRaw)
	if err != nil {
		return u08Invalid("docker_compose_raw", "Invalid YAML format: "+err.Error())
	}
	if servicesSection, ok := document.Root["services"].(map[string]any); !ok || len(servicesSection) == 0 {
		return u08Invalid("docker_compose_raw", `Docker Compose file must contain a "services" section`)
	}

	if err := model.Update(r.Context(), page.Service, db.Values{"docker_compose_raw": form.DockerComposeRaw}); err != nil {
		return web.Fail(fmt.Errorf("store the compose file of service %s: %w", page.Service.UUID, err))
	}
	page.Service.DockerComposeRaw = form.DockerComposeRaw
	if err := services.U08ParseService(r.Context(), page.Service); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Service saved.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "compose"))
}

// U08ComposeEscape answers POST .../service/{service}/compose/escape: store the
// label escaping setting of the editor and reparse the stack.
func U08ComposeEscape(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form struct {
		Escape string `json:"escape"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if err := model.Update(r.Context(), page.Service, db.Values{"is_container_label_escape_enabled": u08Bool(form.Escape)}); err != nil {
		return web.Fail(fmt.Errorf("store the label setting of service %s: %w", page.Service.UUID, err))
	}
	page.Service.IsContainerLabelEscapeEnabled = u08Bool(form.Escape)
	if err := services.U08ParseService(r.Context(), page.Service); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Compose settings saved.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "compose"))
}

// u08ServiceHeader is the small service prop of the editor and tab pages.
func u08ServiceHeader(service *models.Service) U08Service {
	serviceType := ""
	if service.ServiceType != nil {
		serviceType = *service.ServiceType
	}

	return U08Service{
		UUID:                   service.UUID,
		Name:                   service.Name,
		Description:            u08String(service.Description),
		ServiceType:            serviceType,
		ComposeParsingVersion:  service.ComposeParsingVersion,
		IsContainerLabelEscape: service.IsContainerLabelEscapeEnabled,
		Documentation:          u08Documentation(serviceType),
		CanUpdate:              true,
	}
}

func u08NameError(name string) string {
	if name == "" {
		return "The name field is required."
	}
	length := len([]rune(name))
	if length < 3 {
		return "The name must be at least 3 characters."
	}
	if length > 255 {
		return "The name may not be greater than 255 characters."
	}
	if !u08NamePattern.MatchString(name) {
		return "The name may only contain letters, numbers, spaces, and these characters: - _ . / @ & ( ) # , : +"
	}

	return ""
}

func u08EnvironmentHref(projectUUID, environmentUUID string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID
}

func u08Bool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes", "enabled":
		return true
	}

	return false
}

func u08NilString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}
