# Laravel Go port: task board

Decision (2026-12-07): full port of the Laravel PHP app to Laravel Go. Plan and phases: [`laravel-go-migration-plan.md`](laravel-go-migration-plan.md).

This file splits the port into small tasks. One agent takes one task. Each task fits in one PR and names its PHP sources, its Go target, its gate, and the tasks it waits for.

## Rules for every task

1. **Read only the listed PHP sources.** Port the behavior. Do not port PHP structure (traits, facades, magic) one-to-one.
2. **Write only in the listed Go target.** If you need a change in another package, stop and add a note to the task. Do not edit it.
3. **Gate first.** If the gate is an e2e spec or a fixture that does not exist yet, write it first, run it green against PHP, commit it, then port. A test that only passes on Go proves nothing.
4. **The schema belongs to PHP** until task `Z-02`. Go reads and writes existing tables. Do not add Go migrations before that.
5. **No shared queue payloads.** Go jobs use queue names prefixed with `go-`. A PHP-to-Go dispatch goes through `F-09`.
6. **Done means:** the gate passes, `go vet` and `go test ./...` pass, and the proxy route (if any) is switched behind a flag that is off by default.
7. Mark a task `[x]` in this file in the same PR.

Task size: up to about 10 PHP files or 1,500 PHP lines. If a task is bigger when you start, split it here first.

Go layout follows Laravel Go (`handlers/`, `models/`, `jobs/`, `commands/`, `notifications/`, `mails/`, `policies/`, `routes/`). Domain logic with no framework need goes in `internal/<domain>/`.

## How the waves depend on each other

```
F (foundations) ─┬─> M (models) ─┬─> P (platform services) ─┬─> E (engines) ──> J (jobs, scheduler, commands)
                 │               │                          ├─> A (REST API) ──> H (webhooks)
                 │               │                          ├─> N (notifications)
                 │               └─> U0 (auth) ─────────────┴─> U (UI, blocked on the UI decision)
                 └─────────────────────────────────────────────────────────────────> X (integrations)
                                                                     all ──> Z (cutover)
```

Inside a wave, tasks run in parallel unless the "Needs" column says otherwise.

---

## F: Foundations (do these first, mostly in order)

| ID | Task | PHP sources | Go target | Gate | Needs |
| --- | --- | --- | --- | --- | --- |
| [x] F-01 | Create the Laravel Go app, Dockerfile, CI build | `docker/`, `docker-compose*.yml` | repo root `go/` | `go build` in CI, image starts, `/up` returns 200 | — |
| [x] F-02 | Read config from the existing `.env` (DB, Redis, `APP_KEY`, mail, URLs) | `config/*.php` (only keys the app reads) | `go/config/` | Unit test: same `.env` gives same values as `php artisan config:show` | F-01 |
| [x] F-03 | Decrypt and encrypt Laravel PHP payloads (`APP_KEY`, AES-256-CBC, `iv`/`value`/`mac`, previous keys) | `app/Casts/EncryptedArrayCast.php`, `ReencryptWithAppKey` command | `go/internal/phpcrypt/` | Fixture file of 20 values encrypted by PHP, decrypted by Go; Go output decrypted by PHP | F-01 |
| [x] F-04 | Verify `$2y$` bcrypt password hashes | Fortify config | `go/internal/auth/hash` | Fixture hashes from PHP verify in Go | F-01 |
| [x] F-05 | Sanctum token middleware (`personal_access_tokens`, SHA-256, abilities, expiry, team) | `ApiAbility`, `ApiAllowed`, `ApiIpAllowed`, `ApiSensitiveData`, `ThrottleFailedApiRequests`, `EnsureTokenBelongsToCurrentTeamMember` middleware | `go/middleware/api*` | `e2e/api/smoke.spec.ts` 401/403 cases pass against Go | F-02, M-01 |
| [x] F-06 | Proxy routing by path with a per-prefix flag | `docker-compose.prod.yml` | Traefik labels + `go/config/routing` | A flagged prefix reaches Go, others reach PHP | F-01 |
| [x] F-07 | Go harness for golden fixtures (`tests/Fixtures/golden/**`) with the same transcript format | `tests/Golden/Support/GoldenHarness.php` (docblock = format) | `go/tests/golden/` | Harness loads every fixture and diffs a hand-written transcript | F-01 |
| [x] F-08 | Go harness for parser fixtures (`tests/Fixtures/parser/**`) | `tests/Feature/ServiceParserReferenceTest.php` | `go/tests/parser/` | Harness loads fixtures and expected files | F-01 |
| [x] F-09 | PHP↔Go job bridge (DB table or internal HTTP, signed) | — | `go/internal/bridge/` + one small PHP class | PHP dispatches, Go job runs once; retries are idempotent | F-02 |
| [x] F-10 | CI runs `e2e/api` against both stacks | `e2e/playwright.config.ts` | CI workflow | Both runs reported per spec | F-06 |
| [x] F-11 | Find the intermittent 30 s hang of `GET /api/v1/applications` (a07 replay) seen once in a full `go test -p 2 ./...` run | `go/tests/api` | `go/handlers/` | Ten full runs without a 503 | F-10 |
| [x] F-13 | Give every test database a per-checkout name, as F-11 did for the API harness (`coolify_e21b_update`, `coolify_a18_handler`, the shared `coolify` used by `internal/dns` and `commands`) | `go/**/*_test.go` | test helpers | Two checkouts run `go test ./...` at once without failures | F-11 |
| [x] F-14 | Rows with ID 0 (root user, root team, localhost server and its settings, instance settings): Laravel Go `model.Update/Save/Delete/Attach` refuse a zero ID. Find every model write that can reach an ID-0 row and route it through one helper that writes by key with the query builder. Seen live: root login crashed on the password rehash (`auth.Validate` → `UpdatePassword`) | `go/models/`, all Go write call sites | Feature tests that log in as user 0, update team 0, server 0 and instance settings 0 through the real handlers | F-11 |
| [x] F-14b | The other seeded ID-0 rows that F-14 left: `private_keys` 0 (`handlers/api/security/security.go`), `github_apps` 0 (`handlers/gitsources/github.go`), `gitlab_apps` 0 (`handlers/gitsources/gitlab.go`), `standalone_dockers` 0 (`handlers/destinations/destinations.go`), `standalone_postgresqls` 0 (`handlers/databases/a11_update.go`). Route their writes through `models.F14Update`; search for any other `model.Update`/`Save`/`Delete` that can reach an ID-0 row | all Go write call sites | Tests that write each ID-0 row through the real handler | F-14 |
| [x] F-11 | Model generator: read the live Postgres schema, emit Go structs with `db` tags | `database/migrations/` (for reference only) | `go/tools/modelgen/` | Generated structs compile for all tables | F-01 |
| [x] F-12 | Broadcasting: Go Reverb server compatible with the current Echo client and channel auth | `routes/channels.php`, `app/Events/` (shape only) | `go/routes/channels.go`, `go/events/` | Existing frontend receives one event from Go | F-05 |

---

## M: Models (parallel after F-11)

Each task: struct, relationships, typed fields for every cast, `phpcrypt` for encrypted columns, scopes as query functions, and accessors that other code reads. Gate for every M task: round-trip test (read a row PHP wrote, write it back, PHP reads the same values) on a seeded DB.

| ID | Models | Needs |
| --- | --- | --- |
| [x] M-01 | `User`, `Team`, `TeamInvitation`, `PersonalAccessToken`, `InstanceSettings` (row id `0` is the instance) | F-03, F-11 |
| [x] M-02 | `Project`, `ProjectSetting`, `Environment`, `Tag`, `Star`, `ResourceLink`, `UserChangelogRead` | M-01 |
| [x] M-03 | `Server`, `ServerSetting`, `PrivateKey`, `StandaloneDocker`, `SwarmDocker`, `ServerHostScan`, `SslCertificate` | M-01 |
| [x] M-04 | `CloudProviderToken`, `CloudInitScript`, `DnsProviderZone`, `ManagedDnsRecord`, `ManagedDnsRecordReference` | M-03 |
| [x] M-05 | `Application`, `ApplicationSetting`, `ApplicationPreview`, `ApplicationDeploymentQueue` | M-02, M-03 |
| [x] M-06 | `EnvironmentVariable`, `SharedEnvironmentVariable`, `LocalFileVolume`, `LocalPersistentVolume`, `SecretManagerLink` (polymorphic owners) | M-05 |
| [x] M-07 | `StandalonePostgresql`, `StandaloneMysql`, `StandaloneMariadb`, `StandaloneMongodb`, `StandaloneRedis` | M-02, M-03 |
| [x] M-08 | `StandaloneKeydb`, `StandaloneDragonfly`, `StandaloneClickhouse`, `StandaloneSqlite` | M-07 |
| [x] M-09 | `Service`, `ServiceApplication`, `ServiceDatabase` | M-02, M-03 |
| [x] M-10 | `S3Storage`, `ScheduledDatabaseBackup`, `ScheduledDatabaseBackupExecution`, `DatabaseBackupS3Replica`, `ScheduledVolumeBackup`, `ScheduledVolumeBackupExecution`, `VolumeBackupS3Replica` | M-07 |
| [x] M-11 | `ScheduledTask`, `ScheduledTaskExecution`, `ScheduledJobState`, `ScheduledJobDelivery`, `DockerCleanupExecution` | M-05 |
| [x] M-12 | `GithubApp`, `GitlabApp`, `GiteaApp`, `GithubRunnerConfig`, `GithubRunnerExecution` | M-01 |
| [x] M-13 | `EmailNotificationSettings`, `DiscordNotificationSettings`, `SlackNotificationSettings`, `TelegramNotificationSettings`, `PushoverNotificationSettings`, `WebhookNotificationSettings`, `NotificationThrottle` | M-01 |
| [x] M-14 | `ImageScan`, `ImageScanIgnore`, `ImageScanPolicy`, `ImageScanNotificationState`, `ImageSbom` | M-05 |
| [x] M-15 | `AuditEvent`, `IntegrationToken`, `OauthIdentity`, `OauthSetting`, `Subscription` | M-01 |
| [x] M-16 | Morph map and shared resource interface (Application, Service, every Standalone*) | M-05..M-09 |
| [x] M-17 | Policies (`app/Policies/`, `app/Services/Access/`) as Go policies | M-16 |

---

## P: Platform services (parallel after M)

| ID | Task | PHP sources | Go target | Gate | Needs |
| --- | --- | --- | --- | --- | --- |
| [x] P-01 | SSH: connect, multiplexing, run command, stream output, timeouts | `bootstrap/helpers/remoteProcess.php`, `app/Support/RemoteProcessCommand.php`, `app/Actions/CoolifyTask/` | `go/internal/ssh/` | Runs against `e2e/ssh-target.sh` | M-03 |
| [x] P-02 | SFTP / FTPS / WebDAV filesystems | `app/Support/Sftp*`, `Ftps*`, `WebdavFilesystemAdapter.php`, `AtomicFilesystem.php` | `go/internal/remotefs/` | Read/write/delete test on the SSH target | P-01 |
| [x] P-03 | Docker command helpers | `bootstrap/helpers/docker.php`, `app/Services/DockerImageParser.php`, `DockerRegistryLogins.php` | `go/internal/docker/` | Table tests from PHP outputs (fixtures) | P-01 |
| [x] P-04 | Domains, URLs, FQDN, ports | `bootstrap/helpers/domains.php`, `app/Support/Domain*`, `ValidationPatterns.php` | `go/internal/domains/` | Fixture table tests | — |
| [x] P-05 | Proxy labels and config generation (Traefik/Caddy) | `bootstrap/helpers/proxy.php`, `app/Services/ProxyPortParser.php`, `TraefikAcmeService.php` | `go/internal/proxy/` | Parser fixtures for proxy labels | P-04, F-08 |
| [x] P-06 | Compose parser: services | `bootstrap/helpers/parsers.php` (service part), `services.php`, `app/Services/ComposeIncludeFlattener.php` | `go/internal/compose/` | All `service-*.yaml` parser fixtures identical | P-05, M-09 |
| [x] P-07 | Compose parser: applications | `bootstrap/helpers/parsers.php` (application part) | `go/internal/compose/` | `application-reference.yaml` identical | P-06 |
| [x] P-08 | Every template in `templates/compose` parses | — | — | Parser harness over all templates | P-06 |
| [x] P-09 | Environment variable resolution and magic variables | `bootstrap/helpers/shared.php` (env parts), `app/Support/RemoteSecretReferences.php` | `go/internal/envvars/` | Parser fixtures with magic variables | P-06 |
| [x] P-10 | Mail transports (SMTP presets, Resend) | `app/Support/SmtpPresets.php`, `SmtpTransportFactory.php`, `bootstrap/helpers/email.php` | `go/internal/mail/` | Sends to Mailpit in dev | F-02 |
| [x] P-11 | Audit log | `bootstrap/helpers/audit.php`, `AuditEvent` usage | `go/internal/audit/` | Same rows written for 3 sample actions | M-15 |
| [x] P-12 | Version and update helpers | `bootstrap/helpers/versions.php`, `app/Services/CoolifyUpgradeStatus.php`, `ChangelogService.php` | `go/internal/versions/` | Table tests | — |
| [x] P-13 | Git provider helpers (GitHub app JWT, GitLab, Gitea APIs) | `bootstrap/helpers/github.php`, `gitlab.php`, `gitea.php`, `app/Auth/GitlabProvider.php` | `go/internal/git/` | Recorded HTTP fixtures | M-12 |
| [x] P-14 | Resource status aggregation | `app/Services/ContainerStatusAggregator.php`, `ResourceStatusRefresher.php`, `RestartCountTracker.php` | `go/internal/status/` | Table tests | M-16 |
| [x] P-14b | Replace the local status aggregator copies (`a03AggregateStatuses`, `a12AggregateStatus`, `a13Aggregate`, `a20AggregateStatuses`) with `internal/status` | A-03, A-12, A-13, A-20 handlers | `go/internal/status/` | Existing API and canvas replays stay green | P-14 |
| [x] P-15 | Backups support (compression, file validation, ClickHouse command, Postgres user) | `app/Support/BackupCompression.php`, `DatabaseBackupFileValidator.php`, `ClickhouseBackupCommand.php`, `PostgresUser.php`, `app/Services/RcloneTransfer.php` | `go/internal/backup/` | Table tests | P-03 |

---

## E: Engines (each gated by golden transcripts)

| ID | Task | PHP sources | Gate | Needs |
| --- | --- | --- | --- | --- |
| [x] E-01 | Deployment pipeline core (queue, helper container, clone, env, logs, status, cancel) | `app/Jobs/ApplicationDeploymentJob.php` (core), `app/Services/DeploymentConfiguration/`, `CancelSupersededDeploymentJob` | `golden/applications/dockerimage.yaml` | P-01, P-03, P-07, P-09 |
| [x] E-01b | Queue-wire the deploy engine: a Go `ApplicationDeploymentJob` that takes a queued `application_deployment_queues` row and runs `internal/deploy`; dispatch it from every admission path (A-09 `A09QueueApplication`, H-01 `deploy.H01QueueDeployment`, H-02..H-04 `h02QueueDeployment`; merge those two admission helpers into one); write `horizon_job_worker`; call `Hooks.PreviewStatus` (E-07); `CleanupCancelledDeployment` on cancel; `SyncGithubDeploymentJob` | `ApplicationDeploymentJob`, `QueueApplicationDeployment`, `CleanupCancelledDeployment` | A deploy queued through `POST /api/v1/deploy` reaches `finished` on the e2e SSH target | E-01, A-09, H-01 |
| [x] E-01d | Deploy job gaps left by E-01b: wire `Hooks.ImageScan` (E-21c gate) and `Hooks.ContainersStatus`; generate magic env variables; deploy to additional servers; deployment success/failure notifications; configuration snapshots; make the job safe if redelivered while `in_progress`; share the next-queued check between `internal/deploy` (`h01IsNextQueuable`) and `handlers/deploy` (`a09IsNextQueuable`) | E-01b |
| [x] E-01c | Audit events for applications resolve `team_id` through the environment and project (`applications.team_id` does not exist; A-09 saw "Audit event persistence failed") | `internal/audit` | Audit test: an application event stores its team | F-14 |
| [x] E-02 | Build pack: Dockerfile | deployment job, Dockerfile branch | `dockerfile.yaml` | E-01 |
| [x] E-03 | Build pack: Railpack / Nixpacks | deployment job, build branch | `railpack.yaml` | E-01 |
| [x] E-04 | Build pack: static | deployment job, static branch | `static.yaml` | E-01 |
| [x] E-05 | Build pack: Docker Compose applications | deployment job, compose branch | new fixture `compose.yaml` (write against PHP first) | E-01 |
| [x] E-06 | Rolling update, health checks, proxy labels | deployment job | `rolling-update.yaml`, `proxy-labels.yaml` | E-01, P-05 |
| [x] E-07 | Preview deployments | `ApplicationPullRequestUpdateJob`, `CleanupOrphanedPreviewContainersJob` | `preview.yaml` | E-01 |
| [x] E-08 | Database start: shared base + PostgreSQL | `app/Actions/Database/` (base + Postgres), `app/Services/DatabaseStartCommandExecutor.php` | `golden/databases/postgresql.yaml` | P-01, M-07 |
| [x] E-09 | Database start: MySQL, MariaDB | `app/Actions/Database/` | `mysql.yaml`, `mariadb.yaml` | E-08 |
| [x] E-10 | Database start: MongoDB, ClickHouse | `app/Actions/Database/` | `mongodb.yaml`, `clickhouse.yaml` | E-08 |
| [x] E-11 | Database start: Redis, KeyDB, Dragonfly | `app/Actions/Database/` | `redis.yaml`, `keydb.yaml`, `dragonfly.yaml` | E-08 |
| [x] E-12 | Database stop, restart, delete, import | `app/Actions/Database/`, `app/Support/DatabaseImport/` | New golden fixtures (write against PHP first) | E-08 |
| [x] E-12b | Database import from S3 (`s3` source of `StartDatabaseImport`): presigned URLs, mc/curl helpers, using E-18's S3 code | `app/Actions/Database/StartDatabaseImport.php` (s3 branch) | New golden fixture (`e12-*` naming) | E-12, E-18 |
| [x] E-13 | Service start, stop, restart, delete | `app/Actions/Service/` | New golden fixtures | P-06, P-01 |
| [x] E-14 | Proxy start, stop, restart, config, version check | `app/Actions/Proxy/`, `RestartProxyJob`, `CheckTraefikVersion*Job` | New golden fixtures | P-05 |
| [x] E-15 | Server validate and install (Docker, prerequisites) | `app/Actions/Server/` (validate/install), `ValidateAndInstallServerJob` | New golden fixtures | P-01 |
| [x] E-16 | Server checks (status, storage, patch, connection, limits) | `ServerCheckJob`, `ServerStorageCheckJob`, `ServerPatchCheckJob`, `ServerConnectionCheckJob`, `ServerLimitCheckJob`, `ServerManagerJob` | New golden fixtures | E-15 |
| [x] E-17 | Remaining server actions (cleanup, Sentinel, keys rotation, cloudflare tunnel) | `app/Actions/Server/` rest, `DockerCleanupJob`, `CheckAndStartSentinelJob`, `RotatePrivateKeyJob`, `RemoveRotatedAuthorizedKeyJob`, `app/Services/CloudflareTunnelService.php` | New golden fixtures | E-15 |
| [x] E-17b | Server actions left from E-17: `CheckUpdates`, `DeleteServer`, `StartLogDrain`, `UpdateCoolify`, `ConfigureTrafficAnalytics`, plus DB integration tests for the E-17 jobs | `app/Actions/Server/` (those files) | New golden fixtures | E-17 |
| [x] E-18 | Database backups + S3 replicas + restore | `DatabaseBackupJob`, `CheckMissingDatabaseBackupsJob` | New golden fixtures | P-15, M-10 |
| [x] E-18b | Queue job `DatabaseBackupJob` around `internal/backup.RunDatabaseBackup`, and wire `schedule:run-manual` (J-08's `j08DispatchDatabaseBackup` seam) to it | `DatabaseBackupJob` | Job test: a dispatch runs the backup and writes the execution row | E-18, J-08 |
| [x] E-19 | Volume backups, recovery, clone | `VolumeBackupJob`, `VolumeBackupRecoveryJob`, `VolumeCloneJob`, `HostPathCloneJob`, `CheckMissingVolumeBackupsJob` | New golden fixtures | P-15 |
| [x] E-20 | Server transfer: bundle contract and coverage registry. Split: rest in E-20b..f | `app/Services/ServerTransfer/ServerTransferBundle.php`, coverage maps | Bundles recorded from PHP replay on Go | E-15, E-18, E-19 |
| [x] E-20b | Server transfer exporter (dependencies, warnings, post-transfer checklist, icons, env/storage/backup/tag payloads) | `app/Services/ServerTransfer/` exporter classes | Exported bundles match PHP for seeded servers | E-20 |
| [x] E-20c | Server transfer importer (uuid keep vs adopt, archive replace, destinations, icons, env vars, storages, backups, SSL/DNS/scan records) | `app/Services/ServerTransfer/` importer classes | Imported rows match PHP for recorded bundles | E-20b |
| [x] E-20d | Server transfer migrator and `MigrateServerToInstanceJob` (target handshake, progress in `server_metadata.transfer`, stopped-job reconcile) | migrator, `MigrateServerToInstanceJob` | Golden transcripts from PHP | E-20c |
| [x] E-20e | Server transfer claimer and finish checklist (owner marker, Sentinel token, DNS reclaim/park) + `CheckTransferFinishStepsJob`, `FinalizeResourceMigrationJob` | claimer, checklist, two jobs | Golden transcripts from PHP | E-20d |
| [x] E-20g | Server transfer fixes found by the E-20f run on levi: (1) `e20dNormalizeTargetURL` drops the port when it rewrites a loopback host to `host.docker.internal` (read the port first); (2) `e20dDefaultMigrator` builds `MigratorOptions` without `Exec`, so the SSH precheck always fails ("SSH: unknown error"); give it a per-server executor like `j04` (`e17ExecutorFor`); (3) the import handler (`handlers/servers/a06_transfer.go` ~296) passes no `Claim`, so the import never answers `claimed: true` and the PHP source fails the transfer; wire the E-20e claimer; (4) also pass `StoreProjectIcon` so project icons move; (5) `POST /api/v1/servers/import` needs a body limit above the framework 2 MiB default (PHP accepts bigger bundles); (6) the Go images (dev and `go/Dockerfile`) have no `ssh` binary but the code shells out to it: add openssh-client. Each fix gets a Go test | E-20d, E-20e, A-06 |
| [x] E-20f | Live `scripts/transfer-test/` pass on Go. Run on levi 2026-12-11: PHP 48/0, 18/0, 39/0, 52/0 (e2e, reverse, extras, full) and Go (split routing `/api/v1/servers`, sidecar worker) 48/0, 18/0, 39/0, 52/0. Kit fixes: `seed-full.php` ports_mappings, `coolify-minio` in the allowed hosts, `full-e2e.sh` expectations (ssh_host_key_source, S3 is_usable, anonymous volumes, scan gate off on B, runner reconcile race), scanner containers left out of the runtime snapshot, `docker network prune` on the VMs at reset, and `scripts/transfer-test/go-front/` to put Go in front of the PHP apps. Go fixes: SSH transport relations for the migration job (`e20fLoadServerRelations`); validation job and finish checklist after an import claim (`e20fAfterClaim`); `ValidateAndInstallServer` used CamelCase relation names (panic), marks the server reachable and usable before it collects metadata, stores the metadata in the row, queues the Sentinel check; `CheckAndStartSentinel` was not registered as a job; import checks backup endpoints against the instance allowlist; imported `custom_network_aliases` normalized to the JSON array PHP reads. Found, not fixed (other tasks): the same CamelCase relation names in `internal/serveractions/hosts.go`, `jobs/e16_*`, `jobs/e19_volume_backup.go`, `jobs/e19_executor.go` (latent panics); the Go image has no `release.json` or `upstream.json` (the kit passes `COOLIFY_VERSION` and mounts `upstream.json`); local `go test ./...` has 3 failures outside E-20f: `TestE21CReplaysThePhpScanJobs`, `TestTheVulnerabilitiesPageListsTheHostScanFindings` (shared test DB 55432 lacks `image_scan_policies`), `TestTheGithubRunnersPageSavesAConfigAndCancelsARunner` (90 s 503) | `scripts/transfer-test/` | `scripts/transfer-test/` passes on Go | E-20e |
| [x] R-01 | Relation names that Laravel Go's `model.Load*`, `With*`, `Has*`, `WhereRelation*`, `Related`, `Attach*` and the other relation calls take must be the snake_case names the model registers (E-20f found `ValidateAndInstallServer` panicking on `"Settings"`). Fixed the CamelCase names left in `internal/serveractions/hosts.go:30`, `jobs/e16_server_check.go:38`, `e16_server_connection_check.go:37`, `e16_server_limit_check.go:41`, `e16_server_manager.go:51`, `e16_server_patch_check.go:67`, `e16_server_storage_check.go:36`, `e19_executor.go:53`, `e19_volume_backup.go:82`. `internal/relationnames` type-checks every non-test package of `go/`, finds each call into `go.laravel.com/model` with a `relation` or `relations` parameter, and checks each constant name (dotted paths too) against the model's `model:"..."` tags; it failed on all 12 names before the fix and finds no other call site. Not checked: test files, names built at run time (none exist), and calls on a generic model type parameter (`WhereRelationEq` in `handlers/u01/u01_fleet.go`) | `go/internal/serveractions/`, `go/jobs/`, `go/internal/relationnames/` | `go test ./internal/relationnames` | E-20f |
| [x] R-02 | Make four failing Go tests green on main by fixing the cause. (1) `TestE21CReplaysThePhpScanJobs`: the fixture scan time was fixed at 2026-12-09, so after two days `SecurityStatus` correctly said `stale` (PHP does the same); the fixtures now use the current time. U-24 did not change this. (2) `TestTheVulnerabilitiesPageListsTheHostScanFindings`: `u15Tables` and `u15bTables` did not list the five image scan tables U-24 reads; the schema dump had them. (3) `TestTheGithubRunnersPageSavesAConfigAndCancelsARunner`: the page opened an SSH connection for the Sysbox check on every GET (over 30 s to an unreachable server, 503); PHP checks in the lazy `SysboxStatus` component only in Sysbox mode, so `sysboxInstalled` is now an Inertia optional prop the page reloads in Sysbox mode. (4) U-25/U-26 `column "id" of relation "taggables" does not exist`: not a race. `u006CreateTable` numbered `id` of a pivot table that has none, which failed on the first run against a fresh database; `taggables` is now skipped | `go/internal/imagescan/`, `go/handlers/servers/`, `go/resources/js/pages/Server/`, `go/tests/feature/` | the four tests, `go test -p 2 ./...` twice, `go vet ./...` | R-01 |
| [x] E-21 | Image scanning primitives (parsers, scanner commands, rules, SBOM). Split: rest in E-21b..d | `app/Actions/ImageScan/`, `app/Services/ImageScan/`, `ImageScan*Job`, `ScanResourceImagesJob`, `PrepareImageScannerJob`, `RefreshImageScanSummariesJob` | New golden fixtures | P-03, M-14 |
| [x] E-21b | Image scan actions: `ScanImage`, `ScanHostPackages`, `RefreshCandidates`, `UpdateResourceImage`, `SetServerImageScanning` (DB, SSH, locks, progress) | `app/Actions/ImageScan/` | New golden fixtures | E-21 |
| [x] E-21c | Image scan jobs (8) and the deployment gate (`DeploymentImageScan`) | `app/Jobs/*ImageScan*`, `ScanResourceImagesJob`, `PrepareImageScannerJob`, `RefreshImageScanSummariesJob` | New golden fixtures | E-21b |
| [x] E-21d | Image scan status and reporting: `SecurityStatus`, `SecurityCard`, `SecuritySentences`, `ResourceScans`, `ResourceSecurity`, `TeamVulnerabilities`, exports | `app/Services/ImageScan/` (status/report files) | PHP-generated fixtures | E-21 |
| [x] E-22 | GitHub runners | `app/Services/GithubRunner/`, `ProvisionGithubRunnerJob`, `DeregisterGithubRunnerJob`, `ReconcileGithubRunnersJob`, `CleanupGithubRunnerJob` | New golden fixtures | P-13 |
| [x] E-23 | Managed DNS records | `app/Services/Dns/`, `ConfigureDnsRecordJob`, `CheckDomainDnsJob`, `Release*DnsRecordsJob`, `ReleaseRemovedDnsHostnamesJob` | Recorded HTTP fixtures | M-04 |
| [x] E-24 | Sentinel metrics and traffic | `app/Services/SentinelMetricsClient.php`, `SentinelTrafficClient.php`, `FleetMetricsAggregator.php`, `TrafficAnalyticsAggregator.php`, `app/Support/Metrics/` | Recorded HTTP fixtures | P-14 |
| [x] E-25 | Container files, file browser, downloads | `app/Services/ContainerFilesystemService.php`, `FileDownloadStorageService.php`, `PrepareFileDownloadJob`, `DeleteFileDownloadJob`, `ServerFilesFromServerJob` | New golden fixtures | P-02 |
| [x] E-26 | Resource delete and container removal | `DeleteResourceJob`, `RemoveContainerJob`, `NotifyResourceStoppedJob` | New golden fixtures | E-01, E-08, E-13 |

---

## J: Jobs, scheduler, commands

| ID | Task | PHP sources | Gate | Needs |
| --- | --- | --- | --- | --- |
| [x] J-01 | Scheduler: every entry in the PHP schedule, same times | `app/Console/Kernel.php`, `routes/console.php`, `ScheduledJobManager`, `DispatchScheduledJobs` | Table test: list of (job, cron) equals PHP list | E-16 |
| [x] J-02 | Scheduled tasks (user cron jobs) | `ScheduledTaskJob`, `app/Services/ScheduledJobDeliveryService.php` | Golden fixture | J-01, M-11 |
| [x] J-03 | Cleanup jobs | `Cleanup*Job` (helper containers, instance stuff, stale connections, unused SSH keys), `RevalidateUnusableS3StoragesJob` | Unit tests per job | J-01 |
| [x] J-04 | Update and template jobs | `CheckForUpdatesJob`, `UpdateCoolifyJob`, `PullChangelog`, `PullTemplatesFromCDN`, `CheckHelperImageJob`, `PushServerUpdateJob`, `RegenerateSslCertJob` | Unit tests | J-01, P-12 |
| [x] J-04b | Add J-01 schedule runners for CheckForUpdatesJob, UpdateCoolifyJob, PullChangelog, PullTemplatesFromCDN, CheckHelperImageJob, RegenerateSslCertJob, with the CDN delay formula | `app/Console/Kernel.php` | `go/commands/j01_schedule.go` | J-01 schedule test still matches PHP | J-01, J-04 |
| [x] J-05 | Commands: root and admin | `AdminDeleteUser`, `RootChangeEmail`, `RootResetPassword`, `UserAllowSsoLink`, `RekeyOauthIdentities`, `ReencryptWithAppKey` | CLI test per command | M-01 |
| [x] J-06 | Commands: cleanup | `Cleanup*` commands, `ServicesDelete`, `ReleaseOrphanedManagedDnsRecords` | CLI tests | J-03 |
| [x] J-06b | Wire `j06DeleteResource` (cleanup:stucked-resources, services:delete) to E-26's `DeleteResource` job | `go/commands/j06_commands.go` | `go/commands/` | Command tests delete the resources | J-06, E-26 |
| [x] J-07 | Commands: init and instance | `Init`, `UpdateChannel`, `UpdateServiceVersions`, `Migration`, `CheckApplicationDeploymentQueue`, `CheckTraefikVersionCommand`, `ClearGlobalSearchCache` | Fresh install boots with Go `init` | J-01 |
| [x] J-08 | Commands: diagnostics and dev | `ScheduledJobDiagnostics`, `ViewScheduledLogs`, `RunScheduledJobsManually`, `Dev`, `Seeder`, `Generate/`, `ManageDevelopmentQemuVmCommand`, `SeedDevelopment*` | CLI tests | J-01 |
| [x] J-09 | Queue monitoring to replace Horizon (logs, OpenTelemetry, failed job list) | `HorizonManage`, `docs/cloud-horizon-workers.md` | Failed jobs visible and retryable | J-01 |
| [ ] J-10 | Run the Go queue workers and the Go scheduler in production. Today the Go image runs only `./app` (serve), and `go/deploy/docker-compose.go.yml` starts nothing else, so jobs on `go-high`, `go-default`, `go-maintenance` and `go-webhooks` are never consumed and the J-01 schedule (and `uploads:clear`) never runs. No harm while `GO_ROUTE_PREFIXES` is empty; any Go route that queues work drops it once enabled. Add worker and scheduler processes (or services) with the PHP queue split, timeouts and retries, a single scheduler leader, a volume for `storage/`, health checks, and a staging check that a dispatched job runs. Found by the U-27 review (2026-12-10). Must land before Z-01 | `go/Dockerfile`, `go/deploy/docker-compose.go.yml`, `docs/cloud-horizon-workers.md` | J-01, J-09 |

---

## A: REST API `/api/v1` (one controller group per task)

Gate for every A task (decided 2026-12-08): **record PHP, replay on Go.** No running PHP instance is needed.

1. A PHP script in `tests/Fixtures/api/<area>/` seeds a task database (`coolify_aXX`) through the real PHP models with fixed ids, then sends each request through the PHP HTTP kernel in-process and records the request and response (status, JSON body, error body) as a case file.
2. The Go test seeds the same database with the same script, sends the same requests to the Go router, and must return the same responses. Volatile values (timestamps, generated uuids, tokens) are normalized by the A-00 harness.
3. Cover per endpoint: success, 401 without a token, 403 for a missing ability, 404 for another team's resource, and the 422 error body.
4. The live `e2e/api` run against both stacks stays in CI (F-10) as the final check before a prefix is switched to Go. `e2e/openapi-known-mismatches.json` must not grow.

| ID | Controllers | Needs |
| --- | --- | --- |
| [x] A-00 | Record-and-replay harness: PHP recorder (seed, in-process request, case file format), Go replayer and normalizer in `go/tests/api/`, one example case (`GET /api/v1/version`) | F-05, M-01 |
| [x] A-01 | `OtherController` (version, health, enable/disable API), `TeamController`, `SecurityController` (keys) | A-00, F-05, M-01 |
| [x] A-02 | `ProjectController` | A-00, M-02 |
| [x] A-03 | `ServersController` | A-00, M-03, E-15 |
| [x] A-04 | `ServerProxyController`, `ServerDockerCleanupController`, `ServerDockerRegistriesController`, `ServerLogDrainsController` | A-00, A-03, E-14 |
| [x] A-05 | `ServerSentinelController`, `SentinelController`, `ServerCloudflareTunnelController`, `ServerImageScanningController` | A-00, A-03, E-24 |
| [x] A-06 | `ServerTransferController` | A-00, E-20 |
| [x] A-07 | `ApplicationsController` create and read | A-00, M-05, M-06 |
| [x] A-08 | `ApplicationsController` update, env vars, start/stop/restart | A-00, A-07, E-01 |
| [x] A-09 | `DeployController`, `ApplicationPreviewsController` | A-00, E-01, E-07 |
| [x] A-10 | `DatabasesController` create and read | A-00, M-07, M-08 |
| [x] A-11 | `DatabasesController` update, actions, backups | A-00, A-10, E-12, E-18 |
| [x] A-11b | Databases API remainder: `DELETE /databases/{uuid}`, move/migrate/clone, logs, env CRUD, storages, tags; real lifecycle jobs for start/stop/restart; `backup_configs` in `GET /databases` | A-11, E-12, E-26 |
| [x] A-12 | `ServicesController`, `ServiceApplicationsController`, `ServiceDatabasesController`: list/show/update/delete and lifecycle refusals. Split: rest in A-12b | A-00, M-09, E-13 |
| [x] A-12b | Services API remainder: `POST /services` (template + compose parse), compose reparse on update, lifecycle actions queue real jobs, delete runs `DeleteResourceJob` | A-12, E-13, P-08 |
| [x] A-13 | `ResourcesController`, `DestinationsController`, `TagsController` | A-00, M-16 |
| [x] A-14 | `ScheduledTasksController`, `VolumeBackupsController` | A-00, J-02, E-19 |
| [x] A-15 | `SharedEnvironmentVariablesController`, `SecretManagerController` | A-00, M-06, X-03 |
| [x] A-16 | `S3StoragesController`, `NotificationsController`, `InstanceEmailSettingsController` | A-00, M-10, M-13 |
| [x] A-17b | The A-17 seed starts a fake git provider (`php -S 127.0.0.1:18017`) and never stops it. Stop it when the replay test ends, and reuse a healthy one only when its script path matches | `tests/Fixtures/api/a17/seed.php`, `go/tests/api/` | `go test ./tests/api` twice in a row passes, and no `php -S` is left running after | A-17 |
| [x] A-17 | `GithubController`, `GitlabController`, `GiteaController` | A-00, P-13 |
| [x] A-18 | `HetznerController`, `DigitalOceanController`, `VultrController`, `HostingerController`, `CloudProviderTokensController`, `CloudInitScriptsController` | A-00, X-01 |
| [x] A-19 | `DnsController`, `IntegrationTokensController`, `AuditEventsController`, `VulnerabilitiesController` | A-00, E-23, E-21, P-11 |
| [x] A-20 | Canvas controllers: `ProjectCanvas`, `EnvironmentCanvas`, `ServerCanvas`, `SharedVariableCanvas`, `TagCanvas` (+ `app/Services/*Canvas.php`) | A-00, A-02, A-03 |
| [x] A-21 | OpenAPI route parity: the Go router against `openapi.json` (paths, methods, path parameter names). PHP serves no spec route (`php artisan generate:openapi` writes the file), so Go serves none. `go/internal/openapi` derives the operations from the router; `TestRouteParity` fails on a difference not listed in `testdata/known_differences.txt` (3 PHP routes without an attribute, 10 spec operations Go lacks). `OPENAPI_OUT=file go test ./internal/openapi -run WriteDocument` writes the Go-derived document. Also found: 14 `GET` "post_required" routes of PHP have no Go route | `app/Http/Controllers/Api/OpenApi.php`, `routes/api.php` | `TestRouteParity` | all A |
| [x] A-21b | Port the 10 spec operations Go lacks (`known_differences.txt`, `spec-only`): application logs, start and migrate; service logs and migrate; service application and database logs; database and service-database `imports/uploads`. Add the 14 `GET` post_required routes (405 with `Allow: POST`). Done: recorded area `tests/Fixtures/api/a21b` (67 PHP cases replayed on Go) and `go/tests/api/a21b_test.go`. `migrate` answers the PHP 404 outside development; on a development instance it validates the body and answers 501, because `MigrateResourceToDestination` is not ported. The success answers of the logs routes need a server and have no test | `routes/api.php`, `OtherController::post_required` | `known_differences.txt` has no `spec-only` line | A-21 |
| [ ] A-21c | Full schema parity: query parameters, request bodies and response schemas of the Go API against the spec. Go has no attributes, so the spec cannot be derived. Candidate: a typed request/response registry per handler, or run `e2e/api` with `OPENAPI_STRICT=1` against Go (its Ajv check already validates responses against `openapi.json`) | `openapi.json`, `e2e/lib/openapi.ts` | Spec diff of parameters and request bodies is empty, e2e strict run is green on Go | A-21 |

---

## H: Inbound webhooks (`routes/webhooks.php`)

Gate: realistic payload and signature headers produce the same queued deployment or preview. A wrong signature is rejected.

| ID | Task | Needs |
| --- | --- | --- |
| [x] H-01 | GitHub (`Webhook/Github.php`, `ProcessGithubPullRequestWebhook`, `GithubAppPermissionJob`, `SyncGithubDeploymentJob`) | E-01, E-07, P-13 |
| [x] H-02 | GitLab | E-01, P-13 |
| [x] H-03 | Bitbucket | E-01 |
| [x] H-04 | Gitea | E-01, P-13 |
| [x] H-05 | Stripe (`Webhook/Stripe.php`, `StripeProcessJob`) | X-02 |

---

## N: Notifications

Gate: for each notification, the rendered message per channel equals the PHP output (fixture files generated from PHP first).

| ID | Task | PHP sources | Needs |
| --- | --- | --- | --- |
| [x] N-01 | Channel framework, throttling, per-team settings | `app/Notifications/Channels/`, `Dto/`, `ThrottledNotification`, `bootstrap/helpers/notifications.php` | M-13 |
| [x] N-02 | Email channel + transactional emails | `EmailChannel`, `TransactionalEmailChannel`, `TransactionalEmails/`, `SendVerificationEmailJob` | N-01, P-10 |
| [x] N-03 | Discord, Slack | `DiscordChannel`, `SlackChannel`, `SendMessageToDiscordJob`, `SendMessageToSlackJob` | N-01 |
| [x] N-04 | Telegram, Pushover, Webhook | channels + `SendMessageTo*Job`, `SendWebhookJob` | N-01 |
| [x] N-05 | Application and container notifications | `Application/`, `Container/` | N-01 |
| [x] N-06 | Database, scheduled task, volume backup notifications | `Database/`, `ScheduledTask/`, `VolumeBackup/`, `ScheduledJobRecovered` | N-01 |
| [x] N-07 | Server notifications | `Server/`, `SslExpirationNotification` | N-01 |
| [x] N-08 | Image scan, internal, API token, custom, test | `ImageScan/`, `Internal/`, `ApiToken*`, `CustomEmailNotification`, `Test` | N-01 |

---

## U0: Auth (before any UI group)

| ID | Task | PHP sources | Gate | Needs |
| --- | --- | --- | --- | --- |
| [x] U0-00 | Session store compatible with the PHP `sessions` table: Laravel Go's database store writes `last_activity` as a timestamp, the PHP table has an integer (Unix seconds). Write a session store (or adapter) that reads and writes the PHP format, so one login works on both stacks during the move | `config/session.php`, `sessions` table in `tests/Fixtures/schema/pgsql-schema.sql` | Go writes a session PHP reads, and PHP writes one Go reads | F-03, M-01 |
| [x] U0-01 | Login, logout, register, password reset, email verification, force password reset | `app/Actions/Fortify/`, `app/Actions/User/`, `CheckForcePasswordReset`, `RequirePassword` | e2e UI login journey | U0-00, F-04, M-01, N-02 |
| [x] U0-02 | Two-factor (TOTP + recovery codes) reading the stored Fortify secrets | Fortify 2FA, `RequireTeamTwoFactor`, `TwoFactorRequired` | Existing 2FA user logs in on Go | U0-01, F-03 |
| [x] U0-03 | Passkeys | `ConfigurePasskeys`, `app/Support/PasskeyRelyingParty.php` | Existing passkey works | U0-01 |
| [x] U0-04 | OAuth: GitHub, GitLab, Google, Microsoft Azure | `OauthController`, `bootstrap/helpers/socialite.php`, `OauthSetting` | Login with a mocked provider | U0-01 |
| [x] U0-05 | OAuth: Authentik, Clerk, Discord, Infomaniak, Zitadel, generic OIDC | `app/Auth/Oidc/`, socialite providers | Same | U0-04 |
| [x] U0-06 | Teams in session: switch team, team-wide access, resource team switch | `SwitchToResourceTeam`, `KeepConcurrentTeamSwitch`, `EnsureTeamWideAccess`, `DecideWhatToDoWithUser`, `UseSessionTeamApiToken` | e2e team switch journey | U0-01 |
| [x] U0-07 | Remaining web middleware (CSRF, maintenance, trust proxies, timing headers, terminal access, create/update resource gates) | `app/Http/Middleware/` rest | Unit tests | U0-01 |

---

## U: UI (Inertia + React + shadcn/ui)

Stack: Inertia React pages in `go/resources/js/pages/`, TypeScript, Tailwind, shadcn/ui with **UI SDK** (`@ui-sdk/react`) components from `go/resources/js/components/ui` (task U-KIT). Use those components; add new ones with the shadcn CLI, never hand-roll a primitive that UI SDK has. One task per Livewire area. Each task ports the screens, their actions (calling the Go services above), and their live updates. Gate: `e2e/ui` journey for that area passes against PHP and Go (write it first). Follow `DESIGN.md`.

| ID | Area (`app/Livewire/…` + its Blade views) | Files | Needs |
| --- | --- | --- | --- |
| [x] U-KIT | Bring in UI SDK from shadcn's starter kit (https://github.com/shadcn/laravel-starter-kits/tree/main/go-react): the 25 components in `resources/js/components/ui`, `lib/utils.ts`, `hooks/`, `components.json`, the theme in `resources/css/app.css`, and its npm deps pinned to exact versions. Map theme tokens to `DESIGN.md` (colors, fonts, radius) | `DESIGN.md`, `resources/css/app.css` (PHP, for the current tokens) | — |
| [x] U-00 | App shell: layout, navbar, settings dropdown, team switch, global search, deployments indicator, layout popups, help, upgrade banner | root files in `app/Livewire/` | U0-06, F-12 |
| [x] U-01 | Dashboard, Fleet, ActivityMonitor, Analytics, DeployCanvas | `Dashboard/`, `Fleet/`, root | U-00 |
| [ ] U-01b | DeployCanvas: port the canvas engine (`resources/js/canvas`, Svelte today) and the canvas application-creation endpoints; U-01 ships only the launcher page | U-01, U-03 |
| [x] U-02 | Onboarding (Boarding) | `Boarding/` | U-00, E-15 |
| [x] U-02b | Onboarding "Start validation": dispatch E-15 `ValidateAndInstallServer` and show the ActivityMonitor panel (U-02 runs the inline checks and does not install Docker); add the cloud-provider cards from U-13b. Done: `POST /onboarding/server/install` queues the job with an `activity_log` row (`ValidateAndInstallServer.ActivityID`, the job writes its commands and output there) and the page hands the activity to the U-11 monitor; a passed run posts `/onboarding/server/continue` (Traefik proxy, project step), a failed run stays on the step with the message and "Try again". The cards on the server type step link to `/servers/new/{type}?from_onboarding=1`; PHP does not return to the wizard after such an order: it turns `show_boarding` off and opens the server page, and Go does the same. The self-hosted onboarding redirect stays in U-25b: with it on, `/servers/new/*` and `/security/cloud-tokens` must be allowed for a team that is still onboarding, or the cards bounce back. Also: `/activity/` is allowed for onboarding teams on Cloud, and the U-11 monitor stops polling when the process has an exit code | U-02, U-11, U-13b |
| [x] U-03 | Projects: list, environments, new resource wizard | `Project/` root, `Project/New/`, `Project/Resource/` | U-00, A-02 |
| [x] U-04 | Application: general, build, source, advanced. Also add the private Git sources (GitHub App, GitLab, Gitea, deploy key) to the U-03 new-resource wizard, and send the wizard to the application page after create | `Project/Application/` (half) | U-00, U-03, E-01 |
| [x] U-05 | Application: deployments, previews, logs, rollback | `Project/Application/` (rest) | U-00, U-04 |
| [x] U-06 | Database screens: general, per-engine config | `Project/Database/` (engine files) | U-00, U-03, E-08 |
| [x] U-07 | Database backups and import | `Project/Database/` (backup/import files) | U-00, U-06, E-18 |
| [x] U-07b | Database backup follow-ups from U-07: import from an S3 source (now refused), stream SFTP/FTPS/WebDAV copies on download and remove them when a schedule is deleted, and populate the SQLite import file list. Done: the restore form has a "Backup storage" source (`POST .../backups/import` with `s3_storage_uuid`, and `POST .../backups/import/check`, the "Check file" step of PHP); the storage must belong to the team and be usable, its endpoint goes through the instance address policy (`internal/database` `U07bPrepareImportStorage`: checked and pinned addresses, `--resolve` pins for the helper, redirects are never followed), and SFTP/FTPS/WebDAV storages restore through the rclone helper as in PHP; the REST import job uses the same storage preparation and now lists the files of a SQLite database (before, every SQLite restore through the API was refused); a download streams an SFTP/FTPS/WebDAV copy with its size as Content-Length (`filedownload.U07bOpenBackup`, no full read; tested with 256 MiB and a bound on allocations), the first live copy in team order as `s3Download()` does; deleting a schedule or an execution with "delete S3 copies" removes the SFTP/FTPS/WebDAV copies and their empty directories, and a failed delete keeps the schedule with an error toast, as PHP throws (this also applies to S3 now). The SQLite file list of the form was already filled; the "Check file" step preselects the file of the backup name. Touched `jobs/x04c_database_import.go` and `internal/database`, `internal/filedownload` outside the listed target. Left: the S3 delete in `u07DeleteCopy` still uses `http.DefaultClient` (U-23b) | `Project/Database/` (backups) | U-07 |
| [ ] U-07c | U-07b follow-up: the database Backups page (import form: backup source, storage, backup contents, restore target) still uses native `<select>` elements; switch them to the shadcn Select like U-24b did, keeping the placeholder for an empty value | `resources/js/pages/Project/Database/Backups.tsx` | U-07b |
| [x] U-08 | Service screens. Also add one-click services and Docker Compose to the U-03 new-resource wizard | `Project/Service/` | U-00, U-03, E-13 |
| [x] U-09 | Shared: environment variables, secret manager links | `Project/Shared/EnvironmentVariable/`, `SecretManagerLinks` | U-00, U-04 |
| [x] U-10 | Shared: storages, file browser, maintenance | `Project/Shared/Storages/`, `FileBrowser`, `Maintenance` | U-00, U-04, E-25 |
| [x] U-10b | U-10 follow-up, FileBrowser part. Done: the file browser of a running container for applications, databases and services (list, view/edit, create file/folder, rename, chmod, delete, upload, download, container picker, helper-container fallback when the container has no shell), as stateless JSON endpoints under `.../{application,database,service}/{uuid}/files/*` plus a `Files` page and nav item for each resource, behind the admin/owner terminal group (members get 403). Path rules as PHP, stricter on `..`: container must be a running container of the resource, names with `/`, `\`, NUL, `.`, `..` or shell metacharacters are refused, folders must be absolute without a `..` segment, symlinks refused in helper mode. Saved content travels as base64 (`contentBase64`, 5 MB cap, route body limit 8 MiB) because the global `TrimStrings` would eat newlines. Uploads go through `uploadlimit.ReserveUpload` (429 on refusal). Downloads use a one-time 60 s token bound to user and resource, streamed through the new non-buffering `ssh.Runner.RunStream` (touches `internal/ssh/u10b_stream.go` and `internal/containerfiles/runner.go`, outside the listed target: the old buffered stream hung on 256 MiB of binary output); S3 downloads queue `jobs.PrepareFileDownload` and are polled. Tests: `tests/feature/u10b_files_test.go` (fake remote, exact PHP commands, escape refusals, team/permission checks), `tests/feature/u10b_target_test.go` (lists and edits a real file in `coolify-e2e-ssh-target`), `internal/containerfiles/u10b_stream_test.go`. Maintenance sync moved to U-10c | `Project/Shared/` (storage), `handlers/runtimeui/u10b_*` | U-10, U-27b |
| [ ] U-10c | Sync the maintenance page to the proxy: port `HasMaintenancePage::syncMaintenancePage()` and `Server::setupMaintenancePages` (write the maintenance HTML and the Traefik/Caddy dynamic config on the server, exact files and commands as PHP) and call it where PHP does (`Maintenance.php`, `StartService`, `DeleteResourceJob`, `ApplicationDeploymentJob`). Tests assert the exact files/commands for Traefik and Caddy; one run against `coolify-e2e-ssh-target` | `Project/Shared/Maintenance`, `Server/Proxy/` | U-10b, U-14b |
| [x] U-11 | Shared: logs, terminal, execute command, metrics, traffic | `Logs`, `GetLogs`, `Terminal`, `ExecuteContainerCommand`, `Metrics`, `ResourceTrafficAnalytics` | U-00, U-04, E-24 | (live terminal session waits on U-16)
| [x] U-11c | Runtime pages show a plain error naming the server, never the raw SSH error (key path, command, stderr); full error to the server log | `go/handlers/runtimeui` | U-11 | (written by SubQ Savant 1.4 Free, reviewed by Claude)
| [x] U-12 | Shared: scheduled tasks, health checks, limits, webhooks, tags, danger, destination, operations | rest of `Project/Shared/` | U-00, U-04 |
| [x] U-13 | Servers: list, new server, private keys, CA certificate | `Server/` root, `Server/New/`, `Server/PrivateKey/`, `Server/CaCertificate/` | U-00, A-03 |
| [x] U-13b | Server cloud provisioning pages: `Server/New/` ByHetzner and ByDigitalOcean (`/servers/new/{type}/{token_uuid}`, shared `Server/CreateCloud` page; the catalog loads as an Inertia deferred prop). Vultr and Hostinger moved to U-13c. The onboarding `from_onboarding` hook is left to U-02b | U-13, A-18 |
| [x] U-13c | Server cloud provisioning pages: `Server/New/` ByVultr and ByHostinger, on the U-13b `Server/CreateCloud` page and `components/server/cloud` pieces (add a `u13bProviders` entry and a catalog loader per provider; the chooser falls back to the chooser page for these types until then) | U-13b, A-18 |
| [x] U-14 | Server: proxy, Sentinel, analytics | `Server/Proxy/`, `Server/Sentinel/`, `Server/Analytics/` | U-00, U-13, E-14 |
| [ ] U-14b | U-14 follow-ups: run `e2e/ui/server-proxy.spec.ts` against Go with the SSH target; create the `coolify-proxy-error-pages` container and catch-all service for the custom error page; rerun dynamic proxy config after a certificate resolver change; regenerate Caddy labels on a traffic-analytics toggle; port the Sentinel custom-image override | `Server/Proxy/`, `Server/Sentinel/` | U-14 |
| [x] U-15 | Server: security, docker registries, cloud provider tokens, remaining server pages | `Server/Security/`, `Server/DockerRegistries/`, `Server/CloudProviderToken/`, other root files | U-00, U-13 |
| [x] U-15b | Server pages U-15 left: LogDrains, Resources (managed/unmanaged containers), Charts (/metrics), GithubRunners + executions + SysboxStatus, Transfer and TransferFinish, CloudflareTunnel, ValidateAndInstall, and the legacy redirects (`/security/terminal-access`, `/security/host-key`, `/security/image-scanning`). Add each to the one `ServerShell` nav | `Server/` (rest) | U-15 |
| [x] U-16 | Terminal server wiring (keep JS, change backend auth) | `Terminal/`, `app/Services/TerminalSessionService.php` | U-00, U-11 |
| [ ] U-16b | U-16 follow-ups. **Rollout hazard:** terminal sessions and tokens live in Go's cache and PHP's cache separately, so `/terminal` (callbacks: auth, auth/ips, session, session/check, session/end) must move to Go in the same switch as every page that issues terminal tokens (the Terminal page, the server terminal page, the U-11 resource tabs), and the switch ends any open terminal. Deploy needs `TERMINAL_AUTH_HOST` pointing at Go, `/terminal` in `GO_ROUTE_PREFIXES`, the proxy keeping `/terminal/ws` on the realtime server, and the shared storage volume for the key files. Other items: dropdowns that start at `''` show a blank box instead of their placeholder (`Server/GithubRunners.tsx`, `Server/CloudflareTunnel.tsx`; fix once in `components/ui/select.tsx` or pass `null`); `terminal-controller.ts` has two type errors while the @xterm types do not resolve in the worktree; no browser test opens a real shell through the realtime server | `handlers/terminalui`, `internal/terminalsession`, `resources/js/components/terminal` | U-16 |
| [x] U-17 | Security: API tokens, integration tokens, private keys | `Security/` | U-00 |
| [x] U-17b | Security: Cloud Tokens, Cloud Provider Tokens and Cloud Init Scripts pages (not in U-17) | U-17 |
| [x] U-18 | Team, members, invitations | `Team/` | U-00 |
| [x] U-18b | Invitation acceptance: `GET/POST /invitations/{uuid}` and `GET/POST /auth/link` (PHP `app/Http/Controllers/Controller.php` acceptInvitation / link). Without it, links from the U-18 team page only work on the PHP stack | `Http/Controllers/Controller.php` (invitation parts) | U-18 |
| [x] U-18c | Invitation fixes found by U-18b: `models.TeamInvitation.HasExpired` truncates to whole days, but PHP (Carbon 3) expires after 3.0 days, fractional; switch it to `> 72h` and drop the private `u18bExpired` copy. The dashboard links pending invitations to `/team/invitations/{uuid}`; the route is `/invitations/{uuid}`. Optional: lock the invitation inside the accept transaction so two POSTs cannot add two `team_user` rows | `models/team_invitation.go`, `handlers/u01/u01_dashboard.go`, `handlers/invitations/` | U-18b |
| [x] U-19 | Profile, avatars | `Profile/`, `ProfileAvatarController`, `TeamAvatarController` | U-00 |
| [ ] U-19b | U-19 follow-ups: team avatar upload/remove (PHP `Team\Index`, `internal/avatar` ForTeam is ready); the rest of the Appearance page (custom theme, page width, navigation and item style, chart times); account deletion re-checks blockers inside the locked transaction; limit concurrent avatar decodes and re-encode every upload (no EXIF kept); one shared `isCloud` and password-confirmation helper instead of the U-19 copies; recovery codes not kept in browser history (Inertia encrypt/clear history) | `handlers/profile`, `internal/avatar`, `internal/teamadmin` | U-19 |
| [x] U-20 | Instance settings, email, OAuth settings, backup settings | `Settings/`, `SettingsEmail`, `SettingsOauth`, `SettingsBackup` | U-00 |
| [ ] U-20b | U-20 follow-ups: a failed update check after saving shows a toast instead of a 500; a way to clear a stored secret (SMTP password, Resend key, OAuth client secret) and drop the SMTP password when the host changes; backup S3 picker only offers usable storages and forces save_s3 off when none exist, audit carries the database uuid; `allowed_ips` accepts only `0.0.0.0` or a valid `0.0.0.0/n`; registry sync on every Updates save; one shared public-IP detect and cron validator (U-20 copies J-07 / A-14), both IP lookups at once; test-email rate limit through the shared cache; Upgrade button, backup execution delete; OAuth providers collapsed when disabled, "GitHub" label | `handlers/instancesettings` | U-20 |
| [x] U-21 | Notification settings | `Notifications/` | U-00, N-01 |
| [ ] U-21b | U-21 follow-ups: a test send to a stored URL the send-time check blocks, or a 4xx answer, says "sent" (run the URL check first and return the provider status for tests); test-email rate limit through the shared cache key `test-email:{team}`, shared with U-20; one shared hostname-error helper; sentinel errors instead of matching N-02/N-03 error strings; prefix `configAppURL`, delete `U21TeamEmailSettings`; drop the SMTP password when the host changes; `smtp_timeout` range check and PHP `numeric` ("25.0"); save the email fields even when instance settings are used; a deleted session team redirects instead of a 500; show admins the webhook host or last 4 characters of stored keys; tests for project-only members (403) and a test send to a stored private URL; event checkboxes use the themed shadcn Checkbox (native boxes show light with a blue tick in dark) | `handlers/notificationsettings`, `notifications/u21_*` | U-21 |
| [x] U-22 | Git sources | `Source/` | U-00, A-17 |
| [ ] U-22b | U-22 follow-ups: return to the new-resource wizard after setup (PHP `session('from')`); save the GitHub App name in kebab case; a way to clear a stored secret; save the GitLab/Gitea `redirect_uri` when the endpoint changes; the one-time `newSecret` flash (kept, owner decision 2026-12-10): clear or encrypt Inertia history on those responses; tests for a user in both teams whose session is on the other team, the state switching teams, and the in-use delete without `t.Skipf`; one shared `isCloud` and random-name helper; show pages filter `canMakeSystemWide` for cloud; move the notifications address checks (`n02`/`n03`/`n04`) onto `internal/netpolicy`; POST kept on same-origin 301/302 as PHP `strict` | `handlers/sourceui`, `internal/netpolicy`, `notifications` | U-22 |
| [x] U-23 | S3 storages, destinations, shared variables | `Storage/`, `Destination/`, `SharedVariables/` | U-00 |
| [ ] U-23b | U-23 follow-ups: a failed connection test emails the team admins and sets `unusable_email_sent`, a write test (`assertWritable`), and the switch to virtual-hosted URLs when a provider refuses path-style (A-16); REST API storage Store/Update apply the address policy like the UI; the restore/download/presign and J-03 retention S3/SFTP/WebDAV clients follow redirects and skip the address check; built-in server variables go through the `viewSensitive` check; an unknown server redirects to the dashboard; schedule move/disable in one transaction through `F14Update`; storage name optional on update; `prefersCanvasView` redirect; the storage breadcrumb repeats the name; a long variable name overflows its column on the canvas; tests for project-only members on team-wide routes, read vs read:sensitive, server 0 variables | `handlers/s3ui`, `handlers/sharedui`, `handlers/s3storages`, `internal/filedownload` | U-23 |
| [x] U-24 | Image scan screens | `ImageScan/` | U-00, E-21 |
| [x] U-24b | U-24 follow-ups: an image update of an id-0 app or database answers a toast where PHP answers 403, and the service path also refuses only on the service id, not on a ServiceApplication/ServiceDatabase with key 0; database and service restarts after an image update are queued, so a failed restart does not put the old image back as PHP's inline run does (fix or record the decision); SBOM, export and the Security page look the resource up in the session team only (PHP: any team of the user); `u24RunID` uses `math/rand` (use `crypto/rand`); no test for the failed-dispatch path that clears the queued mark; the scan rule selects are native `<select>` (switch to the shadcn Select with the other U pages) All six items are implemented and their tests pass; mark `[x]` once one full `go test -p 2 ./...` is green (the first run stopped because Postgres stopped answering). (1) `UpdateResourceImage` now refuses key 0 of the resource or of its service with `ErrCoolifyOwnResource`, a 403 `Denial` (PHP `AuthorizationException`); the handler answers 403 and no longer short-circuits with a toast, so the order is PHP's: a card without a button is still the "Coolify cannot run this update" toast, because PHP builds no button for key 0. (2) Decision: match PHP. The restart stays queued, and the job carries an `imagescan.ImageRestore` (images, compose file, variables, pin keys). `DatabaseLifecycle` and `A12bServiceLifecycle` apply it when the job fails before the start went through (no server, transport or start error) and not when only the status write fails after it; the dispatch-failure path applies it too. PHP restores in the same two cases (exception or refusal string of the inline run) and does not restore when the queued start script itself fails later; a failed pull keeps the old container running, so that matches. A restore overwrites the image even if someone changed it in between. (3) The Security page, export, SBOM and every write endpoint of the screen look the project up in any team of the user (`u12LoadScoped`), and the page carries the team of the project, which ignores and audit rows use; a GET already switched the session team (`U006SwitchToResourceTeam`), so the difference shows on writes. (4) `u24RunID` uses `crypto/rand.Text`. (5) `TestU24ScanNowClearsTheQueuedMarkWhenTheDispatchFails`. (6) New `U24Select` over the shadcn Select for the scan rules, the scanner limits and the ignore dialog; a value with no option shows the placeholder, and an option with value '' travels as a sentinel. Tests: `internal/imagescan/u24b_own_resource_test.go`, `jobs/u24b_restore_test.go`, `handlers/servers/u24_run_id_test.go`, `TestU24SecurityScreensFindTheResourceInAnyTeamOfTheUser`, `TestU24ScanNowClearsTheQueuedMarkWhenTheDispatchFails`, `TestU24ImageUpdateOfCoolifyItselfChangesNothing`. Outside the listed target, because the items need it: `jobs/a11b_database_lifecycle.go`, `jobs/a12b_service_lifecycle.go` (the restore), `handlers/servers/u24_image_scanning.go` (the run ID), `handlers/resourceui/u12_resource.go` (the scoped loader). | `handlers/resourceui/u24_*`, `internal/imagescan`, `components/imagescan` | U-24 |
| [x] U-25 | Subscription and billing (cloud) | `Subscription/` | U-00, X-02 |
| [ ] U-25b | U-25 follow-ups: "Delete my account" with cancel-now is refused (needs U-19's cloud account deletion); the self-hosted onboarding redirect of `DecideWhatToDoWithUser` (`!isCloud() && showBoarding()`) is not in Go (when adding it, allow `/activity/`, `/servers/new/*`, `/security/cloud-tokens` and `/servers/keys/generate` for a team that is still onboarding: U-02b made the wizard link to them); the server-limit message on `Server/Create.tsx` has no upgrade link; PHP's `Cache::forget('user:{id}:team:{id}')` after a status sync has no Go counterpart; a refund failure always shows the generic contact toast (the already-used reason is hidden); the root team's plan page prints the internal limit 999999999999; the gate runs two subscription queries per cloud request; the shell's other cloud checks still read `os.Getenv("SELF_HOSTED")` (one shared helper, see U-26b) | `middleware/u25_subscription.go`, `handlers/subscriptionui`, `resources/js/pages/Subscription` | U-25 |
| [x] U-26 | Admin, tags, dev pages, forms, Monaco editor, star toggle | `Admin/`, `Tags/`, `Dev/`, `Forms/`, `MonacoEditor`, `StarToggle` | U-00 |
| [ ] U-26b | U-26 follow-ups: real Monaco (a textarea `CodeEditor` stands in, unused; the ported pages use monospace textareas) and the CodeEditor Tab keyboard trap; the admin user search is unbounded with one subscription query per user (one join plus a limit); one shared Cloud helper instead of `u26IsCloud`/`u00Cloud`/`u19Cloud`/`netpolicy.isCloud` (use `config.Constants.Coolify.SelfHosted`) and `u26BaseURL` replaced by `notifications.U21BaseURL`; tests: session id changes on switch and switch-back, dev pages 404 with `APP_ENV` unset or `staging`, a concurrent star double click; Redeploy and Toggle answer a bare 403 where PHP shows a toast | `handlers/adminui`, `handlers/tagsui`, `handlers/canvas`, `components/ui/code-editor.tsx` | U-26 |
| [x] U-27 | Uploads (chunked) and project icons | `UploadController`, `ProjectIconController`, `ReiconSpriteController`, `LimitLivewireUploads` | U-00 |
| [x] U-27b | U-27 follow-ups. Done: `containerfiles.SSHRunner.Upload` streams the backup to the SSH stdin in small blocks (new `ssh.Runner.RunCommandReader`, which opens the input again on a retry), tested with a 256 MiB sparse file and a bound on allocations; `database.ImportDatabase` removes the partial server file after a failed or cancelled copy and runs its cleanup on a context that a cancellation does not reach (it also stops a restore that still runs), as do `containerfiles.Service.Upload` and the success cleanup of `U07Import`; icon and avatar uploads reserve their bytes with `uploadlimit.ReserveUpload` (LimitLivewireUploads: hourly budget, free space, bytes returned on failure); the dashboard project cards show the project icons; E-20g stores an imported icon through `avatar.U27StoreImportedProjectIcon` (the disk of the instance settings, also S3); `avatar.U27ProjectIconURLs` reads the settings and the S3 storages once for a list of projects; `TestU27ImportOfAnUploadWithoutAStagedFileIsRefused` checks the 422 body and that the server is not contacted. Dropped, already done: the `storage/` volume (J-10: `go-storage` in the compose file), the REST `uploadDatabaseImport` (A-21b: `imports/uploads`), the U27 prefix (every new exported `avatar` name has it), the tests for another user joining an upload and for a successful staged import (`u27_review_test.go`). Touched `internal/ssh` (stdin as an `io.Reader`) and `internal/database` outside the listed targets, because the streaming and the cleanup live there | `internal/containerfiles`, `internal/uploadlimit`, `handlers/uploads`, `handlers/projectui`, `go/deploy/docker-compose.go.yml` | U-27, J-10 |

---

## X: Integrations (parallel, mostly independent)

| ID | Task | PHP sources | Gate | Needs |
| --- | --- | --- | --- | --- |
| [x] X-01 | Cloud providers: Hetzner, DigitalOcean, Vultr, Hostinger (clients done; `ValidateNewCloudServerJob` waits for E-15) | `app/Services/{Hetzner,DigitalOcean,Vultr,Hostinger}Service.php`, `ServerCloudProviderStatusCheckJob`, `ValidateNewCloudServerJob` | Recorded HTTP fixtures | M-04 |
| [x] X-02 | Stripe billing | `app/Actions/Stripe/`, `bootstrap/helpers/subscriptions.php`, `Subscription*Job`, `VerifyStripeSubscriptionStatusJob`, `UpdateStripeCustomerEmailJob` | Stripe test-mode fixtures | M-15 |
| [x] X-03 | Secret managers: Doppler, Infisical, Vault | `app/Services/SecretManagers/`, `DopplerService.php`, `InfisicalService.php`, `VaultService.php` | Recorded HTTP fixtures | M-06 |
| [x] X-04 | MCP server | `app/Mcp/`, `routes/ai.php`, `EnsureMcpEnabled`, `EnsureTeamMcpEnabled` | MCP client lists tools and calls one | A-13 |
| [x] X-04b | The other 61 MCP tools (actions, writes, env vars, logs, backups...); see X-04's notes for the known gaps: `list_shared_env_keys` fallback, config blobs for `read:sensitive`, cumulative abilities | `app/Mcp/` | Each tool called through `/mcp` matches the PHP tool on recorded cases | X-04 |
| [x] X-04c | MCP actions that answer "not available over this port yet" because the REST route is missing: application delete/clone/move/add_server/remove_server; service clone/move; database and service-database imports; preview logs/update/delete; service env create/update/bulk/delete; app/service storage create/update/delete; app/service tag attach/detach; rollback. Port the REST routes; the MCP action table then works unchanged | X-04b, A-08, A-11, A-12 |
| [x] X-05 | Domain Connect and favicons | `app/Support/DomainConnect/`, `DomainFavicon.php` | Fixture tests | P-04 |
| [x] X-06 | Development tooling (`scripts/dev` works with the Go container) | `app/Actions/Development/`, `scripts/dev` | `./scripts/dev start` serves Go | F-01 |

---

## Z: Cutover (in order, after everything above)

| ID | Task | Gate |
| --- | --- | --- |
| [ ] Z-01 | Turn on every proxy flag in staging, run all e2e and golden suites | All green for one week |
| [ ] Z-02 | Schema ownership moves to Go: baseline migration from the current schema, PHP migrations frozen | Fresh install and upgraded install have the same schema |
| [ ] Z-03 | Self-hosted upgrade path (`scripts/upgrade.sh`, same volumes, `.env`, `APP_KEY`) | Upgrade from the last PHP release works (see `AGENTS.md`) |
| [ ] Z-04 | Drain PHP queues, move remaining jobs to Go | No PHP job left in Redis |
| [ ] Z-05 | Remove PHP, Composer, Livewire, Horizon from images and repo | Image builds, all suites green |
