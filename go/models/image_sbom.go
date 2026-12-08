package models

import (
	"time"

	"go.laravel.com/db"
)

// ImageSbom is the package list of one image on one server, shared by the
// resources that run it. The PHP model keeps no timestamps.
type ImageSbom struct {
	ID                int64                     `json:"id" db:"id"`
	ServerID          int64                     `json:"server_id" db:"server_id"`
	ImageID           string                    `json:"image_id" db:"image_id"`
	Platform          string                    `json:"platform" db:"platform"`
	Packages          db.JSON[[]map[string]any] `json:"packages" db:"packages"`
	PackagesTruncated bool                      `json:"packages_truncated" db:",default"`
	LastUsedAt        time.Time                 `json:"last_used_at" db:"last_used_at"`

	Server *Server     `json:"server,omitzero" model:"belongs_to"`
	Scans  []ImageScan `json:"scans,omitzero" model:"has_many"`
}
