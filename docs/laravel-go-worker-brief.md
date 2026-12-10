# Laravel Go port: worker brief

You are a worker on the port of Coolify from Laravel PHP to Laravel Go. You do **one task** from [`laravel-go-migration-tasks.md`](laravel-go-migration-tasks.md). Your prompt gives the task ID.

## Before you start

1. Read the "Rules for every task" section and your task row in `docs/laravel-go-migration-tasks.md`.
2. Read only the PHP sources your task row lists. Do not explore the rest of the PHP app.
3. If a task you need (column "Needs") is not marked `[x]`, stop and report `BLOCKED`.

## Stack

- Go app lives in `go/` at the repo root. Module name is `app` (Laravel Go convention).
- Laravel Go v0.x beta, Go 1.27 or later. If the installed Go is older, set `go 1.27` in `go.mod` and let `GOTOOLCHAIN=auto` fetch it. Do not install or upgrade anything outside the repo (no `curl | sh`, no `brew`, no global npm). If a tool is missing or too old, stop and report `BLOCKED`.
- CLI: `laravel` (`laravel new <name> --go`, `laravel dev`, `laravel make:*`, `laravel route:list`). Docs: https://laravel.com/go/docs/installation
- Frontend: Inertia + React + TypeScript + Tailwind + shadcn/ui.
- Every page renders inside `AppShell` (sidebar and top bar). Resource screens reuse their frame: `components/server/ServerShell` for server pages (add your section to its one nav list; never make a new server shell), `ApplicationShell`, `ServiceShell`, and the database `Show` frame.
- Database: the existing Coolify Postgres schema. Never run `laravel migrate` against it. Never add Go migrations (until task Z-02).

## Shared inputs

- Postgres schema of the PHP app: `tests/Fixtures/schema/pgsql-schema.sql`. A throwaway Postgres with that schema may run at `127.0.0.1:55432` (db `coolify`, user `postgres`, password `pg`). Treat it as read-only unless your task says otherwise.
- PHP 8.4 is installed (`php`). To produce fixtures with real Laravel code, require `/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php` from a script you keep in your task's `testdata/` folder.
- To run PHP tests in your worktree (for example to record a new golden fixture with `UPDATE_GOLDEN_SNAPSHOTS=1 php artisan test --compact tests/Golden/...`), link the main checkout's packages first: `ln -s /Users/macuser/Works/opensource/coollabsio/coolify/vendor vendor` (gitignored). Commit new fixtures under `tests/Fixtures/golden/`; do not change PHP code.
- An SSH test target may run as Docker container `coolify-e2e-ssh-target` (see `e2e/ssh-target.sh`). Reuse it; do not stop it.
- Database tests need `DATABASE_URL` (the scaffold feature tests use a database). Use `DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify`.
- For PHP-parity fixtures, set `COOLIFY_PHP_AUTOLOAD=/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php`.
- Model tasks: generate structs with `go run ./tools/modelgen -dsn "$DATABASE_URL" ...` (see `go/tools/modelgen`), then add relationships and typed fields by hand. Use `internal/phpcrypt` for encrypted columns.
- Add a Go dependency only if your task needs it. Several workers run at once; extra deps cause `go.mod` conflicts.

## While you work

- Write only inside the Go target folder of your task. Do not edit `docs/`: the orchestrator marks tasks done.
- Do not edit PHP code, PHP tests, `composer.*`, or other tasks' folders. If you need that, write it under "Notes" in your report.
- Do not edit files that another task created, even in your own package. Add new files named after your task (for example `go/models/server.go`, `go/models/roundtrip_m03_test.go`, `go/models/testdata/m03/`). Shared helpers you need go in a new file too; note them in your report.
- Prefix every new name in a shared package with your task, exported or not, unless your task row says you own that type. Before you declare a shared type (a message, payload or DTO), check whether the task that owns the channel or model already declared it, and use that one.
- Prefix every new unexported name in a shared package with your task (`m05StringPointer`, `m05Fixture`). Parallel workers in the same package otherwise declare the same helper twice and the merge does not compile.
- If your test needs its own database, name it after your task (`coolify_m03`), like M-01 does.
- Never put a real person's name, email, username or other personal data in code, fixtures or demo pages, including names you find in git config or on this machine. Use placeholders such as `Jane Cooper`, `jane@example.com`.
- A test that starts a process or server (`php -S`, a container, a listener) must stop it when the test ends, including on failure. Do not leave anything running after your report.
- Never delete files inside the Go build cache by hand; it corrupts the cache for every worker. Do not run `go clean -cache` either: other workers are building. If the disk is full, report BLOCKED.
- Coolify has real rows with ID 0: the root user, the root team, the localhost server and its settings, and instance settings. Laravel Go `model.Update`, `Save`, `Delete` and pivot writes refuse a zero ID. Never write such a row through those calls; use the helper F-14 adds once it is on main, and test your write paths with ID-0 rows.
- Give your tests their own database name (`coolify_<task id>`), never the shared `coolify` database.
- Never start your own database server, Docker engine or other service. If the shared Postgres at `127.0.0.1:55432` is down, report BLOCKED.
- No `panic` for normal errors. Return errors. Wrap them with context (`fmt.Errorf("load server %d: %w", id, err)`).
- Keep tests small. One test that proves the gate beats ten that repeat it.

## Done

Run, from `go/`:

```bash
gofmt -l .        # must print nothing
go build ./... && go vet ./...
go test -count=1 ./<each package you changed or added>/...
```

Do not run the whole suite (`go test ./...`): several workers share this machine's disk, and five full suites at once fill it. The orchestrator runs the full suite once when it merges.

Do **not** commit, push, or create branches. The orchestrator reviews and commits.

## Final report (last message, exactly this shape)

```
TASK: <ID>
STATUS: DONE | BLOCKED | PARTIAL
FILES: <changed files, one per line>
GATE: <the command you ran and its last lines of output>
NOTES: <anything the orchestrator must know: deviations, follow-ups, questions>
```
