package instancesettings

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/dns"
	"app/internal/domains"
	"app/models"
)

var u20DevHelperVersionPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// u20GeneralRequest is the general settings form.
type u20GeneralRequest struct {
	FQDN                         *string `json:"fqdn"`
	IsDashboardForceHTTPSEnabled bool    `json:"isDashboardForceHttpsEnabled"`
	InstanceName                 *string `json:"instanceName"`
	PublicIPv4                   *string `json:"publicIpv4"`
	PublicIPv6                   *string `json:"publicIpv6"`
	InstanceTimezone             string  `json:"instanceTimezone"`
	DevHelperVersion             *string `json:"devHelperVersion"`
	ForceSaveDomains             bool    `json:"forceSaveDomains"`
}

// u20CheckDNS asks whether the instance domain points at the localhost
// server. The tests replace it to stay off the network.
var u20CheckDNS = func(ctx context.Context, fqdn string, server *models.Server) (bool, error) {
	results, err := dns.CheckDomainDNS(ctx, map[string]string{"fqdn": fqdn}, server, nil, false, 5)
	if err != nil {
		return false, err
	}
	status := results["fqdn"].Status

	return status == "ok" || status == "skipped", nil
}

// u20DetectPublicIPs asks ifconfig.io for the public addresses of this host,
// as detect_public_ips() does. The tests replace it.
var u20DetectPublicIPs = func(ctx context.Context) map[string]string {
	detected := map[string]string{}
	for _, family := range []struct {
		column string
		flag   string
		v4     bool
	}{{"public_ipv4", "-4s", true}, {"public_ipv6", "-6s", false}} {
		output, err := exec.CommandContext(ctx, "curl", family.flag, "--max-time", "10", "https://ifconfig.io").Output()
		if err != nil {
			continue
		}
		address := strings.TrimSpace(string(output))
		parsed := net.ParseIP(address)
		if parsed == nil || family.v4 != (parsed.To4() != nil) {
			continue
		}
		detected[family.column] = address
	}

	return detected
}

// U20General answers GET /settings.
func U20General(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}

	return u20RenderGeneral(r, page.settings, nil)
}

func u20RenderGeneral(r *web.Request, settings *models.InstanceSettings, extra inertia.Props) *web.Response {
	props := inertia.Props{
		"settings": map[string]any{
			"fqdn":                         u20Text(settings.FQDN),
			"isDashboardForceHttpsEnabled": settings.IsDashboardForceHTTPSEnabled,
			"instanceName":                 u20Text(settings.InstanceName),
			"publicIpv4":                   u20Text(settings.PublicIpv4),
			"publicIpv6":                   u20Text(settings.PublicIpv6),
			"instanceTimezone":             settings.InstanceTimezone,
			"devHelperVersion":             u20Text(settings.DevHelperVersion),
		},
		"timezones":     u20Timezones,
		"isDev":         config.From(r).App.Env == "local",
		"helperVersion": settings.HelperVersion,
	}
	for key, value := range extra {
		props[key] = value
	}

	return inertia.Render("Settings/General", props)
}

// U20UpdateGeneral answers PATCH /settings.
func U20UpdateGeneral(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u20GeneralRequest]()
	if err != nil {
		return web.Fail(err)
	}

	fqdn := strings.TrimSpace(u20Text(form.FQDN))
	var invalid validation.Errors
	switch {
	case utf8.RuneCountInString(fqdn) > 255:
		invalid.Add("fqdn", "URL must not exceed 255 characters.")
	case fqdn != "" && !u20ValidURL(fqdn):
		invalid.Add("fqdn", "Invalid instance URL.")
	}
	if name := u20Text(form.InstanceName); utf8.RuneCountInString(name) > 255 {
		invalid.Add("instanceName", "The instance name may not be greater than 255 characters.")
	}
	if ip := u20Text(form.PublicIPv4); ip != "" && !u20IsIPv4(ip) {
		invalid.Add("publicIpv4", "The public ipv4 field must be a valid IPv4 address.")
	}
	if ip := u20Text(form.PublicIPv6); ip != "" && !u20IsIPv6(ip) {
		invalid.Add("publicIpv6", "The public ipv6 field must be a valid IPv6 address.")
	}
	timezone := strings.TrimSpace(form.InstanceTimezone)
	if timezone == "" {
		invalid.Add("instanceTimezone", "The instance timezone field is required.")
	} else if !slices.Contains(u20Timezones, timezone) {
		invalid.Add("instanceTimezone", "Invalid timezone.")
	}
	devHelper := u20Text(form.DevHelperVersion)
	if devHelper != "" && !u20DevHelperVersionPattern.MatchString(devHelper) {
		invalid.Add("devHelperVersion", "Dev helper version must match Docker tag format (alphanumeric, _, ., -; first char cannot be . or -).")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if fqdn != "" && !form.ForceSaveDomains {
		conflicts, err := u20InstanceDomainConflicts(r, fqdn)
		if err != nil {
			return web.Fail(err)
		}
		if len(conflicts) > 0 {
			inertia.Flash(r, "domainConflicts", conflicts)

			return web.Back()
		}
	}

	dnsFailed := false
	if page.settings.IsDNSValidationEnabled && fqdn != "" {
		server, err := model.Find[models.Server](r, models.LocalhostServerID)
		if err == nil {
			ok, checkErr := u20CheckDNS(r, fqdn, &server)
			dnsFailed = checkErr != nil || !ok
		}
	}

	settings := page.settings
	change := newU20Change()
	change.text("fqdn", settings.FQDN, u20NormalizedFQDN(fqdn))
	change.bool("is_dashboard_force_https_enabled", settings.IsDashboardForceHTTPSEnabled, form.IsDashboardForceHTTPSEnabled)
	change.text("instance_name", settings.InstanceName, u20Text(form.InstanceName))
	change.text("public_ipv4", settings.PublicIpv4, u20Text(form.PublicIPv4))
	change.text("public_ipv6", settings.PublicIpv6, u20Text(form.PublicIPv6))
	change.plain("instance_timezone", settings.InstanceTimezone, timezone)
	if config.From(r).App.Env == "local" {
		change.text("dev_helper_version", settings.DevHelperVersion, devHelper)
	}
	if err := change.save(r, settings, "ui.instance.settings.updated", "general"); err != nil {
		return web.Fail(fmt.Errorf("save the general instance settings: %w", err))
	}

	if dnsFailed {
		u20Toast(r, "error", "Validating DNS failed. Point the domain at this server, then check the DNS configuration documentation at https://coolify.io/docs/knowledge-base/dns-configuration.")
	} else {
		u20Toast(r, "success", "Instance settings updated successfully!")
	}

	return web.Back()
}

// U20DetectPublicIPs answers POST /settings/detect-ips: look up the public
// addresses of this host again and save them.
func U20DetectPublicIPs(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}

	detected := u20DetectPublicIPs(r)
	if len(detected) == 0 {
		u20Toast(r, "error", "Could not detect a public IP address.")

		return web.Back()
	}

	change := newU20Change()
	found := make([]string, 0, 2)
	for _, column := range []string{"public_ipv4", "public_ipv6"} {
		address, present := detected[column]
		if !present {
			continue
		}
		found = append(found, address)
		current := page.settings.PublicIpv4
		if column == "public_ipv6" {
			current = page.settings.PublicIpv6
		}
		change.text(column, current, address)
	}
	if err := change.save(r, page.settings, "ui.instance.settings.updated", "general"); err != nil {
		return web.Fail(fmt.Errorf("save the detected public addresses: %w", err))
	}
	u20Toast(r, "success", "Detected "+strings.Join(found, " and ")+".")

	return web.Back()
}

// u20NormalizedFQDN returns the instance URL as the page shows it back: the
// model keeps only scheme and host when it stores the value.
func u20NormalizedFQDN(fqdn string) string {
	if fqdn == "" {
		return ""
	}
	parsed, err := url.Parse(fqdn)
	if err != nil {
		return ""
	}

	return parsed.Scheme + "://" + parsed.Host
}

// u20ValidURL is Laravel's url rule: a scheme and a host.
func u20ValidURL(value string) bool {
	if strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" {
		return false
	}

	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func u20IsIPv4(value string) bool {
	parsed := net.ParseIP(value)

	return parsed != nil && parsed.To4() != nil && !strings.Contains(value, ":")
}

func u20IsIPv6(value string) bool {
	parsed := net.ParseIP(value)

	return parsed != nil && strings.Contains(value, ":")
}

// u20InstanceDomainConflicts is checkDomainUsage(domain: $fqdn): the resources
// of every team that already use the domain.
func u20InstanceDomainConflicts(ctx context.Context, fqdn string) ([]map[string]any, error) {
	resources, err := u20DomainResources(ctx)
	if err != nil {
		return nil, err
	}
	conflicts, has := domains.FindDomainConflicts([]string{fqdn}, resources, "", "")
	if !has {
		return nil, nil
	}

	payload := make([]map[string]any, 0, len(conflicts))
	for _, conflict := range conflicts {
		payload = append(payload, map[string]any{
			"domain":       conflict.Domain,
			"resourceName": conflict.ResourceName,
			"resourceType": conflict.ResourceType,
			"message":      conflict.Message,
		})
	}

	return payload, nil
}

func u20DomainResources(ctx context.Context) ([]domains.Resource, error) {
	applications, err := model.Query[models.Application]().WhereNull("deleted_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications for the domain check: %w", err)
	}

	resources := make([]domains.Resource, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		resources = append(resources, domains.Resource{
			UUID:    application.UUID,
			Name:    application.Name,
			Type:    "application",
			Hidden:  false,
			Domains: u20ApplicationDomains(application),
		})
	}

	serviceApplications, err := model.Query[models.ServiceApplication]().WhereNull("deleted_at").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the service applications for the domain check: %w", err)
	}
	names := map[int64]string{}
	for index := range serviceApplications {
		serviceApplication := &serviceApplications[index]
		name, known := names[serviceApplication.ServiceID]
		if !known {
			service, err := model.Query[models.Service]().WhereEq("id", serviceApplication.ServiceID).First(ctx)
			if err == nil {
				name = service.Name
			}
			names[serviceApplication.ServiceID] = name
		}
		entries := []domains.DomainEntry{}
		for _, domain := range strings.Split(u20Text(serviceApplication.FQDN), ",") {
			if domain = strings.TrimSpace(domain); domain != "" {
				entries = append(entries, domains.DomainEntry{Domain: domain})
			}
		}
		resources = append(resources, domains.Resource{
			UUID:    serviceApplication.UUID,
			Name:    name,
			Type:    "service",
			Domains: entries,
		})
	}

	return resources, nil
}

// u20ApplicationDomains is applicationDomainEntries(): the stored domains, and
// the compose domains of a Docker Compose application.
func u20ApplicationDomains(application *models.Application) []domains.DomainEntry {
	entries := []domains.DomainEntry{}
	for _, domain := range application.FQDNs() {
		if domain = strings.TrimSpace(domain); domain != "" {
			entries = append(entries, domains.DomainEntry{Domain: domain})
		}
	}
	if application.BuildPack != models.BuildPackDockerCompose || application.DockerComposeDomains == nil {
		return entries
	}

	composeDomains := map[string]any{}
	if err := json.Unmarshal([]byte(*application.DockerComposeDomains), &composeDomains); err != nil {
		return entries
	}
	names := make([]string, 0, len(composeDomains))
	for name := range composeDomains {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value, ok := domains.ComposeDomainEntryString(composeDomains[name])
		if !ok {
			continue
		}
		for _, domain := range strings.Split(value, ",") {
			if domain = strings.TrimSpace(domain); domain != "" {
				entries = append(entries, domains.DomainEntry{Domain: domain, ServiceName: name})
			}
		}
	}

	return entries
}
