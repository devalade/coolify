package jobs

// J-03: CleanupInstanceStuffs is the Go port of CleanupInstanceStuffsJob. It
// runs every minute or two on the instance and removes state that a killed
// worker, a restart, or a lost queue left behind.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/models"
)

const (
	// j03InstanceStuffsTimeout is the PHP $timeout of the job.
	j03InstanceStuffsTimeout = 60 * time.Second
	// j03StoppedWorkerGraceSeconds is the grace of
	// fail_deployments_of_stopped_workers().
	j03StoppedWorkerGraceSeconds = 600
	// j03InvitationExpirationDays is constants.invitation.link.expiration_days.
	j03InvitationExpirationDays = 3
	// j03StoppedWorkerReason is the log line of a deployment whose worker is
	// gone.
	j03StoppedWorkerReason = "Deployment failed: the worker that ran it stopped, for example because the Coolify host ran out of memory. Check the free memory and deploy again."
)

// CleanupInstanceStuffs removes expired invitations, expired email change
// requests, old backups, orphaned throttles, and deployments of dead workers.
type CleanupInstanceStuffs struct {
	// Now is the clock. Nil uses the job clock.
	Now func() time.Time `json:"-"`
	// Retention enforces the backup retention of one schedule. Nil uses the
	// local and S3 retention of the PHP helpers.
	Retention func(ctx context.Context, backup *models.ScheduledDatabaseBackup) error `json:"-"`
}

// JobOptions matches the PHP job: one try and one minute.
func (CleanupInstanceStuffs) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: j03InstanceStuffsTimeout}
}

// Handle logs a failure, as the PHP job does, so the every-minute schedule
// keeps running.
func (j CleanupInstanceStuffs) Handle(ctx context.Context) error {
	if err := j.run(ctx); err != nil {
		slog.ErrorContext(ctx, "CleanupInstanceStuffsJob failed with error", "error", err)
	}

	return nil
}

func (j CleanupInstanceStuffs) run(ctx context.Context) error {
	if err := j.cleanupInvitationLink(ctx); err != nil {
		return err
	}
	if err := j.cleanupExpiredEmailChangeRequests(ctx); err != nil {
		return err
	}
	if err := j.enforceBackupRetention(ctx); err != nil {
		return err
	}
	j.deleteOrphanedNotificationThrottles(ctx)
	j.failDeploymentsOfStoppedWorkers(ctx)

	return nil
}

func (j CleanupInstanceStuffs) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}

	return time.Now()
}

// cleanupInvitationLink deletes the expired invitations, and the account that
// an invitation created when nobody uses it.
func (j CleanupInstanceStuffs) cleanupInvitationLink(ctx context.Context) error {
	invitations, err := model.Query[models.TeamInvitation]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the invitations: %w", err)
	}

	days := j03InvitationExpirationDays
	now := j.now()
	for index := range invitations {
		invitation := &invitations[index]
		if !invitation.HasExpired(now, days) {
			continue
		}
		if err := model.Delete(ctx, invitation); err != nil {
			return fmt.Errorf("delete the invitation %d: %w", invitation.ID, err)
		}

		user, err := models.UserByEmail(ctx, invitation.Email)
		if err != nil {
			if db.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("load the invited user %s: %w", invitation.Email, err)
		}
		unused, err := j03IsUnusedInvitedAccount(ctx, user)
		if err != nil {
			return err
		}
		if unused {
			if err := j03DeleteUnusedInvitedUser(ctx, user); err != nil {
				return err
			}
		}
	}

	return nil
}

// j03IsUnusedInvitedAccount is User::isUnusedInvitedAccount(): the owner never
// set a password, the account is in no shared team, and no invitation is
// pending for it.
func j03IsUnusedInvitedAccount(ctx context.Context, user *models.User) (bool, error) {
	if user.EmailVerifiedAt != nil || !user.ForcePasswordReset {
		return false, nil
	}

	pending, err := model.Query[models.TeamInvitation]().WhereEq("email", user.Email).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check the invitations of user %d: %w", user.ID, err)
	}
	if pending {
		return false, nil
	}

	shared, err := db.Select[int](ctx, `select count(*) from teams
		join team_user on team_user.team_id = teams.id
		where team_user.user_id = ?
		and (teams.personal_team = false
			or exists (select 1 from team_user others where others.team_id = teams.id and others.user_id != ?))`, user.ID, user.ID)
	if err != nil {
		return false, fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}

	return len(shared) == 0 || shared[0] == 0, nil
}

// j03DeleteUnusedInvitedUser removes an invited account that nobody uses. The
// PHP deleting hook also revokes its tokens and deletes the personal teams
// that hold no resources, as it does for an unused account.
func j03DeleteUnusedInvitedUser(ctx context.Context, user *models.User) error {
	teamIDs, err := db.Table("team_user").WhereEq("user_id", user.ID).Pluck[int64](ctx, "team_id")
	if err != nil {
		return fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}
	if _, err := db.Table("personal_access_tokens").
		WhereEq("tokenable_type", models.UserMorphName).
		WhereEq("tokenable_id", user.ID).
		Delete(ctx); err != nil {
		return fmt.Errorf("revoke the tokens of user %d: %w", user.ID, err)
	}
	if _, err := db.Table("team_user").WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("remove user %d from their teams: %w", user.ID, err)
	}
	for _, teamID := range teamIDs {
		if _, err := db.Table("teams").WhereEq("id", teamID).WhereEq("personal_team", true).Delete(ctx); err != nil {
			return fmt.Errorf("delete the personal team %d: %w", teamID, err)
		}
	}
	if err := model.Delete(ctx, user); err != nil {
		return fmt.Errorf("delete the unused invited user %d: %w", user.ID, err)
	}

	return nil
}

// cleanupExpiredEmailChangeRequests clears the codes of the requests that
// expired, so the user can start a new one.
func (j CleanupInstanceStuffs) cleanupExpiredEmailChangeRequests(ctx context.Context) error {
	if _, err := db.Table("users").
		WhereNotNull("email_change_code_expires_at").
		WhereLt("email_change_code_expires_at", j.now()).
		Update(ctx, db.Values{
			"pending_email":                nil,
			"email_change_code":            nil,
			"email_change_code_expires_at": nil,
		}); err != nil {
		return fmt.Errorf("clear the expired email change requests: %w", err)
	}

	return nil
}

// enforceBackupRetention applies the retention of every enabled schedule at
// most every 30 minutes.
func (j CleanupInstanceStuffs) enforceBackupRetention(ctx context.Context) error {
	added, err := cache.Add(ctx, "backup-retention-enforcement", true, 30*time.Minute)
	if err != nil || !added {
		return nil
	}

	backups, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("enabled", true).Get(ctx)
	if err != nil {
		_ = cache.Forget(ctx, "backup-retention-enforcement")

		return fmt.Errorf("list the backup schedules: %w", err)
	}

	retention := j.Retention
	if retention == nil {
		retention = j03RemoveOldBackups
	}
	for index := range backups {
		backup := &backups[index]
		if err := retention(ctx, backup); err != nil {
			slog.WarnContext(ctx, "Failed to enforce retention for backup", "backup_id", backup.ID, "error", err)
		}
	}

	return nil
}

// deleteOrphanedNotificationThrottles removes the throttles of the subjects
// that no longer exist, at most every hour.
func (j CleanupInstanceStuffs) deleteOrphanedNotificationThrottles(ctx context.Context) {
	added, err := cache.Add(ctx, "notification-throttle-orphan-cleanup", true, time.Hour)
	if err != nil || !added {
		return
	}

	if _, err := models.DeleteOrphanedNotificationThrottles(ctx, models.M16MorphTables()); err != nil {
		slog.ErrorContext(ctx, "Failed to delete orphaned notification throttles", "error", err)
		_ = cache.Forget(ctx, "notification-throttle-orphan-cleanup")
	}
}

// failDeploymentsOfStoppedWorkers fails the deployments whose queue worker
// stopped, and asks for a helper container cleanup on their servers. The PHP
// helper also syncs the GitHub deployment, notifies the team, and starts the
// next queued deployment; those wait for the deployment queue port.
func (j CleanupInstanceStuffs) failDeploymentsOfStoppedWorkers(ctx context.Context) {
	now := j.now()
	cutoff := now.Add(-j03StoppedWorkerGraceSeconds * time.Second)

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("status", models.DeploymentInProgress).
		WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			return q.WhereNotNull("horizon_job_id").OrWhereRaw("horizon_job_worker is not null")
		}).
		WhereLt("updated_at", cutoff).
		Get(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to fail the deployments of stopped workers", "error", err)

		return
	}

	servers := map[int64]bool{}
	for index := range deployments {
		deployment := &deployments[index]
		timeout := int32(3600)
		if deployment.ServerID != nil {
			server, err := model.Find[models.Server](ctx, *deployment.ServerID)
			if err == nil {
				if err := model.LoadMissing(ctx, &server, "settings"); err == nil && server.Settings != nil && server.Settings.DynamicTimeout > 0 {
					timeout = server.Settings.DynamicTimeout
				}
			}
		}
		if deployment.UpdatedAt == nil || !deployment.UpdatedAt.Before(now.Add(-time.Duration(timeout+j03StoppedWorkerGraceSeconds)*time.Second)) {
			continue
		}

		failed, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("id", deployment.ID).
			WhereEq("status", models.DeploymentInProgress).
			Update(ctx, db.Values{"status": models.DeploymentFailed, "finished_at": now})
		if err != nil {
			slog.ErrorContext(ctx, "Failed to fail a deployment of a stopped worker", "deployment_uuid", deployment.DeploymentUUID, "error", err)

			continue
		}
		if failed == 0 {
			continue
		}

		slog.WarnContext(ctx, "Deployment failed: the worker that ran it stopped", "deployment_uuid", deployment.DeploymentUUID, "reason", j03StoppedWorkerReason)
		for _, serverID := range []*int32{deployment.ServerID, deployment.BuildServerID} {
			if serverID != nil && *serverID != 0 {
				servers[int64(*serverID)] = true
			}
		}
	}

	for serverID := range servers {
		if _, err := queue.Dispatch(ctx, CleanupHelperContainers{Server: models.Server{ID: serverID}}); err != nil {
			slog.WarnContext(ctx, "could not dispatch the helper container cleanup", "server_id", serverID, "error", err)
		}
	}
}
