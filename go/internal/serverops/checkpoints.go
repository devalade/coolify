package serverops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"

	"app/internal/docker"
)

// Steps of the validation list, in the order that the "Validate and configure"
// dialog shows them.
const (
	StepReachable = iota
	StepOS
	StepPrerequisites
	StepDocker
	StepCompose
	StepVersion
)

// Status of one step of the validation list.
const (
	CheckpointPending = "pending"
	CheckpointRunning = "running"
	CheckpointSuccess = "success"
	CheckpointError   = "error"
)

// checkpointStale is how long a run that never ended still counts as running.
// The job gives up after 10 minutes.
const checkpointStale = 15 * time.Minute

// Checkpoint is one line of the "Validation checkpoints" list.
type Checkpoint struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// Progress is the validation list of a server and when it last changed.
type Progress struct {
	Checkpoints []Checkpoint `json:"checkpoints"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// NewCheckpoints is the list of a validation that has not started.
func NewCheckpoints() []Checkpoint {
	return []Checkpoint{
		{Title: "Server is reachable", Description: "Verify SSH connectivity and key-based authentication", Status: CheckpointPending},
		{Title: "Supported OS type", Description: "Confirm a supported Linux distribution", Status: CheckpointPending},
		{Title: "Prerequisites are installed", Description: "Install required system packages when missing", Status: CheckpointPending},
		{Title: "Docker is installed", Description: "Install or detect Docker Engine", Status: CheckpointPending},
		{Title: "Docker Compose is installed", Description: "Install or detect Docker Compose", Status: CheckpointPending},
		{Title: "Minimum Docker version", Description: "Require Docker Engine " + strings.Split(docker.MinimumEngineVersion, ".")[0] + " or newer", Status: CheckpointPending},
	}
}

// Running reports whether a validation is still going: no step failed, not
// every step passed, and the list changed recently.
func (p Progress) Running(now time.Time) bool {
	if now.Sub(p.UpdatedAt) > checkpointStale {
		return false
	}
	passed := 0
	for _, checkpoint := range p.Checkpoints {
		switch checkpoint.Status {
		case CheckpointError:
			return false
		case CheckpointSuccess:
			passed++
		}
	}

	return passed < len(p.Checkpoints)
}

// Complete reports whether every step passed.
func (p Progress) Complete() bool {
	for _, checkpoint := range p.Checkpoints {
		if checkpoint.Status != CheckpointSuccess {
			return false
		}
	}

	return len(p.Checkpoints) > 0
}

// ProgressStore keeps the list of one server in the cache, where the page that
// shows the dialog finds what the queued job has done so far.
type ProgressStore struct {
	ServerID int64
}

func (s ProgressStore) key() string {
	return fmt.Sprintf("server-validation:%d", s.ServerID)
}

// Start replaces the list with one that has the first step running.
func (s ProgressStore) Start(ctx context.Context) (Progress, error) {
	progress := Progress{Checkpoints: NewCheckpoints()}
	progress.Checkpoints[StepReachable].Status = CheckpointRunning

	return progress, s.save(ctx, progress)
}

// Load returns the stored list, or false when no validation ran lately.
func (s ProgressStore) Load(ctx context.Context) (Progress, bool, error) {
	return cache.Get[Progress](ctx, s.key())
}

// Set changes one step and stores the list.
func (s ProgressStore) Set(ctx context.Context, step int, status string) error {
	progress, ok, err := s.Load(ctx)
	if err != nil {
		return fmt.Errorf("read the validation of server %d: %w", s.ServerID, err)
	}
	if !ok {
		progress = Progress{Checkpoints: NewCheckpoints()}
	}
	progress.Checkpoints[step].Status = status

	return s.save(ctx, progress)
}

// Fail marks every running step as failed, for a validation that stopped on an
// error that no step reported.
func (s ProgressStore) Fail(ctx context.Context) error {
	progress, ok, err := s.Load(ctx)
	if err != nil {
		return fmt.Errorf("read the validation of server %d: %w", s.ServerID, err)
	}
	if !ok {
		progress = Progress{Checkpoints: NewCheckpoints()}
		progress.Checkpoints[StepReachable].Status = CheckpointRunning
	}
	for index := range progress.Checkpoints {
		if progress.Checkpoints[index].Status == CheckpointRunning {
			progress.Checkpoints[index].Status = CheckpointError
		}
	}

	return s.save(ctx, progress)
}

// Forget removes the stored list.
func (s ProgressStore) Forget(ctx context.Context) error {
	return cache.Forget(ctx, s.key())
}

func (s ProgressStore) save(ctx context.Context, progress Progress) error {
	progress.UpdatedAt = date.Now(ctx)

	return cache.Put(ctx, s.key(), progress, time.Hour)
}
