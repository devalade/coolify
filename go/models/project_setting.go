package models

import "time"

// ProjectSetting is the settings row every project gets when it is created. It
// holds no settings of its own yet.
type ProjectSetting struct {
	ID        int64      `json:"id"`
	ProjectID int64      `json:"project_id"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`

	Project *Project `json:"project,omitzero" model:"belongs_to"`
}
