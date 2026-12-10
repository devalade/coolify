package deploy

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// a09GeneratePreviewFQDN is generate_preview_fqdn() for a Docker Image preview
// that the deploy endpoint opens: the application domain rewritten with the
// preview URL template.
func a09GeneratePreviewFQDN(r *web.Request, application *models.Application, preview *models.ApplicationPreview) error {
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" {
		return nil
	}

	source := strings.Split(*application.FQDN, ",")[0]
	parsed, err := url.Parse(strings.TrimSpace(source))
	if err != nil || parsed.Hostname() == "" {
		return nil
	}
	scheme := parsed.Scheme
	path := parsed.Path
	if path == "/" {
		path = ""
	}

	generated := application.PreviewURLTemplate
	generated = strings.ReplaceAll(generated, "{{random}}", A09PublicID())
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

	return nil
}
