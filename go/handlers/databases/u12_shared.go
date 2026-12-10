package databases

// U-12: the database clone that the resource operations screen calls. It is
// the body of A11bClone without the token checks of the API.

import (
	"log/slog"

	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/jobs"
)

// U12Clone copies the database of the team to the destination: the row, its
// tags, storages, backup schedules, and variables. A queued job copies the
// volume data when cloneVolumes is set. A destination that the team does not
// own, or whose server cannot host resources, answers a problem instead of an
// error. The returned uuid is the one of the clone.
func U12Clone(r *web.Request, uuid string, teamID int64, destinationUUID, name string, cloneVolumes bool) (string, string, error) {
	row, found, err := a10DatabaseByUUID(r.Context(), uuid, teamID)
	if err != nil {
		return "", "", err
	}
	table, known := a11bTables[row.DatabaseType]
	if !found || !known {
		return "", "Database not found.", nil
	}
	database := a11bDatabase{Row: row, Morph: a10MorphOf(row.DatabaseType), ID: a10IDOf(row.Model), Table: table}

	destinationType, destinationID, failure := a11bCloneDestination(r, teamID, destinationUUID)
	if failure != nil {
		return "", "Destination not found.", nil
	}

	cloneUUID := a11bNewPublicID()
	if name == "" {
		name = a11bCloneName(a11RowName(database.Row), cloneUUID)
	}

	newID, err := a11bReplicateDatabase(r, database, cloneUUID, name, destinationType, destinationID)
	if err != nil {
		return "", "", err
	}
	if err := a11bCopyTags(r, database, newID); err != nil {
		return "", "", err
	}
	volumes, err := a11bCopyStorages(r, database, newID, cloneUUID, cloneVolumes)
	if err != nil {
		return "", "", err
	}
	if err := a11bCopyBackups(r, database, newID, teamID); err != nil {
		return "", "", err
	}
	if err := a11bCopyVariables(r, database, newID); err != nil {
		return "", "", err
	}

	if cloneVolumes && len(volumes) > 0 {
		sourceServer, err := a11ServerOf(r.Context(), database.Row)
		if err != nil {
			return "", "", err
		}
		targetServer, err := a11bServerOfDestination(r.Context(), destinationType, destinationID)
		if err != nil {
			return "", "", err
		}
		if sourceServer != nil && targetServer != nil {
			for _, volume := range volumes {
				targetServerID := targetServer.ID
				if _, err := queue.Dispatch(r, jobs.VolumeClone{
					SourceVolume:       volume.Source,
					TargetVolume:       volume.Target,
					SourceServerID:     sourceServer.ID,
					TargetServerID:     &targetServerID,
					PersistentVolumeID: volume.ID,
				}); err != nil {
					slog.WarnContext(r.Context(), "volume clone job failed on the sync queue",
						"database", cloneUUID, "volume", volume.Target, "error", err)
				}
			}
		}
	}

	return cloneUUID, "", nil
}
