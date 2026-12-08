package models

import (
	"time"

	"go.laravel.com/db"
)

// ImageScanNotificationState is what the image security notifications told the
// team about one resource, see ScanNotifications. A baseline row records
// findings and fixes without notifying until it ends.
//
// ResourceType holds the resource's PHP morph name. The morph_to relationship
// arrives with the morph map in M-16.
type ImageScanNotificationState struct {
	ID                        int64              `json:"id" db:"id"`
	ResourceType              string             `json:"resource_type" db:"resource_type"`
	ResourceID                int64              `json:"resource_id" db:"resource_id"`
	TeamID                    int64              `json:"team_id" db:"team_id"`
	NotifiedIDs               *db.JSON[[]string] `json:"notified_ids" db:"notified_ids"`
	NotifiedCandidates        *db.JSON[[]string] `json:"notified_candidates" db:"notified_candidates"`
	DigestIDs                 *db.JSON[[]string] `json:"digest_ids" db:"digest_ids"`
	CheckReported             bool               `json:"check_reported" db:",default"`
	HeldDigests               int16              `json:"held_digests" db:",default"`
	IsBaseline                bool               `json:"is_baseline" db:"is_baseline"`
	BaselineDeploymentQueueID *int64             `json:"baseline_deployment_queue_id" db:"baseline_deployment_queue_id"`
	CreatedAt                 *time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt                 *time.Time         `json:"updated_at" db:"updated_at"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}
