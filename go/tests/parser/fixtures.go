// Package parser loads the compose-parser golden fixtures in tests/Fixtures/parser and
// compares a parser result with the recorded snapshot.
//
// A case is one recorded parser run: an input compose file, the settings of the run, and a
// snapshot per step (deploy, custom domains, preview). The PHP suite that produces the
// snapshots is tests/Feature/ServiceParserReferenceTest.php.
package parser

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	fixturesDir  = "tests/Fixtures/parser"
	templatesDir = "templates/compose"

	// StepDeploy is the first parse: the service or application is created and deployed.
	StepDeploy = "1_deploy"
	// StepCustomDomains is the parse after a custom domain is saved on the General page.
	StepCustomDomains = "2_custom_domains"
	// StepDomainOnApplicationsWithoutOne is the service parse after a domain is saved on every
	// application that had none.
	StepDomainOnApplicationsWithoutOne = "3_domain_on_applications_without_one"
	// StepPreview is the application parse for a pull request with generated preview domains.
	StepPreview = "3_preview"
	// StepPreviewWithoutGeneratedDomains is the application parse for a pull request whose domains
	// the parser still has to generate.
	StepPreviewWithoutGeneratedDomains = "4_preview_without_generated_domains"

	// ServiceFixtureUUID is the fixed service uuid of the reference fixture, embedded in generated hosts.
	ServiceFixtureUUID = "referenceservice00000001"
	// ApplicationFixtureUUID is the fixed application uuid of the reference fixture.
	ApplicationFixtureUUID = "referenceapplication0001"
)

// Group tells the two datasets apart: a service parsed by serviceParser, or an application
// with the Docker Compose build pack.
type Group string

const (
	GroupService     Group = "service"
	GroupApplication Group = "application"
)

// ServiceOptions are the settings the service parse runs with, as the PHP dataset passes them.
type ServiceOptions struct {
	// Proxy is the server proxy type set before the parse (empty keeps the default).
	Proxy string
	// Server holds columns of the server settings row.
	Server map[string]any
	// Applications holds columns of one ServiceApplication, keyed by service name.
	Applications map[string]map[string]any
	// Databases holds columns of one ServiceDatabase, keyed by service name.
	Databases map[string]map[string]any
	// Migrated is a service name mapped to the type a user converted it to before the first parse.
	Migrated map[string]string
}

// ApplicationOptions are the settings the application parse runs with.
type ApplicationOptions struct {
	Proxy    string
	Server   map[string]any
	Settings map[string]any
}

// Case is one recorded parser run.
type Case struct {
	Name string
	// Group is the dataset the case belongs to.
	Group Group
	// Compose is the input compose file, relative to the repository root.
	Compose string
	// Template is the template name for the cases that parse every file in templates/compose.
	Template string
	// ServiceType is the service_type column of the service row.
	ServiceType string
	// Service and Application carry the options of the matching group.
	Service     ServiceOptions
	Application ApplicationOptions
	// Expected is the recorded snapshot, relative to tests/Fixtures/parser/expected.
	Expected string
}

// ComposeFile returns the absolute path of the input compose file.
func (c Case) ComposeFile(root string) string {
	return filepath.Join(root, filepath.FromSlash(c.Compose))
}

// ExpectedFile returns the absolute path of the recorded snapshot.
func (c Case) ExpectedFile(root string) string {
	return filepath.Join(root, filepath.FromSlash(fixturesDir), "expected", filepath.FromSlash(c.Expected))
}

// ExpectedError returns the recorded error of a step, when the step failed and the steps after it
// were skipped.
func (f *Fixture) ExpectedError(step string) (string, bool) {
	snapshot, ok := f.Expected[step].(map[string]any)
	if !ok {
		return "", false
	}
	message, ok := snapshot["error"].(string)
	if !ok {
		return "", false
	}

	return message, true
}

// Steps returns the snapshot labels the case records when every step succeeds.
func (c Case) Steps() []string {
	if c.Group == GroupApplication {
		return []string{StepDeploy, StepCustomDomains, StepPreview, StepPreviewWithoutGeneratedDomains}
	}

	return []string{StepDeploy, StepCustomDomains, StepDomainOnApplicationsWithoutOne}
}

// StepKeys returns the snapshot keys of a step that did not fail.
func (c Case) StepKeys() []string {
	if c.Group == GroupApplication {
		return []string{"docker_compose_domains", "previews", "volumes", "files", "environment_variables", "compose"}
	}

	return []string{"applications", "databases", "environment_variables", "compose"}
}

// IsStep reports whether label is a snapshot label of the case.
func (c Case) IsStep(label string) bool {
	for _, step := range c.Steps() {
		if step == label {
			return true
		}
	}

	return false
}

// RepoRoot returns the repository root of this checkout.
func RepoRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("locate the parser harness source")
	}

	return FindRepoRoot(filepath.Dir(file))
}

// FindRepoRoot walks up from start until it finds the compose fixtures and the templates.
func FindRepoRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", fmt.Errorf("resolve start directory %s: %w", start, err)
	}
	for {
		if isDirectory(filepath.Join(dir, fixturesDir)) && isDirectory(filepath.Join(dir, templatesDir)) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("repository root not found above %s", start)
		}
		dir = parent
	}
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// Cases returns every recorded parser run: the service cases, including every template in
// templates/compose, followed by the application cases.
func Cases(root string) ([]Case, error) {
	service, err := ServiceCases(root)
	if err != nil {
		return nil, err
	}

	return append(service, ApplicationCases()...), nil
}

// ServiceCases returns the service dataset: the reference compose with its setting variations,
// the error cases, and one case per template in templates/compose.
func ServiceCases(root string) ([]Case, error) {
	const reference = fixturesDir + "/service-reference.yaml"

	cases := []Case{
		{
			Name:     "reference",
			Group:    GroupService,
			Compose:  reference,
			Expected: "reference.yaml",
		},
		{
			Name:     "reference with exact traefik labels",
			Group:    GroupService,
			Compose:  reference,
			Expected: "reference-with-exact-traefik-labels.yaml",
			Service: ServiceOptions{
				Proxy:  "TRAEFIK",
				Server: map[string]any{"generate_exact_labels": true},
			},
		},
		{
			Name:     "reference with exact caddy labels",
			Group:    GroupService,
			Compose:  reference,
			Expected: "reference-with-exact-caddy-labels.yaml",
			Service: ServiceOptions{
				Proxy:  "CADDY",
				Server: map[string]any{"generate_exact_labels": true, "is_traffic_analytics_enabled": true},
			},
		},
		{
			Name:     "reference with application settings",
			Group:    GroupService,
			Compose:  reference,
			Expected: "reference-with-application-settings.yaml",
			Service: ServiceOptions{
				Server: map[string]any{"is_logdrain_custom_enabled": true},
				Applications: map[string]map[string]any{
					"web": {
						"is_gzip_enabled":        false,
						"is_force_https_enabled": false,
						"redirect":               "www",
						"noindex":                true,
						"is_log_drain_enabled":   true,
					},
					"api": {"is_stripprefix_enabled": false},
					"www": {"redirect": "non-www"},
				},
				Databases: map[string]map[string]any{
					"db": {"is_log_drain_enabled": true},
				},
			},
		},
		{
			Name:     "reference with migrated services",
			Group:    GroupService,
			Compose:  reference,
			Expected: "reference-with-migrated-services.yaml",
			Service: ServiceOptions{
				Migrated: map[string]string{"db": "application", "sidecar": "database"},
			},
		},
		{
			Name:     "unsafe volume path",
			Group:    GroupService,
			Compose:  fixturesDir + "/service-unsafe.yaml",
			Expected: "unsafe-volume-path.yaml",
		},
		{
			Name:     "unsafe service name",
			Group:    GroupService,
			Compose:  fixturesDir + "/service-unsafe-name.yaml",
			Expected: "unsafe-service-name.yaml",
		},
		{
			Name:     "invalid yaml",
			Group:    GroupService,
			Compose:  fixturesDir + "/service-invalid-yaml.yaml",
			Expected: "invalid-yaml.yaml",
		},
	}

	templates, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(templatesDir), "*.y*ml"))
	if err != nil {
		return nil, fmt.Errorf("list templates in %s: %w", templatesDir, err)
	}
	if len(templates) == 0 {
		return nil, fmt.Errorf("no templates found in %s under %s", templatesDir, root)
	}

	for _, template := range templates {
		name := strings.TrimSuffix(filepath.Base(template), filepath.Ext(template))
		cases = append(cases, Case{
			Name:        "template " + name,
			Group:       GroupService,
			Compose:     templatesDir + "/" + filepath.Base(template),
			Template:    name,
			ServiceType: name,
			Expected:    "templates/" + name + ".yaml",
		})
	}

	return cases, nil
}

// ApplicationCases returns the application dataset: the reference compose with its setting
// variations.
func ApplicationCases() []Case {
	const reference = fixturesDir + "/application-reference.yaml"

	return []Case{
		{
			Name:     "application",
			Group:    GroupApplication,
			Compose:  reference,
			Expected: "application.yaml",
		},
		{
			Name:     "application with exact traefik labels",
			Group:    GroupApplication,
			Compose:  reference,
			Expected: "application-with-exact-traefik-labels.yaml",
			Application: ApplicationOptions{
				Proxy:  "TRAEFIK",
				Server: map[string]any{"generate_exact_labels": true},
			},
		},
		{
			Name:     "application with exact caddy labels",
			Group:    GroupApplication,
			Compose:  reference,
			Expected: "application-with-exact-caddy-labels.yaml",
			Application: ApplicationOptions{
				Proxy:  "CADDY",
				Server: map[string]any{"generate_exact_labels": true},
			},
		},
		{
			Name:     "application with settings",
			Group:    GroupApplication,
			Compose:  reference,
			Expected: "application-with-settings.yaml",
			Application: ApplicationOptions{
				Server: map[string]any{"is_logdrain_custom_enabled": true},
				Settings: map[string]any{
					"is_gzip_enabled":                   false,
					"is_stripprefix_enabled":            false,
					"is_container_label_escape_enabled": false,
					"is_log_drain_enabled":              true,
					"connect_to_docker_network":         true,
				},
			},
		},
	}
}

// Snapshot is a recorded run: a snapshot label mapped to the snapshot of that step, or to
// {"error": "..."} when the step failed. It is an alias so a snapshot keeps comparing as a
// plain tree.
type Snapshot = map[string]any

// Fixture is a case with its compose file and recorded snapshot loaded.
type Fixture struct {
	Case
	// Compose is the raw input compose file.
	Compose []byte
	// Expected is nil when the case has no committed snapshot, which is the normal state of a
	// template case in a fresh checkout: those files are generated by the PHP suite and gitignored.
	Expected Snapshot
	// ExpectedPath is the absolute path the snapshot was read from.
	ExpectedPath string
}

// Load reads the compose file of the case and its recorded snapshot, if one exists.
func Load(root string, c Case) (*Fixture, error) {
	compose, err := os.ReadFile(c.ComposeFile(root))
	if err != nil {
		return nil, fmt.Errorf("load compose of case %q: %w", c.Name, err)
	}

	fixture := &Fixture{
		Case:         c,
		Compose:      compose,
		ExpectedPath: c.ExpectedFile(root),
	}

	raw, err := os.ReadFile(fixture.ExpectedPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fixture, nil
	case err != nil:
		return nil, fmt.Errorf("load snapshot of case %q: %w", c.Name, err)
	}

	snapshot, err := DecodeSnapshot(raw)
	if err != nil {
		return nil, fmt.Errorf("decode snapshot of case %q at %s: %w", c.Name, fixture.ExpectedPath, err)
	}
	fixture.Expected = snapshot

	return fixture, nil
}

// DecodeSnapshot reads a recorded snapshot file.
func DecodeSnapshot(raw []byte) (Snapshot, error) {
	var snapshot Snapshot
	if err := yaml.Unmarshal(raw, &snapshot); err != nil {
		return nil, err
	}
	if len(snapshot) == 0 {
		return nil, errors.New("snapshot is empty")
	}

	return snapshot, nil
}
