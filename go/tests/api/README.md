# API record and replay (task A-00)

The gate for every `A-*` task is **record PHP, replay on Go**. No running PHP
instance is needed:

1. `tests/Fixtures/api/record.php` boots the PHP application against a
   throwaway Postgres database, seeds it with the area's `seed.php` (real PHP
   models, fixed ids), sends every request of the area's `requests.php` through
   the PHP HTTP kernel in-process, and writes one JSON case per request to
   `tests/Fixtures/api/<area>/cases/`.
2. The Go test in this package runs the same PHP `seed.php` against the same
   database, starts the Go application from `bootstrap.Options()` on it, sends
   the recorded requests to the Go router, normalizes volatile values, and diffs
   the responses with readable paths.

The live `e2e/api` run on both stacks stays in CI as the final check before a
prefix is switched to Go. `e2e/openapi-known-mismatches.json` must not grow.

## Requirements

- `php` (8.4) and the PHP packages: link the main checkout with
  `ln -s /path/to/coolify/vendor vendor` in the repository root, or set
  `COOLIFY_PHP_AUTOLOAD=/path/to/vendor/autoload.php`.
- `psql` on `PATH` (`PSQL_BIN` overrides it). The recorder uses it to load
  `tests/Fixtures/schema/pgsql-schema.sql`, whose dump holds psql
  meta-commands.
- A Postgres. `DATABASE_URL` names the server and a base database
  (`postgres://postgres:pg@127.0.0.1:55432/coolify` is the throwaway one the
  migration brief describes). The harness only uses its host, port, user, and
  password; each area gets its own database, `coolify_<area>`, which is dropped
  and recreated on every run. Never point `DATABASE_URL` at a database whose
  rows you need. The Go replay skips an area when `DATABASE_URL` is unset;
  `record.php` falls back to the throwaway server.

The Go test **skips** an area when `php`, the PHP packages, `psql`, or
`DATABASE_URL` is missing, so `go test ./...` still runs on a machine without
the fixture tools.

## Commands

```bash
# Record (or re-record) every case of an area. Writes cases/*.json.
DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify \
  php tests/Fixtures/api/record.php a00

# Prove the committed cases are still what PHP returns. Writes nothing.
DATABASE_URL=... php tests/Fixtures/api/record.php a00 --check

# Replay every area on Go. Rename the database to avoid clashing with a
# parallel worker: API_FIXTURE_DATABASE=coolify_a01_mine.
DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify go test ./tests/api -count=1
```

`record.php` deletes case files of the area that `requests.php` no longer
lists. Commit the recorded cases with the task.

## Adding an area

An area is one `A-*` task. Name its directory after the task id, so its
database is `coolify_a01` for A-01. The directory holds:

```
tests/Fixtures/api/a01/
  seed.php        # writes rows with real PHP models; returns values for requests
  requests.php    # the requests to record, in order
  cases/          # written by record.php, committed
  normalize.json  # optional extra normalization rules
```

### 1. `seed.php`

The file is `require`d inside the booted PHP application (`$app` and
`$database` are in scope). It must write **fixed ids** and **fixed secrets**,
and return a JSON-serializable array for `requests.php`:

```php
<?php

declare(strict_types=1);

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;

InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(
    ['id' => 0],
    ['is_api_enabled' => true],
));

$team = Team::forceCreate([
    'id' => 10,
    'name' => 'Team A',
    'personal_team' => false,
    'show_boarding' => false,
]);

$user = User::forceCreate([
    'id' => 10,
    'name' => 'Owner',
    'email' => 'owner@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);

// A member of another team, for the 404 case.
$otherTeam = Team::forceCreate([...]);
$otherUser = User::forceCreate([...]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a01-project',
    'team_id' => 10,
    'name' => 'Project',
]);

// Fixed ids need the sequence moved past them, or a later insert collides.
foreach (['teams', 'users', 'team_user', 'projects'] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'ids' => ['team' => 10, 'project' => 'a01-project'],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a01-read-secret-....'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a01-write-secret-...'),
    ],
];
```

Rules that keep the replay stable:

- Set `id`, `uuid`, and every other generated value by hand with `forceCreate`
  or `forceFill`. Never let Faker or a random token decide a value.
- `apiFixtureToken($id, $userId, $teamId, $abilities, $secret)` inserts a
  Sanctum token and returns the plain `id|secret` for the header.
- Call `apiFixtureSyncSequence($table)` after inserting rows with ids, so an
  API call that creates a row does not hit a duplicate key.
- The seed runs once per area, and the cases run in order against that one
  database. A case that creates or deletes rows changes the database for the
  cases after it; order `requests.php` with that in mind.
- The seed output is the only channel to `requests.php`. Keep it scalars.

### 2. `requests.php`

`$seed` is in scope. Return a list of cases in execution order:

```php
<?php

/** @var array<string, mixed> $seed */

return [
    [
        'name' => 'create-project',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"name":"Demo"}',
    ],
    [
        'name' => 'list-without-token',
        'method' => 'GET',
        'path' => '/api/v1/projects',
        'headers' => ['Accept' => 'application/json'],
    ],
];
```

- `name`: lowercase letters, digits, and dashes. The file is
  `cases/<sequence>-<name>.json`.
- `method`, `path` (starts with `/`), optional `query` (without `?`), optional
  `headers`, optional `body` (a raw string, already JSON-encoded).
- `{{a.b}}` in any string is replaced with `seed['a']['b']`.
- The request goes through the PHP HTTP kernel exactly as the proxy sends it,
  including the API middleware chain. No session or CSRF setup is needed.

Cover every endpoint with: success, 401 without a token, 403 for a missing
ability, 404 for another team's resource, and the 422 validation body.

### 3. Record and review

```bash
DATABASE_URL=... php tests/Fixtures/api/record.php a01
```

Read the produced files. `response.body_format` is `json` for a JSON response
and `text` for anything else (the version endpoint answers text). The recorded
response is PHP's raw body; normalization happens only in Go, so a later
normalizer change never rewrites the fixtures.

### 4. Normalize volatile values (only when needed)

Timestamps are normalized automatically (`2026-12-08T06:00:00Z` becomes
`<timestamp>`). Add `normalize.json` for anything else that really changes
between runs:

```json
{
  "keys": ["uuid", "token"],
  "patterns": [
    { "pattern": "^deployment-[0-9a-z]+$", "replacement": "<deployment>" }
  ]
}
```

- `keys` replaces the value of that key anywhere in the body with `<volatile>`.
- `patterns` rewrites a string value with a Go regular expression.

Do not normalize values that are part of the contract. A generated uuid or a
timestamp that the endpoint returns is volatile; a status, a name, an error
message, or an id the seed fixed is not.

### 5. Run the Go replay

```bash
DATABASE_URL=... go test ./tests/api -count=1 -run 'TestRecordedAPICasesReplayOnGo/a01'
```

A failure shows the case file and one line per difference:

```
tests/Fixtures/api/a01/cases/01-create-project.json
response differs from PHP:
  body.data.name: expected "Demo", got "demo"
  body.message: missing from the Go response (PHP sent "Created")
```

## What the comparison covers

- The status code.
- The body: JSON is decoded with exact numbers (`json.Number`) and compared key
  by key, so key order and whitespace do not matter; text is compared exactly.
- Response headers are **not** compared (PHP and Go disagree on content-type
  parameters), and neither are side effects. A side effect a later task needs
  (a queued job, a row) belongs in a `requests.php` case that reads it back
  through the API.

## Files

- `tests/Fixtures/api/support.php` — shared PHP helpers (`apiFixture*`).
- `tests/Fixtures/api/seed.php` — recreates and seeds one area database.
- `tests/Fixtures/api/record.php` — records the cases of an area.
- `go/tests/api/harness.go` — area discovery, seeding, replay, diffing.
- `go/tests/api/normalize.go` — the normalization rules.
- `go/tests/api/replay_test.go` — the test (`TestRecordedAPICasesReplayOnGo`).
