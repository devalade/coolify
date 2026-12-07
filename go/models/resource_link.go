package models

import (
	"context"
	"time"
)

// ResourceLink is a line between two resources of one environment on the
// environment canvas. It is display-only: deleting a resource removes its
// links, but a link changes no deployment.
//
// SourceType and TargetType hold PHP morph names. The morph_to relationships
// arrive with the morph map in M-16.
type ResourceLink struct {
	ID            int64      `json:"id"`
	UUID          string     `json:"uuid"`
	EnvironmentID int64      `json:"environment_id"`
	SourceType    string     `json:"source_type"`
	SourceID      int64      `json:"source_id"`
	TargetType    string     `json:"target_type"`
	TargetID      int64      `json:"target_id"`
	Label         *string    `json:"label"`
	CreatedBy     *int64     `json:"created_by"`
	CreatedAt     *time.Time `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at"`

	Environment *Environment `json:"environment,omitzero" model:"belongs_to"`
}

// Creating gives the link its public id, as the PHP BaseModel does.
func (l *ResourceLink) Creating(_ context.Context) error {
	if l.UUID == "" {
		l.UUID = newPublicID()
	}

	return nil
}
