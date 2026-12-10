package mcpserver

import (
	"net/url"
	"testing"

	"app/internal/mcp"
)

// TestX04bRegistersThePhpTools proves the port registers the 62 tools that
// X-04 left, with unique names and a usable schema.
func TestX04bRegistersThePhpTools(t *testing.T) {
	tools := x04bTools()
	if len(tools) != 62 {
		t.Fatalf("x04b registers %d tools, want the 62 tools of App\\Mcp\\Tools that X-04 left", len(tools))
	}

	seen := map[string]bool{}
	for _, tool := range tools {
		if tool.Name == "" {
			t.Fatal("a tool has no name")
		}
		if seen[tool.Name] {
			t.Fatalf("%s is registered twice", tool.Name)
		}
		seen[tool.Name] = true
		if tool.Schema == nil {
			t.Fatalf("%s has no schema", tool.Name)
		}
		if tool.Run == nil {
			t.Fatalf("%s has no run function", tool.Name)
		}
		if tool.Ability == "" && len(tool.AnyAbility) == 0 {
			if !tool.ReadOnly {
				t.Fatalf("%s writes but declares no ability", tool.Name)
			}
		}
	}

	for _, name := range []string{"manage_application", "control", "deploy", "get_logs", "list_unhealthy_resources", "manage_secret_manager"} {
		if !seen[name] {
			t.Fatalf("x04b does not register %s", name)
		}
	}
}

// TestX04bEveryActionNamesItsRouteOrSaysSo proves the table has no action with
// a handler but no route, and every action states its ability.
func TestX04bEveryActionNamesItsRouteOrSaysSo(t *testing.T) {
	for name, tool := range x04bActionTable {
		if len(tool.Actions) == 0 {
			t.Fatalf("%s has no action", name)
		}
		for _, action := range tool.Actions {
			if action.Ability == "" {
				t.Fatalf("%s/%s has no ability", name, action.Name)
			}
			if len(action.Variants) == 0 {
				if action.Handler != nil && action.GoPath == "" {
					t.Fatalf("%s/%s has a handler without a Go path", name, action.Name)
				}
				continue
			}
			for _, variant := range action.Variants {
				if variant.Handler != nil && variant.GoPath == "" {
					t.Fatalf("%s/%s/%s has a handler without a Go path", name, action.Name, variant.Resource)
				}
			}
		}
	}
}

// TestX04bRunsThePhpRouteOfAnAction proves the action runs the Go route of the
// same path, with its parameter names translated.
func TestX04bRunsThePhpRouteOfAnAction(t *testing.T) {
	target, err := x04bResolvePath("github-apps/{source_id}", "/github-apps/{github_app_id}", map[string]string{"source_id": "x04-app"})
	if err != nil {
		t.Fatal(err)
	}
	if target != "/github-apps/x04-app" {
		t.Fatalf("resolved %s", target)
	}

	if _, err := x04bResolvePath("tags/{tag_uuid}", "/tags/{uuid}", map[string]string{}); err == nil {
		t.Fatal("a missing path parameter was accepted")
	}
	if _, err := x04bResolvePath("tags/{tag_uuid}", "/tags/{uuid}", map[string]string{"tag_uuid": "../etc"}); err == nil {
		t.Fatal("a path traversal was accepted")
	}
}

// TestX04bEncodesQueryLikePhp proves the GET body is a PHP query string.
func TestX04bEncodesQueryLikePhp(t *testing.T) {
	encoded := x04bQuery(map[string]any{
		"z":     true,
		"a":     false,
		"page":  float64(2),
		"skip":  nil,
		"state": "fixed",
	})
	values, err := url.ParseQuery(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if values.Get("z") != "1" || values.Get("a") != "0" || values.Get("page") != "2" || values.Get("state") != "fixed" {
		t.Fatalf("encoded %s", encoded)
	}
	if values.Has("skip") {
		t.Fatalf("encoded a nil value: %s", encoded)
	}
}

// TestX04bToolVisibilityIsCumulative proves an action-grouped tool is visible
// to a token that holds any one of its action abilities.
func TestX04bToolVisibilityIsCumulative(t *testing.T) {
	tool := x04bActionTable["manage_registry"].tool()
	readSensitive := mcp.Actor{Abilities: []string{"read:sensitive"}}
	deploy := mcp.Actor{Abilities: []string{"deploy"}}
	none := mcp.Actor{Abilities: []string{"read"}}

	if !tool.UsableBy(readSensitive) {
		t.Fatal("manage_registry is hidden from a read:sensitive token")
	}
	if !tool.UsableBy(deploy) {
		t.Fatal("manage_registry is hidden from a deploy token")
	}
	if tool.UsableBy(none) {
		t.Fatal("manage_registry is visible to a token with no action ability")
	}
}
