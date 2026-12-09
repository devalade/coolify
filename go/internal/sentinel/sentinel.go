// Package sentinel reads the Sentinel agent API of a server: the fleet metrics
// (summary, container load, history) and the traffic analytics views. It ports
// App\Services\SentinelMetricsClient, SentinelTrafficClient,
// FleetMetricsAggregator, TrafficAnalyticsAggregator, and
// App\Support\Metrics\PressureLevel.
package sentinel

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/serverops"
)

const (
	// apiBase is the Sentinel API root inside the container.
	apiBase = "http://localhost:8888/api"
	// responseTTL is the shared cache window of one response body.
	responseTTL = 60 * time.Second
	// remoteTimeout bounds one metrics batch SSH round-trip.
	remoteTimeout = 20 * time.Second
	// fetchOverSSHTimeout bounds one optional metrics read. Chart reads must
	// not occupy a web worker for the general SSH timeout.
	fetchOverSSHTimeout = 8 * time.Second
	// fetchOverSSHResponseTTL is the shorter cache window of Optional chart reads.
	fetchOverSSHResponseTTL = 10 * time.Second
	// unavailableTTL remembers that a server's Sentinel stopped answering, so
	// repeated dashboard refreshes do not reconnect to it.
	unavailableTTL = 60 * time.Second
)

var (
	// errMetricsInvalid is the PHP guard message for a metrics body that is not
	// a JSON object or array.
	errMetricsInvalid = errors.New("Metrics returned an invalid response.")
	// errMetricsFailed is the PHP guard message for a metrics error payload.
	errMetricsFailed = errors.New("Metrics request failed.")
	// errTrafficInvalid is the PHP guard message for a traffic body that is not
	// a JSON object or array.
	errTrafficInvalid = errors.New("Traffic analytics returned an invalid response.")
	// ErrTrafficUnavailable is returned while the server's Sentinel is known
	// to be unavailable.
	ErrTrafficUnavailable = errors.New("Traffic analytics is temporarily unavailable on this server.")
	// ErrServerUnreachable is returned for a server that Coolify cannot reach.
	ErrServerUnreachable = errors.New("Server is not reachable.")
)

// Executor runs one command batch on a server (P-01).
type Executor = serverops.Executor

// ExecOptions changes one remote call.
type ExecOptions = serverops.ExecOptions

// Target is the server whose Sentinel container answers, with the API token of
// its settings row. Unreachable mirrors !Server::isFunctional(): traffic
// analytics refuses to reach a server Coolify cannot connect to.
type Target struct {
	ID          int64
	UUID        string
	Token       string
	Unreachable bool
}

// Transport returns the body of one Sentinel API URL. SSHTransport is the
// production implementation; a test supplies recorded bodies instead.
type Transport interface {
	Fetch(ctx context.Context, url string) (string, error)
}

// BatchTransport answers several URLs in one SSH round-trip.
type BatchTransport interface {
	Transport
	FetchBatch(ctx context.Context, urls []string) ([]string, error)
}

// Store caches a Sentinel response body. The application wires the Laravel
// cache store; NewMemoryStore is the in-process default.
type Store interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Put(ctx context.Context, key, value string, ttl time.Duration) error
}

// DefaultStore is shared by the clients of every request, as the PHP cache is.
var DefaultStore Store = NewMemoryStore()

// MemoryStore is a Store with expiration times, safe for concurrent use.
type MemoryStore struct {
	mu     sync.Mutex
	values map[string]memoryValue
	now    func() time.Time
}

type memoryValue struct {
	value   string
	expires time.Time
}

// NewMemoryStore returns an empty in-process store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{values: map[string]memoryValue{}, now: time.Now}
}

// Get returns the value of key and whether it is still valid.
func (s *MemoryStore) Get(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.values[key]
	if !ok {
		return "", false, nil
	}
	if !entry.expires.IsZero() && s.now().After(entry.expires) {
		delete(s.values, key)
		return "", false, nil
	}

	return entry.value, true, nil
}

// Put stores value under key for ttl. A zero ttl keeps it forever.
func (s *MemoryStore) Put(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var expires time.Time
	if ttl > 0 {
		expires = s.now().Add(ttl)
	}
	s.values[key] = memoryValue{value: value, expires: expires}

	return nil
}

// MetricsTransport fetches metrics bodies the way the PHP client does: a
// single-attempt read without multiplexing, with its own short response cache
// and an unavailable marker, so an optional chart never waits on a dead server.
type MetricsTransport struct {
	Remote Executor
	Target Target
	Cache  Store
}

// Fetch reads one URL. It returns the P01 error of the SSH call, or an error
// when the read was skipped inside the unavailable window.
func (t MetricsTransport) Fetch(ctx context.Context, url string) (string, error) {
	cache := t.cache()
	prefix := fmt.Sprintf("sentinel:metrics-ssh:%d", t.Target.ID)
	responseKey := prefix + ":response:" + hashKey(url)

	if stored, ok, _ := cache.Get(ctx, prefix+":unavailable"); ok && stored == "1" {
		return "", errMetricsFailed
	}
	if cached, ok, _ := cache.Get(ctx, responseKey); ok {
		return cached, nil
	}

	script := "curl -sS --connect-timeout 2 --max-time 3 -H @- \"" + url + "\"" + authorizationHeredoc(t.Target.Token)
	command := "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + script + "\nCOOLIFY_SENTINEL_SCRIPT"

	callCtx, cancel := context.WithTimeout(ctx, fetchOverSSHTimeout)
	defer cancel()

	output, err := t.Remote.Execute(callCtx, []string{command}, ExecOptions{DisableMultiplexing: true, MaxAttempts: 1})
	if err == nil && strings.TrimSpace(output) == "" {
		err = errors.New("Metrics returned an empty response.")
	}
	if err != nil {
		_ = cache.Put(ctx, prefix+":unavailable", "1", unavailableTTL)
		return "", err
	}

	_ = cache.Put(ctx, responseKey, output, fetchOverSSHResponseTTL)

	return output, nil
}

// FetchBatch curls every URL in one docker exec, separated by the 0x1E record
// separator. A failed curl empties only its own response.
func (t MetricsTransport) FetchBatch(ctx context.Context, urls []string) ([]string, error) {
	if t.Remote == nil || len(urls) == 0 {
		return nil, errors.New("Metrics batch needs a remote executor.")
	}

	parts := make([]string, 0, len(urls))
	for _, url := range urls {
		parts = append(parts, "curl -s --connect-timeout 3 --max-time 10 -H @- \""+url+"\""+authorizationHeredoc(t.Target.Token))
	}
	script := strings.Join(parts, "\nprintf '\\036'\n")
	command := "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + script + "\ntrue\nCOOLIFY_SENTINEL_SCRIPT"

	callCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()

	output, err := t.Remote.Execute(callCtx, []string{command}, ExecOptions{MaxAttempts: 1})
	if err != nil {
		return nil, err
	}

	return splitResponses(output, len(urls)), nil
}

func (t MetricsTransport) cache() Store {
	if t.Cache != nil {
		return t.Cache
	}

	return DefaultStore
}

// TrafficTransport fetches traffic bodies the way the PHP client does: one
// docker exec per URL, with the token on stdin, and an unavailable marker that
// keeps a dead server out of the next polls.
type TrafficTransport struct {
	Remote Executor
	Target Target
	Cache  Store
}

// Fetch reads one URL and trims the body. A literal "null" body becomes empty,
// as the PHP client returns it.
func (t TrafficTransport) Fetch(ctx context.Context, url string) (string, error) {
	cache := t.cache()

	if stored, ok, _ := cache.Get(ctx, unavailableKey(t.Target.UUID)); ok && stored == "1" {
		return "", ErrTrafficUnavailable
	}
	if t.Target.Unreachable {
		return "", ErrServerUnreachable
	}

	command := "docker exec -i coolify-sentinel curl -sS --connect-timeout 3 --max-time 10 -H @- \"" + url + "\"" + authorizationHeredoc(t.Target.Token)

	callCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()

	output, err := t.Remote.Execute(callCtx, []string{command}, ExecOptions{MaxAttempts: 1})
	if err != nil {
		_ = cache.Put(ctx, unavailableKey(t.Target.UUID), "1", unavailableTTL)
		return "", err
	}

	return normalizeTrafficBody(output), nil
}

// FetchBatch curls every URL in one docker exec and splits the responses.
func (t TrafficTransport) FetchBatch(ctx context.Context, urls []string) ([]string, error) {
	cache := t.cache()

	if stored, ok, _ := cache.Get(ctx, unavailableKey(t.Target.UUID)); ok && stored == "1" {
		return nil, ErrTrafficUnavailable
	}
	if t.Target.Unreachable {
		return nil, ErrServerUnreachable
	}

	lines := make([]string, 0, len(urls))
	for _, url := range urls {
		lines = append(lines, "curl -s --connect-timeout 3 --max-time 10 -H @- \""+url+"\""+authorizationHeredoc(t.Target.Token)+"\nprintf '\\036'")
	}
	command := "docker exec -i coolify-sentinel sh -s <<'COOLIFY_SENTINEL_SCRIPT'\n" + strings.Join(lines, "\n") + "\nCOOLIFY_SENTINEL_SCRIPT"

	callCtx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()

	output, err := t.Remote.Execute(callCtx, []string{command}, ExecOptions{MaxAttempts: 1})
	if err != nil {
		_ = cache.Put(ctx, unavailableKey(t.Target.UUID), "1", unavailableTTL)
		return nil, err
	}

	responses := splitResponses(output, len(urls))
	for index := range responses {
		responses[index] = normalizeTrafficBody(responses[index])
	}

	return responses, nil
}

func (t TrafficTransport) cache() Store {
	if t.Cache != nil {
		return t.Cache
	}

	return DefaultStore
}

func unavailableKey(uuid string) string {
	return "traffic:unavailable:" + uuid
}

// authorizationHeredoc carries the Sentinel token on curl's stdin, so it is
// never a process argument that other users can read in /proc.
func authorizationHeredoc(token string) string {
	return " <<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer " + token + "\nCOOLIFY_SENTINEL_AUTH"
}

// splitResponses splits a batched output on 0x1E. The traffic batch prints the
// record separator after every response, so one empty trailing piece is
// expected. A different count means the batch failed as a whole, as the PHP
// prefetch treats it.
func splitResponses(output string, want int) []string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return make([]string, want)
	}
	parts := strings.Split(trimmed, "\x1e")
	if len(parts) == want+1 && strings.TrimSpace(parts[want]) == "" {
		parts = parts[:want]
	}
	if len(parts) != want {
		return make([]string, want)
	}

	return parts
}

// normalizeTrafficBody trims the body and maps a literal "null" to empty.
func normalizeTrafficBody(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "null" {
		return ""
	}

	return strings.ToValidUTF8(trimmed, "\uFFFD")
}

func hashKey(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

func md5Key(value string) string {
	sum := md5.Sum([]byte(value))

	return hex.EncodeToString(sum[:])
}

// query builds a query string in the order PHP's http_build_query emits. The
// colons of ISO-8601 timestamps stay unencoded, as Sentinel expects them.
func query(params [][2]string) string {
	if len(params) == 0 {
		return ""
	}

	parts := make([]string, 0, len(params))
	for _, param := range params {
		parts = append(parts, param[0]+"="+strings.ReplaceAll(urlQueryEscape(param[1]), "%3A", ":"))
	}

	return "?" + strings.Join(parts, "&")
}

func urlQueryEscape(value string) string {
	escaped := ""
	for _, char := range []byte(value) {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
			escaped += string(char)
		case char == '-', char == '_', char == '.', char == '~':
			escaped += string(char)
		case char == ' ':
			escaped += "+"
		default:
			escaped += "%" + strings.ToUpper(hex.EncodeToString([]byte{char}))
		}
	}

	return escaped
}

func buildURL(path string, params [][2]string) string {
	return apiBase + path + query(params)
}

// jsonObject decodes a JSON object. A JSON list or scalar is not an object.
func jsonObject(body string) (map[string]any, bool) {
	var value any
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return nil, false
	}
	object, ok := value.(map[string]any)

	return object, ok
}

// jsonArray decodes a JSON list.
func jsonArray(body string) ([]any, bool) {
	var value any
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return nil, false
	}
	list, ok := value.([]any)

	return list, ok
}

// digValue reads a nested object member like Laravel's data_get.
func digValue(value any, path ...string) any {
	current := value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = object[key]
		if !ok {
			return nil
		}
	}

	return current
}

// digPresent reports isset() of a nested member: present and not null.
func digPresent(value any, path ...string) bool {
	return digValue(value, path...) != nil
}

// number converts a JSON value the way PHP's (float) cast does.
func number(value any) (float64, bool) {
	switch value := value.(type) {
	case float64:
		return value, true
	case float32:
		return float64(value), true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case json.Number:
		parsed, err := value.Float64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return parsed, err == nil
	case bool:
		if value {
			return 1, true
		}
		return 0, true
	}

	return 0, false
}

func asFloat(value any) float64 {
	parsed, _ := number(value)

	return parsed
}

func asInt(value any) int64 {
	switch value := value.(type) {
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			return int64(parsed)
		}
		return 0
	case bool:
		if value {
			return 1
		}
		return 0
	}

	return int64(asFloat(value))
}

// roundTo mirrors PHP's round($value, $places): half away from zero.
func roundTo(value float64, places int) float64 {
	factor := math.Pow(10, float64(places))

	return math.Round(value*factor) / factor
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}

	return out
}

func sortedStrings(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)

	return out
}
