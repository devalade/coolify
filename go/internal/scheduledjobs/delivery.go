package scheduledjobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/serverchecks"
	"app/models"
)

// The delivery types that the scheduler owns. A type names the job that an
// occurrence starts.
const (
	JobTypeScheduledTask  = "scheduled-task"
	JobTypeDatabaseBackup = "database-backup"
	JobTypeVolumeBackup   = "volume-backup"
	JobTypeDockerCleanup  = "docker-cleanup"
)

const (
	// CatchUpWindow is how late an occurrence may still be published.
	CatchUpWindow = 10 * time.Minute

	// EnqueuedStaleAfter is how long a queued occurrence may wait before its
	// queued job is considered lost.
	EnqueuedStaleAfter = 60 * time.Minute

	// RecoveryBatchSize bounds how many open occurrences one scheduler run
	// recovers, so a backlog is worked off in steps.
	RecoveryBatchSize = 500

	// InterruptedClaimMargin is added to the worker timeout to decide that a
	// claimed occurrence has no live worker.
	InterruptedClaimMargin = 15 * time.Minute

	// MissedOccurrenceNotification is the throttle name of the missed-run
	// notification.
	MissedOccurrenceNotification = "scheduled-occurrence-missed"

	// MissedOccurrenceNotificationInterval is how often a team is told about
	// missed runs of one schedule.
	MissedOccurrenceNotificationInterval = 60 * time.Minute

	// LateRunMaxAge is how old a lost backup occurrence may be to still run
	// late.
	LateRunMaxAge = 24 * time.Hour

	// DefaultWorkerTimeout is config('horizon.worker_timeout') with its
	// default HORIZON_TIMEOUT.
	DefaultWorkerTimeout = 39600 * time.Second
)

// LateRunJobTypes are the job types that run once when they are late. A lost
// task or cleanup is reported instead of run.
var LateRunJobTypes = map[string]bool{
	JobTypeDatabaseBackup: true,
	JobTypeVolumeBackup:   true,
}

// ErrSkipOccurrence tells the delivery service that the occurrence has no job,
// because its resource is gone, so the occurrence is closed as skipped.
var ErrSkipOccurrence = errors.New("scheduledjobs: the occurrence has no job")

// Publisher hands a pending occurrence to its queue. The job package provides
// it, so the delivery service does not import every engine.
type Publisher func(ctx context.Context, occurrence models.ScheduledJobDelivery) error

// MissedReporter records a missed occurrence as a failed execution and tells
// the team. The job package provides the reporter for each job type.
type MissedReporter func(ctx context.Context, occurrence models.ScheduledJobDelivery) error

// Service is the occurrence bookkeeping of the scheduler: it records the
// occurrence of one schedule, publishes it once, and closes it when the job
// claims it, completes it, or fails.
type Service struct {
	Publish      Publisher
	ReportMissed MissedReporter
	// WorkerTimeout is the timeout after which a worker is killed, so an
	// older claim has no live worker.
	WorkerTimeout time.Duration
}

// New builds the service with the publisher and missed reporter of the job
// package.
func New(publisher Publisher, report MissedReporter) *Service {
	return &Service{
		Publish:       publisher,
		ReportMissed:  report,
		WorkerTimeout: j02WorkerTimeout(),
	}
}

// RecordAndPublish records the occurrence of one schedule at executionTime and
// publishes it. It reports false when the occurrence is outside the catch-up
// window or was already delivered.
func (s *Service) RecordAndPublish(
	ctx context.Context,
	scheduleKey, frequency, timezone, jobType string,
	resourceID int64,
	payload map[string]any,
	executionTime *time.Time,
) (bool, error) {
	at := date.Now(ctx)
	if executionTime != nil {
		at = *executionTime
	}
	scheduledFor, ok, err := j02DueOccurrence(frequency, timezone, at)
	if err != nil || !ok {
		return false, err
	}

	delivery, err := db.TransactionValue[*models.ScheduledJobDelivery](ctx, func(ctx context.Context) (*models.ScheduledJobDelivery, error) {
		state, err := j02RecordState(ctx, scheduleKey)
		if err != nil {
			return nil, err
		}
		if j02DuplicateOccurrence(state, scheduledFor, frequency, timezone) {
			return nil, nil
		}
		if err := j02SetStateOccurrence(ctx, state, scheduledFor); err != nil {
			return nil, err
		}

		occurrence := models.ScheduledJobDelivery{
			ScheduleKey:  scheduleKey,
			ScheduledFor: scheduledFor,
			JobType:      jobType,
			ResourceID:   resourceID,
			Status:       models.ScheduledJobDeliveryPending,
		}
		if payload != nil {
			envelope := db.NewJSON(payload)
			occurrence.Payload = &envelope
		}
		if err := model.Create(ctx, &occurrence); err != nil {
			return nil, fmt.Errorf("record the occurrence of schedule %s: %w", scheduleKey, err)
		}

		return &occurrence, nil
	})
	if err != nil || delivery == nil {
		return false, err
	}

	return s.PublishOccurrence(ctx, *delivery)
}

// RecordSkipped records that the schedule was due but skipped, so one
// occurrence is not recorded twice.
func (s *Service) RecordSkipped(ctx context.Context, scheduleKey, frequency, timezone string, executionTime *time.Time) (bool, error) {
	at := date.Now(ctx)
	if executionTime != nil {
		at = *executionTime
	}
	scheduledFor, ok, err := j02DueOccurrence(frequency, timezone, at)
	if err != nil || !ok {
		return false, err
	}

	return db.TransactionValue[bool](ctx, func(ctx context.Context) (bool, error) {
		state, err := j02RecordState(ctx, scheduleKey)
		if err != nil {
			return false, err
		}
		if j02DuplicateOccurrence(state, scheduledFor, frequency, timezone) {
			return false, nil
		}
		if err := j02SetStateOccurrence(ctx, state, scheduledFor); err != nil {
			return false, err
		}

		return true, nil
	})
}

// PublishPending publishes the occurrences whose publication did not finish.
// An occurrence that stayed pending too long follows the same late-run policy
// as a lost queued job.
func (s *Service) PublishPending(ctx context.Context, jobTypes []string) error {
	query := model.Query[models.ScheduledJobDelivery]().
		WhereEq("status", string(models.ScheduledJobDeliveryPending)).
		OrderBy("id").
		Limit(RecoveryBatchSize)
	if jobTypes != nil {
		query = query.WhereIn("job_type", jobTypes)
	}
	occurrences, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("load the pending occurrences: %w", err)
	}

	for _, occurrence := range occurrences {
		if occurrence.CreatedAt != nil && occurrence.CreatedAt.Before(date.Now(ctx).Add(-EnqueuedStaleAfter)) {
			if err := s.recoverUnstartedOccurrence(ctx, occurrence); err != nil {
				slog.ErrorContext(ctx, "Failed to recover pending scheduled occurrence", "occurrence_uuid", occurrence.UUID, "error", err)
			}

			continue
		}

		j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence publishing again", slog.LevelWarn)
		if _, err := s.PublishOccurrence(ctx, occurrence); err != nil {
			slog.ErrorContext(ctx, "Failed to publish pending scheduled occurrence", "occurrence_uuid", occurrence.UUID, "error", err)
		}
	}

	return nil
}

// StaleOpenOccurrenceCounts counts the occurrences that are still open 15
// minutes after they were created.
func (s *Service) StaleOpenOccurrenceCounts(ctx context.Context) (map[string]int, error) {
	type countRow struct {
		Status    string `db:"status"`
		Aggregate int    `db:"aggregate"`
	}
	rows, err := db.Table("scheduled_job_deliveries").
		SelectRaw("status, count(*) as aggregate").
		WhereIn("status", []string{
			string(models.ScheduledJobDeliveryPending),
			string(models.ScheduledJobDeliveryEnqueued),
			string(models.ScheduledJobDeliveryClaimed),
		}).
		WhereLt("created_at", date.Now(ctx).Add(-15*time.Minute)).
		GroupBy("status").
		Get[countRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("count the stale open occurrences: %w", err)
	}

	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.Status] = row.Aggregate
	}

	return counts, nil
}

// RecoverStaleEnqueued publishes the occurrences whose queued job was not
// started, and reports the ones that must not run late.
func (s *Service) RecoverStaleEnqueued(ctx context.Context, jobTypes []string) error {
	query := model.Query[models.ScheduledJobDelivery]().
		WhereEq("status", string(models.ScheduledJobDeliveryEnqueued)).
		WhereLt("enqueued_at", date.Now(ctx).Add(-EnqueuedStaleAfter)).
		OrderBy("id").
		Limit(RecoveryBatchSize)
	if jobTypes != nil {
		query = query.WhereIn("job_type", jobTypes)
	}
	occurrences, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("load the stale enqueued occurrences: %w", err)
	}

	for _, occurrence := range occurrences {
		if err := s.recoverUnstartedOccurrence(ctx, occurrence); err != nil {
			slog.ErrorContext(ctx, "Failed to recover enqueued scheduled occurrence", "occurrence_uuid", occurrence.UUID, "error", err)
		}
	}

	return nil
}

// FailInterruptedClaims marks the claimed occurrences as failed when no worker
// can still run them.
func (s *Service) FailInterruptedClaims(ctx context.Context, jobTypes []string) error {
	startedBefore := date.Now(ctx).Add(-s.workerTimeout()).Add(-InterruptedClaimMargin)
	query := model.Query[models.ScheduledJobDelivery]().
		WhereEq("status", string(models.ScheduledJobDeliveryClaimed)).
		WhereLt("started_at", startedBefore).
		OrderBy("id").
		Limit(RecoveryBatchSize)
	if jobTypes != nil {
		query = query.WhereIn("job_type", jobTypes)
	}
	occurrences, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("load the interrupted claims: %w", err)
	}

	for _, occurrence := range occurrences {
		update := db.Table("scheduled_job_deliveries").
			WhereEq("id", occurrence.ID).
			WhereEq("status", string(models.ScheduledJobDeliveryClaimed))
		if occurrence.ClaimToken == nil {
			update = update.WhereNull("claim_token")
		} else {
			update = update.WhereEq("claim_token", *occurrence.ClaimToken)
		}
		updated, err := update.Update(ctx, db.Values{
			"status":     string(models.ScheduledJobDeliveryFailed),
			"updated_at": date.Now(ctx),
		})
		if err != nil {
			return fmt.Errorf("fail interrupted occurrence %s: %w", occurrence.UUID, err)
		}
		if updated == 1 {
			j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence interrupted: its worker stopped after it claimed the occurrence", slog.LevelWarn)
		}
	}

	return nil
}

// DeleteOldOccurrences fails claims older than two days and drops the failed
// and skipped occurrences of the last month.
func (s *Service) DeleteOldOccurrences(ctx context.Context) error {
	if _, err := db.Table("scheduled_job_deliveries").
		WhereEq("status", string(models.ScheduledJobDeliveryClaimed)).
		WhereLt("updated_at", date.Now(ctx).Add(-48*time.Hour)).
		Update(ctx, db.Values{
			"status":     string(models.ScheduledJobDeliveryFailed),
			"updated_at": date.Now(ctx),
		}); err != nil {
		return fmt.Errorf("fail the old claims: %w", err)
	}

	cutoff := date.Now(ctx).Add(-30 * 24 * time.Hour)
	for {
		occurrences, err := model.Query[models.ScheduledJobDelivery]().
			WhereIn("status", []string{
				string(models.ScheduledJobDeliveryFailed),
				string(models.ScheduledJobDeliverySkipped),
			}).
			WhereLt("created_at", cutoff).
			OrderBy("id").
			Limit(100).
			Get(ctx)
		if err != nil {
			return fmt.Errorf("load the old occurrences: %w", err)
		}
		if len(occurrences) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(occurrences))
		for _, occurrence := range occurrences {
			ids = append(ids, occurrence.ID)
		}
		if _, err := db.Table("scheduled_job_deliveries").WhereIn("id", ids).Delete(ctx); err != nil {
			return fmt.Errorf("delete the old occurrences: %w", err)
		}
	}
}

// Claim marks an occurrence as started by claimToken. A retry of the same claim
// keeps it.
func (s *Service) Claim(ctx context.Context, uuid, claimToken string) (bool, error) {
	now := date.Now(ctx)
	updated, err := db.Table("scheduled_job_deliveries").
		WhereEq("uuid", uuid).
		WhereIn("status", []string{
			string(models.ScheduledJobDeliveryPending),
			string(models.ScheduledJobDeliveryEnqueued),
		}).
		Update(ctx, db.Values{
			"status":      string(models.ScheduledJobDeliveryClaimed),
			"claim_token": claimToken,
			"started_at":  now,
			"updated_at":  now,
		})
	if err != nil {
		return false, fmt.Errorf("claim occurrence %s: %w", uuid, err)
	}

	claimed := updated == 1
	if !claimed {
		claimed, err = model.Query[models.ScheduledJobDelivery]().
			WhereEq("uuid", uuid).
			WhereEq("status", string(models.ScheduledJobDeliveryClaimed)).
			WhereEq("claim_token", claimToken).
			Exists(ctx)
		if err != nil {
			return false, fmt.Errorf("read claim %s: %w", uuid, err)
		}
	}

	occurrence, _ := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", uuid).First(ctx)
	j02LogOccurrence(ctx, &occurrence, j02ClaimMessage(claimed), j02ClaimLevel(claimed))

	return claimed, nil
}

// Complete drops an occurrence that finished, so the schedule state is the only
// record that it ran.
func (s *Service) Complete(ctx context.Context, uuid, claimToken string) error {
	occurrence, _ := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", uuid).First(ctx)
	j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence completed", slog.LevelInfo)
	if _, err := db.Table("scheduled_job_deliveries").
		WhereEq("uuid", uuid).
		WhereEq("claim_token", claimToken).
		Delete(ctx); err != nil {
		return fmt.Errorf("complete occurrence %s: %w", uuid, err)
	}

	return nil
}

// Skip closes an occurrence that no job claimed, so the recovery does not
// publish it again.
func (s *Service) Skip(ctx context.Context, uuid, reason string) error {
	updated, err := db.Table("scheduled_job_deliveries").
		WhereEq("uuid", uuid).
		WhereIn("status", []string{
			string(models.ScheduledJobDeliveryPending),
			string(models.ScheduledJobDeliveryEnqueued),
		}).
		Update(ctx, db.Values{
			"status":     string(models.ScheduledJobDeliverySkipped),
			"updated_at": date.Now(ctx),
		})
	if err != nil {
		return fmt.Errorf("skip occurrence %s: %w", uuid, err)
	}
	if updated == 1 {
		occurrence, _ := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", uuid).First(ctx)
		j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence skipped: "+reason, slog.LevelWarn)
	}

	return nil
}

// Fail closes an occurrence whose job failed.
func (s *Service) Fail(ctx context.Context, uuid, claimToken string) error {
	if _, err := db.Table("scheduled_job_deliveries").
		WhereEq("uuid", uuid).
		WhereEq("claim_token", claimToken).
		Update(ctx, db.Values{
			"status":     string(models.ScheduledJobDeliveryFailed),
			"updated_at": date.Now(ctx),
		}); err != nil {
		return fmt.Errorf("fail occurrence %s: %w", uuid, err)
	}
	occurrence, _ := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", uuid).First(ctx)
	j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence failed", slog.LevelWarn)

	return nil
}

// WithoutOverlapping runs fn while it holds the lock of key. When another run
// holds it, the occurrence of this run is skipped, so the recovery does not run
// it later.
func (s *Service) WithoutOverlapping(ctx context.Context, key string, occurrenceUUID string, ttl time.Duration, fn func(ctx context.Context) error) (bool, error) {
	if ttl <= 0 {
		ttl = DefaultTaskTimeout + WorkerTimeoutMargin
	}
	ran, err := cache.Lock("scheduled-overlap-"+key, ttl).Run(ctx, fn)
	if err != nil {
		return false, err
	}
	if !ran {
		if occurrenceUUID != "" {
			if skipErr := s.Skip(ctx, occurrenceUUID, "the previous run of this schedule is still running"); skipErr != nil {
				slog.ErrorContext(ctx, "skip the overlapping scheduled occurrence", "occurrence_uuid", occurrenceUUID, "error", skipErr)
			}
		}

		return false, nil
	}

	return true, nil
}

// PublishOccurrence hands a pending occurrence to its queue and records that
// it was enqueued.
func (s *Service) PublishOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) (bool, error) {
	if occurrence.Status != models.ScheduledJobDeliveryPending {
		return false, nil
	}
	if s.Publish == nil {
		if err := j02MarkSkipped(ctx, occurrence.ID); err != nil {
			return false, err
		}

		return false, nil
	}

	if err := s.Publish(ctx, occurrence); err != nil {
		if errors.Is(err, ErrSkipOccurrence) {
			if skipErr := j02MarkSkipped(ctx, occurrence.ID); skipErr != nil {
				return false, skipErr
			}

			return false, nil
		}

		return false, err
	}

	previousOpen, err := model.Query[models.ScheduledJobDelivery]().
		WhereEq("schedule_key", occurrence.ScheduleKey).
		WhereLt("scheduled_for", occurrence.ScheduledFor).
		WhereIn("status", []string{
			string(models.ScheduledJobDeliveryPending),
			string(models.ScheduledJobDeliveryEnqueued),
			string(models.ScheduledJobDeliveryClaimed),
		}).
		OrderByDesc("scheduled_for").
		First(ctx)
	hasPrevious := err == nil
	if err != nil && !j02NotFound(err) {
		return false, fmt.Errorf("read the previous occurrence of %s: %w", occurrence.ScheduleKey, err)
	}

	if _, err := db.Table("scheduled_job_deliveries").
		WhereEq("id", occurrence.ID).
		WhereEq("status", string(models.ScheduledJobDeliveryPending)).
		Update(ctx, db.Values{
			"status":      string(models.ScheduledJobDeliveryEnqueued),
			"enqueued_at": date.Now(ctx),
			"updated_at":  date.Now(ctx),
		}); err != nil {
		return false, fmt.Errorf("record the published occurrence %s: %w", occurrence.UUID, err)
	}

	if hasPrevious {
		slog.WarnContext(ctx, "Scheduled occurrence enqueued while the previous occurrence is still open",
			"occurrence_uuid", occurrence.UUID,
			"schedule_key", occurrence.ScheduleKey,
			"previous_occurrence_uuid", previousOpen.UUID,
			"previous_status", string(previousOpen.Status),
		)
	} else {
		j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence enqueued", slog.LevelInfo)
	}

	return true, nil
}

// recoverUnstartedOccurrence decides what happens to an occurrence that never
// started: a backup runs late, a task or cleanup is reported as missed.
func (s *Service) recoverUnstartedOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) error {
	now := date.Now(ctx)
	staleBefore := now.Add(-EnqueuedStaleAfter)

	hasNewerOccurrence, err := model.Query[models.ScheduledJobState]().
		WhereEq("schedule_key", occurrence.ScheduleKey).
		WhereGt("last_scheduled_for", occurrence.ScheduledFor).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("read the newer state of %s: %w", occurrence.ScheduleKey, err)
	}
	if !hasNewerOccurrence {
		hasNewerOccurrence, err = model.Query[models.ScheduledJobDelivery]().
			WhereEq("schedule_key", occurrence.ScheduleKey).
			WhereGt("scheduled_for", occurrence.ScheduledFor).
			Exists(ctx)
		if err != nil {
			return fmt.Errorf("read the newer occurrence of %s: %w", occurrence.ScheduleKey, err)
		}
	}
	tooOld := occurrence.ScheduledFor.Before(now.Add(-LateRunMaxAge))
	runLate := LateRunJobTypes[occurrence.JobType] && !hasNewerOccurrence && !tooOld

	update := db.Table("scheduled_job_deliveries").
		WhereEq("id", occurrence.ID).
		WhereEq("status", string(occurrence.Status))
	if occurrence.Status == models.ScheduledJobDeliveryEnqueued {
		update = update.WhereLt("enqueued_at", staleBefore)
	} else {
		update = update.WhereLt("created_at", staleBefore)
	}
	status := models.ScheduledJobDeliveryFailed
	if runLate {
		status = models.ScheduledJobDeliveryPending
	}
	moved, err := update.Update(ctx, db.Values{
		"status":     string(status),
		"updated_at": now,
	})
	if err != nil {
		return fmt.Errorf("move occurrence %s: %w", occurrence.UUID, err)
	}
	if moved != 1 {
		return nil
	}

	if !runLate {
		j02LogOccurrence(ctx, &occurrence, j02MissedMessage(&occurrence, hasNewerOccurrence, tooOld), slog.LevelWarn)
		if s.ReportMissed != nil {
			if err := s.ReportMissed(ctx, occurrence); err != nil {
				return fmt.Errorf("report the missed occurrence %s: %w", occurrence.UUID, err)
			}
		}

		return nil
	}

	occurrence.Status = models.ScheduledJobDeliveryPending
	j02LogOccurrence(ctx, &occurrence, "Scheduled occurrence publishing again: its queued job was not started", slog.LevelWarn)
	_, err = s.PublishOccurrence(ctx, occurrence)

	return err
}

func (s *Service) workerTimeout() time.Duration {
	if s.WorkerTimeout > 0 {
		return s.WorkerTimeout
	}

	return j02WorkerTimeout()
}

// j02DueOccurrence resolves the occurrence that a schedule has at at, and
// reports whether it is inside the catch-up window. It looks back only over the
// window, so a yearly schedule does not scan a year of minutes.
func j02DueOccurrence(frequency, timezone string, at time.Time) (time.Time, bool, error) {
	location, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" {
		location = time.UTC
	}
	expression := serverchecks.TranslateCron(frequency)
	cron, err := serverchecks.ParseCron(expression)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read the schedule expression %q: %w", frequency, err)
	}

	local := at.In(location).Truncate(time.Minute)
	for back := 0; back <= int(CatchUpWindow/time.Minute); back++ {
		candidate := local.Add(-time.Duration(back) * time.Minute)
		if cron.Due(candidate) {
			return candidate.UTC(), true, nil
		}
	}

	return time.Time{}, false, nil
}

// j02RecordState inserts the state row of a schedule if it does not exist, and
// locks it for the transaction.
func j02RecordState(ctx context.Context, scheduleKey string) (*models.ScheduledJobState, error) {
	now := date.Now(ctx)
	if _, err := db.Table("scheduled_job_states").InsertOrIgnore(ctx, db.Values{
		"uuid":         j02PublicID(),
		"schedule_key": scheduleKey,
		"created_at":   now,
		"updated_at":   now,
	}); err != nil {
		return nil, fmt.Errorf("create the state of schedule %s: %w", scheduleKey, err)
	}
	state, err := model.Query[models.ScheduledJobState]().
		WhereEq("schedule_key", scheduleKey).
		LockForUpdate().
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the state of schedule %s: %w", scheduleKey, err)
	}

	return &state, nil
}

func j02SetStateOccurrence(ctx context.Context, state *models.ScheduledJobState, scheduledFor time.Time) error {
	utc := scheduledFor.UTC()
	if _, err := db.Table("scheduled_job_states").
		WhereEq("id", state.ID).
		Update(ctx, db.Values{
			"last_scheduled_for": utc,
			"updated_at":         date.Now(ctx),
		}); err != nil {
		return fmt.Errorf("record the state of schedule %s: %w", state.ScheduleKey, err)
	}
	state.LastScheduledFor = &utc

	return nil
}

// j02DuplicateOccurrence is isDuplicateOccurrence(): the same schedule can have
// the same local time twice when daylight saving time ends, and a schedule with
// fixed hours runs once then.
func j02DuplicateOccurrence(state *models.ScheduledJobState, scheduledFor time.Time, frequency, timezone string) bool {
	last := state.LastScheduledFor
	if last == nil {
		return false
	}
	if !last.Before(scheduledFor) {
		return true
	}

	fields := strings.Fields(serverchecks.TranslateCron(frequency))
	if len(fields) != 5 || !j02NumericCronField(fields[1]) {
		return false
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.UTC
	}

	return last.In(location).Format("2006-01-02 15:04") == scheduledFor.In(location).Format("2006-01-02 15:04")
}

func j02NumericCronField(field string) bool {
	if field == "" {
		return false
	}
	for _, char := range field {
		if (char < '0' || char > '9') && char != ',' && char != '-' {
			return false
		}
	}

	return true
}

func j02MarkSkipped(ctx context.Context, id int64) error {
	if _, err := db.Table("scheduled_job_deliveries").WhereEq("id", id).Update(ctx, db.Values{
		"status": string(models.ScheduledJobDeliverySkipped),
	}); err != nil {
		return fmt.Errorf("skip occurrence %d: %w", id, err)
	}
	slog.WarnContext(ctx, "Scheduled occurrence skipped: resource not found", "occurrence_id", id)

	return nil
}

func j02MissedMessage(occurrence *models.ScheduledJobDelivery, hasNewer, tooOld bool) string {
	switch {
	case hasNewer:
		return "Scheduled occurrence skipped: its queued job was not started and a newer occurrence exists"
	case tooOld && LateRunJobTypes[occurrence.JobType]:
		return "Scheduled occurrence missed: its queued job was not started and it is too old to run late"
	}

	return "Scheduled occurrence missed: its queued job was not started"
}

func j02ClaimMessage(claimed bool) string {
	if claimed {
		return "Scheduled occurrence claimed"
	}

	return "Scheduled occurrence claim rejected"
}

func j02ClaimLevel(claimed bool) slog.Level {
	if claimed {
		return slog.LevelInfo
	}

	return slog.LevelWarn
}

// j02LogOccurrence logs one step of an occurrence, as the PHP scheduled log
// channel does.
func j02LogOccurrence(ctx context.Context, occurrence *models.ScheduledJobDelivery, message string, level slog.Level) {
	attrs := []any{}
	if occurrence != nil {
		attrs = append(attrs,
			"occurrence_uuid", occurrence.UUID,
			"schedule_key", occurrence.ScheduleKey,
			"status", string(occurrence.Status),
			"scheduled_for", occurrence.ScheduledFor.UTC().Format(time.RFC3339),
		)
	}
	slog.Log(ctx, level, message, attrs...)
}

func j02NotFound(err error) bool {
	var missing *db.NotFoundError

	return errors.As(err, &missing)
}

// j02WorkerTimeout is config('horizon.worker_timeout'): HORIZON_TIMEOUT,
// at least 36600 seconds, at most 85800.
func j02WorkerTimeout() time.Duration {
	seconds := int64(DefaultWorkerTimeout / time.Second)
	if configured, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("HORIZON_TIMEOUT")), 10, 64); err == nil {
		seconds = configured
	}
	if seconds < 36600 {
		seconds = 36600
	}
	if seconds > 85800 {
		seconds = 85800
	}

	return time.Duration(seconds) * time.Second
}

func j02PublicID() string {
	return strings.ToLower(str.Random(24))
}
