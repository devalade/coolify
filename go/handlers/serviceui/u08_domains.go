package serviceui

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/internal/domains"
	"app/models"
	"app/policies"
)

// U08DomainRow is one domain of one application container.
type U08DomainRow struct {
	URL             string `json:"url"`
	Host            string `json:"host"`
	Port            string `json:"port"`
	Path            string `json:"path"`
	Application     string `json:"application"`
	ApplicationUUID string `json:"applicationUuid"`
	Noindex         bool   `json:"noindex"`
	ForceHTTPS      bool   `json:"forceHttps"`
	Permanent       bool   `json:"permanentRedirect"`
	Redirect        string `json:"redirect"`
}

// U08DomainsProps are the props of the domains screen of a service.
type U08DomainsProps struct {
	Project      U08Project     `json:"project"`
	Environment  U08Environment `json:"environment"`
	Service      U08Service     `json:"service"`
	Rows         []U08DomainRow `json:"rows"`
	Applications []U08Part      `json:"applications"`
}

// U08Domains answers GET .../service/{service}/domains: every domain of every
// application container of the stack.
func U08Domains(r *web.Request) *web.Response {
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

	rows := []U08DomainRow{}
	applicationParts := []U08Part{}
	for index := range applications {
		application := &applications[index]
		parts := u08PartViews(page.Project, page.Environment, page.Service, []models.ServiceApplication{*application}, nil)
		applicationParts = append(applicationParts, parts[0])
		noindex := map[string]bool{}
		if application.NoindexDomains != nil {
			for _, domain := range application.NoindexDomains.V {
				noindex[domain] = true
			}
		}
		for _, raw := range application.FQDNs() {
			parts := domains.SplitDomainURL(raw)
			rows = append(rows, U08DomainRow{
				URL:             raw,
				Host:            parts.Host,
				Port:            parts.Port,
				Path:            parts.Path,
				Application:     u08PartDisplayName(application.HumanName, application.Name),
				ApplicationUUID: application.UUID,
				Noindex:         noindex[raw],
				ForceHTTPS:      application.IsForceHTTPSEnabled,
				Permanent:       application.IsPermanentRedirectEnabled,
				Redirect:        u08Redirect(application.Redirect),
			})
		}
	}

	return inertia.Render("Service/Domains", inertia.Props{
		"project":      u08ProjectView(page.Project),
		"environment":  u08EnvironmentView(page.Environment),
		"service":      service,
		"rows":         rows,
		"applications": applicationParts,
	})
}

// U08DomainAdd answers POST .../service/{service}/domains: append a domain to
// one application and rewrite its compose variables.
func U08DomainAdd(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form struct {
		Application string `json:"application"`
		Domain      string `json:"domain"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	domain := strings.TrimSpace(form.Domain)
	if domain == "" {
		return u08Invalid("domain", "The domain field is required.")
	}
	if errors := domains.ValidateApplicationDomains(domain); len(errors) > 0 {
		return u08Invalid("domain", errors[0])
	}
	normalized := domains.NormalizeApplicationDomains(domain)
	if normalized == nil || strings.TrimSpace(*normalized) == "" {
		return u08Invalid("domain", "Please enter a valid domain URL.")
	}

	application, failure := u08ApplicationOf(r, page, form.Application, "application")
	if failure != nil {
		return failure
	}
	current := application.FQDNs()
	for _, existing := range current {
		if domains.ConflictKey(existing) == domains.ConflictKey(*normalized) {
			return u08Invalid("domain", "Domain "+*normalized+" is already configured for this service.")
		}
	}
	updated := append(current, domains.ApplicationDomainList(*normalized)...)
	if err := u08SaveDomains(r, page, application, updated); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Domain added.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "domains"))
}

// U08DomainRemove answers POST .../service/{service}/domains/remove: drop one
// domain from one application.
func U08DomainRemove(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form struct {
		Application string `json:"application"`
		Domain      string `json:"domain"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	application, failure := u08ApplicationOf(r, page, form.Application, "application")
	if failure != nil {
		return failure
	}
	domain := strings.TrimSpace(form.Domain)
	updated := []string{}
	removed := false
	for _, existing := range application.FQDNs() {
		if existing == domain {
			removed = true

			continue
		}
		updated = append(updated, existing)
	}
	if !removed {
		u08FlashToast(r, "error", "That domain is not configured on this container.")

		return web.Back()
	}
	if err := u08SaveDomains(r, page, application, updated); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Domain removed.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "domains"))
}

// U08DomainToggle answers POST .../service/{service}/domains/toggle: change the
// indexing, redirect, HTTPS, or permanent redirect setting of one domain.
func U08DomainToggle(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form struct {
		Application string `json:"application"`
		Domain      string `json:"domain"`
		Field       string `json:"field"`
		Value       string `json:"value"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	application, failure := u08ApplicationOf(r, page, form.Application, "application")
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateServiceApplication(application)); err != nil {
		return web.Fail(err)
	}
	domain := strings.TrimSpace(form.Domain)

	switch form.Field {
	case "noindex":
		noindex := map[string]bool{}
		if application.NoindexDomains != nil {
			for _, item := range application.NoindexDomains.V {
				noindex[item] = true
			}
		}
		if u08Bool(form.Value) {
			noindex[domain] = true
		} else {
			delete(noindex, domain)
		}
		keys := make([]string, 0, len(noindex))
		for key := range noindex {
			keys = append(keys, key)
		}
		values := db.Values{"noindex_domains": db.NewJSON(keys)}
		if err := model.Update(r.Context(), application, values); err != nil {
			return web.Fail(fmt.Errorf("store the indexing of %s: %w", domain, err))
		}
	case "force_https":
		if err := model.Update(r.Context(), application, db.Values{"is_force_https_enabled": u08Bool(form.Value)}); err != nil {
			return web.Fail(fmt.Errorf("store the HTTPS redirect of %s: %w", domain, err))
		}
	case "permanent":
		if err := model.Update(r.Context(), application, db.Values{"is_permanent_redirect_enabled": u08Bool(form.Value)}); err != nil {
			return web.Fail(fmt.Errorf("store the redirect type of %s: %w", domain, err))
		}
	case "redirect":
		redirect := u08Redirect(form.Value)
		if err := model.Update(r.Context(), application, db.Values{"redirect": redirect}); err != nil {
			return web.Fail(fmt.Errorf("store the www redirect of %s: %w", domain, err))
		}
	default:
		return u08Invalid("field", "Unknown domain setting.")
	}

	if err := services.U08ParseService(r.Context(), page.Service); err != nil {
		return web.Fail(err)
	}
	u08FlashToast(r, "success", "Domain setting saved.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "domains"))
}

// u08SaveDomains stores the domain list of an application and reparses the
// stack so the generated compose and its SERVICE_URL_ variables follow.
func u08SaveDomains(r *web.Request, page *u08Page, application *models.ServiceApplication, list []string) error {
	var fqdn *string
	if len(list) > 0 {
		joined := strings.Join(list, ",")
		fqdn = &joined
	}
	if err := services.U08SetApplicationDomain(r.Context(), page.Service, application, fqdn); err != nil {
		return err
	}

	return services.U08ParseService(r.Context(), page.Service)
}

// u08ApplicationOf loads one application of the service from a form uuid.
func u08ApplicationOf(r *web.Request, page *u08Page, uuid, field string) (*models.ServiceApplication, *web.Response) {
	application, _, err := u08FindPart(r, page.Service, uuid)
	if err != nil {
		return nil, web.Fail(err)
	}
	if application == nil {
		return nil, u08Invalid(field, "Select a service application.")
	}
	if err := auth.Authorize(r.Context(), policies.UpdateServiceApplication(application)); err != nil {
		return nil, web.Fail(err)
	}

	return application, nil
}

func u08Redirect(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "www", "non-www":
		return strings.ToLower(strings.TrimSpace(value))
	}

	return "both"
}
