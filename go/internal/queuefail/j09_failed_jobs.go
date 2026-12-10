// Package queuefail records permanently failed queue jobs in the PHP
// application's failed_jobs table (columns uuid, connection, queue, payload,
// exception, failed_at).
//
// J-09: the framework's own failed-job store writes job_id and error, columns
// that the Coolify schema does not have, so it cannot be used until the schema
// moves to Go (Z-02). A queue driver wrapper implements queue.Failer on its
// reservations instead: the worker hands the raw payload to Fail, which
// removes the job from Redis and writes the row the PHP application reads.
package queuefail

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/queue/redisqueue"
	"go.laravel.com/redis"
)

// Table is the PHP application's failed job table.
const Table = "failed_jobs"

// Register replaces every Redis queue connection with a driver that records a
// permanent failure in [Table]. Connections on other drivers keep the
// framework behavior.
func Register(app *laravel.Registrar) error {
	for name, connection := range app.Config().Queue.Connections {
		if connection.Driver != "redis" {
			continue
		}

		app.QueueConnection(name, queue.Connection{
			Driver: New(name, connection.Connection, connection.BlockFor),
			Queue:  connection.Queue,
		})
	}

	return nil
}

// Driver wraps a Redis queue driver whose reservations record permanent
// failures in the PHP failed_jobs table.
type Driver struct {
	connection      string
	redisConnection string
	blockFor        time.Duration

	once  sync.Once
	inner *redisqueue.Driver
	err   error
}

// New returns a driver for the queue connection named connection, backed by
// the named Redis connection from config.Redis. blockFor is the queue
// connection's BlockFor, passed to the Redis driver.
func New(connection, redisConnection string, blockFor time.Duration) *Driver {
	if redisConnection == "" {
		redisConnection = "default"
	}

	return &Driver{connection: connection, redisConnection: redisConnection, blockFor: blockFor}
}

// driver opens the Redis driver once. The client comes from the application
// attached to ctx, so a test's Redis settings apply.
func (d *Driver) driver(ctx context.Context) (*redisqueue.Driver, error) {
	d.once.Do(func() {
		client, err := redis.Manager(ctx).Client(d.redisConnection)
		if err != nil {
			d.err = fmt.Errorf("open the Redis queue connection %s: %w", d.redisConnection, err)

			return
		}
		d.inner = redisqueue.New(client, d.blockFor)
	})

	return d.inner, d.err
}

// Push stores payload on queue in Redis.
func (d *Driver) Push(ctx context.Context, name string, payload []byte, delay time.Duration) error {
	inner, err := d.driver(ctx)
	if err != nil {
		return err
	}

	return inner.Push(ctx, name, payload, delay)
}

// PushBulk stores payloads on queue in Redis.
func (d *Driver) PushBulk(ctx context.Context, name string, payloads [][]byte) error {
	inner, err := d.driver(ctx)
	if err != nil {
		return err
	}

	return inner.PushBulk(ctx, name, payloads)
}

// Reserve claims the next job, wrapped so a permanent failure is recorded in
// the PHP failed_jobs table.
func (d *Driver) Reserve(ctx context.Context, names []string) (queue.Reserved, error) {
	inner, err := d.driver(ctx)
	if err != nil {
		return nil, err
	}

	job, err := inner.Reserve(ctx, names)
	if err != nil || job == nil {
		return job, err
	}

	return &reservation{Reserved: job, connection: d.connection}, nil
}

// Clear deletes all jobs waiting on queue.
func (d *Driver) Clear(ctx context.Context, name string) (int64, error) {
	inner, err := d.driver(ctx)
	if err != nil {
		return 0, err
	}

	return inner.Clear(ctx, name)
}

// Sizes reports the job counts of queue.
func (d *Driver) Sizes(ctx context.Context, name string) (queue.Sizes, error) {
	inner, err := d.driver(ctx)
	if err != nil {
		return queue.Sizes{}, err
	}

	return inner.Sizes(ctx, name)
}

// reservation is a job whose permanent failure goes to the PHP table.
type reservation struct {
	queue.Reserved
	connection string
}

// Fail removes the job and records the failure in failed_jobs, returning
// whether this worker still owned it.
func (r *reservation) Fail(ctx context.Context, failure error) (bool, error) {
	held, err := r.Reserved.Delete(ctx)
	if err != nil || !held {
		return held, err
	}

	return true, Record(ctx, r.Reserved, r.connection, failure)
}

// Record writes one failed job in the PHP schema. An earlier row for the same
// job is replaced, as the framework store does, so a retried job that fails
// again keeps one row.
func Record(ctx context.Context, job queue.Reserved, connection string, failure error) error {
	id := payloadID(job.Payload())

	_, err := db.Table(Table).WhereEq("uuid", id).Delete(ctx)
	if err != nil {
		return fmt.Errorf("replace the failed job %s: %w", id, err)
	}

	err = db.Table(Table).Insert(ctx, db.Values{
		"uuid":       id,
		"connection": connection,
		"queue":      job.Queue(),
		"payload":    string(job.Payload()),
		"exception":  failure.Error(),
		"failed_at":  time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("record the failed job %s: %w", id, err)
	}

	return nil
}

// payloadID decodes the job ID the queue payload stores, and falls back to a
// new ID when the payload is unreadable.
func payloadID(payload []byte) string {
	var stored struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(payload, &stored); err != nil || stored.ID == "" {
		return queue.NewID()
	}

	return stored.ID
}
