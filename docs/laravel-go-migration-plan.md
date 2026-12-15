# Plan: migrate Coolify to Laravel Go

Status: draft, 2026-12-07. Laravel Go is at v0.1 beta (released 2026-12-02, Go 1.27+). The beta warns that APIs may change before 1.0.

## 1. What has to move

| Area | Size today | Laravel Go equivalent |
| --- | --- | --- |
| Livewire components | 291 | None. Inertia (React/Vue/Svelte) or `html/template` (+ HTMX) |
| Blade views | 555 | None. Rewrite |
| Models (Eloquent) | 81 | Struct models, `model:"has_many"` tags, explicit `With()`, typed fields instead of casts, `crypt.Encrypted[T]` |
| Jobs (Horizon/Redis) | 85 | Queues on Redis/DB/SQS with retries, chains and batches. No Horizon |
| Actions | 110 | Plain Go services |
| Controllers + routes | 73 / 1,311 route lines | Handler functions, groups, middleware, route model binding |
| Notifications | 55 | Notifications (mail, SMS, Slack). Discord, Telegram, Pushover and webhook channels need custom code |
| Artisan commands | 42 | `commands/` + `schedule.go` |
| Migrations | 535 | Go migrations. The Go app must adopt the existing schema, not recreate it |
| REST API | `openapi.json` (30k lines) | Rewrite against the same contract |
| Websockets (Reverb) | 29 broadcasting files | Reverb-compatible Go server ships with the framework |
| Auth | Fortify (2FA), Sanctum tokens, Socialite + 7 providers | Session auth, email verification, Google/GitHub/Microsoft. No Sanctum, no 2FA documented, Authentik/Clerk/Discord/Infomaniak/Zitadel are custom work |
| Other packages | laravel/mcp, spatie/activitylog, spatie/laravel-data, Stripe, phpseclib (SSH), Symfony YAML | Go libraries: `x/crypto/ssh`, `yaml.v3`, `stripe-go`. MCP and activity log are custom |

The UI is the largest part. Laravel Go has no Livewire, so every screen is rewritten.

## 2. What already helps

The repository is prepared for a stack change (see `AGENTS.md`, "Writing tests"):

- `e2e/api/` Playwright specs check status and body against `openapi.json`. They do not use PHP. **They become the acceptance gate for the Go API.**
- Golden fixtures in `tests/Fixtures/golden/` (deploy, database start) and `tests/Fixtures/parser/` (compose parsers) are YAML data. A Go test harness can run the same fixtures and compare the same expected transcripts.
- `tests/Unit/StackCoupledTestsGuardTest.php` keeps new tests stack-neutral.

## 3. Approach: strangler, not big bang

Run PHP and Go side by side on the same Postgres and Redis. A proxy in front routes paths to one app or the other. Move one boundary at a time. Each step is proven by the stack-neutral tests above, then PHP code for that boundary is deleted.

Rules for the side-by-side period:

- **PHP owns the schema** until cutover. Go reads and writes existing tables. Go does not run `laravel migrate` on the shared database (it would create its own `users`, `sessions` and queue tables).
- **Separate queues.** PHP and Go job payloads are not compatible. Go jobs use their own queue names. Cross-stack dispatch goes through a small bridge (a DB row or an internal HTTP call).
- **No shared sessions.** The browser UI stays in PHP until the UI phase. The API uses tokens, so it can move first.

## 4. Phases

### Phase 0: spike (2 weeks). Go / no-go gate

Prove the blockers in a throwaway Go app against a copy of a production database:

1. Decrypt values written by Laravel PHP (`APP_KEY`, AES-256-CBC payload: base64 JSON with `iv`, `value`, `mac`). Coolify stores SSH private keys, env vars and secrets this way. If `crypt.Encrypted[T]` cannot read them, write a compatible decoder.
2. Verify `$2y$` bcrypt password hashes with Go `bcrypt`.
3. Authenticate a Sanctum token (`personal_access_tokens`, SHA-256 of the token part, abilities JSON) in Go middleware.
4. Map 5 real models (Server, Application, Team, PrivateKey, Environment) onto the existing tables, including the primary-key-`0` instance rows.
5. Run one SSH command to a server and stream its output (`x/crypto/ssh`).
6. Run the compose parser golden fixtures from a Go test.
7. Connect the existing Echo client to the Go Reverb server and receive one broadcast.

Exit: all 7 pass, or each failure has a known workaround. If 1, 4 or 5 fail, stop.

### Phase 1: platform (2–3 weeks)

- Go app in `go/` (or a new repo), one Docker image, built in CI next to the PHP image.
- Proxy routing by path (Traefik in the existing compose files).
- Shared config from `.env` (`APP_KEY`, DB, Redis).
- Go test harness that runs `tests/Fixtures/golden/**` and `tests/Fixtures/parser/**`.
- CI runs `e2e/api` against both stacks.

### Phase 2: REST API `/api/v1` (6–10 weeks)

- Port resource by resource: teams, projects, servers, private keys, applications, databases, services, deployments.
- Gate per resource: the `e2e/api` specs pass against Go, and `e2e/openapi-known-mismatches.json` does not grow.
- Flip the proxy per path prefix. Delete the PHP controller after one release.

### Phase 3: webhooks (2 weeks)

- GitHub, GitLab, Bitbucket, Gitea, Stripe (`routes/webhooks.php`). Signature checks first, with rejection tests.

### Phase 4: core engine (10–16 weeks). Highest risk

- Compose parsers (`serviceParser`, `applicationParser`), proxy labels, magic variables. Gate: all parser golden fixtures identical.
- Deployment job, database start/stop, backups, proxy management, server validation. Gate: golden transcripts identical (same commands in the same order, same files written).
- Jobs move to Go queues. Status checks and scheduled tasks move to `schedule.go`.
- Replace Horizon dashboard with logs + OpenTelemetry, or a small admin page.

### Phase 5: notifications, auth, billing (4–6 weeks)

- 55 notifications across all channels.
- Login, 2FA (TOTP + recovery codes, compatible with stored Fortify secrets), password reset, email verification, 7 OAuth providers, OIDC.
- Stripe subscriptions (cloud only), MCP server, activity log.

### Phase 6: UI (6–9 months). Largest phase

- **Decided: Inertia + React + shadcn/ui** (see Decisions). A React/Inertia frontend was already built and archived (`docs/v5/package.md`).
- Move screen group by screen group (Dashboard, Servers, Projects/Resources, Settings, Team, Admin). Proxy routes each group.
- Session cookie must move with the UI. Plan one switch for login + all screens of a group, or a short dual-session period.
- Gate per group: `e2e/ui` journeys pass against Go. Follow `DESIGN.md`.
- Terminal server and Monaco editor are kept as-is (JS), only the backend wiring changes.

### Phase 7: cutover (3–4 weeks)

- Go takes ownership of the schema: baseline migration from the current Postgres schema, then Go migrations only.
- Self-hosted upgrade path: `scripts/upgrade.sh` installs the Go image, keeps the same volumes, `.env` and `APP_KEY`. Test the upgrade from the last PHP release (see "Testing the Self-Hosted Upgrade Process" in `AGENTS.md`).
- Remove PHP, Composer, Livewire and Horizon from images.

Rough total: 12–18 months for a small team. Phases 2–3 can ship value in the first quarter.

## 5. Risks

- **Beta framework.** Breaking changes before 1.0, no stable date announced. Pin versions and budget for upgrades.
- **Self-hosted fleet.** Every instance must upgrade without data loss. Encryption compatibility (Phase 0, item 1) is the key risk.
- **Package gaps.** No Horizon, Sanctum, Fortify 2FA, activitylog, or most Socialite providers. Each is custom code.
- **Overlap with v5.** The v5 architecture (`docs/v5/architecture/adr/`) already moves host work to `coold`/`flux` (Rust). Decide whether Go replaces the PHP control plane described in ADR 0004 before porting the current deployment engine.
- **Two stacks for a long time.** Each feature added during migration must be built once, in the stack that owns its boundary.

## 6. Decisions

Made:

- 2026-12-07: **Scope is a full port.** The whole Laravel PHP app moves to Laravel Go, and PHP is removed at the end. Tasks are in [`laravel-go-migration-tasks.md`](laravel-go-migration-tasks.md).
- 2026-12-07: **UI is Inertia + React** (TypeScript, Tailwind, Vite), with **shadcn/ui** and shadcn's new primitive kit. The archived V5 React/Inertia/shadcn frontend under `docs/v5/archive/` is a reference, not a base to copy.
- 2026-12-07: **Workers run in OpenCode** (`opencode2`) with the model `opencode-go/deepseek-v4.1-flash`, one task per worker. Worker rules are in [`laravel-go-worker-brief.md`](laravel-go-worker-brief.md).
- 2026-12-10: **Workers switch to Claude Sonnet subagents.** OpenCode Go hit its weekly usage limit for `deepseek-v4.1-flash`, and the user chose Claude subagents to continue (over the free model, Extra Usage, or pausing). Same brief, one task per worker, same worktrees.
- 2026-12-10: **Sonnet stays the worker.** SubQ Savant 1.4 Free (`opencode/subq-savant-1.4-free`) was tried on U-11c and then head to head with Sonnet on U-18b (same brief, blind Opus review: Sonnet 8.5/10, Savant 7/10; Savant's version posted its form to an absolute APP_URL, which breaks installs reached by IP). The user's decision: "Let's continue with Sonnet". Every worker change still gets an independent review before merge.
- 2026-12-10: **Dark is the default theme**, as in PHP Coolify. The user's decision: "we can go for dark theme". A browser with no stored choice gets dark; light and system stay available on Profile → Appearance. The theme is set by an inline script in `resources/views/app.html` before the first paint, so pages do not flash light.
- 2026-12-10: **Finish the port before any cutover.** The user's decision: "We finish the rest of porting we are doing." All remaining U, A and E tasks (and their follow-ups) are done first; Z-01..Z-05 wait, and the user decides on them after that (suggested first step: Z-01, a one-week staging run on `levi`).
- 2026-12-15: **Cutover steps approved, after the port is finished.** The user's answers: Z-01 "you can do that"; Z-02 "Go takes over" (Go owns the schema); Z-03 "we can do that"; Z-05 "yeah". Z-04 (drain the PHP queues) was questioned ("Why do you need to that ?") and waits for the user's answer. The order stays: finish every U, A and E task first, then Z-01, Z-02, Z-03, Z-05.
- 2026-12-10: **Git source webhook secrets are shown once.** The user's decision: "yes keep the secret one-time". The secret is flashed once after a source is created or regenerated and never sent to the page again. Sources created on PHP cannot show their secret, only regenerate it (which breaks webhooks already set up at the provider).

- 2026-12-08: **The shadcn kit is UI SDK** (`@ui-sdk/core`, `@ui-sdk/react`, beta), as used by shadcn's Laravel Go + React starter kit: https://github.com/shadcn/laravel-starter-kits/tree/main/go-react. Components live in `go/resources/js/components/ui`, configured by `go/components.json` (shadcn CLI). Task U-KIT brings them in.
- 2026-12-08: **API parity gate is record-and-replay.** PHP's HTTP kernel answers each request in-process and the responses are recorded; Go must return the same. No running PHP instance per task. The live `e2e/api` run on both stacks stays in CI as the final check before switching a prefix. Details in the A section of the task board.

Open:

1. Timing: start now on the beta, or run Phase 0 now and wait for Laravel Go 1.0 for Phase 1+?
