package u01

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// u01Activity is the activity_log row the monitor reads.
type u01Activity struct {
	ID          int64                    `db:"id"`
	Description string                   `db:"description"`
	SubjectType *string                  `db:"subject_type"`
	SubjectID   *int64                   `db:"subject_id"`
	CauserID    *int64                   `db:"causer_id"`
	Properties  *db.JSON[map[string]any] `db:"properties"`
	Event       *string                  `db:"event"`
}

// U01ActivityPayload is the answer of GET /activity/{id}.
type U01ActivityPayload struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	Output     string `json:"output"`
	ExitCode   *int   `json:"exitCode"`
	Header     string `json:"header"`
	Found      bool   `json:"found"`
	PollActive bool   `json:"pollActive"`
}

// U01Activity answers GET /activity/{id}, the poll of the activity monitor.
// A user sees an activity only when the user may update the resource it ran
// for, because the output can contain secrets.
func U01Activity(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return u01NotFound("Activity not found.")
	}

	row, err := u01FindActivity(r.Context(), id)
	if err != nil {
		if db.IsNotFound(err) || u01ErrMissingTable(err) {
			return web.JSON(U01ActivityPayload{Found: false})
		}
		return web.Fail(fmt.Errorf("load activity %d: %w", id, err))
	}

	allowed, err := u01CanReadActivity(r, user, row)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.JSON(U01ActivityPayload{Found: false})
	}

	payload := U01ActivityPayload{ID: row.ID, Found: true, Output: u01ActivityOutput(u01String(&row.Description))}
	if row.Properties != nil {
		if value, ok := row.Properties.V["exitCode"].(float64); ok {
			exit := int(value)
			payload.ExitCode = &exit
		}
		if value, ok := row.Properties.V["exitCode"].(string); ok {
			if exit, err := strconv.Atoi(value); err == nil {
				payload.ExitCode = &exit
			}
		}
	}
	switch {
	case payload.ExitCode == nil:
		payload.Status = "running"
	case *payload.ExitCode == 0:
		payload.Status = "finished"
	default:
		payload.Status = "failed"
	}
	payload.PollActive = payload.ExitCode == nil

	return web.JSON(payload)
}

// u01FindActivity loads one activity row.
func u01FindActivity(ctx context.Context, id int64) (u01Activity, error) {
	return db.Table("activity_log").WhereEq("id", id).First[u01Activity](ctx)
}

// u01CanReadActivity is ActivityMonitor::canReadActivity(): the user may update
// the subject, the service named in the properties, or the server named in the
// properties. It fails closed.
func u01CanReadActivity(r *web.Request, user *models.User, activity u01Activity) (bool, error) {
	ctx := r.Context()
	if activity.SubjectType != nil && activity.SubjectID != nil {
		if allowed, err := u01CanReadSubject(ctx, user, *activity.SubjectType, *activity.SubjectID); err != nil || allowed {
			return allowed, err
		}
	}

	if activity.Properties != nil {
		if value, ok := activity.Properties.V["type_uuid"].(string); ok && strings.TrimSpace(value) != "" {
			service, err := model.Query[models.Service]().WhereEq("uuid", value).First(ctx)
			if err == nil {
				return u01CanUpdateResource(ctx, user, &service)
			}
		}
		if value, ok := activity.Properties.V["server_uuid"].(string); ok && strings.TrimSpace(value) != "" {
			server, err := model.Query[models.Server]().WhereEq("uuid", value).First(ctx)
			if err == nil {
				return u01CanUpdateServer(ctx, user, &server)
			}
		}
	}

	return false, nil
}

// u01CanReadSubject resolves the polymorphic subject and checks update.
func u01CanReadSubject(ctx context.Context, user *models.User, morph string, id int64) (bool, error) {
	switch morph {
	case models.ServerMorphName:
		server, err := model.Find[models.Server](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateServer(ctx, user, &server)
	case models.ApplicationMorphName:
		row, err := model.Find[models.Application](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.ServiceMorphName:
		row, err := model.Find[models.Service](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandalonePostgresqlMorphName:
		row, err := model.Find[models.StandalonePostgresql](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneMysqlMorphName:
		row, err := model.Find[models.StandaloneMysql](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneMariadbMorphName:
		row, err := model.Find[models.StandaloneMariadb](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneMongodbMorphName:
		row, err := model.Find[models.StandaloneMongodb](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneRedisMorphName:
		row, err := model.Find[models.StandaloneRedis](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneKeydbMorphName:
		row, err := model.Find[models.StandaloneKeydb](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneDragonflyMorphName:
		row, err := model.Find[models.StandaloneDragonfly](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneClickhouseMorphName:
		row, err := model.Find[models.StandaloneClickhouse](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	case models.StandaloneSqliteMorphName:
		row, err := model.Find[models.StandaloneSqlite](ctx, id)
		if err != nil {
			return false, nil
		}
		return u01CanUpdateResource(ctx, user, &row)
	}

	return false, nil
}

// u01ActivityOutput is RunRemoteProcess::decodeOutput(): the chunks of the
// description, sorted by order, joined.
func u01ActivityOutput(description string) string {
	var chunks []struct {
		Order  int    `json:"order"`
		Output string `json:"output"`
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(description)))
	if err := decoder.Decode(&chunks); err != nil {
		return ""
	}
	sort.SliceStable(chunks, func(i, j int) bool { return chunks[i].Order < chunks[j].Order })
	var output strings.Builder
	for _, chunk := range chunks {
		output.WriteString(chunk.Output)
	}

	return output.String()
}
