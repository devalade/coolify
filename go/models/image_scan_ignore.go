package models

import (
	"context"
	"time"

	"go.laravel.com/model"
)

// ImageScanIgnore is a vulnerability or package a team chose to ignore, for one
// resource or, with a null ResourceType, for every resource of the team.
type ImageScanIgnore struct {
	ID              int64      `json:"id" db:"id"`
	UUID            string     `json:"uuid" db:"uuid"`
	TeamID          int64      `json:"team_id" db:"team_id"`
	ResourceType    *string    `json:"resource_type" db:"resource_type"`
	ResourceID      *int64     `json:"resource_id" db:"resource_id"`
	VulnerabilityID *string    `json:"vulnerability_id" db:"vulnerability_id"`
	Package         *string    `json:"package" db:"package"`
	Reason          string     `json:"reason" db:"reason"`
	ExpiresAt       *time.Time `json:"expires_at" db:"expires_at"`
	CreatedBy       *int64     `json:"created_by" db:"created_by"`
	CreatedAt       *time.Time `json:"created_at" db:"created_at"`
	UpdatedAt       *time.Time `json:"updated_at" db:"updated_at"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (i *ImageScanIgnore) Creating(_ context.Context) error {
	if i.UUID == "" {
		i.UUID = newPublicID()
	}

	return nil
}

// ImageScanIgnoresActive keeps the ignores that do not expire, and the ones
// that expire in the future.
func ImageScanIgnoresActive(q *model.Builder[ImageScanIgnore]) *model.Builder[ImageScanIgnore] {
	return q.WhereGroup(func(q *model.Builder[ImageScanIgnore]) *model.Builder[ImageScanIgnore] {
		return q.WhereNull("expires_at").OrWhereGt("expires_at", time.Now().UTC())
	})
}
