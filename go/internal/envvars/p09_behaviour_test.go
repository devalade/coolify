package envvars_test

import (
	"testing"

	"app/internal/envvars"
)

// TestResolveShared follows resolveSharedEnvironmentVariables(): the value is
// trimmed, a known scope with a value is replaced, and everything else stays.
func TestResolveShared(t *testing.T) {
	values := map[string]string{
		"team.DATABASE_PASSWORD": "secret",
		"environment.SHARED_KEY": "shared",
	}
	lookup := func(reference envvars.SharedReference) (string, bool) {
		value, ok := values[reference.Type+"."+reference.Key]

		return value, ok
	}

	cases := map[string]string{
		"{{team.DATABASE_PASSWORD}}":                            "secret",
		"  {{ team.DATABASE_PASSWORD }}  ":                      "secret",
		"{{environment.SHARED_KEY}}-{{environment.SHARED_KEY}}": "shared-shared",
		"prefix {{project.MISSING}} suffix":                     "prefix {{project.MISSING}} suffix",
		"{{unknown.TYPE}}":                                      "{{unknown.TYPE}}",
		"   ":                                                   "",
		"":                                                      "",
	}
	for value, expected := range cases {
		if actual := envvars.ResolveShared(value, lookup); actual != expected {
			t.Errorf("resolve %q: expected %q, got %q", value, expected, actual)
		}
	}
}

func TestShouldBeUnsetKeepsAStoredValue(t *testing.T) {
	value := "stored"
	if envvars.ShouldBeUnset("services:\n  web:\n    environment:\n      - KEY\n", "KEY", &value) {
		t.Error("a variable with a stored value is not unset")
	}
}

// TestGenerateHasNoValueForNonMagicCommands pins the commands that generate
// nothing, which is the PHP null: the domain declarations, an unknown command,
// and a Supabase token without its signing key.
func TestGenerateHasNoValueForNonMagicCommands(t *testing.T) {
	for _, command := range []string{"FQDN", "URL", "NAME", "FOO", ""} {
		if value, ok, err := envvars.Generate(command, envvars.Options{}); ok || err != nil {
			t.Errorf("%q: expected no value, got %q (error %v)", command, value, err)
		}
	}
}

func TestPassthroughKeys(t *testing.T) {
	cases := []struct {
		name        string
		environment any
		expected    []string
	}{
		{"list", []any{"KEY=value", "BARE", "EMPTY=", "BARE"}, []string{"BARE"}},
		{"map", map[string]any{"BARE": nil, "VALUE": "x"}, []string{"BARE"}},
		{"scalar", "KEY=value", []string{}},
	}
	for _, c := range cases {
		actual := envvars.PassthroughKeys(c.environment)
		if len(actual) != len(c.expected) {
			t.Errorf("%s: expected %v, got %v", c.name, c.expected, actual)

			continue
		}
		for index, key := range c.expected {
			if actual[index] != key {
				t.Errorf("%s: expected %v, got %v", c.name, c.expected, actual)

				break
			}
		}
	}
	if !envvars.IsSharedReference("{{team.KEY}}") || envvars.IsSharedReference("plain") {
		t.Error("IsSharedReference does not find a shared reference")
	}
}
