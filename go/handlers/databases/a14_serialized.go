package databases

import (
	"context"

	"app/models"
)

// A14FindDatabase returns a standalone database of the token team by its uuid,
// as queryDatabaseByUuidWithinTeam() does for the storage backup endpoints. It
// reuses the lookup of A-10 so both endpoints resolve a database the same way.
func A14FindDatabase(ctx context.Context, uuid string, teamID int64) (models.Resource, bool, error) {
	row, found, err := a10DatabaseByUUID(ctx, uuid, teamID)
	if err != nil || !found {
		return nil, false, err
	}
	resource, ok := row.Model.(models.Resource)
	if !ok {
		return nil, false, nil
	}

	return resource, true, nil
}
