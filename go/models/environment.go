package models

import (
	"cmp"
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Environment is one deployment stage (production, staging, ...) of a
// project. Its name is lowercased, trimmed and keeps no slashes, as the PHP
// setters do.
type Environment struct {
	ID              int64         `json:"id"`
	Name            string        `json:"name"`
	ProjectID       int64         `json:"project_id"`
	CreatedAt       *time.Time    `json:"created_at"`
	UpdatedAt       *time.Time    `json:"updated_at"`
	Description     *string       `json:"description"`
	UUID            string        `json:"uuid"`
	CanvasPositions *db.JSON[any] `json:"canvas_positions"`

	Project       *Project       `json:"project,omitzero" model:"belongs_to"`
	ResourceLinks []ResourceLink `json:"resource_links,omitzero" model:"has_many"`
}

// EnvironmentsOfProject lists a project's environments by name.
func EnvironmentsOfProject(projectID int64) *model.Builder[Environment] {
	return model.Query[Environment]().WhereEq("project_id", projectID).OrderBy("name")
}

// EnvironmentsOfTeam lists the environments of every project of a team, by
// name. It is the PHP ownedByCurrentTeam and ownedByCurrentTeamAPI scope with
// the team passed in.
func EnvironmentsOfTeam(teamID int64) *model.Builder[Environment] {
	projects := model.Query[Project]().WhereEq("team_id", teamID).Select("id")

	return model.Query[Environment]().WhereIn("project_id", projects).OrderBy("name")
}

// CompareEnvironmentNames orders environment names the way the PHP model does:
// production, staging and development first, then the rest by natural,
// case-insensitive order.
func CompareEnvironmentNames(first, second string) int {
	if byRank := cmp.Compare(environmentRank(first), environmentRank(second)); byRank != 0 {
		return byRank
	}

	return naturalCompareFold(first, second)
}

func environmentRank(name string) int {
	switch strings.ToLower(name) {
	case "production":
		return 0
	case "staging":
		return 1
	case "development":
		return 2
	default:
		return 3
	}
}

// naturalCompareFold compares two strings like strnatcasecmp: digit runs count
// as numbers, and letters compare without case.
func naturalCompareFold(first, second string) int {
	a, b := strings.ToLower(first), strings.ToLower(second)
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isASCIIDigit(a[i]) && isASCIIDigit(b[j]) {
			startA, startB := i, j
			for i < len(a) && isASCIIDigit(a[i]) {
				i++
			}
			for j < len(b) && isASCIIDigit(b[j]) {
				j++
			}
			if byNumber := compareDigitRuns(a[startA:i], b[startB:j]); byNumber != 0 {
				return byNumber
			}

			continue
		}
		if a[i] != b[j] {
			return cmp.Compare(a[i], b[j])
		}
		i++
		j++
	}

	return cmp.Compare(len(a)-i, len(b)-j)
}

func compareDigitRuns(first, second string) int {
	first = strings.TrimLeft(first, "0")
	second = strings.TrimLeft(second, "0")
	if byLength := cmp.Compare(len(first), len(second)); byLength != 0 {
		return byLength
	}

	return strings.Compare(first, second)
}

func isASCIIDigit(char byte) bool {
	return char >= '0' && char <= '9'
}

// Creating gives the environment its public id and applies the PHP setters.
func (e *Environment) Creating(_ context.Context) error {
	if e.UUID == "" {
		e.UUID = newPublicID()
	}
	e.Name = customizeEnvironmentName(e.Name)
	e.Description = stripTagsPointer(e.Description)

	return nil
}

// Updating applies the PHP setters to a name or description sent through
// db.Values.
func (e *Environment) Updating(_ context.Context, values db.Values) error {
	sanitizeNameValues(values, customizeEnvironmentName)
	sanitizeDescriptionValues(values)

	return nil
}

func customizeEnvironmentName(value string) string {
	return strings.ReplaceAll(strings.TrimSpace(strings.ToLower(value)), "/", "-")
}
