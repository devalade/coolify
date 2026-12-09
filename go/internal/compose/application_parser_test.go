package compose_test

import (
	"testing"

	"app/internal/compose"
	"app/tests/parser"
)

// TestApplicationReferenceFixturesMatchRecordedSnapshots is the gate of P-07:
// every recorded application fixture parses in Go into the same snapshot that
// the PHP parser recorded.
func TestApplicationReferenceFixturesMatchRecordedSnapshots(t *testing.T) {
	root := repoRoot(t)

	ran := 0
	for _, c := range parser.ApplicationCases() {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			fixture, err := parser.Load(root, c)
			if err != nil {
				t.Fatalf("load fixture: %v", err)
			}

			actual := parseApplicationCase(t, fixture, c)
			fixture.AssertMatches(t, actual, nil)
		})
		ran++
	}

	if ran == 0 {
		t.Fatal("no application fixture cases")
	}
}

// parseApplicationCase runs the four recorded steps of an application fixture:
// the first deploy, custom domains, a pull request preview with generated
// domains, and a preview without them.
func parseApplicationCase(t *testing.T, fixture *parser.Fixture, c parser.Case) map[string]any {
	t.Helper()

	server := &compose.Server{IP: "10.0.0.1", Proxy: c.Application.Proxy}
	server.Settings.TraefikCertificateResol = "letsencrypt"
	if server.Proxy == "" {
		server.Proxy = compose.ProxyTraefik
	}
	if truthy(c.Application.Server["generate_exact_labels"]) {
		server.Settings.GenerateExactLabels = true
	}

	settings := compose.DefaultApplicationSettings()
	if value, ok := c.Application.Settings["is_gzip_enabled"]; ok {
		settings.GzipEnabled = truthy(value)
	}
	if value, ok := c.Application.Settings["is_stripprefix_enabled"]; ok {
		settings.StripprefixEnabled = truthy(value)
	}
	if value, ok := c.Application.Settings["is_force_https_enabled"]; ok {
		settings.ForceHTTPSEnabled = truthy(value)
	}
	if value, ok := c.Application.Settings["is_permanent_redirect_enabled"]; ok {
		settings.PermanentRedirectEnabled = truthy(value)
	}
	if value, ok := c.Application.Settings["is_log_drain_enabled"]; ok {
		settings.LogDrainEnabled = truthy(value)
	}
	if value, ok := c.Application.Settings["connect_to_docker_network"]; ok {
		settings.ConnectToDockerNetwork = truthy(value)
	}
	if value, ok := c.Application.Settings["is_container_label_escape_enabled"]; ok {
		settings.EscapeContainerLabels = truthy(value)
	}
	if truthy(c.Application.Server["is_logdrain_custom_enabled"]) {
		server.Settings.IsLogdrainCustom = true
	}

	commit := "abcdef0123456789abcdef0123456789abcdef01"
	application := compose.NewApplicationParser(compose.ApplicationOptions{
		UUID:                  "referenceapplication0001",
		Name:                  "reference",
		ProjectName:           "Reference Project",
		EnvironmentName:       "production",
		BuildPack:             "dockercompose",
		GitBranch:             "main",
		PreviewURLTemplate:    "{{pr_id}}.{{domain}}",
		ComposeParsingVersion: 5,
		Raw:                   string(fixture.Compose),
		Server:                server,
		Network:               "coolify",
		Timestamp:             "20260102T030405",
		Settings:              settings,
		SharedVariables:       map[string]string{"environment.SHARED_KEY": "shared-value"},
	})
	productionValue := "production-value"
	previewValue := "preview-value"
	application.UpdateProductionVariable("MAP_EMPTY_FROM_DATABASE", &productionValue, false)
	application.FirstOrCreatePreviewVariable("MAP_EMPTY_FROM_DATABASE", &previewValue, false)
	application.Commit = &commit

	snapshot := map[string]any{}

	// Step 1: the first deploy.
	snapshot[parser.StepDeploy] = recordApplicationStep(t, application)

	// Step 2: custom domains saved on the General page.
	domainsMap := map[string]any{}
	for name, entry := range application.DockerComposeDomains {
		text := ""
		if mapping, ok := entry.(map[string]any); ok {
			text, _ = mapping["domain"].(string)
		}
		if text == "" {
			domainsMap[name] = map[string]any{"domain": nil}

			continue
		}
		domainsMap[name] = map[string]any{"domain": parser.CustomDomains(text)}
	}
	domainsMap["api.v2"] = map[string]any{"domain": "https://api-v2.example.com"}
	domainsMap["api"] = map[string]any{"domain": "https://www.api.example.com", "redirect": "non-www"}
	application.SetDockerComposeDomains(domainsMap)
	snapshot[parser.StepCustomDomains] = recordApplicationStep(t, application)

	// Step 3: a pull request preview with domains generated before the parse.
	application.AddPreview(compose.ApplicationPreview{
		PullRequestID:        7,
		UUID:                 "referencepreview00000001",
		DockerComposeDomains: map[string]any{},
	})
	application.PullRequestID = 7
	// The PHP generation parses once before it generates the preview domains.
	if _, err := application.Parse(); err != nil {
		t.Fatalf("parse before generating preview domains: %v", err)
	}
	application.GeneratePreviewDomains()
	snapshot[parser.StepPreview] = recordApplicationStep(t, application)

	// Step 4: a preview whose domains are not generated before the parse.
	application.AddPreview(compose.ApplicationPreview{
		PullRequestID:        8,
		UUID:                 "referencepreview00000002",
		DockerComposeDomains: map[string]any{},
	})
	application.PullRequestID = 8
	snapshot[parser.StepPreviewWithoutGeneratedDomains] = recordApplicationStep(t, application)

	return normalizeApplicationSnapshot(t, application, snapshot)
}

func recordApplicationStep(t *testing.T, application *compose.ApplicationParser) map[string]any {
	t.Helper()

	composeTree, err := application.Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	return application.Snapshot(composeTree)
}

func normalizeApplicationSnapshot(t *testing.T, application *compose.ApplicationParser, snapshot map[string]any) map[string]any {
	t.Helper()

	normalizer := parser.NewNormalizer().
		Version(compose.CoolifyVersion).
		Generated(parser.ApplicationGeneratedSecret, application.EnvironmentValues())

	tree, err := parser.Canonical(snapshot)
	if err != nil {
		t.Fatalf("canonicalize snapshot: %v", err)
	}
	normalized, ok := normalizer.Apply(tree).(map[string]any)
	if !ok {
		t.Fatal("normalized snapshot is not a mapping")
	}

	return normalized
}
