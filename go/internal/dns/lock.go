package dns

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
)

// HostnameLock serializes managed DNS changes per team and hostname. The
// create path (check the existing row, create the provider record, add
// references) and the release path (re-check usage, delete the provider record
// and the row) both run inside this lock, so a release never deletes a record
// that a concurrent create just started to use.
type HostnameLock struct {
	Wait time.Duration
	TTL  time.Duration
}

// NewHostnameLock returns the PHP lock timings: a 60 second hold and a 5
// second wait.
func NewHostnameLock() *HostnameLock {
	return &HostnameLock{Wait: 5 * time.Second, TTL: 60 * time.Second}
}

// Key returns the cache key of a team's hostname.
func (l *HostnameLock) Key(teamID int64, hostname string) string {
	return fmt.Sprintf("managed-dns:%d:%s", teamID, strings.ToLower(strings.TrimRight(hostname, ".")))
}

// Run holds the hostname lock while fn runs. A lock that cannot be taken in
// time returns a *cache.LockTimeoutError.
func (l *HostnameLock) Run(ctx context.Context, teamID int64, hostname string, fn func(context.Context) error) error {
	wait := l.Wait
	if wait == 0 {
		wait = 5 * time.Second
	}
	ttl := l.TTL
	if ttl == 0 {
		ttl = 60 * time.Second
	}

	return cache.Lock(l.Key(teamID, hostname), ttl).BlockRun(ctx, wait, fn)
}
