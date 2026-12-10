package u01

import (
	"context"
	"fmt"
	"sort"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// u01UpdateNowResources lists the uuids of the team's resources that need a
// security update now. It is the dashboard subset of
// TeamVulnerabilities::updateNowResources().
func u01UpdateNowResources(ctx context.Context, teamID int64) ([]string, error) {
	scans, err := u01UpdateNowScanRows(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if len(scans) == 0 {
		return []string{}, nil
	}

	seen := map[string]bool{}
	uuids := make([]string, 0, len(scans))
	for _, scan := range scans {
		uuid, err := u01ScanResourceUUID(ctx, scan.ResourceType, scan.ResourceID)
		if err != nil {
			return nil, err
		}
		if uuid == "" || seen[uuid] {
			continue
		}
		seen[uuid] = true
		uuids = append(uuids, uuid)
	}
	sort.Strings(uuids)

	return uuids, nil
}

// u01UpdateNowScanRow is one completed scan with a fixed exploit finding.
type u01UpdateNowScanRow struct {
	ResourceType string `db:"resource_type"`
	ResourceID   int64  `db:"resource_id"`
}

// u01UpdateNowScanRows reads the completed scans of the team's servers whose
// summary has a fixed finding with an exploit signal.
func u01UpdateNowScanRows(ctx context.Context, teamID int64) ([]u01UpdateNowScanRow, error) {
	var rows []u01UpdateNowScanRow
	err := db.SelectInto(ctx, &rows, `
		select distinct s.resource_type, s.resource_id
		from image_scans s
		join servers v on v.id = s.server_id
		where v.team_id = ? and s.status = 'completed'
		  and (s.summary::jsonb #>> '{security,facts,counts,signal_fixed}') ~ '^[1-9][0-9]*$'`,
		teamID)
	if err != nil {
		return nil, fmt.Errorf("list the update-now scans of team %d: %w", teamID, err)
	}

	return rows, nil
}

// u01ScanResourceUUID resolves a scanned owner to the uuid the dashboard shows.
func u01ScanResourceUUID(ctx context.Context, morph string, id int64) (string, error) {
	switch morph {
	case models.ApplicationMorphName:
		row, err := model.Find[models.Application](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.ServiceMorphName:
		row, err := model.Find[models.Service](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandalonePostgresqlMorphName:
		row, err := model.Find[models.StandalonePostgresql](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneMysqlMorphName:
		row, err := model.Find[models.StandaloneMysql](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneMariadbMorphName:
		row, err := model.Find[models.StandaloneMariadb](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneMongodbMorphName:
		row, err := model.Find[models.StandaloneMongodb](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneRedisMorphName:
		row, err := model.Find[models.StandaloneRedis](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneKeydbMorphName:
		row, err := model.Find[models.StandaloneKeydb](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneDragonflyMorphName:
		row, err := model.Find[models.StandaloneDragonfly](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneClickhouseMorphName:
		row, err := model.Find[models.StandaloneClickhouse](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	case models.StandaloneSqliteMorphName:
		row, err := model.Find[models.StandaloneSqlite](ctx, id)
		if err != nil {
			return "", nil
		}
		return row.UUID, nil
	}

	return "", nil
}
