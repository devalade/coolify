package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Tag labels applications and services of a team. Its name is stored
// lowercased, as the PHP setter does.
type Tag struct {
	ID        int64      `json:"id"`
	UUID      string     `json:"uuid"`
	Name      string     `json:"name"`
	TeamID    *int64     `json:"team_id"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// TagsOfTeam lists a team's tags by name.
func TagsOfTeam(teamID int64) *model.Builder[Tag] {
	return model.Query[Tag]().WhereEq("team_id", teamID).OrderBy("name")
}

// Creating gives the tag its public id and lowercases its name.
func (t *Tag) Creating(_ context.Context) error {
	if t.UUID == "" {
		t.UUID = newPublicID()
	}
	t.Name = customizeTagName(t.Name)

	return nil
}

// Updating lowercases a name sent through db.Values.
func (t *Tag) Updating(_ context.Context, values db.Values) error {
	sanitizeNameValues(values, customizeTagName)

	return nil
}

func customizeTagName(value string) string {
	return strings.ToLower(value)
}
