package commands

// J-10: the queues the Go jobs use and the worker pools that consume them.
// The compose file go/deploy/docker-compose.go.yml starts one service per
// pool, and TestJ10ComposeStartsEveryPool keeps both lists equal, so a queue
// without a consumer fails a test instead of dropping jobs in production.

import "slices"

// J10DefaultQueue is the queue of a job, a queued notification or a queued
// mail that names none. bootstrap.Options sets it as the queue of the redis
// connection, so such work never lands on a queue that no worker reads (the
// framework default is "default", or REDIS_QUEUE).
const J10DefaultQueue = "go-default"

// J10Pool is one kind of queue worker. The PHP split is high and default on
// the self-hosted supervisor, plus the maintenance and webhooks pools that
// Coolify Cloud gives their own workers (docs/cloud-horizon-workers.md). The
// Go queues keep that split on their own pools, so a slow Docker cleanup or a
// burst of webhooks cannot hold the workers of go-high.
type J10Pool struct {
	// Name is the compose service suffix.
	Name string
	// Queues are the queues the pool works, in priority order.
	Queues []string
	// Concurrency is the default of --concurrency. PHP's self-hosted
	// supervisor runs up to HORIZON_MAX_PROCESSES (4) workers for high and
	// default.
	Concurrency int
	// Env names the variable that overrides Concurrency in the compose file.
	Env string
}

// J10Pools lists the worker pools.
var J10Pools = []J10Pool{
	{Name: "worker", Queues: []string{"go-high", "go-default"}, Concurrency: 4, Env: "GO_WORKER_CONCURRENCY"},
	{Name: "worker-maintenance", Queues: []string{"go-maintenance"}, Concurrency: 2, Env: "GO_WORKER_MAINTENANCE_CONCURRENCY"},
	{Name: "worker-webhooks", Queues: []string{"go-webhooks"}, Concurrency: 2, Env: "GO_WORKER_WEBHOOKS_CONCURRENCY"},
}

// J10Queues is every queue that has a consumer.
func J10Queues() []string {
	var queues []string
	for _, pool := range J10Pools {
		queues = append(queues, pool.Queues...)
	}

	return queues
}

// J10HasConsumer reports whether a worker pool reads the queue. An empty name
// is the connection's default queue, which is J10DefaultQueue.
func J10HasConsumer(queueName string) bool {
	if queueName == "" {
		queueName = J10DefaultQueue
	}

	return slices.Contains(J10Queues(), queueName)
}
