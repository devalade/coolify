package middleware

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	laravelmiddleware "go.laravel.com/middleware"
	"go.laravel.com/redis"
	"go.laravel.com/web"
)

// u007MaintenanceCacheKey is the key CacheBasedMaintenanceMode stores.
const u007MaintenanceCacheKey = "illuminate:foundation:down"

// u007MaintenanceExcept are the paths that stay reachable while the instance
// is down, as PreventRequestsDuringMaintenance::$except lists them.
var u007MaintenanceExcept = []string{"webhooks/*", "/api/health"}

// U007Maintenance is PreventRequestsDuringMaintenance with both drivers of
// app.maintenance: the file storage/framework/down and the cache store, which
// a Coolify install uses (redis). The PHP stack keeps the flag in the cache, so
// one stack's `down` takes the other down too.
type U007Maintenance struct{}

// Handle answers while the instance is down: the secret path sets the bypass
// cookie, a valid bypass cookie gets through, and every other request gets the
// redirect, template, or 503 response of the stored payload.
func (U007Maintenance) Handle(r *web.Request, next web.Next) *web.Response {
	if r.Is(u007MaintenanceExcept...) {
		return next(r)
	}

	data, active, err := u007MaintenanceData(r)
	if err != nil {
		return web.Fail(err)
	}
	if !active {
		return next(r)
	}

	path := strings.Trim(r.URL.Path, "/")
	now := date.Now(r)

	if secret, ok := data["secret"].(string); ok && secret != "" {
		if path == strings.Trim(secret, "/") {
			return web.Redirect("/").WithCookie(u007BypassCookie(secret, now.Add(u007BypassLifetime)))
		}
		if cookie, err := r.Cookie(u007BypassCookieName); err == nil && u007ValidBypass(cookie.Value, secret, now) {
			return next(r)
		}
	}

	if except := u007StringList(data["except"]); len(except) > 0 && r.Is(except...) {
		return next(r)
	}

	if redirect, ok := data["redirect"].(string); ok && redirect != "" && path != strings.Trim(redirect, "/") {
		return web.Redirect("/" + strings.TrimLeft(redirect, "/"))
	}

	status := u007Int(data["status"], http.StatusServiceUnavailable)
	header := http.Header{}
	if retry := u007Int(data["retry"], 0); retry > 0 {
		header.Set("Retry-After", strconv.Itoa(retry))
	}
	if refresh := u007Int(data["refresh"], 0); refresh > 0 {
		header.Set("Refresh", strconv.Itoa(refresh))
	}

	if template, ok := data["template"].(string); ok && template != "" {
		res := web.HTML(template).WithStatus(status)
		for key := range header {
			res.Header[key] = header[key]
		}

		return res
	}

	return web.Fail(&web.Error{Status: status, Header: header, Message: "Service Unavailable"})
}

// U007ReplaceMaintenance swaps the framework's file-only maintenance
// middleware for U007Maintenance, keeping its position in the global stack.
func U007ReplaceMaintenance(stack *web.Stack) {
	for i, current := range *stack {
		if _, ok := current.(laravelmiddleware.PreventRequestsDuringMaintenance); ok {
			(*stack)[i] = U007Maintenance{}

			return
		}
	}

	stack.Prepend(U007Maintenance{})
}

// u007MaintenanceData reads the flag from the configured driver.
func u007MaintenanceData(r *web.Request) (map[string]any, bool, error) {
	if u007Config.MaintenanceDriver == "file" {
		return u007ReadDownFile(r)
	}

	return u007ReadCacheMaintenance(r)
}

// u007ReadDownFile reads storage/framework/down, as FileBasedMaintenanceMode
// does. A file that doesn't parse still counts as down, with the defaults.
func u007ReadDownFile(r *web.Request) (map[string]any, bool, error) {
	path := config.From(r).App.StoragePath("framework", "down")

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("read the maintenance file %s: %w", path, err)
	}

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return map[string]any{}, true, nil
	}

	return data, true, nil
}

// u007ReadCacheMaintenance reads the flag from the maintenance cache store.
// PHP serializes the payload before the Redis store writes it, so the Redis
// store is read raw and decoded as both formats.
func u007ReadCacheMaintenance(r *web.Request) (map[string]any, bool, error) {
	cfg := config.From(r)
	store := cmp.Or(u007Config.MaintenanceStore, cfg.Cache.Store)

	if store == "redis" {
		return u007ReadRedisMaintenance(r)
	}

	data, ok, err := cache.Use(store).Get[map[string]any](r, u007MaintenanceCacheKey)
	if err != nil {
		return nil, false, fmt.Errorf("read the maintenance flag from the %q cache store: %w", store, err)
	}

	return data, ok, nil
}

// u007ReadRedisMaintenance reads the raw cached payload, which may be the JSON
// this stack writes or the serialized array PHP writes.
func u007ReadRedisMaintenance(r *web.Request) (map[string]any, bool, error) {
	cfg := config.From(r)
	key := cfg.Cache.Prefix + u007MaintenanceCacheKey

	connection := cfg.Cache.RedisConnection
	if _, ok := cfg.Redis.Connections[J10PHPCacheConnection]; ok {
		connection = J10PHPCacheConnection
	}

	raw, err := redis.Connection(r, connection).Get(r, key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read the maintenance flag from Redis: %w", err)
	}

	if strings.HasPrefix(strings.TrimSpace(raw), "a:") {
		data, err := u007ParsePHPArray(raw)
		if err != nil {
			return nil, true, fmt.Errorf("decode the PHP maintenance flag: %w", err)
		}

		return data, true, nil
	}

	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, true, fmt.Errorf("decode the maintenance flag: %w", err)
	}

	return data, true, nil
}

// u007Int reads an integer from a decoded JSON or PHP value.
func u007Int(value any, fallback int) int {
	switch value := value.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		if number, err := value.Int64(); err == nil {
			return int(number)
		}
	case string:
		if number, err := strconv.Atoi(value); err == nil {
			return number
		}
	}

	return fallback
}

// u007StringList reads a list of paths from a decoded JSON or PHP value.
func u007StringList(value any) []string {
	switch value := value.(type) {
	case []string:
		return value
	case []any:
		list := make([]string, 0, len(value))
		for _, item := range value {
			if path, ok := item.(string); ok {
				list = append(list, path)
			}
		}

		return list
	case map[string]any:
		// A PHP list decodes to a map with numbered keys.
		list := make([]string, 0, len(value))
		for index := range len(value) {
			if path, ok := value[strconv.Itoa(index)].(string); ok {
				list = append(list, path)
			}
		}

		return list
	}

	return nil
}

// u007BypassCookieName is the cookie that MaintenanceModeBypassCookie sets.
const u007BypassCookieName = "laravel_maintenance"

// u007BypassLifetime is how long the bypass cookie lets its visitor through.
const u007BypassLifetime = 12 * time.Hour

// u007BypassCookie signs the visitor in for the secret path, in the format
// both stacks verify.
func u007BypassCookie(secret string, expires time.Time) *http.Cookie {
	payload, _ := json.Marshal(struct {
		ExpiresAt int64  `json:"expires_at"`
		MAC       string `json:"mac"`
	}{expires.Unix(), u007BypassMAC(secret, expires.Unix())})

	return &http.Cookie{
		Name:     u007BypassCookieName,
		Value:    base64.StdEncoding.EncodeToString(payload),
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// u007ValidBypass reports whether value is a bypass cookie signed with secret
// that hasn't expired at now.
func u007ValidBypass(value, secret string, now time.Time) bool {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return false
	}

	var payload struct {
		ExpiresAt int64  `json:"expires_at"`
		MAC       string `json:"mac"`
	}
	if json.Unmarshal(decoded, &payload) != nil {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(u007BypassMAC(secret, payload.ExpiresAt)), []byte(payload.MAC)) == 1 &&
		payload.ExpiresAt >= now.Unix()
}

// u007BypassMAC signs the expiry the way MaintenanceModeBypassCookie does.
func u007BypassMAC(secret string, expires int64) string {
	hash := hmac.New(sha256.New, []byte(secret))
	hash.Write([]byte(strconv.FormatInt(expires, 10)))

	return hex.EncodeToString(hash.Sum(nil))
}
