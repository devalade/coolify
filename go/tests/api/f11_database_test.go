package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"testing"

	"app/tests/api"
)

// f11DatabaseNamePattern is the database name rule of the PHP fixtures: a
// lowercase identifier that starts with a letter or an underscore.
var f11DatabaseNamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// f11IsolatedDatabase reports whether this run gave its checkout a database of
// its own instead of using the shared coolify_<area> name.
var f11IsolatedDatabase bool

// f11OperatorDatabase reports whether API_FIXTURE_DATABASE was already set
// before this process started, the documented way to name the replay database.
var f11OperatorDatabase bool

// F-11: every checkout on this machine replays against the same Postgres, and
// the harness names each area's database coolify_<area>. A second full run then
// drops and recreates the database this run is using: the seed dies with
// "database already exists" or "connection to server was lost", and a request
// that is in flight when the drop terminates this run's backends fails, which is
// the reported 30 s stall and 503 of the a07 replay. One database per checkout
// removes the collision. The areas still run one after another and each seed
// recreates the database, so they share it safely. API_FIXTURE_DATABASE still
// wins when the operator sets it, as tests/api/README.md describes.
func init() {
	if os.Getenv("API_FIXTURE_DATABASE") != "" {
		f11OperatorDatabase = true

		return
	}
	name := f11IsolatedDatabaseName()
	if !f11DatabaseNamePattern.MatchString(name) {
		return
	}
	if err := os.Setenv("API_FIXTURE_DATABASE", name); err == nil {
		f11IsolatedDatabase = true
	}
}

// f11IsolatedDatabaseName derives a stable database name from the checkout's
// path, so parallel checkouts never name the same database and one checkout
// keeps one name across runs. A path that cannot be found falls back to the
// shared default naming.
func f11IsolatedDatabaseName() string {
	root, err := api.A00RepoRoot()
	if err != nil {
		return ""
	}

	sum := sha256.Sum256([]byte(root))

	return fmt.Sprintf("coolify_api_%s", hex.EncodeToString(sum[:6]))
}

// TestF11FixtureDatabaseIsIsolated keeps the isolation in place: without it a
// parallel run of another checkout drops this run's database mid-request.
func TestF11FixtureDatabaseIsIsolated(t *testing.T) {
	if f11OperatorDatabase {
		t.Skip("API_FIXTURE_DATABASE is set by the operator")
	}
	if !f11IsolatedDatabase {
		t.Fatal("API_FIXTURE_DATABASE is not set: this run shares coolify_<area> databases with every other checkout on the Postgres")
	}

	name := api.A00DatabaseName("a07")
	if !f11DatabaseNamePattern.MatchString(name) {
		t.Fatalf("database %q does not match the PHP fixture name rule", name)
	}
	if name == "coolify_a07" {
		t.Fatalf("the replay still uses the shared default database %q", name)
	}
	if other := api.A00DatabaseName("a20"); other != name {
		t.Fatalf("areas use different databases %q and %q, but they run one after another in one database", name, other)
	}
	if derived := f11IsolatedDatabaseName(); derived != name {
		t.Fatalf("database %q differs from the name derived from the checkout %q", name, derived)
	}
}
