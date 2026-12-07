package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/models"
)

const (
	failedRequestWindow = time.Minute
	strikeMemory        = time.Hour
	notificationPeriod  = 24 * time.Hour
)

// failedRequestBlocks are the block lengths for a client that reaches the
// limit again within an hour: one minute, then five, then fifteen.
var failedRequestBlocks = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// FailedTokenNotifier warns the team of a token that keeps failing. The
// notifications wave installs one through SetFailedTokenNotifier.
type FailedTokenNotifier func(ctx context.Context, teamID int64, token *models.PersonalAccessToken, lastRequest string) error

// ThrottleFailedAPIRequests slows down API clients that keep sending requests
// that fail: 401, 403, and 404 without a token. A failed request counts for
// its bearer token, or for the source IP without one; a 404 with a token does
// not count, because a client often checks whether a resource exists.
//
// When a client reaches the limit within a minute, every request it sends gets
// 429 for the block, and the block grows when the client reaches the limit
// again within an hour.
type ThrottleFailedAPIRequests struct{}

// Handle answers 429 while the client is blocked, and counts the failure after
// the handler ran otherwise.
func (ThrottleFailedAPIRequests) Handle(r *web.Request, next web.Next) *web.Response {
	limit := settings.FailedRequestRateLimit
	if limit <= 0 || !throttledPath(r.URL.Path) {
		return next(r)
	}

	key := failedRequestKey(r)

	blocked, err := blockedFor(r.Context(), key)
	if err != nil {
		return web.Fail(fmt.Errorf("read the API block of %s: %w", key, err))
	}
	if blocked > 0 {
		return tooManyFailedRequests(blocked)
	}

	res := next(r)
	if !countedFailure(r, res.Status) {
		return res
	}

	hits, err := cache.IncrementOrAdd(r.Context(), key+":hits", 1, failedRequestWindow)
	if err != nil {
		laravel.Report(r.Context(), fmt.Errorf("count a failed API request of %s: %w", key, err))

		return res
	}
	if hits < int64(limit) {
		return res
	}

	if err := block(r.Context(), key); err != nil {
		laravel.Report(r.Context(), fmt.Errorf("block failed API requests of %s: %w", key, err))

		return res
	}
	notifyFailingTeam(r, res.Status)

	return res
}

func throttledPath(path string) bool {
	return strings.HasPrefix(path, "/api/") &&
		path != "/api/health" && path != "/api/v1/health"
}

func failedRequestKey(r *web.Request) string {
	if bearer := r.BearerToken(); bearer != "" {
		sum := sha256.Sum256([]byte(bearer))

		return "api-failed-requests:token:" + hex.EncodeToString(sum[:])
	}

	return "api-failed-requests:ip:" + r.IP()
}

func countedFailure(r *web.Request, status int) bool {
	return status == http.StatusUnauthorized ||
		status == http.StatusForbidden ||
		(status == http.StatusNotFound && r.BearerToken() == "")
}

func blockedFor(ctx context.Context, key string) (int, error) {
	until, ok, err := cache.Get[int64](ctx, key+":blocked-until")
	if err != nil || !ok {
		return 0, err
	}

	remaining := int(until - date.Now(ctx).Unix())

	return max(remaining, 0), nil
}

func block(ctx context.Context, key string) error {
	strikes, err := cache.IncrementOrAdd(ctx, key+":strikes", 1, strikeMemory)
	if err != nil {
		return err
	}

	seconds := failedRequestBlocks[min(int(strikes), len(failedRequestBlocks))-1]
	if err := cache.Put(ctx, key+":blocked-until", date.Now(ctx).Add(seconds).Unix(), seconds); err != nil {
		return err
	}

	return cache.Forget(ctx, key+":hits")
}

func tooManyFailedRequests(seconds int) *web.Response {
	return web.JSON(map[string]string{
		"message": fmt.Sprintf("Too many failed API requests. Retry after %d seconds.", seconds),
	}).
		WithStatus(http.StatusTooManyRequests).
		WithHeader("Retry-After", strconv.Itoa(seconds))
}

// notifyFailingTeam tells the team of the failing token once a day. A client
// without a valid token has no team to warn.
func notifyFailingTeam(r *web.Request, status int) {
	bearer := r.BearerToken()
	if bearer == "" {
		return
	}

	token, err := models.FindPersonalAccessToken(r.Context(), bearer)
	if err != nil || token == nil {
		return
	}

	teamID, ok := tokenTeamID(token)
	if !ok {
		return
	}

	if settings.FailedTokenNotifier == nil {
		return
	}

	first, err := cache.Add(r.Context(), fmt.Sprintf("api-token-failing-notified:%d", token.ID), true, notificationPeriod)
	if err != nil || !first {
		return
	}

	lastRequest := fmt.Sprintf("%s /%s → %d", r.Method, strings.TrimPrefix(r.URL.Path, "/"), status)
	if err := settings.FailedTokenNotifier(r.Context(), teamID, token, lastRequest); err != nil {
		laravel.Report(r.Context(), fmt.Errorf("notify team %d of failing API token %d: %w", teamID, token.ID, err))
	}
}
