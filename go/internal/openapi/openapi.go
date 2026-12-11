// Package openapi compares the REST routes of the Go router with the OpenAPI
// document that the PHP application generates (openapi.json at the repository
// root, written by `php artisan generate:openapi`).
//
// PHP does not serve the document from a route, so Go does not either. The
// document is the contract of the API: this package derives the operations
// from the Go router and reports every difference from it.
package openapi

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.laravel.com/web"
)

// APIPrefix is the path of the API in front of every spec path.
const APIPrefix = "/api/v1"

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// Operation is one method on one path, from either side.
type Operation struct {
	Method string
	// Path has the form of the spec, for example /servers/{uuid}.
	Path       string
	PathParams []string
	// Source names the Go handler or the spec operationId.
	Source string
}

// Key identifies an operation by method and path shape. The names of path
// parameters do not take part, so /team/envs/{env_id} and /team/envs/{id} are
// the same operation; a name difference is reported on its own.
func (o Operation) Key() string {
	return o.Method + " " + shape(o.Path)
}

var param = regexp.MustCompile(`\{[^}/]+\}`)

func shape(path string) string {
	return param.ReplaceAllString(path, "{}")
}

func pathParams(path string) []string {
	var names []string
	for _, match := range param.FindAllString(path, -1) {
		names = append(names, strings.Trim(match, "{}"))
	}
	return names
}

// FromRoutes returns the v1 operations of the router. routes must come from a
// router that mounts the API under /api. HEAD, the unversioned /api/health and
// /api/version, and fallback routes are not part of the spec.
func FromRoutes(routes []web.Route) []Operation {
	var operations []Operation
	for _, route := range routes {
		path, ok := strings.CutPrefix(route.URI, APIPrefix)
		if !ok || path == "" || !strings.HasPrefix(path, "/") {
			continue
		}
		for _, method := range route.Methods {
			if !slices.Contains(httpMethods, method) {
				continue
			}
			operations = append(operations, Operation{
				Method:     method,
				Path:       path,
				PathParams: pathParams(path),
				Source:     route.Handler,
			})
		}
	}
	return operations
}

// Spec is the part of an OpenAPI document that the comparison reads.
type Spec struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Parameters map[string]specParameter `json:"parameters"`
	} `json:"components"`
}

type specParameter struct {
	Ref    string `json:"$ref"`
	Name   string `json:"name"`
	In     string `json:"in"`
	Schema struct {
		Enum []string `json:"enum"`
	} `json:"schema"`
}

type specOperation struct {
	OperationID string          `json:"operationId"`
	Parameters  []specParameter `json:"parameters"`
}

// LoadSpec reads an OpenAPI JSON document.
func LoadSpec(path string) (*Spec, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read spec: %w", err)
	}
	var spec Spec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}
	return &spec, nil
}

// Operations returns the operations of the spec with their declared path
// parameters.
func (s *Spec) Operations() ([]Operation, error) {
	var operations []Operation
	for path, item := range s.Paths {
		for method, raw := range item {
			upper := strings.ToUpper(method)
			if !slices.Contains(httpMethods, upper) {
				continue
			}
			var operation specOperation
			if err := json.Unmarshal(raw, &operation); err != nil {
				return nil, fmt.Errorf("parse %s %s: %w", upper, path, err)
			}
			var params []string
			paths := []string{path}
			for _, p := range operation.Parameters {
				p = s.resolve(p)
				if p.In != "path" {
					continue
				}
				params = append(params, p.Name)
				// PHP writes /{resource_type}/{uuid}/... once, with the types
				// in an enum; Go registers one route per type.
				if len(p.Schema.Enum) > 0 {
					var expanded []string
					for _, p2 := range paths {
						for _, value := range p.Schema.Enum {
							expanded = append(expanded, strings.ReplaceAll(p2, "{"+p.Name+"}", value))
						}
					}
					paths = expanded
				}
			}
			for _, expanded := range paths {
				operations = append(operations, Operation{
					Method:     upper,
					Path:       expanded,
					PathParams: slices.DeleteFunc(slices.Clone(params), func(name string) bool { return !strings.Contains(expanded, "{"+name+"}") }),
					Source:     operation.OperationID,
				})
			}
		}
	}
	return operations, nil
}

func (s *Spec) resolve(p specParameter) specParameter {
	name, ok := strings.CutPrefix(p.Ref, "#/components/parameters/")
	if !ok {
		return p
	}
	return s.Components.Parameters[name]
}

// Difference is one finding of the comparison.
type Difference struct {
	// Kind is go-only, spec-only, or param-names.
	Kind string
	// Key is "METHOD /path" in the form of the side that has it; for
	// param-names it is the Go key.
	Key    string
	Detail string
}

// String is the line format of the known-differences file.
func (d Difference) String() string {
	return d.Kind + " " + d.Key
}

// Compare lists the operations that only one side has, and the operations
// whose path parameter names differ.
func Compare(goOps, specOps []Operation) []Difference {
	specByKey := index(specOps)
	goByKey := index(goOps)

	var diffs []Difference
	for key, op := range goByKey {
		other, ok := specByKey[key]
		if !ok {
			diffs = append(diffs, Difference{Kind: "go-only", Key: op.Method + " " + op.Path, Detail: op.Source})
			continue
		}
		if !sameSet(op.PathParams, other.PathParams) {
			diffs = append(diffs, Difference{
				Kind:   "param-names",
				Key:    op.Method + " " + op.Path,
				Detail: fmt.Sprintf("go %v, spec %v (%s)", op.PathParams, other.PathParams, other.Path),
			})
		}
	}
	for key, op := range specByKey {
		if _, ok := goByKey[key]; !ok {
			diffs = append(diffs, Difference{Kind: "spec-only", Key: op.Method + " " + op.Path, Detail: op.Source})
		}
	}
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].String() < diffs[j].String() })
	return diffs
}

func index(operations []Operation) map[string]Operation {
	byKey := make(map[string]Operation, len(operations))
	for _, op := range operations {
		byKey[op.Key()] = op
	}
	return byKey
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Document is the OpenAPI document the Go router can state by itself: the
// paths, the methods, and the path parameters. Everything else in the PHP
// document comes from annotations on PHP controllers, which Go does not have
// (task A-21b).
func Document(operations []Operation) map[string]any {
	paths := map[string]map[string]any{}
	for _, op := range operations {
		var params []map[string]any
		for _, name := range op.PathParams {
			params = append(params, map[string]any{
				"name": name, "in": "path", "required": true,
				"schema": map[string]any{"type": "string"},
			})
		}
		item, ok := paths[op.Path]
		if !ok {
			item = map[string]any{}
			paths[op.Path] = item
		}
		entry := map[string]any{"x-go-handler": op.Source}
		if params != nil {
			entry["parameters"] = params
		}
		item[strings.ToLower(op.Method)] = entry
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "Coolify", "version": "0.1"},
		"paths":   paths,
	}
}
