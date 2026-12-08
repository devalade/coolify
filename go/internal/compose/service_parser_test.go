package compose_test

import (
	"testing"

	"app/internal/compose"
	"app/tests/parser"
)

// TestServiceReferenceFixturesMatchRecordedSnapshots is the gate of P-06: every
// recorded service fixture parses in Go into the same snapshot that the PHP
// parser recorded.
func TestServiceReferenceFixturesMatchRecordedSnapshots(t *testing.T) {
	root := repoRoot(t)
	cases, err := parser.ServiceCases(root)
	if err != nil {
		t.Fatalf("load cases: %v", err)
	}

	ran := 0
	for _, c := range cases {
		if c.Template != "" {
			// Every template in templates/compose is the gate of P-08.
			continue
		}
		c := c
		t.Run(c.Name, func(t *testing.T) {
			fixture, err := parser.Load(root, c)
			if err != nil {
				t.Fatalf("load fixture: %v", err)
			}

			actual := parseServiceCase(t, string(fixture.Compose), c)
			fixture.AssertMatches(t, actual, nil)
		})
		ran++
	}

	if ran == 0 {
		t.Fatal("no service fixture cases")
	}
}

// parseServiceCase runs the three recorded steps of a service fixture: the
// first deploy, the custom domains, and a domain on each application without
// one.
func parseServiceCase(t *testing.T, raw string, c parser.Case) map[string]any {
	t.Helper()

	server := &compose.Server{IP: "10.0.0.1", Proxy: c.Service.Proxy}
	server.Settings.TraefikCertificateResol = "letsencrypt"
	if server.Proxy == "" {
		server.Proxy = compose.ProxyTraefik
	}
	for key, value := range c.Service.Server {
		switch key {
		case "generate_exact_labels":
			server.Settings.GenerateExactLabels = truthy(value)
		case "is_traffic_analytics_enabled":
			server.Settings.IsTrafficAnalyticsEnabl = truthy(value)
		case "is_logdrain_custom_enabled":
			server.Settings.IsLogdrainCustom = truthy(value)
		}
	}

	service := compose.NewServiceParser(parser.ServiceFixtureUUID, "reference", raw, server, "Reference Project", "production")
	service.SharedVariables["environment.SHARED_KEY"] = "shared-value"
	for name, kind := range c.Service.Migrated {
		if kind == "database" {
			service.AddDatabase(name, true)

			continue
		}
		service.AddApplication(name, true)
	}

	snapshot := map[string]any{}

	// Step 1: the first deploy (the UI parses twice), then the saved settings.
	if _, err := service.Parse(); err != nil {
		snapshot[parser.StepDeploy] = map[string]any{"error": "Exception: " + err.Error()}

		return normalizeSnapshot(t, service, snapshot)
	}
	for name, settings := range c.Service.Applications {
		noindex := truthy(settings["noindex"])
		service.ApplyApplicationSettings(name, settings)
		if noindex {
			service.SetApplicationNoindexFromFQDN(name)
		}
	}
	for name, settings := range c.Service.Databases {
		service.ApplyDatabaseSettings(name, settings)
	}
	recordStep(t, service, snapshot, parser.StepDeploy)

	// Step 2: a custom domain per application, saved the way the domains page
	// does (save the domain, updateCompose, parse).
	for _, application := range service.ApplicationsSorted() {
		if application.FQDN == nil || *application.FQDN == "" {
			continue
		}
		domain := parser.CustomDomains(*application.FQDN)
		service.SetApplicationFQDN(application.Name, domain)
		if err := service.UpdateCompose(application.Name); err != nil {
			t.Fatalf("update compose of %s: %v", application.Name, err)
		}
	}
	recordStep(t, service, snapshot, parser.StepCustomDomains)

	// Step 3: a domain on each application that had none.
	for _, application := range service.ApplicationsSorted() {
		if application.FQDN != nil && *application.FQDN != "" {
			continue
		}
		domain := "https://" + application.Name + "-extra.example.com"
		service.SetApplicationFQDN(application.Name, domain)
		if err := service.UpdateCompose(application.Name); err != nil {
			t.Fatalf("update compose of %s: %v", application.Name, err)
		}
	}
	recordStep(t, service, snapshot, parser.StepDomainOnApplicationsWithoutOne)

	return normalizeSnapshot(t, service, snapshot)
}

func recordStep(t *testing.T, service *compose.ServiceParser, snapshot map[string]any, step string) {
	t.Helper()

	composeTree, err := service.Parse()
	if err != nil {
		t.Fatalf("parse %s: %v", step, err)
	}
	snapshot[step] = service.Snapshot(composeTree)
}

// normalizeSnapshot replaces the values that change on every run, the way the
// recorded snapshot does.
func normalizeSnapshot(t *testing.T, service *compose.ServiceParser, snapshot map[string]any) map[string]any {
	t.Helper()

	normalizer := parser.NewNormalizer().
		Version(compose.CoolifyVersion).
		Generated(parser.ServiceGeneratedSecret, service.EnvironmentValues()).
		ResourceUUIDs(service.PartUUIDs())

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

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return v != "" && v != "0"
	case int:
		return v != 0
	case float64:
		return v != 0
	default:
		return value != nil
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()

	root, err := parser.RepoRoot()
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}

	return root
}
