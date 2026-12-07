package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/domains"
)

// ApplicationPreview is a running preview of one pull request of an
// application.
type ApplicationPreview struct {
	ID                        int64                    `json:"id" db:"id"`
	UUID                      string                   `json:"uuid" db:"uuid"`
	PullRequestID             int32                    `json:"pull_request_id" db:"pull_request_id"`
	PullRequestHtmlURL        string                   `json:"pull_request_html_url" db:"pull_request_html_url"`
	PullRequestIssueCommentID *string                  `json:"pull_request_issue_comment_id" db:"pull_request_issue_comment_id"`
	FQDN                      *string                  `json:"fqdn" db:"fqdn"`
	Status                    string                   `json:"status" db:"status,default"`
	ApplicationID             int64                    `json:"application_id" db:"application_id"`
	CreatedAt                 *time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt                 *time.Time               `json:"updated_at" db:"updated_at"`
	GitType                   *string                  `json:"git_type" db:"git_type"`
	DockerComposeDomains      *string                  `json:"docker_compose_domains" db:"docker_compose_domains"`
	LastOnlineAt              time.Time                `json:"last_online_at" db:"last_online_at,default"`
	DeletedAt                 *time.Time               `json:"deleted_at" db:"deleted_at"`
	DockerRegistryImageTag    *string                  `json:"docker_registry_image_tag" db:"docker_registry_image_tag"`
	DomainDNSStatuses         *db.JSON[map[string]any] `json:"domain_dns_statuses" db:"domain_dns_statuses"`
	RestartCount              int32                    `json:"restart_count" db:"restart_count,default"`
	MaxRestartCount           int32                    `json:"max_restart_count" db:"max_restart_count,default"`
	RestartLimitReached       bool                     `json:"restart_limit_reached" db:"restart_limit_reached,default"`
	LastRestartAt             *time.Time               `json:"last_restart_at" db:"last_restart_at"`
	LastRestartType           *string                  `json:"last_restart_type" db:"last_restart_type"`
	DomainPortOverrides       *db.JSON[map[string]int] `json:"-" db:"domain_port_overrides"`
	KeepsProductionValues     bool                     `json:"keeps_production_values" db:"keeps_production_values,default"`
	IsSameRepository          bool                     `json:"is_same_repository" db:"is_same_repository,default"`

	Application *Application `json:"application,omitzero" model:"belongs_to"`
}

// Creating gives the preview the public id and applies the saving hook to the
// domains and online time that the PHP model sets on a create.
func (p *ApplicationPreview) Creating(_ context.Context) error {
	p.UUID = ensurePublicID(p.UUID)
	p.normalizeFQDN()
	if p.Status != "" {
		p.LastOnlineAt = time.Now().UTC()
	}

	return nil
}

// Updating refreshes last_online_at when the status changes and normalizes a
// written domain list into portless domains plus the port override map.
func (p *ApplicationPreview) Updating(_ context.Context, values db.Values) error {
	if status, ok := values["status"].(string); ok && status != p.Status {
		values["last_online_at"] = time.Now().UTC()
	}
	if raw, ok := values["fqdn"]; ok {
		value, _ := raw.(string)
		existing := map[string]int{}
		if p.DomainPortOverrides != nil {
			existing = p.DomainPortOverrides.V
		}
		normalized := domains.NormalizePortOverrides(value, existing)
		values["fqdn"] = normalized.FQDN
		if normalized.Overrides != nil {
			values["domain_port_overrides"] = db.NewJSON(normalized.Overrides)
		} else {
			values["domain_port_overrides"] = nil
		}
	}

	return nil
}

// normalizeFQDN stores the domains without ports and keeps the ports in the
// override map, as the PHP saving hook does.
func (p *ApplicationPreview) normalizeFQDN() {
	if p.FQDN == nil {
		return
	}
	if *p.FQDN == "" {
		p.FQDN = nil

		return
	}
	existing := map[string]int{}
	if p.DomainPortOverrides != nil {
		existing = p.DomainPortOverrides.V
	}
	normalized := domains.NormalizePortOverrides(*p.FQDN, existing)
	p.FQDN = normalized.FQDN
	if normalized.Overrides != nil {
		column := db.NewJSON(normalized.Overrides)
		p.DomainPortOverrides = &column
	} else {
		p.DomainPortOverrides = nil
	}
}

// M05PreviewsNewestFirst orders the previews of an application by pull request
// number, newest first, and keeps the PHP soft-delete filter that hides
// deleted previews.
func (ApplicationPreview) M05PreviewsNewestFirst(q *model.Builder[ApplicationPreview]) *model.Builder[ApplicationPreview] {
	return q.WhereNull("deleted_at").OrderByDesc("pull_request_id")
}

// Trashed reports whether the preview is soft-deleted.
func (p *ApplicationPreview) Trashed() bool {
	return p.DeletedAt != nil
}

// IsRunning reports whether the preview container runs.
func (p *ApplicationPreview) IsRunning() bool {
	return strings.HasPrefix(p.Status, "running")
}

// StoppedAfterRestartLimit reports whether Coolify stopped the preview
// container after it reached its restart limit.
func (p *ApplicationPreview) StoppedAfterRestartLimit() bool {
	return strings.HasPrefix(p.Status, "exited") && p.RestartLimitReached
}

// RestartLimitMaximum is the limit of the application, or of the preview when
// the application is not loaded.
func (p *ApplicationPreview) RestartLimitMaximum() int {
	if p.Application != nil {
		return int(p.Application.MaxRestartCount)
	}

	return int(p.MaxRestartCount)
}

// FindPreviewByApplicationAndPullID returns the preview of one pull request.
func FindPreviewByApplicationAndPullID(ctx context.Context, applicationID int64, pullRequestID int32) (*ApplicationPreview, error) {
	preview, err := model.Query[ApplicationPreview]().
		WhereEq("application_id", applicationID).
		WhereEq("pull_request_id", pullRequestID).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &preview, nil
}

// RecordSameRepository stores whether the pull request branch is in the
// application's repository, which decides whether the preview deploys the
// Compose file of its pull request.
func (p *ApplicationPreview) RecordSameRepository(ctx context.Context, sameRepository bool) error {
	if p.IsSameRepository == sameRepository {
		return nil
	}

	return model.Update(ctx, p, db.Values{"is_same_repository": sameRepository})
}
