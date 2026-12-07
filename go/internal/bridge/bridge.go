// Package bridge carries Coolify jobs between the Laravel PHP application and
// the Go application over signed HTTP.
//
// The queue stays in PHP until every job has moved (task Z-04), so a job that
// Go owns travels as an envelope: a JSON body with an id, a job name, a payload
// and the creation time, signed with an HMAC keyed from APP_KEY. The sender
// retries with the same id, and a Receiver runs one job per id, so a delivery
// whose response was lost runs once.
//
// App\Support\GoJobBridge (app/Support/GoJobBridge.php) signs the same
// canonical string, so either application accepts the other's requests.
//
// The endpoint belongs on the private network: the signature stops a forged
// job, not a request that reaches an exposed port.
package bridge

const (
	// Version prefixes the canonical string that is signed, so a later scheme
	// can be introduced beside this one.
	Version = "v1"

	// TimestampHeader carries the unix time of the signature. A request outside
	// the receiver's clock skew is refused, which bounds a replay.
	TimestampHeader = "X-Coolify-Bridge-Timestamp"
	// SignatureHeader carries the lower-case hex HMAC of the canonical string.
	SignatureHeader = "X-Coolify-Bridge-Signature"
)

// Job statuses a Receiver reports.
const (
	StatusDone      = "done"
	StatusDuplicate = "duplicate"
	StatusRunning   = "running"
	StatusFailed    = "failed"
)
