package jobs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/resourceops"
	"app/models"
	"app/notifications"
)

// NotifyResourceStopped is App\Jobs\NotifyResourceStoppedJob: a status check
// queues it after a delay, and it tells the team when the resource is still
// stopped, was not stopped by Coolify, and is not deploying.
type NotifyResourceStopped struct {
	Kind string
	ID   int64
	// Notify sends the message. Nil queues the StatusChanged notification.
	Notify func(ctx context.Context, notification notifications.TeamNotification) `json:"-"`
}

// JobOptions matches the PHP job: one try on the high queue.
func (NotifyResourceStopped) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1}
}

// DispatchNotifyResourceStopped queues the check after the confirmation delay.
func DispatchNotifyResourceStopped(ctx context.Context, kind string, id int64) error {
	delay := resourceops.ConfirmationDelaySeconds
	_, err := queue.Delay(time.Duration(delay)*time.Second).Dispatch(ctx, NotifyResourceStopped{Kind: kind, ID: id})

	return err
}

// Handle checks the resource again and sends the notification.
func (j NotifyResourceStopped) Handle(ctx context.Context) error {
	stopped, err := e26StoppedResource(ctx, j.Kind, j.ID)
	if err != nil {
		return err
	}
	if stopped == nil {
		return nil
	}

	deploying := j.isDeploying(ctx, stopped)
	if !resourceops.ShouldNotifyStopped(stopped.status, stopped.restartLimitReached, stopped.stopExpected, deploying) {
		return nil
	}

	notification := stopped.notification(ctx)
	if j.Notify != nil {
		j.Notify(ctx, notification)

		return nil
	}
	team, err := model.Find[models.Team](ctx, stopped.teamID)
	if err != nil {
		return fmt.Errorf("load the team of %s %d: %w", j.Kind, j.ID, err)
	}

	return notifications.Queue(ctx, &team, notification)
}

// isDeploying reports whether a queued or running deployment will restart the
// resource, which makes the stop temporary.
func (j NotifyResourceStopped) isDeploying(ctx context.Context, stopped *e26Stopped) bool {
	if stopped.applicationID == 0 {
		return false
	}
	count, err := db.Select[int](ctx,
		"select count(*) from application_deployment_queues where application_id = ? and pull_request_id = ? and status in ('queued', 'in_progress')",
		stopped.applicationID, stopped.pullRequestID)

	return err == nil && len(count) > 0 && count[0] > 0
}

// e26Stopped is the state that the notify check reads.
type e26Stopped struct {
	kind                string
	id                  int64
	name                string
	uuid                string
	status              string
	restartLimitReached bool
	stopExpected        bool
	morphName           string
	teamID              int64
	applicationID       int64
	pullRequestID       int
	build               func(ctx context.Context) notifications.TeamNotification
}

func (s *e26Stopped) notification(ctx context.Context) notifications.TeamNotification {
	return s.build(ctx)
}

// e26StoppedResource loads the state of a resource, or nil when its row is
// gone (the job deletes itself then, as deleteWhenMissingModels does).
func e26StoppedResource(ctx context.Context, kind string, id int64) (*e26Stopped, error) {
	switch kind {
	case "application":
		application, err := model.Query[models.Application]().With("environment.project", "settings").Find(ctx, id)
		if err != nil {
			return nil, e26NullOrNotFound(err)
		}
		if application.Trashed() {
			return nil, nil
		}
		stopped := &e26Stopped{
			kind:                kind,
			id:                  application.ID,
			name:                application.Name,
			uuid:                application.UUID,
			status:              application.Status,
			restartLimitReached: application.RestartLimitReached,
			morphName:           models.ApplicationMorphName,
			applicationID:       application.ID,
			build: func(ctx context.Context) notifications.TeamNotification {
				return notifications.NewStatusChangedForApplication(ctx, &application)
			},
		}
		stopped.stopExpected = resourceops.StopIsExpected(ctx, stopped.morphName, stopped.id)
		stopped.teamID = e26TeamIDOf(application.Environment)

		return stopped, nil
	case "application-preview":
		preview, err := model.Query[models.ApplicationPreview]().With("application.environment.project").Find(ctx, id)
		if err != nil {
			return nil, e26NullOrNotFound(err)
		}
		if preview.DeletedAt != nil || preview.Application == nil {
			return nil, nil
		}
		application := preview.Application
		stopped := &e26Stopped{
			kind:                kind,
			id:                  preview.ID,
			name:                application.Name + " PR #" + strconv.FormatInt(int64(preview.PullRequestID), 10),
			uuid:                preview.UUID,
			status:              preview.Status,
			restartLimitReached: preview.RestartLimitReached,
			morphName:           models.ApplicationPreviewMorphName,
			applicationID:       application.ID,
			pullRequestID:       int(preview.PullRequestID),
			build: func(ctx context.Context) notifications.TeamNotification {
				return notifications.NewStatusChangedForPreview(ctx, &preview)
			},
		}
		stopped.stopExpected = resourceops.StopIsExpected(ctx, stopped.morphName, stopped.id)
		stopped.teamID = e26TeamIDOf(application.Environment)

		return stopped, nil
	}

	kindInfo, ok := e26DatabaseKinds[kind]
	if !ok {
		return nil, nil
	}
	rows, err := db.Select[e26StoppedDatabaseRow](ctx,
		"select d.id, d.uuid, d.name, d.status, d.environment_id, coalesce(p.team_id, 0) as team_id, "+
			"coalesce(e.uuid, '') as environment_uuid, coalesce(e.name, '') as environment_name, "+
			"coalesce(p.uuid, '') as project_uuid, coalesce(p.name, '') as project_name "+
			"from "+kindInfo.table+" d left join environments e on e.id = d.environment_id left join projects p on p.id = e.project_id where d.id = ?", id)
	if err != nil || len(rows) == 0 {
		return nil, e26NullOrNotFound(err)
	}
	row := rows[0]
	stopped := &e26Stopped{
		kind:      kind,
		id:        row.ID,
		name:      row.Name,
		uuid:      row.UUID,
		status:    row.Status,
		morphName: kindInfo.morph,
		teamID:    row.TeamID,
		build: func(ctx context.Context) notifications.TeamNotification {
			projectName := row.ProjectName
			projectUUID := row.ProjectUUID
			environmentName := row.EnvironmentName
			environmentUUID := row.EnvironmentUUID

			return notifications.NewStatusChanged(ctx, notifications.ResourceSubject{
				Name:            row.Name,
				UUID:            row.UUID,
				URLType:         "database",
				URLUUID:         row.UUID,
				ProjectName:     &projectName,
				ProjectUUID:     &projectUUID,
				EnvironmentName: &environmentName,
				EnvironmentUUID: &environmentUUID,
				Throttle: notifications.Subject{
					Type: kindInfo.morph,
					ID:   row.ID,
				},
			})
		},
	}
	stopped.stopExpected = resourceops.StopIsExpected(ctx, stopped.morphName, stopped.id)

	return stopped, nil
}

type e26StoppedDatabaseRow struct {
	ID              int64  `db:"id"`
	UUID            string `db:"uuid"`
	Name            string `db:"name"`
	Status          string `db:"status"`
	EnvironmentID   *int64 `db:"environment_id"`
	TeamID          int64  `db:"team_id"`
	EnvironmentUUID string `db:"environment_uuid"`
	EnvironmentName string `db:"environment_name"`
	ProjectUUID     string `db:"project_uuid"`
	ProjectName     string `db:"project_name"`
}

func e26TeamIDOf(environment *models.Environment) int64 {
	if environment == nil || environment.Project == nil {
		return 0
	}

	return environment.Project.TeamID
}

// e26NullOrNotFound treats a deleted resource as gone: the job deletes itself,
// as deleteWhenMissingModels does.
func e26NullOrNotFound(err error) error {
	var notFound *db.NotFoundError
	if err == nil || errors.As(err, &notFound) {
		return nil
	}

	return err
}
