# Canvas API record and replay (task A-20)

The canvas API lives at `/canvas/api` and authenticates with the **browser
session** (`UseSessionTeamApiToken` builds an in-memory token from the session
user and the `X-Canvas-Team` header), not with a bearer token. The shared
recorder in `tests/Fixtures/api` sends every request from a clean auth state and
cannot carry a session, so this area has its own recorder and keeps its cases
here instead of under `tests/Fixtures/api` (which `A00Areas` discovers).

The case format, the seeding, and the comparison are the A-00 ones:

```
tests/Fixtures/canvas/
  seed.php          # boots the app, runs a20/seed.php, prints its JSON
  record.php        # records a20/cases/*.json from PHP
  a20/
    seed.php        # fixed ids, two PHP session rows (admin, member)
    requests.php    # the requests, each with a session cookie and a canvas team
    normalize.json  # logo ?v=<mtime> and generated public ids
    cases/          # written by record.php, committed
```

```bash
DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify \
  php tests/Fixtures/canvas/record.php

DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/coolify \
  go test ./tests/api -count=1 -run TestA20CanvasReplaysOnGo
```

The Go replay (`go/tests/api/a20_canvas_test.go`) seeds through the same
`seed.php` and runs the application with `SESSION_DRIVER=database`, so the
recorded session cookie authenticates it through the sessions table both stacks
share (U0-00). `A20NormalizerFromFile` loads `normalize.json` because the A-00
loader resolves paths under `tests/Fixtures/api`.

Two details the recorder needs and `tests/Fixtures/api/record.php` does not:

- The session store is a singleton in a long-running process, so the recorder
  flushes it before each case; otherwise one case's session leaks into the next.
- `Request::create` does not read a `Cookie` header into `$request->cookies`, so
  the recorder passes the parsed cookie array too.
