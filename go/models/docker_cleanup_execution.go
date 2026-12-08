package models

import (
	"context"
	"time"
)

// DockerCleanupExecutionStatus is the result of one Docker cleanup run on a
// server.
type DockerCleanupExecutionStatus string

const (
	DockerCleanupExecutionRunning DockerCleanupExecutionStatus = "running"
	DockerCleanupExecutionSuccess DockerCleanupExecutionStatus = "success"
	DockerCleanupExecutionFailed  DockerCleanupExecutionStatus = "failed"
)

// DockerCleanupExecution is one Docker cleanup run on a server. Its log holds
// the commands that ran and their output, as JSON text.
type DockerCleanupExecution struct {
	ID         int64                        `json:"id" db:"id"`
	UUID       string                       `json:"uuid" db:"uuid"`
	Status     DockerCleanupExecutionStatus `json:"status" db:"status,default"`
	Message    *string                      `json:"message" db:"message"`
	CleanupLog *string                      `json:"cleanup_log" db:"cleanup_log"`
	ServerID   int64                        `json:"server_id" db:"server_id"`
	CreatedAt  *time.Time                   `json:"created_at" db:"created_at"`
	UpdatedAt  *time.Time                   `json:"updated_at" db:"updated_at"`
	FinishedAt *time.Time                   `json:"finished_at" db:"finished_at"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}

// Creating gives the execution its public id, as the PHP base model does.
func (e *DockerCleanupExecution) Creating(_ context.Context) error {
	e.UUID = ensurePublicID(e.UUID)

	return nil
}
