package models

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Project groups environments, and the resources they hold, for one team.
type Project struct {
	ID              int64         `json:"id"`
	UUID            string        `json:"uuid"`
	Name            string        `json:"name"`
	Description     *string       `json:"description"`
	TeamID          int64         `json:"team_id"`
	CreatedAt       *time.Time    `json:"created_at"`
	UpdatedAt       *time.Time    `json:"updated_at"`
	IconPath        *string       `json:"icon_path"`
	IconStorageType *string       `json:"icon_storage_type"`
	IconS3StorageID *int64        `json:"icon_s3_storage_id"`
	CanvasPosition  *db.JSON[any] `json:"canvas_position"`

	Team         *Team           `json:"team,omitzero" model:"belongs_to"`
	Settings     *ProjectSetting `json:"settings,omitzero" model:"has_one"`
	Environments []Environment   `json:"environments,omitzero" model:"has_many"`
}

// ProjectsOfTeam lists a team's projects the way the PHP scope does: ordered
// by name, ignoring case.
func ProjectsOfTeam(teamID int64) *model.Builder[Project] {
	return model.Query[Project]().WhereEq("team_id", teamID).OrderByRaw("lower(name)")
}

// Creating gives the project its public id and applies the PHP name and
// description setters.
func (p *Project) Creating(_ context.Context) error {
	if p.UUID == "" {
		p.UUID = newPublicID()
	}
	p.Name = stripTags(p.Name)
	p.Description = stripTagsPointer(p.Description)

	return nil
}

// Updating applies the PHP setters to a name or description sent through
// db.Values.
func (p *Project) Updating(_ context.Context, values db.Values) error {
	sanitizeNameValues(values, nil)
	sanitizeDescriptionValues(values)

	return nil
}
