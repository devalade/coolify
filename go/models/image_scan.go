package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
)

// ImageScanStatus is the state of the scan of one image.
type ImageScanStatus string

const (
	ImageScanQueued    ImageScanStatus = "queued"
	ImageScanRunning   ImageScanStatus = "running"
	ImageScanCompleted ImageScanStatus = "completed"
	ImageScanFailed    ImageScanStatus = "failed"
)

// ImageScan is the scan result of one image for one resource on one server.
//
// ResourceType holds the resource's PHP morph name (for example
// App\Models\Application). The morph_to relationship arrives with the morph
// map in M-16, together with the models it can point at.
type ImageScan struct {
	ID                int64                      `json:"id" db:"id"`
	UUID              string                     `json:"uuid" db:"uuid"`
	ServerID          int64                      `json:"server_id" db:"server_id"`
	ImageSbomID       *int64                     `json:"image_sbom_id" db:"image_sbom_id"`
	ImageID           string                     `json:"image_id" db:"image_id"`
	RepoDigest        *string                    `json:"repo_digest" db:"repo_digest"`
	ResourceType      string                     `json:"resource_type" db:"resource_type"`
	ResourceID        int64                      `json:"resource_id" db:"resource_id"`
	ImageRef          string                     `json:"image_ref" db:"image_ref"`
	DeploymentQueueID *int64                     `json:"deployment_queue_id" db:"deployment_queue_id"`
	Status            ImageScanStatus            `json:"status" db:"status"`
	ErrorCode         *ImageScanErrorCode        `json:"error_code" db:"error_code"`
	ErrorContext      *db.JSON[map[string]any]   `json:"error_context" db:"error_context"`
	Summary           *db.JSON[map[string]any]   `json:"summary" db:"summary"`
	Findings          *db.JSON[[]map[string]any] `json:"findings" db:"findings"`
	Candidates        *db.JSON[any]              `json:"candidates" db:"candidates"`
	BaseImageRef      *string                    `json:"base_image_ref" db:"base_image_ref"`
	BuildsImage       bool                       `json:"builds_image" db:"builds_image,default"`
	IsBaseline        bool                       `json:"is_baseline" db:"is_baseline"`
	GrypeDBBuiltAt    *time.Time                 `json:"grype_db_built_at" db:"grype_db_built_at"`
	ScannedAt         *time.Time                 `json:"scanned_at" db:"scanned_at"`
	CreatedAt         *time.Time                 `json:"created_at" db:"created_at"`
	UpdatedAt         *time.Time                 `json:"updated_at" db:"updated_at"`

	Server          *Server                     `json:"server,omitzero" model:"belongs_to"`
	SBOM            *ImageSbom                  `json:"sbom,omitzero" model:"belongs_to,foreign_key=image_sbom_id"`
	DeploymentQueue *ApplicationDeploymentQueue `json:"deployment_queue,omitzero" model:"belongs_to,foreign_key=deployment_queue_id"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (s *ImageScan) Creating(_ context.Context) error {
	if s.UUID == "" {
		s.UUID = newPublicID()
	}

	return nil
}

// CandidateEntries returns the entries of the candidates column. The column is
// written as {status, checked_at, entries}; older rows hold a bare list.
func (s *ImageScan) CandidateEntries() []map[string]any {
	candidates := s.m14Candidates()
	if candidates == nil {
		return nil
	}

	var entries any
	switch candidates := candidates.(type) {
	case []any:
		entries = candidates
	case map[string]any:
		entries = candidates["entries"]
	}

	list, ok := entries.([]any)
	if !ok {
		return nil
	}
	kept := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if item, ok := entry.(map[string]any); ok {
			kept = append(kept, item)
		}
	}

	return kept
}

// CandidateStatus is the result of the last candidate check: ok, no_better,
// cannot_compare, auth_required, or failed. Nil before the first check.
func (s *ImageScan) CandidateStatus() *string {
	candidates, ok := s.m14Candidates().(map[string]any)
	if !ok {
		return nil
	}
	status, ok := candidates["status"].(string)
	if !ok {
		return nil
	}

	return &status
}

// UpdateCandidates returns the better candidates Coolify can switch to: newer
// tags of the same line first, then a newer build of the same tag. A major
// version is never one of them.
func (s *ImageScan) UpdateCandidates() []map[string]any {
	current, ok := m14ParseImageRef(s.ImageRef)
	if !ok || current.Digest != nil {
		return nil
	}

	currentTag := "latest"
	if current.Tag != nil {
		currentTag = *current.Tag
	}
	var line, sameTag []map[string]any
	for _, entry := range s.CandidateEntries() {
		if better, ok := entry["better"].(bool); !ok || !better {
			continue
		}
		refText, ok := entry["ref"].(string)
		if !ok {
			continue
		}
		ref, ok := m14ParseImageRef(refText)
		if !ok {
			continue
		}
		if ref.QualifiedName() != current.QualifiedName() || ref.Digest != nil || ref.Tag == nil {
			continue
		}

		kind, _ := entry["kind"].(string)
		switch {
		case kind == "line" && *ref.Tag != currentTag:
			line = append(line, entry)
		case kind == "same_tag" && *ref.Tag == currentTag:
			sameTag = append(sameTag, entry)
		}
	}

	return append(line, sameTag...)
}

// m14Candidates decodes the candidates column, which may hold a list or a map.
func (s *ImageScan) m14Candidates() any {
	if s.Candidates == nil {
		return nil
	}

	return s.Candidates.V
}

// m14ImageRef is a Docker image reference split into its registry, repository,
// tag, and digest. It mirrors App\Services\ImageScan\ImageRef, which the scan
// engine of E-21 replaces.
type m14ImageRef struct {
	Registry   string
	Repository string
	Tag        *string
	Digest     *string
}

// QualifiedName is the registry and repository without a tag or digest.
func (r m14ImageRef) QualifiedName() string {
	return r.Registry + "/" + r.Repository
}

// m14ParseImageRef splits an image reference. Docker reads `name:tag@digest`
// by its digest alone, so the tag only has to be valid.
func m14ParseImageRef(ref string) (m14ImageRef, bool) {
	if ref == "" {
		return m14ImageRef{}, false
	}
	if name, tag, digest, ok := m14SplitTagAndDigest(ref); ok {
		if !m14IsValidImageTag(tag) {
			return m14ImageRef{}, false
		}
		ref = name + digest
	}

	name := ref
	var tag, digest *string
	if at := strings.Index(ref, "@"); at >= 0 {
		digestValue := ref[at+1:]
		if !m14IsValidImageDigest(digestValue) {
			return m14ImageRef{}, false
		}
		name = ref[:at]
		digest = &digestValue
	} else if colon := strings.LastIndex(ref, ":"); colon >= 0 && colon > strings.LastIndex(ref, "/") {
		tagValue := ref[colon+1:]
		if !m14IsValidImageTag(tagValue) {
			return m14ImageRef{}, false
		}
		name = ref[:colon]
		tag = &tagValue
	}
	if name == "" {
		return m14ImageRef{}, false
	}

	registry := "docker.io"
	repository := name
	if parts := strings.SplitN(name, "/", 2); len(parts) == 2 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		registry, repository = parts[0], parts[1]
	}
	if registry == "index.docker.io" {
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}

	return m14ImageRef{Registry: registry, Repository: repository, Tag: tag, Digest: digest}, true
}

// m14SplitTagAndDigest splits `name:tag@digest` into its parts.
func m14SplitTagAndDigest(ref string) (name, tag, digest string, ok bool) {
	at := strings.Index(ref, "@")
	if at < 0 {
		return "", "", "", false
	}
	nameAndTag, digest := ref[:at], ref[at:]
	colon := strings.LastIndex(nameAndTag, ":")
	if colon < 0 || colon < strings.LastIndex(nameAndTag, "/") {
		return "", "", "", false
	}

	return nameAndTag[:colon], nameAndTag[colon+1:], digest, true
}

// m14IsValidImageTag reports whether tag matches [A-Za-z0-9_][A-Za-z0-9._-]{0,127}.
func m14IsValidImageTag(tag string) bool {
	if tag == "" || len(tag) > 128 {
		return false
	}
	for i, r := range tag {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' && i == 0:
		case (r == '.' || r == '_' || r == '-') && i > 0:
		default:
			return false
		}
	}

	return true
}

// m14IsValidImageDigest reports whether digest matches sha256:<64 lowercase hex>.
func m14IsValidImageDigest(digest string) bool {
	const prefix = "sha256:"
	if !strings.HasPrefix(digest, prefix) || len(digest) != len(prefix)+64 {
		return false
	}
	for _, r := range digest[len(prefix):] {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}

	return true
}
