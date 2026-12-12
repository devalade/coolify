package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/internal/serverops"
)

// ServerValidationOperation names the activity rows that a server validation
// writes, for the onboarding page and its monitor.
const ServerValidationOperation = "server_validation"

// e15ActivityChunk is one piece of output of the activity_log description, the
// shape that RunRemoteProcess stores and the activity monitor reads.
type e15ActivityChunk struct {
	Type      string `json:"type"`
	Output    string `json:"output"`
	Timestamp int64  `json:"timestamp"`
	Batch     int    `json:"batch"`
	Order     int    `json:"order"`
}

// e15Activity is the activity_log row that shows the progress of a validation.
// Only one job writes it at a time, so it keeps the chunks in memory and
// stores them all after each change.
type e15Activity struct {
	id     int64
	chunks []e15ActivityChunk
}

// e15OpenActivity continues the output that the row already holds, so the
// retry of a job adds to the same log.
func e15OpenActivity(ctx context.Context, id int64) *e15Activity {
	activity := &e15Activity{id: id}
	row, err := db.Table("activity_log").WhereEq("id", id).First[struct {
		Description *string `db:"description"`
	}](ctx)
	if err != nil {
		slog.WarnContext(ctx, "validation activity not found", "activity_id", id, "error", err)

		return nil
	}
	if row.Description != nil && *row.Description != "" {
		if err := json.Unmarshal([]byte(*row.Description), &activity.chunks); err != nil {
			activity.chunks = nil
		}
	}

	return activity
}

// append adds one line of output. A failed write is logged and does not stop
// the validation, because the log is only a view of what the job does.
func (a *e15Activity) append(ctx context.Context, kind, text string) {
	if a == nil || text == "" {
		return
	}
	a.chunks = append(a.chunks, e15ActivityChunk{
		Type:      kind,
		Output:    strings.TrimRight(text, "\n") + "\n",
		Timestamp: time.Now().UnixNano(),
		Batch:     1,
		Order:     len(a.chunks) + 1,
	})
	encoded, err := json.Marshal(a.chunks)
	if err != nil {
		slog.WarnContext(ctx, "encode the validation activity", "activity_id", a.id, "error", err)

		return
	}
	if _, err := db.Table("activity_log").WhereEq("id", a.id).Update(ctx, db.Values{
		"description": string(encoded),
		"updated_at":  date.Now(ctx),
	}); err != nil {
		slog.WarnContext(ctx, "write the validation activity", "activity_id", a.id, "error", err)
	}
}

// finish records the exit code that ends the monitor: 0 for a validated server
// and 1 for a failure.
func (a *e15Activity) finish(ctx context.Context, exitCode int) {
	if a == nil {
		return
	}
	row, err := db.Table("activity_log").WhereEq("id", a.id).First[struct {
		Properties *db.JSON[map[string]any] `db:"properties"`
	}](ctx)
	if err != nil {
		slog.WarnContext(ctx, "finish the validation activity", "activity_id", a.id, "error", err)

		return
	}
	properties := map[string]any{}
	if row.Properties != nil && row.Properties.V != nil {
		properties = row.Properties.V
	}
	properties["exitCode"] = exitCode
	properties["status"] = "finished"
	if exitCode != 0 {
		properties["status"] = "error"
	}
	if _, err := db.Table("activity_log").WhereEq("id", a.id).Update(ctx, db.Values{
		"properties": &db.JSON[map[string]any]{V: properties},
		"updated_at": date.Now(ctx),
	}); err != nil {
		slog.WarnContext(ctx, "finish the validation activity", "activity_id", a.id, "error", err)
	}
}

// e15LoggedExecutor writes each remote call and its answer to the activity.
type e15LoggedExecutor struct {
	inner    serverops.Executor
	activity *e15Activity
}

func (e e15LoggedExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	e.activity.append(ctx, "stdout", "$ "+e15DescribeCommands(commands))
	output, err := e.inner.Execute(ctx, commands, options)
	if strings.TrimSpace(output) != "" {
		e.activity.append(ctx, "stdout", output)
	}
	if err != nil {
		e.activity.append(ctx, "stderr", "Failed: "+err.Error())
	}

	return output, err
}

// e15DescribeCommands is the first line of the batch, shortened. The install
// batches are long scripts that would bury the output.
func e15DescribeCommands(commands []string) string {
	if len(commands) == 0 {
		return ""
	}
	first := strings.SplitN(strings.TrimSpace(commands[0]), "\n", 2)[0]
	if len(first) > 100 {
		first = first[:100] + "..."
	}
	if len(commands) > 1 {
		first += fmt.Sprintf(" (and %d more)", len(commands)-1)
	}

	return first
}
