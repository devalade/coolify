# Coolify Cloud Horizon worker pools

Coolify Cloud runs Horizon on two app nodes that share one Redis. On Cloud
(`SELF_HOSTED=false`, `APP_ENV=production`), `config/horizon.php` provisions
one fixed-size supervisor per queue. A busy queue cannot starve the others.

| Supervisor    | Queue         | Env variable                    | Default per node |
|---------------|---------------|---------------------------------|------------------|
| `deployments` | `deployments` | `HORIZON_DEPLOYMENTS_PROCESSES` | 60               |
| `crons`       | `crons`       | `HORIZON_CRONS_PROCESSES`       | 60               |
| `high`        | `high`        | `HORIZON_HIGH_PROCESSES`        | 60               |
| `default`     | `default`     | `HORIZON_DEFAULT_PROCESSES`     | 40               |
| `maintenance` | `maintenance` | `HORIZON_MAINTENANCE_PROCESSES` | 60               |
| `webhooks`    | `webhooks`    | `HORIZON_WEBHOOKS_PROCESSES`    | 10               |
| `sentinel`    | `sentinel`    | `HORIZON_SENTINEL_PROCESSES`    | 20               |

- Counts apply to **each node**. Two nodes with the defaults run 620 workers.
- `maintenance` runs Docker cleanups (scheduled, manual, and the cleanup
  that runs after a resource stops) and the weekly server patch checks.
  Remote prunes and package checks can be slow, so this pool limits how many
  of them run at the same time and keeps them away from the `high` workers. It is added on top of the other
  pools. Each cleanup has a 600 s timeout, and only one cleanup runs per
  server at a time. Self-hosted instances keep cleanups on `high`.
- `webhooks` processes GitHub pull request webhooks, Stripe events, and the
  server limit checks that follow subscription changes, so a full `high`
  queue cannot delay them. These jobs are short (60 s timeout or
  less). Self-hosted instances keep them on `high`.
- `sentinel` processes Sentinel pushes (`PushServerUpdateJob`), so a burst
  of pushes from many servers cannot take the workers of the other pools.
  Self-hosted instances keep them on the default queue.
- Each pool has `minProcesses = maxProcesses` and `balance = false`. Horizon
  does not scale them.
- A value that is not a positive integer falls back to the default.
- `HORIZON_QUEUES`, `HORIZON_MIN_PROCESSES`, `HORIZON_MAX_PROCESSES`, and the
  `HORIZON_BALANCE*` variables have no effect on Cloud production. They still
  configure the self-hosted `s6` supervisor and the `local` environment.
- Timeout, retry, memory, and recycling settings (`HORIZON_TIMEOUT`,
  `HORIZON_MAX_TIME`, `maxJobs`, `memory`, `tries`) are the same as for
  self-hosted.
- The config reads `SELF_HOSTED` with `env()` and does not call `isCloud()`,
  because `isCloud()` reads the config repository, which is not complete while
  config files load.

## Sample Cloud configuration

Put these values in the `.env` of each node. The values are the defaults, so
set only the values that you change.

```dotenv
SELF_HOSTED=false
APP_ENV=production
HORIZON_DEPLOYMENTS_PROCESSES=60
HORIZON_CRONS_PROCESSES=60
HORIZON_HIGH_PROCESSES=60
HORIZON_DEFAULT_PROCESSES=40
HORIZON_MAINTENANCE_PROCESSES=60
HORIZON_WEBHOOKS_PROCESSES=10
HORIZON_SENTINEL_PROCESSES=20
# Worker timeout. Must stay above the longest job timeout (36000 s) and below
# retry_after (86400 s). The config clamps it to 36600..85800.
HORIZON_TIMEOUT=36600
```

Redis that holds queues must use `maxmemory-policy noeviction`. An evicting
policy deletes queued jobs without an error.

## Worker shutdown, retry_after, and interrupted jobs

- **Graceful (`php artisan horizon:terminate`)**: workers stop taking new
  jobs and finish the current job. `fast_termination` is `false`, so the
  master waits until the last worker exits. This can take up to the longest
  job timeout. Waiting jobs stay in Redis. The other node continues to
  process them.
- **Forced (SIGKILL, container stop after its grace period, OOM kill)**: the
  running job stays in `queues:<queue>:reserved`. Redis gives it to a worker
  again only after `retry_after` (86400 s). Then the job has attempt 2:
  - Jobs with `tries = 1` fail with `MaxAttemptsExceededException` and their
    `failed()` method runs.
  - A `ScheduledTaskJob` does not run its command again. It fails.
  - A scheduled occurrence that a killed worker claimed is marked `failed`
    ("interrupted") when it is older than the worker timeout plus 15 minutes.
    It is not run again, because part of its remote work can be done.
- Do not lower `retry_after` below the worker timeout. A running job would
  then be given to a second worker.

### Which settings need new workers

| Change                                                    | Needed action                                    |
|-----------------------------------------------------------|--------------------------------------------------|
| `HORIZON_*_PROCESSES`, `HORIZON_TIMEOUT`, queue names      | `config:cache` and `horizon:terminate`           |
| Horizon `trim` values                                     | `config:cache` and `horizon:terminate`           |
| `retry_after` (`config/queue.php`)                        | `config:cache` and `horizon:terminate`           |
| Application code (jobs, queues, middleware)               | New image, then `horizon:terminate`              |
| New database migration                                    | `php artisan migrate` before new workers start   |

## Rollout

Do these steps on one node at a time. Do not flush Redis or clear queues.

1. Run the database migrations once (the new volume backup recovery columns
   must exist before the new scheduler runs):

   ```bash
   docker exec coolify php artisan migrate --force
   ```

2. Optional: set the `HORIZON_*_PROCESSES` variables in the node's `.env`.
   Remove manual pool overrides from earlier hotfixes.
3. Rebuild the configuration cache:

   ```bash
   docker exec coolify php artisan config:cache
   ```

4. Restart Horizon on this node only. `horizon:terminate` lets the running
   jobs finish, then s6 starts Horizon again with the new configuration:

   ```bash
   docker exec coolify php artisan horizon:terminate
   ```

5. Make sure the seven supervisors are running on this node:

   ```bash
   docker exec coolify php artisan horizon:supervisors
   ```

6. Make sure the `maintenance`, `webhooks`, and `sentinel` queues drain (their depth goes down) and that
   `php artisan scheduled:diagnostics` shows no growing count of stale
   occurrences.
7. Do the same steps on the next node.

Jobs that the old code put on `high` (for example Docker cleanups and webhook
jobs) stay on `high`, and the `high` pool still processes them.

## Rollback

1. Deploy the previous image, or remove the `HORIZON_*_PROCESSES` overrides.
2. Run `config:cache` and `horizon:terminate` on one node at a time.
3. Jobs that wait on the `maintenance`, `webhooks`, or `sentinel` queue are not lost, but
   the old configuration has no pool for them. Keep one node with the new
   configuration until these queues are empty, or start a temporary worker:
   `php artisan queue:work redis --queue=maintenance,webhooks,sentinel --tries=1 --timeout=600`.
4. Do not roll back the migration. The old code ignores the new columns.

## Metrics to collect before you change worker counts

The incident samples are short and show only completed jobs. Collect these
values before you change pool sizes:

- Arrival and completion rate per queue (per minute).
- Age of the oldest waiting job per queue (`LINDEX queues:<queue> -1`, then
  read `pushedAt` from the payload). Do not scan the full list.
- Queue depth (`LLEN queues:<queue>`) and reserved age
  (`ZRANGE queues:<queue>:reserved 0 0 WITHSCORES`).
- Active worker processes per supervisor (count processes, not the
  Horizon reserved count; reserved entries stay after forced restarts).
- Job duration distribution (p50/p95/max) and failure/retry rate per job
  class.
- Stale scheduled occurrences per status (`scheduled:diagnostics` and the
  `open_occurrences_over_15_minutes` value in `scheduled.log`).
- Redis `used_memory` / `maxmemory`, the delta of `evicted_keys` (`INFO
  stats`), and the delta of `errorstat_OOM` (`INFO errorstats`).
- Horizon metadata size: the count of `horizon:*` job hashes and the
  `horizon:recent_jobs` / `horizon:completed_jobs` sizes.

Label metrics only by queue and job class. Do not label by resource ID or
occurrence UUID.

## Go workers and scheduler (task J-10)

The Go application (`go/`) runs its own queue workers and scheduler. They do
not use Horizon and they do not read the PHP queues: Go jobs use the `go-`
queues on the same Redis, so PHP and Go never consume each other's payloads.
`go/deploy/docker-compose.go.yml` starts them with `--profile go`.

| Compose service         | Command                                   | Go queues                     | Default jobs at the same time |
|-------------------------|-------------------------------------------|-------------------------------|-------------------------------|
| `go`                    | web (`./app`), no queue work, no schedule | none                          | n/a                           |
| `go-worker`             | `queue:work redis`                        | `go-high`, `go-default`       | 4 (`GO_WORKER_CONCURRENCY`)   |
| `go-worker-maintenance` | `queue:work redis`                        | `go-maintenance`              | 2 (`GO_WORKER_MAINTENANCE_CONCURRENCY`) |
| `go-worker-webhooks`    | `queue:work redis`                        | `go-webhooks`                 | 2 (`GO_WORKER_WEBHOOKS_CONCURRENCY`)    |
| `go-scheduler`          | `schedule:leader`                         | the Go-only tasks, or the J-01 schedule with `GO_SCHEDULER_ENABLED=true` | one leader |

- The split follows the PHP one: `high` and `default` share the self-hosted
  supervisor (PHP `HORIZON_MAX_PROCESSES` is 4), and `maintenance` and
  `webhooks` have their own pool, as on Cloud. A job that names no queue goes
  to `go-default` (`bootstrap.Options` sets it as the queue of the `redis`
  connection). `commands.J10Pools` is the one list; a test fails when a job,
  notification channel or `OnQueue` call names a queue that no pool reads, and
  when the compose file does not start every pool.
- Timeouts and retries are per job (`JobOptions` of each job: the same one try
  that PHP's `tries = 1` gives most jobs, three for the few that retry). A
  Go worker has no global timeout. A running job renews its 60 s reservation
  every 15 s, so there is no `retry_after`. A job whose worker is killed is
  taken by another worker after 60 s and counts as one attempt.
- On `SIGTERM` a worker finishes its running jobs. `stop_grace_period` is 2 h
  (`GO_WORKER_STOP_GRACE_PERIOD`) because a deployment can run 61 minutes, and
  6 minutes for the webhooks pool (the Stripe job has a 5 minute timeout).
- Scale a pool with its `*_CONCURRENCY` variable or `docker compose up --scale
  go-worker=2`. Do not scale `go-scheduler` to run tasks twice: a second
  instance takes the lock `j10:scheduler-leader` (cache lock, 30 s, renewed
  every 10 s) only when the leader stops or loses it, and then starts
  `schedule:work`. `schedule:leader` refuses a cache store that other processes
  cannot see.
- All Go services get `QUEUE_CONNECTION=redis` and `CACHE_STORE=redis`. The
  framework default is the database queue and a per-process memory cache, with
  which jobs go to the wrong place and locks do nothing. `REDIS_CACHE_DB=2`
  moves the Go cache off Redis database 1, which PHP's `optimize:clear`
  flushes at every start. Queues and locks stay in database 0, shared by all
  instances; the maintenance flag of `artisan down` is still read from PHP's
  database 1 (`REDIS_PHP_CACHE_DB`).
- `DATABASE_URL` and `REDIS_URL` are not set in the compose file. When they are
  missing, the Go application builds them in code from `DB_HOST`, `DB_PORT`,
  `DB_DATABASE`, `DB_USERNAME`, `DB_PASSWORD` and `REDIS_HOST`, `REDIS_PORT`,
  `REDIS_PASSWORD` of the PHP `.env` (PHP's names and defaults), escaping the
  password, so the `/ + =` characters of a generated password are safe. A
  `DATABASE_URL` or `REDIS_URL` in the `.env` wins.
- **Scheduler before the cutover.** PHP's `schedule:work` still runs the whole
  schedule, and the Go lock keys differ from PHP's, so a Go scheduler that ran
  the whole J-01 table too would run every task twice. By default
  (`GO_SCHEDULER_ENABLED=false`) `go-scheduler` runs only the hourly
  `uploads:clear` and `cleanup:database-import-uploads` for the Go storage
  volume. At the cutover set `GO_SCHEDULER_ENABLED=true` for Go and
  `SCHEDULER_ENABLED=false` for PHP in the same change, never one without the
  other.
- `storage/` is the volume `coolify-go-storage`, shared by all five services;
  `storage/app/ssh`, `applications`, `databases`, `services`, `backups` and
  `images` are the same `/data/coolify/*` directories as in the `coolify`
  service. The Go image runs as user 9999, like the PHP image.
- The hourly U-27 upload cleanup is no longer a tick of the web process (a
  tick runs in every replica). The scheduler leader runs `uploads:clear` and
  `cleanup:database-import-uploads` hourly, in the Go-only schedule and in the
  full one.
- Leader lock: each renewal has a deadline of a sixth of the lock lifetime, and
  the scheduler is stopped at two thirds of the lifetime after the last
  successful renewal even if a renewal hangs. After it loses the lock it is
  killed if it has not exited within 5 seconds.
- Health: workers beat a file every 15 s from a tick that runs only in
  `queue:work` (it also reads the queue size from Redis), the scheduler beats
  on every poll or renewal that reached Redis, standby or leader. The container health check is
  `./app workers:health --role=worker|scheduler`.

Check after every deploy that a dispatched job runs. The command dispatches a
probe job to each queue and waits until a worker has written its proof:

```bash
docker compose ... exec go-worker ./app queue:check
docker compose ... exec go-worker ./app horizon:manage --action=pending
docker compose ... exec go-scheduler ./app schedule:list
```

Restart workers after a deploy with `docker compose ... up -d` (the stop
grace period lets running jobs finish) or `./app queue:restart` (workers exit
after their current job and Docker starts them again).
