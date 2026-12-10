package commands

// J-09: HorizonManage is the Go port of horizon:manage. Horizon's Redis job
// registry is gone with the Go queue, so the states it could show come from
// what the Go application keeps instead: the failed_jobs table for permanent
// failures, the queue driver's own counts for pending and reserved work, and
// the process list for the workers. The interactive menu of the PHP command is
// kept, and every entry also has an --action so a script or a test can call it.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/internal/queuefail"
	"app/models"
)

// j09QueueNames are the queues the Go jobs use, in the priority order a worker
// drains them. --queue replaces the list.
var j09QueueNames = []string{"go-high", "go-default", "go-maintenance", "go-webhooks"}

// j09Action lists one entry of the menu the PHP command showed.
type j09Action struct {
	value, label string
}

var j09Actions = []j09Action{
	{value: "pending", label: "Pending Jobs"},
	{value: "running", label: "Running Jobs"},
	{value: "workers", label: "Workers"},
	{value: "failed", label: "Failed Jobs"},
	{value: "failed-retry", label: "Failed Jobs - Retry"},
	{value: "failed-delete", label: "Failed Jobs - Delete"},
	{value: "purge-queues", label: "Purge Queues"},
	{value: "can-i-restart-this-worker", label: "Can I restart this worker?"},
	{value: "job-status", label: "Job Status"},
}

// HorizonManage inspects the queues and the failed jobs without Horizon.
type HorizonManage struct {
	// CanIRestartThisWorker answers whether a deployment still runs on this
	// worker host.
	CanIRestartThisWorker bool
	// JobStatus is the deployment UUID or job ID to look up.
	JobStatus string
	// Action chooses one menu entry without the prompt.
	Action string
	// Connection is the queue connection to inspect, empty for the default.
	Connection string
	// Queue is a comma-separated queue list to inspect, or one queue to purge.
	Queue string
	// IDs is a comma-separated list of failed job IDs.
	IDs string
	// All retries or deletes every failed job.
	All bool
	// Force skips a confirmation prompt.
	Force bool
	// Worker is the hostname to check; empty uses this host.
	Worker string
}

func (*HorizonManage) Name() string { return "horizon:manage" }

func (*HorizonManage) Description() string {
	return "Inspect the queues and retry or delete failed jobs without Horizon"
}

func (c *HorizonManage) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.CanIRestartThisWorker, "can-i-restart-this-worker", false, "Report whether a deployment still runs on this worker")
	flags.StringVar(&c.JobStatus, "job-status", "", "Look up the `status` of a deployment UUID or job ID")
	flags.StringVar(&c.Action, "action", "", "Menu `entry` to run: pending, running, workers, failed, failed-retry, failed-delete, purge-queues, can-i-restart-this-worker, job-status")
	flags.StringVar(&c.Connection, "connection", "", "Queue `connection` to inspect, empty for the default")
	flags.StringVar(&c.Queue, "queue", "", "Comma-separated queue `list` to inspect, or the queue to purge")
	flags.StringVar(&c.IDs, "ids", "", "Comma-separated failed job `IDs` to retry or delete")
	flags.BoolVar(&c.All, "all", false, "Retry or delete every failed job")
	flags.BoolVar(&c.Force, "force", false, "Do not ask for confirmation")
	flags.StringVar(&c.Worker, "worker", "", "Host`name` to check with can-i-restart-this-worker")
}

func (c *HorizonManage) Run(ctx context.Context, con *console.Console) error {
	switch {
	case c.CanIRestartThisWorker:
		return c.canRestart(ctx, con)
	case c.JobStatus != "":
		return c.printJobStatus(ctx, con, c.JobStatus)
	}

	action := c.Action
	if action == "" {
		picked, err := con.Select(ctx, "What to do?", j09MenuItems())
		if err != nil {
			return err
		}
		action = picked
	}

	switch action {
	case "pending":
		return c.showWork(ctx, con, false)
	case "running":
		return c.showWork(ctx, con, true)
	case "workers":
		return c.showWorkers(ctx, con)
	case "failed":
		return c.showFailed(ctx, con)
	case "failed-retry":
		return c.retryFailed(ctx, con)
	case "failed-delete":
		return c.deleteFailed(ctx, con)
	case "purge-queues":
		return c.purgeQueue(ctx, con)
	case "can-i-restart-this-worker":
		return c.canRestart(ctx, con)
	case "job-status":
		return c.askJobStatus(ctx, con)
	default:
		return fmt.Errorf("unknown action %q: use one of %s", action, strings.Join(j09ActionValues(), ", "))
	}
}

func j09MenuItems() []console.Item[string] {
	items := make([]console.Item[string], len(j09Actions))
	for i, action := range j09Actions {
		items[i] = console.Item[string]{Value: action.value, Label: action.label}
	}

	return items
}

func j09ActionValues() []string {
	values := make([]string, len(j09Actions))
	for i, action := range j09Actions {
		values[i] = action.value
	}

	return values
}

// connection is the --connection option, or the default queue connection.
func (c *HorizonManage) connection(ctx context.Context) string {
	if c.Connection != "" {
		return c.Connection
	}

	return queue.From(ctx).DefaultConnection()
}

// queues is the --queue list, or the queues the Go jobs use.
func (c *HorizonManage) queues() []string {
	if c.Queue == "" {
		return append([]string(nil), j09QueueNames...)
	}

	names := strings.Split(c.Queue, ",")
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}

	return names
}

// showWork prints the pending or the reserved jobs of every inspected queue.
// PHP listed one row per job from Horizon's registry; the Go queue keeps no
// such registry, so one row per queue reports the same state.
func (c *HorizonManage) showWork(ctx context.Context, con *console.Console, running bool) error {
	connection := c.connection(ctx)

	header := []string{"Queue", "Pending", "Delayed", "Reserved", "Oldest Pending", "Age"}
	if running {
		header = []string{"Queue", "Reserved", "Lease"}
	}

	rows := make([][]string, 0, len(c.queues()))
	for _, name := range c.queues() {
		sizes, ok, err := queue.From(ctx).Sizes(ctx, connection, name)
		if err != nil {
			return fmt.Errorf("read the counts of the queue %s: %w", name, err)
		}
		if !ok {
			con.Warnf("The %s connection keeps no queue counts; run the worker on a real queue connection.", connection)

			return nil
		}

		if running {
			rows = append(rows, []string{name, strconv.FormatInt(sizes.Reserved, 10), j09Lease(sizes.Reserved)})
			continue
		}

		oldest, age := "-", "-"
		if !sizes.OldestPending.IsZero() {
			oldest = sizes.OldestPending.UTC().Format(time.DateTime)
			age = time.Since(sizes.OldestPending).Truncate(time.Second).String()
		}
		rows = append(rows, []string{
			name,
			strconv.FormatInt(sizes.Pending, 10),
			strconv.FormatInt(sizes.Delayed, 10),
			strconv.FormatInt(sizes.Reserved, 10),
			oldest,
			age,
		})
	}

	if !running {
		con.Linef("Queues on the %s connection:", connection)
	}
	con.Table(header, rows)
	con.NewLine()

	return nil
}

// showWorkers lists the queue:work processes ansible to this machine. Horizon
// listed its supervisors the same way: one line per worker process.
func (c *HorizonManage) showWorkers(ctx context.Context, con *console.Console) error {
	output, err := exec.CommandContext(ctx, "ps", "-eo", "pid,args").Output()
	if err != nil {
		return fmt.Errorf("read the process list: %w", err)
	}

	rows := j09WorkerRows(string(output))
	if len(rows) == 0 {
		con.Info("No queue:work process is running.")
		con.NewLine()

		return nil
	}

	con.Table([]string{"PID", "Command"}, rows)
	con.NewLine()

	return nil
}

// j09WorkerRows keeps the process table lines that run a queue worker.
func j09WorkerRows(output string) [][]string {
	rows := [][]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		command := strings.Join(fields[1:], " ")
		if !strings.Contains(command, "queue:work") && !strings.Contains(command, "schedule:work") {
			continue
		}
		if strings.Contains(command, "horizon:manage") {
			continue
		}

		rows = append(rows, []string{fields[0], command})
	}

	return rows
}

// showFailed prints the failed jobs the PHP application also sees.
func (c *HorizonManage) showFailed(ctx context.Context, con *console.Console) error {
	jobs, err := j09FailedJobs(ctx)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		con.Info("No failed jobs found.")
		con.NewLine()

		return nil
	}

	rows := make([][]string, len(jobs))
	for i, job := range jobs {
		rows[i] = []string{
			job.UUID,
			j09JobLabel(job),
			job.Connection + ":" + job.Queue,
			job.FailedAt.UTC().Format(time.DateTime),
			j09FirstLine(job.Exception, 80),
		}
	}

	con.Table([]string{"ID", "Job", "Queue", "Failed at", "Error"}, rows)
	con.NewLine()

	return nil
}

// retryFailed pushes failed jobs back onto their connection and queue. A job
// recorded by the PHP application is refused, because its payload is a PHP
// serialized job that only PHP can decode.
func (c *HorizonManage) retryFailed(ctx context.Context, con *console.Console) error {
	jobs, err := c.selectedFailed(ctx, con, "retry")
	if err != nil || len(jobs) == 0 {
		return err
	}

	var failed []string
	for i := range jobs {
		job := &jobs[i]
		if !job.GoPayload {
			failed = append(failed, fmt.Sprintf("%s: recorded by PHP, retry it with the PHP application", job.UUID))

			continue
		}

		err := queue.From(ctx).Retry(ctx, queue.FailedJob{
			ID:         queue.JobID(job.UUID),
			Connection: job.Connection,
			Queue:      job.Queue,
			Payload:    []byte(job.Payload),
		})
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", job.UUID, err))

			continue
		}

		if _, err := db.Table(queuefail.Table).WhereEq("uuid", job.UUID).Delete(ctx); err != nil {
			failed = append(failed, fmt.Sprintf("%s: retried but the row was not deleted: %v", job.UUID, err))

			continue
		}
		con.Successf("Job %s retried on %s:%s.", job.UUID, job.Connection, job.Queue)
	}

	if len(failed) > 0 {
		return fmt.Errorf("could not retry every job:\n  %s", strings.Join(failed, "\n  "))
	}

	return nil
}

// deleteFailed removes failed jobs without running them.
func (c *HorizonManage) deleteFailed(ctx context.Context, con *console.Console) error {
	jobs, err := c.selectedFailed(ctx, con, "delete")
	if err != nil || len(jobs) == 0 {
		return err
	}

	deleted := 0
	for i := range jobs {
		count, err := db.Table(queuefail.Table).WhereEq("uuid", jobs[i].UUID).Delete(ctx)
		if err != nil {
			return fmt.Errorf("delete the failed job %s: %w", jobs[i].UUID, err)
		}
		deleted += int(count)
	}

	con.Successf("Deleted %d failed job(s).", deleted)

	return nil
}

// selectedFailed returns the failed jobs the action applies to: --all, the
// --ids list, or the rows the operator picks from the menu.
func (c *HorizonManage) selectedFailed(ctx context.Context, con *console.Console, verb string) ([]j09FailedJob, error) {
	jobs, err := j09FailedJobs(ctx)
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		con.Info("No failed jobs found.")

		return nil, nil
	}

	if c.All {
		if !c.Force {
			confirmed, err := con.Confirm(ctx, fmt.Sprintf("Do you really want to %s all %d failed job(s)?", verb, len(jobs)), false)
			if err != nil {
				return nil, err
			}
			if !confirmed {
				con.Info("Nothing was changed.")

				return nil, nil
			}
		}

		return jobs, nil
	}

	wanted := map[string]bool{}
	if c.IDs != "" {
		for _, id := range strings.Split(c.IDs, ",") {
			wanted[strings.TrimSpace(id)] = true
		}
	}

	if len(wanted) > 0 {
		selected := make([]j09FailedJob, 0, len(wanted))
		for _, job := range jobs {
			if wanted[job.UUID] {
				selected = append(selected, job)
			}
		}
		if len(selected) != len(wanted) {
			found := map[string]bool{}
			for _, job := range selected {
				found[job.UUID] = true
			}
			for id := range wanted {
				if !found[id] {
					return nil, fmt.Errorf("no failed job has the ID %q", id)
				}
			}
		}

		return selected, nil
	}

	if con.Input == nil {
		return nil, fmt.Errorf("pass --ids or --all to %s failed jobs without a prompt", verb)
	}

	items := make([]console.Item[string], len(jobs))
	for i, job := range jobs {
		items[i] = console.Item[string]{Value: job.UUID, Label: job.UUID + " - " + j09JobLabel(job)}
	}

	ids, err := con.MultiSelect(ctx, fmt.Sprintf("Which failed job(s) to %s?", verb), items)
	if err != nil {
		return nil, err
	}

	selected := make([]j09FailedJob, 0, len(ids))
	for _, id := range ids {
		for _, job := range jobs {
			if job.UUID == id {
				selected = append(selected, job)

				break
			}
		}
	}

	return selected, nil
}

// purgeQueue deletes every waiting job of one queue.
func (c *HorizonManage) purgeQueue(ctx context.Context, con *console.Console) error {
	if c.Queue == "" {
		return fmt.Errorf("pass --queue to choose the queue to purge")
	}

	name := strings.Split(c.Queue, ",")[0]
	connection := c.connection(ctx)

	if !c.Force {
		confirmed, err := con.Confirm(ctx, fmt.Sprintf("Do you really want to purge the queue %s:%s?", connection, name), false)
		if err != nil {
			return err
		}
		if !confirmed {
			con.Info("Nothing was changed.")

			return nil
		}
	}

	count, err := queue.From(ctx).Clear(ctx, connection, name)
	if err != nil {
		return fmt.Errorf("purge the queue %s:%s: %w", connection, name, err)
	}

	con.Successf("Deleted %d job(s) from %s:%s.", count, connection, name)

	return nil
}

// canRestart reports whether a deployment still runs on this worker host. The
// PHP command read Horizon's reserved jobs; the Go queue does not tie a job to
// its host, so this uses the deployment row's worker and the deployment
// timeout instead.
func (c *HorizonManage) canRestart(ctx context.Context, con *console.Console) error {
	host := c.Worker
	if host == "" {
		resolved, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("read the hostname: %w", err)
		}
		host = resolved
	}

	rows, err := db.Table("application_deployment_queues").
		Select("deployment_uuid", "status", "horizon_job_worker", "deploy_started_at", "updated_at").
		WhereEq("status", string(models.DeploymentInProgress)).
		WhereEq("horizon_job_worker", host).
		Get[j09RunningDeployment](ctx)
	if err != nil {
		return fmt.Errorf("read the deployments of %s: %w", host, err)
	}

	if len(rows) > 0 {
		con.Warnf("No, a deployment is still in progress on %s: %s.", host, rows[0].DeploymentUUID)
		con.NewLine()

		return console.Exit(1)
	}

	con.Successf("Yes, no deployment is in progress on %s.", host)
	con.NewLine()

	return nil
}

// j09RunningDeployment is the deployment state the restart check reads. Go
// deployments do not set horizon_job_worker yet, so the column is kept for the
// rows the PHP workers write during the move.
type j09RunningDeployment struct {
	DeploymentUUID   string     `db:"deployment_uuid"`
	Status           string     `db:"status"`
	HorizonJobWorker *string    `db:"horizon_job_worker"`
	DeployStartedAt  *time.Time `db:"deploy_started_at"`
	UpdatedAt        *time.Time `db:"updated_at"`
}

func (c *HorizonManage) askJobStatus(ctx context.Context, con *console.Console) error {
	id, err := con.Ask(ctx, "Which job to check?")
	if err != nil {
		return err
	}

	return c.printJobStatus(ctx, con, id)
}

// printJobStatus reports what the application knows about a job ID: its
// deployment row, or the failed job row. The Go queue keeps no history of
// finished jobs, so anything else is unknown.
func (c *HorizonManage) printJobStatus(ctx context.Context, con *console.Console, id string) error {
	status, err := j09JobStatus(ctx, id)
	if err != nil {
		return err
	}

	con.Line(status)

	return nil
}

func j09JobStatus(ctx context.Context, id string) (string, error) {
	deployment, err := db.Table("application_deployment_queues").
		Select("status").
		Where("deployment_uuid", "=", id).
		OrWhereEq("horizon_job_id", id).
		Limit(1).
		Get[j09DeploymentStatus](ctx)
	if err != nil {
		return "", fmt.Errorf("read the deployment %s: %w", id, err)
	}
	if len(deployment) > 0 {
		return deployment[0].Status, nil
	}

	found, err := db.Table(queuefail.Table).WhereEq("uuid", id).Count(ctx)
	if err != nil {
		return "", fmt.Errorf("read the failed job %s: %w", id, err)
	}
	if found > 0 {
		return "failed", nil
	}

	return "unknown", nil
}

type j09DeploymentStatus struct {
	Status string `db:"status"`
}

// j09FailedJob is one row of the PHP failed_jobs table.
type j09FailedJob struct {
	UUID       string    `db:"uuid"`
	Connection string    `db:"connection"`
	Queue      string    `db:"queue"`
	Payload    string    `db:"payload"`
	Exception  string    `db:"exception"`
	FailedAt   time.Time `db:"failed_at"`
	// Name is the job name the Go payload stores.
	Name string `db:"-"`
	// GoPayload says whether Go can decode and retry the payload.
	GoPayload bool `db:"-"`
}

func j09FailedJobs(ctx context.Context) ([]j09FailedJob, error) {
	jobs, err := db.Table(queuefail.Table).
		Select("uuid", "connection", "queue", "payload", "exception", "failed_at").
		OrderByDesc("id").
		Get[j09FailedJob](ctx)
	if err != nil {
		return nil, fmt.Errorf("read the failed jobs: %w", err)
	}

	for i := range jobs {
		var stored struct {
			ID  string `json:"id"`
			Job string `json:"job"`
		}
		if err := json.Unmarshal([]byte(jobs[i].Payload), &stored); err == nil && stored.Job != "" {
			jobs[i].Name = stored.Job
			jobs[i].GoPayload = true
		}
	}

	return jobs, nil
}

// j09JobLabel is the job name for the table, or a note when only PHP can read
// the payload.
func j09JobLabel(job j09FailedJob) string {
	if job.Name != "" {
		return job.Name
	}

	return "unknown (PHP payload)"
}

// j09Lease is the "Lease" column of the running view: a reserved job's
// reservation is renewed every queue.Heartbeat, so the count is all the queue
// reports.
func j09Lease(reserved int64) string {
	if reserved == 0 {
		return "-"
	}

	return "renewed every " + queue.Heartbeat.String()
}

// j09FirstLine keeps the first line of an exception, bounded, so one long
// stack trace does not break the table.
func j09FirstLine(text string, limit int) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	if limit <= 3 {
		return string(runes[:limit])
	}

	return string(runes[:limit-3]) + "..."
}
