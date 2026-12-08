package imagescan

import (
	"encoding/json"
	"strconv"
)

// Package is one package row of a stored SBOM.
type Package struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Type     string   `json:"type"`
	Licenses []string `json:"licenses"`
	PURL     string   `json:"purl"`
	LayerID  string   `json:"layerId"`
}

// PackageFromArray reads a stored package row.
func PackageFromArray(data map[string]any) Package {
	return Package{
		ID:       e21String(data, "id"),
		Name:     e21String(data, "name"),
		Version:  e21String(data, "version"),
		Type:     e21String(data, "type"),
		Licenses: e21StringList(data["licenses"]),
		PURL:     e21String(data, "purl"),
		LayerID:  e21String(data, "layerId"),
	}
}

// Finding is one vulnerability finding of an image.
type Finding struct {
	ID         string   `json:"id"`
	Aliases    []string `json:"aliases"`
	Severity   string   `json:"severity"`
	Package    string   `json:"package"`
	Version    string   `json:"version"`
	Type       string   `json:"type"`
	ArtifactID string   `json:"artifactId"`
	FixedIn    *string  `json:"fixedIn"`
	FixState   string   `json:"fixState"`
	KEV        bool     `json:"kev"`
	EPSS       *float64 `json:"epss"`
	Risk       *float64 `json:"risk"`
	Summary    string   `json:"summary"`
	Layer      string   `json:"layer"`
	CVSSScore  *float64 `json:"cvssScore"`
	Title      string   `json:"title"`
	DisplayID  string   `json:"displayId"`
	Namespace  string   `json:"namespace"`
	MatchType  string   `json:"matchType"`
}

// FindingFromArray reads a stored finding row.
func FindingFromArray(data map[string]any) Finding {
	id := e21String(data, "id")
	aliases := e21StringList(data["aliases"])
	pkg := e21String(data, "package")
	version := e21String(data, "version")
	severity := e21StringDefault(data, "severity", "unknown")
	title := StoredTitle(e21String(data, "title"), pkg, version, severity)
	displayID := e21String(data, "displayId")
	if displayID == "" {
		displayID = DisplayIDFor(id, aliases)
	}

	return Finding{
		ID:         id,
		Aliases:    aliases,
		Severity:   severity,
		Package:    pkg,
		Version:    version,
		Type:       e21String(data, "type"),
		ArtifactID: e21String(data, "artifactId"),
		FixedIn:    e21OptionalString(data, "fixedIn"),
		FixState:   e21String(data, "fixState"),
		KEV:        e21Bool(data["kev"]),
		EPSS:       e21OptionalFloat(data["epss"]),
		Risk:       e21OptionalFloat(data["risk"]),
		Summary:    e21String(data, "summary"),
		Layer:      e21StringDefault(data, "layer", "app"),
		CVSSScore:  e21OptionalFloat(data["cvssScore"]),
		Title:      title,
		DisplayID:  displayID,
		Namespace:  e21String(data, "namespace"),
		MatchType:  e21String(data, "matchType"),
	}
}

// e21String reads a string field, accepting numbers as PHP does.
func e21String(data map[string]any, key string) string {
	value, ok := e21StringValue(data[key])
	if !ok {
		return ""
	}

	return value
}

func e21StringDefault(data map[string]any, key, fallback string) string {
	value, ok := data[key]
	if !ok || value == nil {
		return fallback
	}
	text, ok := e21StringValue(value)
	if !ok {
		return fallback
	}

	return text
}

func e21OptionalString(data map[string]any, key string) *string {
	value, ok := data[key]
	if !ok || value == nil {
		return nil
	}
	text, ok := e21StringValue(value)
	if !ok {
		return nil
	}

	return &text
}

func e21StringList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if direct, ok := value.([]string); ok {
			return append([]string{}, direct...)
		}
		if scalar, ok := e21StringValue(value); ok {
			return []string{scalar}
		}

		return []string{}
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := e21StringValue(item)
		if ok {
			result = append(result, text)
		}
	}

	return result
}

func e21Bool(value any) bool {
	result, _ := value.(bool)

	return result
}

func e21OptionalFloat(value any) *float64 {
	result, ok := e21FloatValue(value)
	if !ok {
		return nil
	}

	return &result
}

func e21FloatValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case bool:
		if typed {
			return 1, true
		}

		return 0, true
	case string:
		parsed, err := strconv.ParseFloat(typed, 64)
		if err != nil {
			return 0, false
		}

		return parsed, true
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false
		}

		return parsed, true
	default:
		return 0, false
	}
}
