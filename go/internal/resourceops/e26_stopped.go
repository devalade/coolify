package resourceops

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
)

// ConfirmationDelaySeconds is the wait before NotifyResourceStoppedJob checks
// the resource again.
const ConfirmationDelaySeconds = 120

// ExpectedStopSeconds is how long a stop that Coolify starts sends no
// notification, in addition to the stop timeout.
const ExpectedStopSeconds = 300

// ExpectedStopKey is the cache key that marks a stop as started by Coolify.
// The morph name matches PHP, so one stack sees the keys of the other while
// both share a cache.
func ExpectedStopKey(morphName string, id int64) string {
	return "resource-stop-expected:" + morphName + ":" + strconv.FormatInt(id, 10)
}

// ExpectStop marks the resource before Coolify stops or recreates its
// containers, so the stop sends no notification.
func ExpectStop(ctx context.Context, morphName string, id int64, stopTimeoutSeconds int) error {
	if stopTimeoutSeconds <= 0 {
		stopTimeoutSeconds = 30
	}
	lifetime := time.Duration(stopTimeoutSeconds+ExpectedStopSeconds) * time.Second

	return cache.Put(ctx, ExpectedStopKey(morphName, id), true, lifetime)
}

// StopIsExpected reports whether Coolify started the stop of a resource.
func StopIsExpected(ctx context.Context, morphName string, id int64) bool {
	expected, err := cache.Has(ctx, ExpectedStopKey(morphName, id))

	return err == nil && expected
}

// IsExited reports whether a stored status is the exited family.
func IsExited(status string) bool {
	return strings.HasPrefix(status, "exited")
}

// ShouldNotifyStopped is the check of NotifyResourceStoppedJob::handle(): a
// resource that is exited, below its restart limit, not stopped by Coolify and
// not deploying has stopped without a stop from Coolify.
func ShouldNotifyStopped(status string, restartLimitReached, stopExpected, deploying bool) bool {
	return IsExited(status) && !restartLimitReached && !stopExpected && !deploying
}
