package applications

// U-05: the preview deployments screen of App\Livewire\Project\Application\Previews
// and Preview\Form.

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
)

// u05PreviewDockerTag is ValidationPatterns::DOCKER_IMAGE_TAG_PATTERN, without
// the environment variable interpolation that a UI form does not need.
var u05PreviewDockerTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// u05PreviewsView is the preview deployments page.
type u05PreviewsView struct {
	IsGitBased          bool         `json:"isGitBased"`
	IsDockerImage       bool         `json:"isDockerImage"`
	IsCompose           bool         `json:"isCompose"`
	HasAdditionalServer bool         `json:"hasAdditionalServer"`
	ServerName          string       `json:"serverName"`
	PreviewTemplate     string       `json:"previewTemplate"`
	GeneratedTemplate   string       `json:"generatedTemplate"`
	Previews            []u05Preview `json:"previews"`
	CanUpdate           bool         `json:"canUpdate"`
	CanDeploy           bool         `json:"canDeploy"`
	CanDelete           bool         `json:"canDelete"`
}

// u05Preview is one configured preview.
type u05Preview struct {
	ID                int64    `json:"id"`
	PullRequestID     int32    `json:"pullRequestId"`
	PullRequestURL    string   `json:"pullRequestUrl"`
	Domains           []string `json:"domains"`
	Status            string   `json:"status"`
	StatusLabel       string   `json:"statusLabel"`
	StatusType        string   `json:"statusType"`
	DockerTag         string   `json:"dockerTag"`
	IsStopped         bool     `json:"isStopped"`
	DeploymentsHref   string   `json:"deploymentsHref"`
	DockerTagEditable bool     `json:"dockerTagEditable"`
}

// U05Previews answers GET .../application/{application}/preview-deployments.
func U05Previews(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	previews, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", page.Application.ID).
		WhereNull("deleted_at").
		OrderByDesc("pull_request_id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the previews of application %d: %w", page.Application.ID, err))
	}
	canUpdate, err := u05Allows(r, page, "update")
	if err != nil {
		return web.Fail(err)
	}
	canDeploy, err := u05Allows(r, page, "deploy")
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := u05Allows(r, page, "delete")
	if err != nil {
		return web.Fail(err)
	}

	rows := make([]u05Preview, 0, len(previews))
	for index := range previews {
		rows = append(rows, u05PreviewOf(&previews[index], page, canUpdate))
	}
	view := u05PreviewsView{
		IsGitBased:      page.Application.GitBased(),
		IsDockerImage:   page.Application.BuildPack == models.BuildPackDockerImage,
		IsCompose:       page.Application.BuildPack == models.BuildPackDockerCompose,
		PreviewTemplate: page.Application.PreviewURLTemplate,
		Previews:        rows,
		CanUpdate:       canUpdate,
		CanDeploy:       canDeploy,
		CanDelete:       canDelete,
	}
	if page.Server != nil {
		view.ServerName = page.Server.Name
	}
	additional, err := page.Application.AdditionalServerRecords(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	view.HasAdditionalServer = len(additional) > 0
	view.GeneratedTemplate = u05GeneratedTemplate(page.Application, page.Application.PreviewURLTemplate)

	return inertia.Render("Project/Application/Previews", inertia.Props{
		"screen":   page.Screen,
		"previews": view,
		"settings": u05PreviewSettingsOf(page.Application),
	})
}

// u05PreviewSettings is the two switches of the preview settings section.
type u05PreviewSettings struct {
	IsPreviewDeploymentsEnabled bool `json:"isPreviewDeploymentsEnabled"`
	IsPrDeploymentsPublic       bool `json:"isPrDeploymentsPublic"`
}

func u05PreviewSettingsOf(application *models.Application) u05PreviewSettings {
	if application.Settings == nil {
		return u05PreviewSettings{}
	}

	return u05PreviewSettings{
		IsPreviewDeploymentsEnabled: application.Settings.IsPreviewDeploymentsEnabled,
		IsPrDeploymentsPublic:       application.Settings.IsPrDeploymentsPublicEnabled,
	}
}

// u05PreviewOf is one preview row.
func u05PreviewOf(preview *models.ApplicationPreview, page *u05Page, canUpdate bool) u05Preview {
	status := strings.TrimSpace(preview.Status)
	stopped := strings.HasPrefix(status, "exited")
	label, kind := status, "neutral"
	switch {
	case status == "":
		label, kind = "Not deployed", "neutral"
	case strings.HasPrefix(status, "running"):
		if strings.Contains(status, "unhealthy") {
			label, kind = status, "warning"
		} else {
			label, kind = status, "success"
		}
	case stopped:
		label, kind = status, "warning"
	}
	dockerTag := ""
	if preview.DockerRegistryImageTag != nil {
		dockerTag = *preview.DockerRegistryImageTag
	}

	return u05Preview{
		ID:                preview.ID,
		PullRequestID:     preview.PullRequestID,
		PullRequestURL:    preview.PullRequestHtmlURL,
		Domains:           u04Domains(&models.Application{FQDN: preview.FQDN}),
		Status:            status,
		StatusLabel:       label,
		StatusType:        kind,
		DockerTag:         dockerTag,
		IsStopped:         stopped,
		DeploymentsHref:   page.Base() + "/deployment?pull_request_id=" + strconv.Itoa(int(preview.PullRequestID)),
		DockerTagEditable: canUpdate && page.Application.BuildPack == models.BuildPackDockerImage,
	}
}

// u05GeneratedTemplate substitutes the application domain into a preview URL
// template, as Preview\Form::generateRealUrl does.
func u05GeneratedTemplate(application *models.Application, template string) string {
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" || !strings.Contains(template, "{{domain}}") {
		return template
	}
	source := strings.TrimSpace(strings.Split(*application.FQDN, ",")[0])
	parsed, err := url.Parse(source)
	if err != nil || parsed.Hostname() == "" {
		return template
	}

	return strings.ReplaceAll(template, "{{domain}}", parsed.Hostname())
}

// U05PreviewsSettings answers POST .../preview-deployments/settings.
func U05PreviewsSettings(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		IsPreviewDeploymentsEnabled string `json:"is_preview_deployments_enabled"`
		IsPrDeploymentsPublic       string `json:"is_pr_deployments_public_enabled"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	values := db.Values{
		"is_preview_deployments_enabled":   u05Bool(form.IsPreviewDeploymentsEnabled),
		"is_pr_deployments_public_enabled": u05Bool(form.IsPrDeploymentsPublic),
	}
	if err := u04UpdateSettings(r, page.Application, values); err != nil {
		return web.Fail(err)
	}
	u04FlashToast(r, "success", "Settings saved.")

	return web.Back()
}

// U05PreviewsToggle answers POST .../preview-deployments/toggle.
func U05PreviewsToggle(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	if page.Application.Settings == nil {
		return web.Fail(fmt.Errorf("application %d has no settings row", page.Application.ID))
	}
	enabled := !page.Application.Settings.IsPreviewDeploymentsEnabled
	if err := u04UpdateSettings(r, page.Application, db.Values{"is_preview_deployments_enabled": enabled}); err != nil {
		return web.Fail(err)
	}
	if enabled {
		u04FlashToast(r, "success", "Preview deployments enabled.")
	} else {
		u04FlashToast(r, "success", "Preview deployments disabled.")
	}

	return web.Back()
}

// U05PreviewsTemplate answers POST .../preview-deployments/template.
func U05PreviewsTemplate(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		PreviewURLTemplate string `json:"preview_url_template"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	template := strings.ReplaceAll(strings.TrimSpace(form.PreviewURLTemplate), " ", "")
	if template == "" {
		return web.Invalid("preview_url_template", "The preview url template field is required.")
	}
	if err := model.Update(r, page.Application, db.Values{"preview_url_template": template}); err != nil {
		return web.Fail(fmt.Errorf("save the preview template of application %d: %w", page.Application.ID, err))
	}
	u04FlashToast(r, "success", "Preview url template updated.")

	return web.Back()
}

// U05PreviewsTemplateReset answers POST .../preview-deployments/template/reset.
func U05PreviewsTemplateReset(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	if err := model.Update(r, page.Application, db.Values{"preview_url_template": "{{pr_id}}.{{domain}}"}); err != nil {
		return web.Fail(fmt.Errorf("reset the preview template of application %d: %w", page.Application.ID, err))
	}
	u04FlashToast(r, "success", "Preview url template updated.")

	return web.Back()
}

// U05PreviewTag answers POST .../preview-deployments/{pull_request_id}/tag: the
// image tag of a Docker Image preview.
func U05PreviewTag(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	preview, failure := u05PreviewOfRoute(r, page)
	if failure != nil {
		return failure
	}
	var form struct {
		DockerRegistryImageTag string `json:"docker_registry_image_tag"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	tag := strings.TrimSpace(form.DockerRegistryImageTag)
	if tag != "" && !u05PreviewDockerTag.MatchString(tag) {
		return web.Invalid("docker_registry_image_tag", "The docker tag format is invalid.")
	}
	if err := model.Update(r, preview, db.Values{"docker_registry_image_tag": u04Blank(tag)}); err != nil {
		return web.Fail(fmt.Errorf("save the image tag of preview %d: %w", preview.PullRequestID, err))
	}
	u05AuditPreview(r, page, "ui.application.preview_updated", preview.PullRequestID, []string{"docker_registry_image_tag"})
	u04FlashToast(r, "success", "Preview saved. Do not forget to redeploy the preview to apply the changes.")

	return web.Back()
}

// U05PreviewDeploy answers POST .../preview-deployments/{pull_request_id}/deploy.
func U05PreviewDeploy(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	preview, failure := u05PreviewOfRoute(r, page)
	if failure != nil {
		return failure
	}
	var form struct {
		ForceRebuild string `json:"force_rebuild"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	force := u05Bool(form.ForceRebuild)

	var tag *string
	if page.Application.BuildPack == models.BuildPackDockerImage {
		tag = preview.DockerRegistryImageTag
	}

	return u05DeployPreview(r, page, preview, force, tag)
}

// U05PreviewManual answers POST .../preview-deployments/manual: create a Docker
// Image preview from a pull request number and an image tag, then deploy it.
func U05PreviewManual(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		PullRequestID          string `json:"pull_request_id"`
		DockerRegistryImageTag string `json:"docker_registry_image_tag"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	pullRequestID := u05PullRequestID(form.PullRequestID)
	tag := strings.TrimSpace(form.DockerRegistryImageTag)
	if page.Application.BuildPack != models.BuildPackDockerImage {
		u04FlashToast(r, "error", "Manual Docker Image previews are only available for Docker Image applications.")

		return web.Back()
	}
	if pullRequestID == nil {
		u04FlashToast(r, "error", "Both pull request id and docker tag are required.")

		return web.Back()
	}
	if tag == "" {
		u04FlashToast(r, "error", "Both pull request id and docker tag are required.")

		return web.Back()
	}
	if !u05PreviewDockerTag.MatchString(tag) {
		return web.Invalid("docker_registry_image_tag", "The docker tag format is invalid.")
	}

	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", page.Application.ID).
		WhereEq("pull_request_id", *pullRequestID).
		WhereNull("deleted_at").
		First(r)
	if u05ErrNotFound(err) {
		preview = models.ApplicationPreview{
			ApplicationID:          page.Application.ID,
			PullRequestID:          *pullRequestID,
			PullRequestHtmlURL:     "",
			DockerRegistryImageTag: &tag,
		}
		if err := model.Create(r, &preview); err != nil {
			return web.Fail(fmt.Errorf("create preview %d of application %d: %w", *pullRequestID, page.Application.ID, err))
		}
		u05AuditPreview(r, page, "ui.application.preview_created", *pullRequestID, nil)
	} else if err != nil {
		return web.Fail(fmt.Errorf("load preview %d: %w", *pullRequestID, err))
	} else if err := u05SavePreviewTag(r, page, &preview, tag); err != nil {
		return web.Fail(err)
	}
	if err := u05GeneratePreviewFQDN(r, page.Application, &preview); err != nil {
		return web.Fail(err)
	}

	return u05DeployPreview(r, page, &preview, false, &tag)
}

// u05DeployPreview queues a deployment of one preview and opens its logs.
func u05DeployPreview(r *web.Request, page *u05Page, preview *models.ApplicationPreview, force bool, tag *string) *web.Response {
	deploymentUUID, err := u05NewID()
	if err != nil {
		return web.Fail(err)
	}
	result, err := u05QueueDeployment(r.Context(), page.Application, u05QueueOptions{
		DeploymentUUID:    deploymentUUID,
		PullRequestID:     preview.PullRequestID,
		ForceRebuild:      force,
		GitType:           preview.GitType,
		DockerRegistryTag: tag,
	})
	if err != nil {
		return web.Fail(err)
	}
	switch {
	case result == "queue_full":
		u04FlashToast(r, "error", "Deployment queue full")

		return web.Back()
	case strings.HasPrefix(result, "skipped:"):
		u04FlashToast(r, "success", "Deployment skipped")

		return web.Back()
	}

	return web.Redirect(page.DeploymentHref(deploymentUUID))
}

// U05PreviewStop answers POST .../preview-deployments/{pull_request_id}/stop.
func U05PreviewStop(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	preview, failure := u05PreviewOfRoute(r, page)
	if failure != nil {
		return failure
	}
	if page.Server != nil && page.Server.IsFunctional() {
		if err := u05StopPreviewContainers(r, page, preview.PullRequestID); err != nil {
			u04FlashToast(r, "error", "The preview could not be stopped on its server.")
		}
	}
	if err := model.Update(r, preview, db.Values{"status": "exited"}); err != nil {
		return web.Fail(fmt.Errorf("stop preview %d: %w", preview.PullRequestID, err))
	}
	audit.Log(r, "ui.application.preview_stopped", map[string]any{
		"team_id":          page.Project.TeamID,
		"application_uuid": page.Application.UUID,
		"application_name": page.Application.Name,
		"pull_request_id":  preview.PullRequestID,
	}, "")
	u04FlashToast(r, "success", "Preview Deployment stopped.")

	return web.Back()
}

// u05StopPreviewContainers stops and removes the containers of one preview.
func u05StopPreviewContainers(r *web.Request, page *u05Page, pullRequestID int32) error {
	server := page.Server
	if server == nil {
		return nil
	}
	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return err
	}
	runner := ssh.NewRunner(ssh.DefaultOptions())
	labels := []string{fmt.Sprintf("label=coolify.pullRequestId=%d", pullRequestID)}
	output, err := runner.Run(r.Context(), target, docker.DockerPsByOwnerCommands("application", page.Application.UUID, labels, "{{json .}}", true, nil), ssh.RunOptions{})
	if err != nil {
		return fmt.Errorf("list the containers of preview %d: %w", pullRequestID, err)
	}
	names := []string{}
	for _, container := range docker.ParseContainerJSONLines(output.Stdout) {
		name, _ := container["Names"].(string)
		if name != "" {
			names = append(names, strings.TrimPrefix(name, "/"))
		}
	}
	if len(names) == 0 {
		return nil
	}
	for _, name := range names {
		quoted := docker.EscapeShellValue(name)
		grace := 30
		if page.Application.Settings != nil {
			grace = page.Application.Settings.StopGracePeriodSeconds()
		}
		lines := []string{
			docker.DockerStopCommand(grace, quoted, u05DockerVersion(server)),
			"docker rm -f " + quoted,
		}
		if _, err := runner.Run(r.Context(), target, lines, ssh.RunOptions{}); err != nil {
			return fmt.Errorf("stop the container %s of preview %d: %w", name, pullRequestID, err)
		}
	}

	return nil
}

// U05PreviewDelete answers POST .../preview-deployments/{pull_request_id}/delete.
func U05PreviewDelete(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDelete(r, page); failure != nil {
		return failure
	}
	preview, failure := u05PreviewOfRoute(r, page)
	if failure != nil {
		return failure
	}
	now := time.Now().UTC()
	if err := model.Update(r, preview, db.Values{"deleted_at": now}); err != nil {
		return web.Fail(fmt.Errorf("delete preview %d: %w", preview.PullRequestID, err))
	}
	u05AuditPreview(r, page, "ui.application.preview_deleted", preview.PullRequestID, nil)
	options := jobs.DefaultDeleteResourceOptions()
	if _, err := queue.Dispatch(r, jobs.DeleteResource{
		Kind:    "application-preview",
		ID:      preview.ID,
		Options: &options,
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the delete of preview %d: %w", preview.PullRequestID, err))
	}
	u04FlashToast(r, "success", "Preview deletion started. It may take a few moments to complete.")

	return web.Back()
}

// u05PreviewOfRoute loads the preview of a pull request of the application.
func u05PreviewOfRoute(r *web.Request, page *u05Page) (*models.ApplicationPreview, *web.Response) {
	pullRequestID := u05PullRequestID(r.PathValue("pull_request_id"))
	if pullRequestID == nil {
		return nil, web.Abort(404)
	}
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", page.Application.ID).
		WhereEq("pull_request_id", *pullRequestID).
		WhereNull("deleted_at").
		First(r)
	if u05ErrNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load preview %d: %w", *pullRequestID, err))
	}

	return &preview, nil
}

// u05SavePreviewTag writes a new image tag when it changed.
func u05SavePreviewTag(r *web.Request, page *u05Page, preview *models.ApplicationPreview, tag string) error {
	if preview.DockerRegistryImageTag != nil && *preview.DockerRegistryImageTag == tag {
		return nil
	}
	if err := model.Update(r, preview, db.Values{"docker_registry_image_tag": tag}); err != nil {
		return fmt.Errorf("save the image tag of preview %d: %w", preview.PullRequestID, err)
	}
	preview.DockerRegistryImageTag = &tag
	u05AuditPreview(r, page, "ui.application.preview_updated", preview.PullRequestID, []string{"docker_registry_image_tag"})

	return nil
}

// u05GeneratePreviewFQDN is generate_preview_fqdn() for a preview of this page:
// the application domain rewritten with the preview URL template.
func u05GeneratePreviewFQDN(r *web.Request, application *models.Application, preview *models.ApplicationPreview) error {
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" {
		return nil
	}
	source := strings.TrimSpace(strings.Split(*application.FQDN, ",")[0])
	parsed, err := url.Parse(source)
	if err != nil || parsed.Hostname() == "" {
		return nil
	}
	scheme := parsed.Scheme
	path := parsed.Path
	if path == "/" {
		path = ""
	}
	random, err := u05NewID()
	if err != nil {
		return err
	}
	generated := application.PreviewURLTemplate
	generated = strings.ReplaceAll(generated, "{{random}}", random)
	generated = strings.ReplaceAll(generated, "{{domain}}", parsed.Hostname())
	generated = strings.ReplaceAll(generated, "{{pr_id}}", strconv.Itoa(int(preview.PullRequestID)))
	if index := strings.Index(generated, "://"); index > 0 {
		lower := strings.ToLower(generated[:index])
		if lower == "http" || lower == "https" {
			scheme = lower
			generated = generated[index+3:]
		}
	}
	fqdn := scheme + "://" + generated + path
	if err := model.Update(r, preview, db.Values{"fqdn": fqdn}); err != nil {
		return fmt.Errorf("generate the domain of preview %d: %w", preview.PullRequestID, err)
	}
	preview.FQDN = &fqdn

	return nil
}

// u05AuditPreview writes the audit event of a preview action.
func u05AuditPreview(r *web.Request, page *u05Page, event string, pullRequestID int32, changed []string) {
	metadata := map[string]any{
		"team_id":          page.Project.TeamID,
		"application_uuid": page.Application.UUID,
		"application_name": page.Application.Name,
		"pull_request_id":  pullRequestID,
	}
	if len(changed) > 0 {
		metadata["changed_fields"] = changed
	}
	audit.Log(r, event, metadata, "")
}

// u05DockerVersion is the Docker version that the stop command adapts to.
func u05DockerVersion(server *models.Server) *string {
	if server == nil || server.Settings == nil {
		return nil
	}

	return server.Settings.DockerVersion
}

// u05Bool reads a checkbox or a listbox value.
func u05Bool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes", "public (fork prs allowed)":
		return true
	}

	return false
}
