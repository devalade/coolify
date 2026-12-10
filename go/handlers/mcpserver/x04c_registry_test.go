package mcpserver

import (
	"strings"
	"testing"
)

// TestX04cEveryActionRunsAPortedRoute is the X-04c gate: every action of the
// REST action table names a Go route now, so no tool answers "not available
// over this port yet" for a missing REST endpoint.
func TestX04cEveryActionRunsAPortedRoute(t *testing.T) {
	for name, tool := range x04bActionTable {
		for _, action := range tool.Actions {
			if len(action.Variants) == 0 {
				if action.GoPath == "" || action.Handler == nil {
					t.Fatalf("%s/%s has no ported route", name, action.Name)
				}
				x04cAssertPath(t, name, action.Name, action.Path, action.GoPath)

				continue
			}
			for _, variant := range action.Variants {
				if variant.GoPath == "" || variant.Handler == nil {
					t.Fatalf("%s/%s/%s has no ported route", name, action.Name, variant.Resource)
				}
				x04cAssertPath(t, name, action.Name+"/"+variant.Resource, variant.PHPPath, variant.GoPath)
			}
		}
	}
}

// x04cAssertPath proves the Go path uses the same parameters as the PHP path,
// and that a request for the action resolves.
func x04cAssertPath(t *testing.T, tool, action, phpPath, goPath string) {
	t.Helper()

	if !strings.HasPrefix(goPath, "/") {
		t.Fatalf("%s/%s: Go path %q is not absolute", tool, action, goPath)
	}
	params := map[string]string{}
	for _, param := range x04bPlaceholders(phpPath) {
		params[param] = "x04c" + param
	}
	if _, err := x04bResolvePath(phpPath, goPath, params); err != nil {
		t.Fatalf("%s/%s: %v", tool, action, err)
	}
}
