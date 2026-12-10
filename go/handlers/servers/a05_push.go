package servers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/events"
	"app/internal/audit"
	"app/internal/phpcrypt"
	"app/internal/phpserialize"
	"app/internal/versions"
	"app/jobs"
	"app/models"
)

// a05SentinelVersionPattern is the version format Sentinel reports.
var a05SentinelVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// a05SentinelPayloadToken is the JSON that a Sentinel token decrypts to.
type a05SentinelPayloadToken struct {
	ServerUUID string `json:"server_uuid"`
}

// A05PushSentinel answers POST /api/v1/sentinel/push: the metrics heartbeat
// that the Sentinel container sends on its interval.
func A05PushSentinel(r *web.Request) *web.Response {
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		audit.LogWebhookFailure(r, "sentinel", "token_missing", nil)

		return web.JSON(map[string]any{"message": "Unauthorized"}).WithStatus(401)
	}
	nakedToken := strings.ReplaceAll(authorization, "Bearer ", "")

	payload, err := a05DecryptSentinelToken(r.Context(), nakedToken)
	if err != nil {
		audit.LogWebhookFailure(r, "sentinel", "decrypt_failed", nil)

		return web.JSON(map[string]any{"message": "Invalid token"}).WithStatus(401).WithHeader("Retry-After", "3600")
	}
	if payload.ServerUUID == "" {
		audit.LogWebhookFailure(r, "sentinel", "invalid_token_payload", nil)

		return web.JSON(map[string]any{"message": "Invalid token"}).WithStatus(401)
	}

	server, err := model.Query[models.Server]().
		WhereEq("uuid", payload.ServerUUID).
		WhereNull("deleted_at").
		With("settings").
		First(r.Context())
	if db.IsNotFound(err) {
		audit.LogWebhookFailure(r, "sentinel", "server_not_found", map[string]any{
			"server_uuid": payload.ServerUUID,
		})

		return web.JSON(map[string]any{"message": "Server not found"}).WithStatus(410).WithHeader("Retry-After", "86400")
	}
	if err != nil {
		return web.Fail(err)
	}

	if response := a05RejectUnpaidServer(r, &server); response != nil {
		return response
	}

	if !server.IsFunctional() {
		audit.LogWebhookFailure(r, "sentinel", "server_not_functional", map[string]any{
			"server_uuid": server.UUID,
			"team_id":     server.TeamID,
		})
		a05RememberSentinelPushProblem(r.Context(), &server, "Coolify rejected the push: the server is marked unreachable, not usable, or disabled. Validate the server connection.")

		return web.JSON(map[string]any{"message": "Server is not functional"}).WithStatus(401).WithHeader("Retry-After", "300")
	}

	if subtle.ConstantTimeCompare([]byte(a05StoredSentinelToken(&server)), []byte(nakedToken)) != 1 {
		audit.LogWebhookFailure(r, "sentinel", "token_mismatch", map[string]any{
			"server_uuid": server.UUID,
			"team_id":     server.TeamID,
		})
		a05RememberSentinelPushProblem(r.Context(), &server, "Coolify rejected the push: the Sentinel token does not match. Sync Sentinel to apply the current token.")

		return web.JSON(map[string]any{"message": "Unauthorized"}).WithStatus(401)
	}

	body, err := a05SentinelBody(r)
	if err != nil {
		return web.Fail(err)
	}
	if errors := a05ContainersErrors(body); errors.any() {
		a05RememberSentinelPushProblem(r.Context(), &server, "Coolify rejected the push: the payload is not valid.")

		return errors.response()
	}

	wasLive := !server.SentinelUpdatedAt.IsZero() &&
		server.SentinelUpdatedAt.After(time.Now().Add(-a05WaitBeforeSSHCheck(&server)))

	if err := models.F14Update(r.Context(), &server, db.Values{
		"sentinel_waiting_since": nil,
		"sentinel_updated_at":    time.Now(),
	}); err != nil {
		return web.Fail(err)
	}

	if !wasLive {
		a05RememberSentinelPushProblem(r.Context(), &server, "")
		if err := event.Dispatch(r.Context(), events.SentinelSynchronized{
			TeamID:     &server.TeamID,
			ServerUUID: server.UUID,
		}); err != nil {
			return web.Fail(err)
		}
	}

	a05UpdateSentinelIfOutdated(r, &server)

	if dispatch, err := a05ShouldDispatchUpdate(r.Context(), &server, body); err != nil {
		return web.Fail(err)
	} else if dispatch {
		if _, err := queue.Dispatch(r.Context(), jobs.PushServerUpdate{Server: server, Data: body}); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"message": "ok"})
}

// a05DecryptSentinelToken decrypts the inner Laravel envelope of a token into
// the JSON payload that ServerSetting::generateSentinelToken() wrote.
func a05DecryptSentinelToken(ctx context.Context, value string) (a05SentinelPayloadToken, error) {
	cfg := config.From(ctx)
	encrypter, err := phpcrypt.New(cfg.App.Key, cfg.App.PreviousKeys, cfg.App.Cipher.String())
	if err != nil {
		return a05SentinelPayloadToken{}, fmt.Errorf("build the encrypter: %w", err)
	}
	serialized, err := encrypter.DecryptString(value)
	if err != nil {
		return a05SentinelPayloadToken{}, fmt.Errorf("decrypt the sentinel token: %w", err)
	}
	plaintext, err := phpserialize.ParseString(serialized)
	if err != nil {
		return a05SentinelPayloadToken{}, fmt.Errorf("unserialize the sentinel token: %w", err)
	}

	var payload a05SentinelPayloadToken
	if err := json.Unmarshal([]byte(plaintext), &payload); err != nil {
		return a05SentinelPayloadToken{}, fmt.Errorf("decode the sentinel token payload: %w", err)
	}

	return payload, nil
}

// a05StoredSentinelToken is the decrypted token of the settings row, or "" when
// it cannot be read.
func a05StoredSentinelToken(server *models.Server) string {
	if server.Settings == nil || server.Settings.SentinelToken == nil {
		return ""
	}

	return server.Settings.SentinelToken.Value
}

// a05RememberSentinelPushProblem stores why the last push was refused, for the
// server page. An empty problem clears it.
func a05RememberSentinelPushProblem(ctx context.Context, server *models.Server, problem string) {
	key := "sentinel:push-problem:" + strconv.FormatInt(server.ID, 10)
	if strings.TrimSpace(problem) == "" {
		_ = cache.Forget(ctx, key)

		return
	}
	if len(problem) > 500 {
		problem = problem[:500]
	}
	_ = cache.Put(ctx, key, problem, 24*time.Hour)
}

// a05RejectUnpaidServer answers the 402 of a Coolify Cloud team whose
// subscription is unpaid.
func a05RejectUnpaidServer(r *web.Request, server *models.Server) *web.Response {
	if !a05IsCloud() || server.TeamID == 0 {
		return nil
	}

	subscription, err := model.Query[models.Subscription]().
		WhereEq("team_id", server.TeamID).
		First(r.Context())
	paid := false
	switch {
	case err == nil:
		paid = subscription.StripeInvoicePaid
	case !db.IsNotFound(err):
		return web.Fail(err)
	}
	if paid {
		return nil
	}

	audit.LogWebhookFailure(r, "sentinel", "subscription_unpaid", map[string]any{
		"server_uuid": server.UUID,
		"team_id":     server.TeamID,
	})
	a05RememberSentinelPushProblem(r.Context(), server, "Coolify rejected the push: the subscription of this team is not active.")
	if added, err := cache.Add(r.Context(), "sentinel:stop-unpaid:"+strconv.FormatInt(server.ID, 10), true, 24*time.Hour); err == nil && added {
		if _, err := queue.Dispatch(r.Context(), jobs.A05StopSentinel{Server: *server}); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"message": "Subscription is not active"}).WithStatus(402).WithHeader("Retry-After", "3600")
}

// a05IsCloud reports whether this instance is Coolify Cloud, which enforces
// subscriptions. SELF_HOSTED defaults to true, and Laravel's env() turns the
// falsey spellings into false, as config/constants.php reads them.
func a05IsCloud() bool {
	value, found := os.LookupEnv("SELF_HOSTED")
	if !found {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false", "(false)", "empty", "(empty)", "null", "(null)":
		return true
	}

	return false
}

// a05WaitBeforeSSHCheck is Server::waitBeforeDoingSshCheck().
func a05WaitBeforeSSHCheck(server *models.Server) time.Duration {
	seconds := int64(120)
	if server.Settings != nil && int64(server.Settings.SentinelPushIntervalSeconds)*3 > seconds {
		seconds = int64(server.Settings.SentinelPushIntervalSeconds) * 3
	}

	return time.Duration(seconds) * time.Second
}

// a05SentinelBody reads the pushed JSON object, as Laravel's $request->all()
// does, and treats a body that does not parse as no fields.
func a05SentinelBody(r *web.Request) (map[string]any, error) {
	body, err := a03ObjectBody(r)
	if err != nil {
		return map[string]any{}, nil
	}

	return body, nil
}

// a05ContainersErrors applies the `containers: present, array` rule.
func a05ContainersErrors(body map[string]any) a03Errors {
	errors := a03Errors{}
	value, present := body["containers"]
	if !present {
		errors.add("containers", "The containers field must be present.")

		return errors
	}
	if _, ok := value.([]any); !ok {
		errors.add("containers", "The containers field must be an array.")
	}

	return errors
}

// a05UpdateSentinelIfOutdated restarts an outdated Sentinel. Sentinel sends its
// version on every push, so no SSH check is needed to find one.
func a05UpdateSentinelIfOutdated(r *web.Request, server *models.Server) {
	runningVersion := r.Header.Get("X-Sentinel-Version")
	if !a05SentinelVersionPattern.MatchString(runningVersion) {
		return
	}

	_ = cache.Put(r.Context(), "sentinel:reported-version:"+strconv.FormatInt(server.ID, 10), runningVersion, 2*time.Hour)

	latest := a05LatestSentinelVersion()
	if latest == "" || versions.AtLeast(runningVersion, latest) {
		return
	}
	if added, err := cache.Add(r.Context(), "sentinel:update-dispatched:"+strconv.FormatInt(server.ID, 10), true, time.Hour); err == nil && added {
		_, _ = queue.Dispatch(r.Context(), jobs.CheckAndStartSentinel{Server: *server})
	}
}

// a05LatestSentinelVersion is get_latest_sentinel_version(): the upstream pin
// and the cached channels.
func a05LatestSentinelVersion() string {
	path := a05FindUpstream()
	if path == "" {
		return ""
	}
	upstream, err := versions.ReadUpstream(path)
	if err != nil {
		return ""
	}
	snapshot := versions.Config{}.Resolve(nil, versions.Settings{}, upstream)
	if snapshot.Sentinel == nil {
		return ""
	}

	return snapshot.Sentinel.Version
}

// a05FindUpstream finds upstream.json above the working directory.
func a05FindUpstream() string {
	if path := os.Getenv("UPSTREAM_PATH"); path != "" {
		return path
	}
	directory, err := os.Getwd()
	if err != nil {
		return ""
	}
	for depth := 0; depth < 5; depth++ {
		path := filepath.Join(directory, "upstream.json")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		directory = filepath.Dir(directory)
	}

	return ""
}

// a05ShouldDispatchUpdate decides whether the push changes the container state
// that the UI shows. It dispatches when the state hash changed, or when the
// force window elapsed.
func a05ShouldDispatchUpdate(ctx context.Context, server *models.Server, body map[string]any) (bool, error) {
	hash := a05ContainerStateHash(body)
	hashKey := "sentinel:push-hash:" + strconv.FormatInt(server.ID, 10)
	forceKey := "sentinel:push-force:" + strconv.FormatInt(server.ID, 10)
	lockKey := "sentinel:push-lock:" + strconv.FormatInt(server.ID, 10)

	dispatch := false
	err := cache.Lock(lockKey, 10*time.Second).BlockRun(ctx, 5*time.Second, func(ctx context.Context) error {
		cached, found, err := cache.Get[string](ctx, hashKey)
		if err != nil {
			return err
		}
		forceActive, err := cache.Has(ctx, forceKey)
		if err != nil {
			return err
		}

		dispatch = !found || cached != hash || !forceActive
		if !dispatch {
			return nil
		}
		if err := cache.Put(ctx, hashKey, hash, 24*time.Hour); err != nil {
			return err
		}

		return cache.Put(ctx, forceKey, true, a05PushForceInterval())
	})
	if err != nil {
		var timeout *cache.LockTimeoutError
		if errors.As(err, &timeout) {
			return false, nil
		}

		return false, err
	}

	return dispatch, nil
}

// a05PushForceInterval is constants.sentinel.push_force_interval_seconds.
func a05PushForceInterval() time.Duration {
	seconds := int64(300)
	if value := strings.TrimSpace(os.Getenv("SENTINEL_PUSH_FORCE_INTERVAL_SECONDS")); value != "" {
		if parsed, err := strconv.ParseInt(value, 10, 64); err == nil && parsed > 0 {
			seconds = parsed
		}
	}

	return time.Duration(seconds) * time.Second
}

// a05ContainerStateHash is SentinelController::containerStateHash(): the name,
// state, health, and restart count of every container, plus the completeness of
// the snapshot. Metrics and disk usage are excluded on purpose: they change on
// every push.
func a05ContainerStateHash(body map[string]any) string {
	containers, _ := body["containers"].([]any)
	type container struct {
		Name         any `json:"name"`
		State        any `json:"state"`
		HealthStatus any `json:"health_status"`
		RestartCount any `json:"restart_count"`
	}
	state := make([]container, 0, len(containers))
	for _, raw := range containers {
		values, ok := raw.(map[string]any)
		if !ok {
			state = append(state, container{})
			continue
		}
		state = append(state, container{
			Name:         values["name"],
			State:        values["state"],
			HealthStatus: values["health_status"],
			RestartCount: values["restart_count"],
		})
	}
	sort.SliceStable(state, func(i, j int) bool {
		return fmt.Sprint(state[i].Name) < fmt.Sprint(state[j].Name)
	})

	encoded, err := json.Marshal(map[string]any{
		"snapshot_complete": a05IsCompleteSnapshot(body),
		"containers":        state,
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)

	return hex.EncodeToString(sum[:])
}

// a05IsCompleteSnapshot is SentinelController::isCompleteSnapshot().
func a05IsCompleteSnapshot(body map[string]any) bool {
	snapshot, ok := body["snapshot"].(map[string]any)
	if !ok {
		return true
	}
	complete, present := snapshot["complete"]

	return !present || complete != false
}
