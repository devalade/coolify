package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyTag reports whether the user may list tags.
func ViewAnyTag() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewTag reports whether the user belongs to the team of the tag.
func ViewTag(tag *models.Tag) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		if tag.TeamID == nil {
			return auth.Allow(false)
		}

		member, err := memberOfTeam(ctx, user, *tag.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// CreateTag reports whether the user may add a tag in the current team. Tags
// are team-wide, so this needs team-wide write.
func CreateTag(teamID int64) auth.Ability[models.User] {
	return tagAdministration(teamID)
}

// UpdateTag reports whether the user may change the tag.
func UpdateTag(tag *models.Tag) auth.Ability[models.User] {
	return tagAdministration(tagTeamID(tag))
}

// DeleteTag reports whether the user may delete the tag.
func DeleteTag(tag *models.Tag) auth.Ability[models.User] {
	return tagAdministration(tagTeamID(tag))
}

// RestoreTag reports whether the user may restore a deleted tag. Tags are
// never restored.
func RestoreTag(_ *models.Tag) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteTag reports whether the user may delete a tag permanently. Tags
// are never force-deleted.
func ForceDeleteTag(_ *models.Tag) auth.Ability[models.User] {
	return denyEverything()
}

// tagTeamID reads the team of a tag, which a legacy row can leave empty.
func tagTeamID(tag *models.Tag) int64 {
	if tag.TeamID == nil {
		return 0
	}

	return *tag.TeamID
}

func tagAdministration(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelWrite, teamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
