package parser_test

import (
	"path/filepath"
	"testing"

	"app/tests/parser"
)

func TestEveryRecordedCaseLoadsItsFixtures(t *testing.T) {
	root := repoRoot(t)
	cases, err := parser.Cases(root)
	if err != nil {
		t.Fatalf("load cases: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}

	templates := 0
	for _, c := range cases {
		c := c
		t.Run(string(c.Group)+"/"+c.Name, func(t *testing.T) {
			fixture, err := parser.Load(root, c)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if len(fixture.Compose) == 0 {
				t.Errorf("compose file %s is empty", c.Compose)
			}

			if fixture.Expected == nil {
				if c.Template == "" {
					t.Fatalf("no recorded snapshot at %s", fixture.ExpectedPath)
				}

				return
			}

			if _, recorded := fixture.Expected[parser.StepDeploy]; !recorded {
				t.Errorf("snapshot has no %s step", parser.StepDeploy)
			}
			for step, value := range fixture.Expected {
				if !c.IsStep(step) {
					t.Errorf("snapshot step %q is not a step of a %s case", step, c.Group)
					continue
				}
				snapshot, ok := value.(map[string]any)
				if !ok {
					t.Errorf("snapshot step %q is not a mapping", step)
					continue
				}
				if _, failed := snapshot["error"]; failed {
					continue
				}
				for _, key := range c.StepKeys() {
					if _, ok := snapshot[key]; !ok {
						t.Errorf("snapshot step %q has no %q key", step, key)
					}
				}
			}

			// A recorded snapshot must survive the comparison machinery unchanged.
			mismatches, err := fixture.Compare(fixture.Expected, nil)
			if err != nil {
				t.Fatalf("compare recorded snapshot with itself: %v", err)
			}
			if len(mismatches) != 0 {
				t.Errorf("recorded snapshot does not compare equal to itself: %s", mismatches[0])
			}
		})
		if c.Template != "" {
			templates++
		}
	}

	if templates == 0 {
		t.Error("no template cases")
	}
}

func TestEveryRecordedSnapshotBelongsToACase(t *testing.T) {
	root := repoRoot(t)
	cases, err := parser.Cases(root)
	if err != nil {
		t.Fatalf("load cases: %v", err)
	}

	known := map[string]bool{}
	for _, c := range cases {
		known[filepath.ToSlash(c.Expected)] = true
	}

	pattern := filepath.Join(root, "tests", "Fixtures", "parser", "expected", "*.yaml")
	snapshots, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("list recorded snapshots: %v", err)
	}
	if len(snapshots) == 0 {
		t.Fatal("no recorded snapshots found")
	}

	for _, snapshot := range snapshots {
		name, err := filepath.Rel(filepath.Join(root, "tests", "Fixtures", "parser", "expected"), snapshot)
		if err != nil {
			t.Fatalf("resolve %s: %v", snapshot, err)
		}
		if !known[filepath.ToSlash(name)] {
			t.Errorf("recorded snapshot %s belongs to no case", name)
		}
	}
}

func TestErrorCasesRecordTheirFailure(t *testing.T) {
	root := repoRoot(t)
	cases, err := parser.Cases(root)
	if err != nil {
		t.Fatalf("load cases: %v", err)
	}

	for _, c := range cases {
		if c.Name != "unsafe service name" && c.Name != "unsafe volume path" {
			continue
		}

		fixture, err := parser.Load(root, c)
		if err != nil {
			t.Fatalf("load case %q: %v", c.Name, err)
		}

		message, failed := fixture.ExpectedError(parser.StepDeploy)
		if !failed {
			t.Errorf("case %q records no error at %s", c.Name, parser.StepDeploy)
			continue
		}
		if message == "" {
			t.Errorf("case %q records an empty error", c.Name)
		}
		if _, recorded := fixture.Expected[parser.StepCustomDomains]; recorded {
			t.Errorf("case %q records a step after the failed deploy", c.Name)
		}
	}
}

func TestCompareReportsDifferencesAgainstARecordedSnapshot(t *testing.T) {
	fixture := &parser.Fixture{
		Case:         parser.Case{Name: "inline"},
		ExpectedPath: "inline.yaml",
		Expected: parser.Snapshot{
			parser.StepDeploy: map[string]any{
				"compose": map[string]any{
					"services": map[string]any{
						"web": map[string]any{"image": "nginx:alpine"},
					},
				},
			},
		},
	}

	actual := parser.Snapshot{
		parser.StepDeploy: map[string]any{
			"compose": map[string]any{
				"services": map[string]any{
					"web": map[string]any{"image": "nginx:1.29"},
				},
			},
		},
	}

	mismatches, err := fixture.Compare(actual, nil)
	if err != nil {
		t.Fatalf("compare: %v", err)
	}
	if len(mismatches) != 1 {
		t.Fatalf("got %d differences, want 1: %v", len(mismatches), mismatches)
	}
	if want := parser.StepDeploy + ".compose.services.web.image"; mismatches[0].Path != want {
		t.Errorf("difference at %q, want %q", mismatches[0].Path, want)
	}
	if mismatches[0].Expected != "nginx:alpine" {
		t.Errorf("recorded value is %v", mismatches[0].Expected)
	}
	if mismatches[0].Actual != "nginx:1.29" {
		t.Errorf("parsed value is %v", mismatches[0].Actual)
	}
}

func TestDiffReportsEveryDifferenceByPath(t *testing.T) {
	tests := []struct {
		name     string
		expected any
		actual   any
		paths    []string
	}{
		{
			name:     "equal maps",
			expected: map[string]any{"a": map[string]any{"b": 1}},
			actual:   map[string]any{"a": map[string]any{"b": 1}},
		},
		{
			name:     "different value",
			expected: map[string]any{"a": map[string]any{"b": "one"}},
			actual:   map[string]any{"a": map[string]any{"b": "two"}},
			paths:    []string{"a.b"},
		},
		{
			name:     "key only in the snapshot",
			expected: map[string]any{"a": map[string]any{"b": "one", "c": "two"}},
			actual:   map[string]any{"a": map[string]any{"b": "one"}},
			paths:    []string{"a.c"},
		},
		{
			name:     "key only in the parse",
			expected: map[string]any{"a": map[string]any{"b": "one"}},
			actual:   map[string]any{"a": map[string]any{"b": "one", "c": "two"}},
			paths:    []string{"a.c"},
		},
		{
			name:     "shorter list",
			expected: map[string]any{"files": []any{"one", "two", "three"}},
			actual:   map[string]any{"files": []any{"one", "two"}},
			paths:    []string{"files[2]"},
		},
		{
			name:     "different element",
			expected: map[string]any{"files": []any{"one", "two"}},
			actual:   map[string]any{"files": []any{"one", "other"}},
			paths:    []string{"files[1]"},
		},
		{
			name:     "number types with the same value",
			expected: map[string]any{"port": 80},
			actual:   map[string]any{"port": float64(80)},
		},
		{
			name:     "nulls",
			expected: map[string]any{"value": nil},
			actual:   map[string]any{"value": nil},
		},
		{
			name:     "map replaced by list",
			expected: map[string]any{"compose": map[string]any{}},
			actual:   map[string]any{"compose": []any{}},
			paths:    []string{"compose"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mismatches := parser.Diff(test.expected, test.actual)

			var paths []string
			for _, mismatch := range mismatches {
				paths = append(paths, mismatch.Path)
			}
			if len(paths) != len(test.paths) {
				t.Fatalf("differences at %v, want %v", paths, test.paths)
			}
			for i, path := range test.paths {
				if paths[i] != path {
					t.Errorf("difference %d at %q, want %q", i, paths[i], path)
				}
			}
		})
	}
}

func TestNormalizerReplacesValuesThatChangeEveryRun(t *testing.T) {
	n := parser.NewNormalizer().
		Version("4.0.0").
		Generated(parser.ServiceGeneratedSecret, map[string]string{
			"SERVICE_PASSWORD_DB":  "secret-value",
			"SERVICE_SUPABASEANON": "anon-value",
			"SERVICE_USER_DB":      "",
			"SHARED_KEY":           "shared-value",
		}).
		ResourceUUIDs(map[string]string{"web": "uuid-of-web"})

	tree := map[string]any{
		"version": "4.0.0",
		"environment": map[string]any{
			"SERVICE_PASSWORD_DB":    "secret-value",
			"SERVICE_SUPABASEANON":   "anon-value",
			"SERVICE_USER_DB":        "",
			"SHARED_KEY":             "shared-value",
			"COOLIFY_CONTAINER_NAME": "web-" + parser.ServiceFixtureUUID,
		},
		"labels": []any{"coolify.service.subUuid=uuid-of-web", "coolify.version=4.0.0"},
	}

	got := n.Apply(tree)
	want := map[string]any{
		"version": "<coolify-version>",
		"environment": map[string]any{
			"SERVICE_PASSWORD_DB":    "<generated:SERVICE_PASSWORD_DB:12>",
			"SERVICE_SUPABASEANON":   "<generated:SERVICE_SUPABASEANON:10>",
			"SERVICE_USER_DB":        "",
			"SHARED_KEY":             "shared-value",
			"COOLIFY_CONTAINER_NAME": "web-" + parser.ServiceFixtureUUID,
		},
		"labels": []any{"coolify.service.subUuid=<uuid:web>", "coolify.version=<coolify-version>"},
	}

	if mismatches := parser.Diff(want, got); len(mismatches) != 0 {
		t.Fatalf("normalized tree differs: %v", mismatches)
	}
}

func TestNormalizerUsesTheApplicationSecretPrefixes(t *testing.T) {
	variables := map[string]string{"SERVICE_SUPABASEANON": "anon-value"}

	service := parser.NewNormalizer().Generated(parser.ServiceGeneratedSecret, variables).Apply("anon-value")
	if service != "<generated:SERVICE_SUPABASEANON:10>" {
		t.Errorf("service pattern gave %v", service)
	}

	application := parser.NewNormalizer().Generated(parser.ApplicationGeneratedSecret, variables).Apply("anon-value")
	if application != "anon-value" {
		t.Errorf("application pattern replaced %v", application)
	}
}

func TestNormalizerTriesTheLongestValueFirst(t *testing.T) {
	n := parser.NewNormalizer().Add("abc", "long").Add("ab", "short")

	if got := n.Apply("abc"); got != "long" {
		t.Errorf("got %v, want the longest match", got)
	}
}

func TestCustomDomainsKeepsTheHostNamePortAndPath(t *testing.T) {
	tests := []struct {
		name   string
		fqdns  string
		expect string
	}{
		{
			name:   "service host",
			fqdns:  "https://my_app-" + parser.ServiceFixtureUUID + ".10.0.0.1.sslip.io",
			expect: "https://my_app.example.com",
		},
		{
			name:   "application host with a port",
			fqdns:  "http://web-" + parser.ApplicationFixtureUUID + ".10.0.0.1.sslip.io:3000",
			expect: "https://web.example.com:3000",
		},
		{
			name:   "path",
			fqdns:  "http://my-app-" + parser.ApplicationFixtureUUID + ".10.0.0.1.sslip.io/blog:2368",
			expect: "https://my-app.example.com/blog:2368",
		},
		{
			name:   "shared host with two services",
			fqdns:  "https://gateway-" + parser.ServiceFixtureUUID + ".10.0.0.1.sslip.io,https://gateway-ws-" + parser.ServiceFixtureUUID + ".10.0.0.1.sslip.io/ws",
			expect: "https://gateway.example.com,https://gateway-ws.example.com/ws",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := parser.CustomDomains(test.fqdns); got != test.expect {
				t.Errorf("got %q, want %q", got, test.expect)
			}
		})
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
