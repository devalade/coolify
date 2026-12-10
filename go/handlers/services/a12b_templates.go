package services

// A-12b: the one-click service template bundle that POST /services reads, the
// Go port of get_service_templates().

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	laravelconfig "go.laravel.com/config"
)

// a12bServiceTemplate is one entry of the template bundle.
type a12bServiceTemplate struct {
	// Compose is the base64 compose file of the template.
	Compose *string `json:"compose"`
	// Envs is the optional base64 env file that the template generates.
	Envs *string `json:"envs"`
}

// a12bTemplateFileName is constants.services.file_name.
const a12bTemplateFileName = "service-templates-latest.json"

// a12bServiceTemplates reads the bundle. ok reports whether a bundle was found,
// so an instance that has not pulled it yet answers the empty catalogue that
// PHP answers.
func a12bServiceTemplates(ctx context.Context) (map[string]a12bServiceTemplate, []string, bool) {
	path, ok := a12bServiceTemplatesPath(ctx)
	if !ok {
		return map[string]a12bServiceTemplate{}, nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]a12bServiceTemplate{}, nil, false
	}

	bundle := map[string]a12bServiceTemplate{}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return map[string]a12bServiceTemplate{}, nil, false
	}
	keys := make([]string, 0, len(bundle))
	for key := range bundle {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return bundle, keys, true
}

// a12bServiceTemplatesPath finds the bundle under the application base path,
// else under one of its parents. The parse runs from the package directory in
// the tests, where the bundle sits above the Go module.
func a12bServiceTemplatesPath(ctx context.Context) (string, bool) {
	base := laravelconfig.From(ctx).App.BasePath
	if base == "" {
		base = "."
	}
	if absolute, err := filepath.Abs(base); err == nil {
		base = absolute
	}
	candidate := base
	for depth := 0; depth < 5; depth++ {
		path := filepath.Join(candidate, "templates", a12bTemplateFileName)
		if _, err := os.Stat(path); err == nil {
			return path, true
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			break
		}
		candidate = parent
	}

	return "", false
}

// a12bResolveServiceTemplateKey is resolve_service_template_key(): a renamed
// template keeps its old key as an alias.
func a12bResolveServiceTemplateKey(serviceType string, templates map[string]a12bServiceTemplate) string {
	if strings.TrimSpace(serviceType) == "" || serviceType != "denoKV" {
		return serviceType
	}
	if _, ok := templates[serviceType]; ok {
		return serviceType
	}

	return "deno-kv"
}
