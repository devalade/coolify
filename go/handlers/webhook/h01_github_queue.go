package webhook

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/domains"
	"app/models"
	"app/services"
)

// h01Cloud reports whether this instance bills its teams (isCloud()).
func h01Cloud(r *web.Request) bool {
	if r == nil {
		return false
	}

	return services.From(r).Billing.IsCloud()
}

// h01AuditQueued records a deployment that the GitHub webhook queued.
func h01AuditQueued(r *web.Request, mode string, application *models.Application, deploymentUUID string, commit *string, attrs map[string]any) {
	context := map[string]any{
		"provider":         "github",
		"mode":             mode,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"deployment_uuid":  deploymentUUID,
	}
	for key, value := range attrs {
		context[key] = value
	}
	if application.Environment != nil && application.Environment.Project != nil {
		context["team_id"] = application.Environment.Project.TeamID
	}
	if commit != nil {
		context["commit"] = *commit
	}

	audit.LogRequest(r, "webhook.deployment.queued", context, models.AuditLevelInfo)
}

// h01AuditApplicationFailure records a refused delivery of one application.
func h01AuditApplicationFailure(r *web.Request, reason string, application *models.Application, repository *string, mode string) {
	attrs := map[string]any{
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"mode":             mode,
	}
	if repository != nil {
		attrs["repository"] = *repository
	}
	if application.Environment != nil && application.Environment.Project != nil {
		attrs["team_id"] = application.Environment.Project.TeamID
	}

	audit.LogWebhookFailure(r, "github", reason, attrs)
}

// h01FindOrCreatePreview returns the preview of the pull request, creating it
// with its generated domain when it does not exist yet.
func h01FindOrCreatePreview(ctx context.Context, application *models.Application, pullRequest h01PullRequest, sameRepository bool) (*models.ApplicationPreview, error) {
	preview, err := h02FindPreview(ctx, application.ID, pullRequest.ID)
	if err != nil {
		return nil, err
	}
	if preview != nil {
		if err := preview.RecordSameRepository(ctx, sameRepository); err != nil {
			return nil, err
		}

		return preview, nil
	}

	gitType := "github"
	preview = &models.ApplicationPreview{
		ApplicationID:         application.ID,
		PullRequestID:         pullRequest.ID,
		GitType:               &gitType,
		IsSameRepository:      sameRepository,
		KeepsProductionValues: false,
	}
	if pullRequest.HTMLURL != nil {
		preview.PullRequestHtmlURL = *pullRequest.HTMLURL
	}
	if application.BuildPack == models.BuildPackDockerCompose {
		preview.DockerComposeDomains = application.DockerComposeDomains
	} else {
		h01GeneratePreviewFQDN(application, preview)
	}

	if err := model.Create(ctx, preview); err != nil {
		return nil, fmt.Errorf("create the preview of application %d: %w", application.ID, err)
	}

	return preview, nil
}

// h01GeneratePreviewFQDN fills the preview domain from the application domain
// and the preview URL template, as generatedPreviewDomain does.
func h01GeneratePreviewFQDN(application *models.Application, preview *models.ApplicationPreview) {
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" {
		return
	}

	source := strings.Split(*application.FQDN, ",")[0]
	parsed, err := url.Parse(strings.TrimSpace(source))
	if err != nil || parsed.Hostname() == "" {
		return
	}
	scheme := parsed.Scheme
	path := parsed.Path
	if path == "/" {
		path = ""
	}

	host := parsed.Hostname()
	generated := application.PreviewURLTemplate
	generated = strings.ReplaceAll(generated, "{{random}}", h02PublicID())
	generated = strings.ReplaceAll(generated, "{{domain}}", host)
	generated = strings.ReplaceAll(generated, "{{pr_id}}", strconv.Itoa(int(preview.PullRequestID)))
	if index := strings.Index(generated, "://"); index > 0 {
		lower := strings.ToLower(generated[:index])
		if lower == "http" || lower == "https" {
			scheme = lower
			generated = generated[index+3:]
		}
	}

	fqdn := scheme + "://" + generated + path
	preview.FQDN = &fqdn

	port := parsed.Port()
	if port == "" && application.DomainPortOverrides != nil {
		if value, ok := application.DomainPortOverrides.V[domains.WithoutPort(source)]; ok {
			port = strconv.Itoa(value)
		}
	}
	if port != "" {
		if number, err := strconv.Atoi(port); err == nil {
			overrides := map[string]int{domains.WithoutPort(fqdn): number}
			column := db.NewJSON(overrides)
			preview.DomainPortOverrides = &column
		}
	}
}
