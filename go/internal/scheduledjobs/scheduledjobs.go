// Package scheduledjobs is the Go port of App\Jobs\ScheduledTaskJob and
// App\Services\ScheduledJobDeliveryService: running a user cron task in a
// container, and the occurrence bookkeeping that decides when a scheduled job
// runs once.
//
// The run engine (Run) has no database: a caller resolves the resource, and the
// job package supplies the model rows. The delivery service (Service) owns the
// scheduled_job_states and scheduled_job_deliveries rows and calls a publisher
// for the queue, so the task, backup, and cleanup jobs stay in their own
// packages.
package scheduledjobs

import (
	"context"
	"errors"
	"time"
)

// Resource kinds of a scheduled task.
const (
	ResourceApplication = "application"
	ResourceService     = "service"
)

// DockerComposeBuildPack is the build pack whose application keeps one
// container per compose service.
const DockerComposeBuildPack = "dockercompose"

// MaxOutputSizeBytes is the output limit of one task run, as the PHP job's
// MAX_OUTPUT_SIZE_BYTES.
const MaxOutputSizeBytes = 5 * 1024 * 1024

// WorkerTimeoutMargin is how long before the worker timeout the job fails
// itself, so a task that runs too long records its failure.
const WorkerTimeoutMargin = 120 * time.Second

// DefaultTaskTimeout is the timeout of a task that stores none.
const DefaultTaskTimeout = 300 * time.Second

// ExecOptions change one remote call. The zero value uses the configured
// command timeout, applies sudo on a non-root server, and keeps multiplexing.
type ExecOptions struct {
	// Timeout bounds the command on the server side. Zero uses the transport
	// default.
	Timeout time.Duration
	// NoSudo leaves the command as given; the task's docker command adds
	// sudo itself for a non-root server.
	NoSudo bool
	// DisableMultiplexing opens a new SSH connection, so concurrent task runs
	// do not share a multiplexed channel.
	DisableMultiplexing bool
}

// Transport runs a command batch on the server of a task.
type Transport interface {
	Run(ctx context.Context, lines []string, options ExecOptions) (string, error)
}

// Server is the SSH identity of the server that runs a task.
type Server struct {
	User string
}

// NonRoot reports whether Coolify logs in as a user other than root.
func (s Server) NonRoot() bool {
	return s.User != "" && s.User != "root"
}

// Task is the stored task of one run.
type Task struct {
	// Command is the container command, already quoted by
	// models.ScheduledTask.ContainerCommand.
	Command string
	// Container is the container name the task names, empty for any.
	Container string
	Timeout   time.Duration
}

// Resource is the application or service that a task runs against.
type Resource struct {
	Kind      string
	UUID      string
	BuildPack string
	// Containers are the running container names of a service stack. An
	// application's containers are discovered on its server.
	Containers []string
}

// Spec is everything a run needs besides the transport.
type Spec struct {
	Server   Server
	Resource Resource
	Task     Task
	// Secrets are the values that a run hides in its output.
	Secrets Secrets
}

// Result is the outcome of one run.
type Result struct {
	// Containers are the containers the task ran in.
	Containers []string
	// Output is what the command printed, redacted.
	Output string
	// Skipped reports that the resource had no running container, which is
	// not a failure.
	Skipped bool
}

// NonReportableError is a failure that the team is notified about, but that
// does not need the original error class: PHP's NonReportableException.
type NonReportableError struct {
	Message string
}

func (e *NonReportableError) Error() string {
	return e.Message
}

// ErrMultipleContainers is the PHP job's plain Exception when several
// containers run and the task names none.
var ErrMultipleContainers = errors.New("ScheduledTaskJob failed: More than one container exists but no container name was provided.")
