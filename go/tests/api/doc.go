// Package api replays the API cases that the PHP recorder wrote.
//
// One area lives in tests/Fixtures/api/<area>: a seed.php that writes rows with
// real PHP models, a requests.php that lists the requests, and a cases/
// directory with one recorded JSON file per request. PHP records them through
// its HTTP kernel in-process (tests/Fixtures/api/record.php). This package
// seeds the same database with the same seed.php, sends the recorded requests
// to the Go router, normalizes volatile values, and diffs the responses with
// readable paths.
//
// Adding an area: see README.md in this package.
package api
