package envvars_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"app/internal/envvars"
	"app/tests/parser"
)

// TestEnvironmentHelpersMatchPHPParserFixture is the gate of P-09: over the
// parser fixture with the magic variables and the P-09 fixture document, the Go
// package returns what the PHP helpers return.
func TestEnvironmentHelpersMatchPHPParserFixture(t *testing.T) {
	root := repoRoot(t)
	cases := loadCases(t)

	sources := mapping(t, cases["compose_sources"])
	fixture := readParserFixture(t, root)
	if text(t, sources["parser"]) != fixture {
		t.Fatal("the recorded cases do not come from the current parser fixture; regenerate testdata/p09/cases.json")
	}

	t.Run("env file", func(t *testing.T) {
		recorded := mapping(t, cases["env_file"])
		input := text(t, recorded["input"])
		expected := mapping(t, recorded["expected"])

		actual := map[string]any{}
		order := []any{}
		for _, entry := range envvars.ParseFile(input) {
			actual[entry.Key] = map[string]any{"value": entry.Value, "comment": entry.Comment}
			order = append(order, entry.Key)
		}
		assertMatches(t, expected, actual)
		assertMatches(t, recorded["order"], order)
	})

	t.Run("dev view", func(t *testing.T) {
		recorded := mapping(t, cases["dev_view"])

		values := []any{}
		for _, item := range list(t, recorded["values"]) {
			entry := mapping(t, item)
			value := text(t, entry["value"])
			formatted, ok := envvars.FormatValue(value)
			var actual any
			if ok {
				actual = formatted
			}
			values = append(values, map[string]any{"value": value, "formatted": actual})
		}
		assertMatches(t, recorded["values"], values)

		flags := devViewFlags(t, recorded["flags"])
		parsed, err := envvars.ParseDevView(text(t, recorded["text"]), flags)
		if err != nil {
			t.Fatalf("parse the recorded developer view: %v", err)
		}
		entries := map[string]any{}
		for _, entry := range parsed {
			settings := any([]any{})
			if len(entry.Settings) > 0 {
				settings = boolMap(entry.Settings)
			}
			entries[entry.Key] = map[string]any{
				"value":    entry.Value,
				"comment":  entry.Comment,
				"settings": settings,
			}
		}
		assertMatches(t, recorded["parsed"], entries)

		for _, item := range list(t, recorded["errors"]) {
			entry := mapping(t, item)
			name := text(t, entry["name"])
			_, err := envvars.ParseDevView(text(t, entry["text"]), flags)
			if entry["error"] == nil {
				if err != nil {
					t.Errorf("%s: expected no error, got %v", name, err)
				}

				continue
			}
			if err == nil {
				t.Errorf("%s: expected the error %q, got none", name, entry["error"])

				continue
			}
			if err.Error() != text(t, entry["error"]) {
				t.Errorf("%s: expected the error %q, got %q", name, entry["error"], err.Error())
			}
		}
	})

	t.Run("magic variables", func(t *testing.T) {
		expected := mapping(t, cases["magic"])
		actual := map[string]any{}
		for key := range expected {
			magic := envvars.ParseMagic(key)
			actual[key] = map[string]any{
				"command":       emptyAsNil(magic.Command),
				"for_service":   emptyAsNil(magic.Service),
				"port":          magic.Port,
				"command_short": envvars.MagicCommand(key),
			}
		}
		assertMatches(t, expected, actual)
	})

	t.Run("generated values", func(t *testing.T) {
		expected := mapping(t, cases["generated"])
		for command, item := range expected {
			if command == "UNKNOWN" || item == nil {
				if value, ok, err := envvars.Generate(command, envvars.Options{}); ok || err != nil {
					t.Errorf("%s: expected no value, got %q (error %v)", command, value, err)
				}

				continue
			}

			value, ok, err := envvars.Generate(command, envvars.Options{})
			if err != nil {
				t.Errorf("%s: generate: %v", command, err)

				continue
			}
			if !ok {
				t.Errorf("%s: expected a value", command)

				continue
			}
			wanted := shapeFields(command, mapping(t, item))
			shape := shapeOf(value)
			selected := map[string]any{}
			for key := range wanted {
				selected[key] = shape[key]
			}
			assertMatches(t, wanted, selected)
		}
	})

	t.Run("supabase tokens", func(t *testing.T) {
		recorded := mapping(t, cases["supabase"])
		signingKey := text(t, recorded["key"])
		for command, item := range mapping(t, recorded["tokens"]) {
			token := mapping(t, item)
			now := time.Unix(int64(token["issued_at"].(int)), 0).UTC()

			value, ok, err := envvars.Generate(command, envvars.Options{Now: now, SupabaseSigningKey: signingKey})
			if err != nil || !ok {
				t.Fatalf("%s: generate (ok %v): %v", command, ok, err)
			}
			if value != text(t, token["token"]) {
				t.Errorf("%s: expected the recorded token, got %s", command, value)
			}
		}

		if _, ok, err := envvars.Generate("SUPABASEANON", envvars.Options{}); ok || err != nil {
			t.Errorf("SUPABASEANON without a signing key: expected no value, got ok %v error %v", ok, err)
		}
	})

	t.Run("remote secrets", func(t *testing.T) {
		recorded := mapping(t, cases["remote_secrets"])

		for value, want := range mapping(t, recorded["contains"]) {
			if got := envvars.ContainsRemoteSecret(value); got != truthy(want) {
				t.Errorf("contains %q: expected %v, got %v", value, want, got)
			}
		}

		for value, want := range mapping(t, recorded["keys"]) {
			assertMatches(t, want, stringsOf(envvars.RemoteSecretKeys(value)))
		}

		for _, item := range list(t, recorded["substitute"]) {
			entry := mapping(t, item)
			value := text(t, entry["value"])
			secrets := stringMap(t, entry["secrets"])
			if got := envvars.SubstituteRemoteSecrets(value, secrets); got != text(t, entry["result"]) {
				t.Errorf("substitute %q: expected %q, got %q", value, entry["result"], got)
			}
			assertMatches(t, entry["missing"], stringsOf(envvars.MissingRemoteSecrets(value, secrets)))
		}
	})

	t.Run("shared references", func(t *testing.T) {
		expected := mapping(t, cases["shared"])
		actual := map[string]any{}
		for value := range expected {
			references := []any{}
			for _, reference := range envvars.SharedReferences(value) {
				references = append(references, map[string]any{
					"text": reference.Text,
					"type": reference.Type,
					"key":  reference.Key,
				})
			}
			actual[value] = references
		}
		assertMatches(t, expected, actual)
	})

	t.Run("compose environment", func(t *testing.T) {
		recorded := mapping(t, cases["compose"])
		for name, item := range recorded {
			source := text(t, sources[name])
			expected := mapping(t, item)
			t.Run(name, func(t *testing.T) {
				actual := composeEnvironment(t, source)
				assertMatches(t, expected, actual)
			})
		}
	})

	t.Run("parser fixture magic keys", func(t *testing.T) {
		source := text(t, sources["parser"])
		expected := mapping(t, cases["magic"])
		seen := 0
		for _, assignment := range envvars.HardcodedVariables(source) {
			magic := envvars.ParseMagic(assignment.Key)
			if magic.Command == "" {
				continue
			}
			seen++
			if _, ok := expected[assignment.Key]; !ok {
				if contains(envvars.GeneratedCommands, magic.Command) {
					t.Errorf("%s: a generated magic variable of the parser fixture has no recorded classification", assignment.Key)
				}

				continue
			}
			if !contains(envvars.GeneratedCommands, magic.Command) {
				continue
			}
			if _, ok, err := envvars.Generate(magic.Command, envvars.Options{}); !ok || err != nil {
				t.Errorf("%s: generate %s: ok %v, error %v", assignment.Key, magic.Command, ok, err)
			}
		}
		if seen == 0 {
			t.Fatal("the parser fixture has no magic variables")
		}
	})
}

// composeEnvironment is the Go reading of one compose source, in the shape of
// the recorded case.
func composeEnvironment(t *testing.T, source string) map[string]any {
	t.Helper()

	assignments := envvars.HardcodedVariables(source)
	hardcoded := make([]any, 0, len(assignments))
	keys := []string{}
	for _, assignment := range assignments {
		hardcoded = append(hardcoded, map[string]any{
			"service":     assignment.Service,
			"key":         assignment.Key,
			"value":       assignment.Value,
			"comment":     assignment.Comment,
			"passthrough": assignment.Passthrough,
		})
		keys = append(keys, assignment.Key)
	}

	info := map[string]any{}
	required := map[string]any{}
	bareDefault := map[string]any{}
	shouldUnset := map[string]any{}
	for _, key := range unique(keys) {
		if variableInfo := envvars.VariableInfo(source, key); variableInfo != nil {
			info[key] = map[string]any{
				"services": stringsOf(variableInfo.Services),
				"default":  variableInfo.Default,
				"operator": variableInfo.Operator,
				"required": variableInfo.Required,
			}
		} else {
			info[key] = nil
		}
		required[key] = envvars.IsRequired(source, key)
		bareDefault[key] = envvars.BareReferenceDefault(source, key)
		shouldUnset[key] = envvars.ShouldBeUnset(source, key, nil)
	}

	comments := any([]any{})
	if found := envvars.YamlEnvironmentComments(source); len(found) > 0 {
		byKey := map[string]any{}
		for key, comment := range found {
			byKey[key] = comment
		}
		comments = byKey
	}

	return map[string]any{
		"yaml_comments": comments,
		"hardcoded":     hardcoded,
		"info":          info,
		"required":      required,
		"bare_default":  bareDefault,
		"should_unset":  shouldUnset,
		"legacy_keys":   stringsOf(envvars.VariablesWithStoredValueBeforeExactEscaping(source)),
	}
}

// shapeOf is the character-set check that the PHP recorder applies to a
// generated value.
func shapeOf(value string) map[string]any {
	decoded, err := base64.StdEncoding.DecodeString(value)

	return map[string]any{
		"length":      len(value),
		"alnum":       shapeAlnum.MatchString(value),
		"lower_alnum": shapeLowerAlnum.MatchString(value),
		"hex":         shapeHex.MatchString(value),
		"base64":      err == nil && base64.StdEncoding.EncodeToString(decoded) == value,
	}
}

var (
	shapeAlnum      = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	shapeLowerAlnum = regexp.MustCompile(`^[a-z0-9]+$`)
	shapeHex        = regexp.MustCompile(`^[0-9a-f]+$`)
)

// shapeFields drops the recorded flags that depend on chance: a real base64
// string of 44 or more characters is all letters and digits often enough that
// its alnum flags say nothing about the port.
func shapeFields(command string, expected map[string]any) map[string]any {
	if strings.HasPrefix(command, "REALBASE64") {
		return map[string]any{
			"length": expected["length"],
			"base64": expected["base64"],
		}
	}

	return expected
}

func devViewFlags(t *testing.T, raw any) []envvars.Flag {
	t.Helper()
	// The order is the order of the fixture's flag defaults; an unknown-flag
	// message lists them in it.
	return []envvars.Flag{
		{Name: "literal", Default: truthy(mapping(t, raw)["literal"])},
		{Name: "buildtime", Default: truthy(mapping(t, raw)["buildtime"])},
		{Name: "runtime", Default: truthy(mapping(t, raw)["runtime"])},
	}
}

func readParserFixture(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "tests", "Fixtures", "parser", "service-reference.yaml"))
	if err != nil {
		t.Fatalf("read the parser fixture: %v", err)
	}

	return string(raw)
}

func loadCases(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "p09", "cases.json"))
	if err != nil {
		t.Fatalf("read the recorded cases: %v", err)
	}
	var cases map[string]any
	if err := yaml.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("decode the recorded cases: %v", err)
	}

	return cases
}

func assertMatches(t *testing.T, expected, actual any) {
	t.Helper()
	canonical, err := parser.Canonical(actual)
	if err != nil {
		t.Fatalf("canonicalize the result: %v", err)
	}
	mismatches := parser.Diff(expected, canonical)
	const show = 20
	for index, mismatch := range mismatches {
		if index == show {
			t.Errorf("%d more differences not shown", len(mismatches)-show)

			break
		}
		t.Error(mismatch.String())
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := parser.RepoRoot()
	if err != nil {
		t.Fatalf("resolve the repository root: %v", err)
	}

	return root
}

func mapping(t *testing.T, value any) map[string]any {
	t.Helper()
	typed, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("expected a mapping, got %T", value)
	}

	return typed
}

func list(t *testing.T, value any) []any {
	t.Helper()
	typed, ok := value.([]any)
	if !ok {
		t.Fatalf("expected a list, got %T", value)
	}

	return typed
}

func text(t *testing.T, value any) string {
	t.Helper()
	typed, ok := value.(string)
	if !ok {
		t.Fatalf("expected a string, got %T", value)
	}

	return typed
}

func truthy(value any) bool {
	flag, ok := value.(bool)
	if !ok {
		return value != nil
	}

	return flag
}

func stringMap(t *testing.T, value any) map[string]string {
	t.Helper()
	typed := map[string]string{}
	for key, item := range mapping(t, value) {
		typed[key] = text(t, item)
	}

	return typed
}

func boolMap(settings map[string]bool) map[string]any {
	typed := map[string]any{}
	for key, value := range settings {
		typed[key] = value
	}

	return typed
}

func stringsOf(values []string) []any {
	typed := make([]any, 0, len(values))
	for _, value := range values {
		typed = append(typed, value)
	}

	return typed
}

func emptyAsNil(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func unique(values []string) []string {
	seen := map[string]bool{}
	list := []string{}
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		list = append(list, value)
	}

	return list
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
