package applications

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/compose"
	"app/models"
)

// a09GeneratePreviewFQDN is generate_preview_fqdn(): the first domain of the
// application, rewritten with the preview URL template.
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
	generated = strings.ReplaceAll(generated, "{{random}}", a09RandomPublicID())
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

// a09GenerateComposePreviewDomains is generate_preview_fqdn_compose(): it fills
// the domains of every Compose service and the FQDN of the preview from the
// application domains.
func a09GenerateComposePreviewDomains(r *web.Request, application *models.Application, preview *models.ApplicationPreview) error {
	loaded, err := model.Query[models.Application]().
		With("settings").
		With("environment.project").
		WhereEq("id", application.ID).
		First(r)
	if err != nil {
		return fmt.Errorf("load application %d for its preview domains: %w", application.ID, err)
	}

	options := compose.ApplicationOptions{
		UUID:                  loaded.UUID,
		Name:                  loaded.Name,
		BuildPack:             string(models.BuildPackDockerCompose),
		GitBranch:             loaded.GitBranch,
		PreviewURLTemplate:    loaded.PreviewURLTemplate,
		ComposeParsingVersion: a09ComposeParsingVersion(loaded.ComposeParsingVersion),
		Raw:                   "",
		Network:               a09DestinationNetwork(r, &loaded),
		Settings:              a09ComposeSettings(loaded.Settings),
		SharedVariables:       map[string]string{},
	}
	if loaded.DockerComposeRaw != nil {
		options.Raw = *loaded.DockerComposeRaw
	}
	if loaded.Environment != nil {
		options.EnvironmentName = loaded.Environment.Name
		if loaded.Environment.Project != nil {
			options.ProjectName = loaded.Environment.Project.Name
		}
	}
	if server, err := loaded.DestinationServer(r.Context()); err == nil && server != nil {
		options.Server = &compose.Server{IP: server.IP}
	}

	parser := compose.NewApplicationParser(options)
	if loaded.DockerComposeDomains != nil {
		parser.SetDockerComposeDomains(a09DecodeDomainMap(*loaded.DockerComposeDomains))
	}
	parser.PullRequestID = int(preview.PullRequestID)
	overrides := map[string]int{}
	if preview.DomainPortOverrides != nil {
		overrides = preview.DomainPortOverrides.V
	}
	parser.AddPreview(compose.ApplicationPreview{
		PullRequestID:        int(preview.PullRequestID),
		UUID:                 preview.UUID,
		FQDN:                 preview.FQDN,
		DockerComposeDomains: a09DecodeDomainMap(a09Deref(preview.DockerComposeDomains)),
		DomainPortOverrides:  overrides,
	})
	if _, err := parser.Parse(); err != nil {
		return fmt.Errorf("parse the Compose file of application %s: %w", loaded.UUID, err)
	}
	parser.GeneratePreviewDomains()

	stored, ok := parser.Previews[int(preview.PullRequestID)]
	if !ok {
		return nil
	}

	values := db.Values{}
	if stored.FQDN != nil {
		values["fqdn"] = *stored.FQDN
	} else {
		values["fqdn"] = nil
	}
	encoded, err := a09MarshalComposeDomains(stored.DockerComposeDomains, parser.DomainOrder)
	if err != nil {
		return fmt.Errorf("encode the Compose domains of preview %d: %w", preview.PullRequestID, err)
	}
	values["docker_compose_domains"] = encoded
	if len(stored.DomainPortOverrides) > 0 {
		values["domain_port_overrides"] = db.NewJSON(stored.DomainPortOverrides)
	} else {
		values["domain_port_overrides"] = nil
	}

	if err := model.Update(r, preview, values); err != nil {
		return fmt.Errorf("store the Compose domains of preview %d: %w", preview.PullRequestID, err)
	}

	return nil
}

// a09MarshalComposeDomains encodes the domain map, keeping the parser's domain
// order and then the remaining keys, as the PHP array keeps its order.
func a09MarshalComposeDomains(domains map[string]any, order []string) (string, error) {
	if len(domains) == 0 {
		return "[]", nil
	}

	keys := make([]string, 0, len(domains))
	seen := make(map[string]bool, len(domains))
	for _, key := range order {
		if _, present := domains[key]; present && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	rest := make([]string, 0, len(domains))
	for key := range domains {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	a09SortStrings(rest)
	keys = append(keys, rest...)

	var builder strings.Builder
	builder.WriteString("{")
	for index, key := range keys {
		if index > 0 {
			builder.WriteString(",")
		}
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return "", err
		}
		encodedValue, err := json.Marshal(domains[key])
		if err != nil {
			return "", err
		}
		builder.Write(encodedKey)
		builder.WriteString(":")
		builder.Write(encodedValue)
	}
	builder.WriteString("}")

	return builder.String(), nil
}

// a09SortStrings sorts a small list of names.
func a09SortStrings(values []string) {
	for i := 0; i < len(values); i++ {
		for j := i + 1; j < len(values); j++ {
			if values[j] < values[i] {
				values[i], values[j] = values[j], values[i]
			}
		}
	}
}

// a09ComposeSettings maps the application settings row to the parser settings.
func a09ComposeSettings(settings *models.ApplicationSetting) compose.ApplicationSettings {
	parsed := compose.DefaultApplicationSettings()
	if settings == nil {
		return parsed
	}
	parsed.GzipEnabled = settings.IsGzipEnabled
	parsed.StripprefixEnabled = settings.IsStripprefixEnabled
	parsed.ForceHTTPSEnabled = settings.IsForceHTTPSEnabled
	parsed.PermanentRedirectEnabled = settings.IsPermanentRedirectEnabled
	parsed.EscapeContainerLabels = settings.IsContainerLabelEscapeEnabled
	parsed.ConsistentContainerName = settings.IsConsistentContainerNameEnabled
	if settings.CustomInternalName != nil {
		parsed.CustomInternalName = *settings.CustomInternalName
	}
	if settings.CustomContainerNamePrefix != nil {
		parsed.CustomContainerNamePrefix = *settings.CustomContainerNamePrefix
	}

	return parsed
}

// a09DestinationNetwork reads the Docker network of the application
// destination.
func a09DestinationNetwork(r *web.Request, application *models.Application) string {
	if application.DestinationID == nil || application.DestinationType == nil {
		return ""
	}
	if *application.DestinationType != models.StandaloneDockerMorphName {
		return ""
	}
	destination, err := model.Find[models.StandaloneDocker](r.Context(), *application.DestinationID)
	if err != nil {
		return ""
	}

	return destination.Network
}

// a09ComposeParsingVersion falls back to the current parser version when the
// row leaves it empty.
func a09ComposeParsingVersion(version string) int {
	number, err := strconv.Atoi(strings.TrimSpace(version))
	if err != nil || number == 0 {
		return 5
	}

	return number
}

// a09DecodeDomainMap reads a stored Compose domain map.
func a09DecodeDomainMap(raw string) map[string]any {
	decoded := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return decoded
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil || decoded == nil {
		return map[string]any{}
	}

	return decoded
}

// a09Deref returns the value of a string pointer, or the empty string.
func a09Deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// a09RandomPublicID is the 24-character id that new_public_id() returns.
func a09RandomPublicID() string {
	return strings.ToLower(str.Random(24))
}
