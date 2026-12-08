package models

import (
	"context"
	"time"

	"go.laravel.com/db"
)

// ScheduledJobState is the last occurrence that the scheduler recorded for one
// schedule key. It is what stops the same cron occurrence from being delivered
// twice.
type ScheduledJobState struct {
	ID               int64      `json:"id" db:"id"`
	UUID             string     `json:"uuid" db:"uuid"`
	ScheduleKey      string     `json:"schedule_key" db:"schedule_key"`
	LastScheduledFor *time.Time `json:"last_scheduled_for" db:"last_scheduled_for"`
	CreatedAt        *time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at" db:"updated_at"`
}

// Creating gives the state its public id, as the PHP base model does.
func (s *ScheduledJobState) Creating(_ context.Context) error {
	s.UUID = ensurePublicID(s.UUID)

	return nil
}

// ScheduledJobDeliveryStatus is the life cycle state of one scheduled
// occurrence.
type ScheduledJobDeliveryStatus string

const (
	ScheduledJobDeliveryPending   ScheduledJobDeliveryStatus = "pending"
	ScheduledJobDeliveryEnqueued  ScheduledJobDeliveryStatus = "enqueued"
	ScheduledJobDeliveryClaimed   ScheduledJobDeliveryStatus = "claimed"
	ScheduledJobDeliveryCompleted ScheduledJobDeliveryStatus = "completed"
	ScheduledJobDeliverySkipped   ScheduledJobDeliveryStatus = "skipped"
	ScheduledJobDeliveryFailed    ScheduledJobDeliveryStatus = "failed"
)

// ScheduledJobDelivery is one occurrence that the scheduler handed to a queue.
// It records which run claimed it, so a retry does not run the work twice.
type ScheduledJobDelivery struct {
	ID           int64                      `json:"id" db:"id"`
	UUID         string                     `json:"uuid" db:"uuid"`
	ScheduleKey  string                     `json:"schedule_key" db:"schedule_key"`
	ScheduledFor time.Time                  `json:"scheduled_for" db:"scheduled_for"`
	JobType      string                     `json:"job_type" db:"job_type"`
	ResourceID   int64                      `json:"resource_id" db:"resource_id"`
	Payload      *db.JSON[map[string]any]   `json:"payload" db:"payload"`
	Status       ScheduledJobDeliveryStatus `json:"status" db:"status,default"`
	ClaimToken   *string                    `json:"claim_token" db:"claim_token"`
	EnqueuedAt   *time.Time                 `json:"enqueued_at" db:"enqueued_at"`
	StartedAt    *time.Time                 `json:"started_at" db:"started_at"`
	CreatedAt    *time.Time                 `json:"created_at" db:"created_at"`
	UpdatedAt    *time.Time                 `json:"updated_at" db:"updated_at"`
}

// Creating gives the delivery its public id, as the PHP base model does.
func (d *ScheduledJobDelivery) Creating(_ context.Context) error {
	d.UUID = ensurePublicID(d.UUID)

	return nil
}
