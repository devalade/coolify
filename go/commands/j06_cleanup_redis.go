package commands

// J-06: CleanupRedis is the Go port of cleanup:redis. It removes the Horizon
// bookkeeping and finished job hashes that nothing reads again, and can mark
// the jobs of dead workers as failed. It only touches keys under the Horizon
// prefix, so the Go queue and the cache keep their own keys.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/redis"
	"go.laravel.com/str"

	laravelconfig "go.laravel.com/config"
)

// j06HorizonTimestamp matches the ten-digit timestamp in a Horizon key.
var j06HorizonTimestamp = regexp.MustCompile(`(\d{10})`)

// j06HorizonQueueKey matches a queue key of Horizon.
var j06HorizonQueueKey = regexp.MustCompile(`queues?[:\-]`)

// j06HorizonQueueSuffix is the suffix a queue key may carry.
var j06HorizonQueueSuffix = regexp.MustCompile(`[:\-](pending|reserved|delayed|processing)$`)

// j06HorizonQueueTail is the numeric suffix a queue key may carry.
var j06HorizonQueueTail = regexp.MustCompile(`[:\-]\d+$`)

// j06HorizonJobKeys are the Horizon bookkeeping keys the cleanup deletes.
var j06HorizonJobKeys = []string{
	"recent_jobs", "failed_jobs", "completed_jobs", "job_classes",
	"queues", "processes", "supervisors", "metrics", "workload",
}

// CleanupRedis removes the finished Horizon data and the jobs of dead workers.
type CleanupRedis struct {
	DryRun          bool
	SkipOverlapping bool
	ClearLocks      bool
	Restart         bool
}

func (*CleanupRedis) Name() string { return "cleanup:redis" }

func (*CleanupRedis) Description() string {
	return "Cleanup Redis (Horizon jobs, metrics, overlapping queues, cache locks, and related data)"
}

func (c *CleanupRedis) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.DryRun, "dry-run", false, "Show what would be deleted without actually deleting")
	flags.BoolVar(&c.SkipOverlapping, "skip-overlapping", false, "Skip overlapping queue cleanup")
	flags.BoolVar(&c.ClearLocks, "clear-locks", false, "Clear stale WithoutOverlapping locks")
	flags.BoolVar(&c.Restart, "restart", false, "Aggressive cleanup mode for a system restart (marks all processing jobs as failed)")
}

func (c *CleanupRedis) Run(ctx context.Context, con *console.Console) error {
	client := redis.From(ctx)
	prefix := j06HorizonPrefix()

	keys, err := j06ScanKeys(ctx, client, prefix+"*")
	if err != nil {
		return err
	}

	deleted := 0
	for _, key := range keys {
		short := strings.TrimPrefix(key, prefix)

		kind, err := client.Type(ctx, key).Result()
		if err != nil {
			return fmt.Errorf("read the type of %s: %w", key, err)
		}

		if kind == "hash" {
			remove, err := c.deleteFinishedJob(ctx, client, key)
			if err != nil {
				return err
			}
			if remove {
				deleted++
			}

			continue
		}

		remove, err := c.deleteHorizonKey(ctx, client, key, short)
		if err != nil {
			return err
		}
		if remove {
			deleted++
		}
	}

	if !c.SkipOverlapping {
		cleaned, err := c.cleanupOverlappingQueues(ctx, client, prefix)
		if err != nil {
			return err
		}
		deleted += cleaned
	}

	if c.ClearLocks {
		cleaned, err := c.cleanupCacheLocks(ctx, con)
		if err != nil {
			return err
		}
		deleted += cleaned
	}

	if c.Restart || c.ClearLocks {
		cleaned, err := c.cleanupStuckJobs(ctx, client, prefix, con)
		if err != nil {
			return err
		}
		deleted += cleaned
	}

	if c.DryRun {
		con.Infof("Redis cleanup: would delete %d items", deleted)
	} else {
		con.Infof("Redis cleanup: deleted %d items", deleted)
	}

	return nil
}

// deleteFinishedJob removes a finished job hash. A job that still runs stays,
// so a cleanup never interrupts work.
func (c *CleanupRedis) deleteFinishedJob(ctx context.Context, client redis.Client, key string) (bool, error) {
	data, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		return false, fmt.Errorf("read the job %s: %w", key, err)
	}

	status := data["status"]
	if status != "completed" && status != "failed" {
		return false, nil
	}
	if !c.DryRun {
		if err := client.Del(ctx, key).Err(); err != nil {
			return false, fmt.Errorf("delete the job %s: %w", key, err)
		}
	}

	return true, nil
}

// deleteHorizonKey removes a bookkeeping key of Horizon, or data older than a
// week.
func (c *CleanupRedis) deleteHorizonKey(ctx context.Context, client redis.Client, key, short string) (bool, error) {
	for _, marker := range j06HorizonJobKeys {
		if !strings.Contains(short, marker) {
			continue
		}
		if !c.DryRun {
			if err := client.Del(ctx, key).Err(); err != nil {
				return false, fmt.Errorf("delete the Horizon key %s: %w", key, err)
			}
		}

		return true, nil
	}

	match := j06HorizonTimestamp.FindStringSubmatch(short)
	if match == nil {
		return false, nil
	}
	timestamp, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return false, nil
	}
	if timestamp >= time.Now().AddDate(0, 0, -7).Unix() {
		return false, nil
	}

	if !c.DryRun {
		if err := client.Del(ctx, key).Err(); err != nil {
			return false, fmt.Errorf("delete the old Horizon key %s: %w", key, err)
		}
	}

	return true, nil
}

// cleanupOverlappingQueues deletes the empty duplicate queue keys of a group
// and the repeated entries of a list.
func (c *CleanupRedis) cleanupOverlappingQueues(ctx context.Context, client redis.Client, prefix string) (int, error) {
	keys, err := j06ScanKeys(ctx, client, prefix+"*")
	if err != nil {
		return 0, err
	}

	groups := map[string][]string{}
	order := []string{}
	for _, key := range keys {
		short := strings.TrimPrefix(key, prefix)
		if !j06HorizonQueueKey.MatchString(short) {
			continue
		}

		base := j06HorizonQueueTail.ReplaceAllString(short, "")
		base = j06HorizonQueueSuffix.ReplaceAllString(base, "")
		if _, ok := groups[base]; !ok {
			order = append(order, base)
		}
		groups[base] = append(groups[base], key)
	}

	cleaned := 0
	for _, base := range order {
		group := groups[base]
		if len(group) > 1 {
			count, err := c.deduplicateQueueGroup(ctx, client, group)
			if err != nil {
				return cleaned, err
			}
			cleaned += count
		}
		for _, key := range group {
			count, err := c.deduplicateQueueContents(ctx, client, key)
			if err != nil {
				return cleaned, err
			}
			cleaned += count
		}
	}

	return cleaned, nil
}

// deduplicateQueueGroup keeps one key of a group and deletes the empty ones.
func (c *CleanupRedis) deduplicateQueueGroup(ctx context.Context, client redis.Client, keys []string) (int, error) {
	sorted := append([]string(nil), keys...)

	j06SortPreferredQueueKey(sorted)

	cleaned := 0
	for _, key := range sorted[1:] {
		kind, err := client.Type(ctx, key).Result()
		if err != nil {
			return cleaned, fmt.Errorf("read the type of %s: %w", key, err)
		}

		var size int64
		switch kind {
		case "list":
			size, err = client.LLen(ctx, key).Result()
		case "set":
			size, err = client.SCard(ctx, key).Result()
		case "zset":
			size, err = client.ZCard(ctx, key).Result()
		default:
			continue
		}
		if err != nil {
			return cleaned, fmt.Errorf("count the entries of %s: %w", key, err)
		}
		if size != 0 {
			continue
		}

		if !c.DryRun {
			if err := client.Del(ctx, key).Err(); err != nil {
				return cleaned, fmt.Errorf("delete the empty queue %s: %w", key, err)
			}
		}
		cleaned++
	}

	return cleaned, nil
}

// j06SortPreferredQueueKey sorts a group so the key to keep comes first: a key
// without a timestamp, then the newest timestamp, then the name.
func j06SortPreferredQueueKey(keys []string) {
	// Insertion sort by the preference, so the stable order stays readable.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && j06QueueKeyAfter(keys[j-1], keys[j]); j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
}

// j06QueueKeyAfter reports whether b is preferred over a.
func j06QueueKeyAfter(a, b string) bool {
	aMatch := j06HorizonTimestamp.FindStringSubmatch(a)
	bMatch := j06HorizonTimestamp.FindStringSubmatch(b)
	switch {
	case aMatch != nil && bMatch == nil:
		return true
	case aMatch == nil && bMatch != nil:
		return false
	case aMatch != nil && bMatch != nil:
		aStamp, _ := strconv.ParseInt(aMatch[1], 10, 64)
		bStamp, _ := strconv.ParseInt(bMatch[1], 10, 64)

		return bStamp > aStamp
	default:
		return strings.Compare(a, b) > 0
	}
}

// deduplicateQueueContents removes the repeated entries of a list.
func (c *CleanupRedis) deduplicateQueueContents(ctx context.Context, client redis.Client, key string) (int, error) {
	kind, err := client.Type(ctx, key).Result()
	if err != nil {
		return 0, fmt.Errorf("read the type of %s: %w", key, err)
	}
	if kind != "list" {
		return 0, nil
	}

	length, err := client.LLen(ctx, key).Result()
	if err != nil {
		return 0, fmt.Errorf("count the entries of %s: %w", key, err)
	}
	if length <= 1 {
		return 0, nil
	}

	items, err := client.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		return 0, fmt.Errorf("read the entries of %s: %w", key, err)
	}

	seen := make(map[string]bool, len(items))
	unique := make([]string, 0, len(items))
	for _, item := range items {
		if seen[item] {
			continue
		}
		seen[item] = true
		unique = append(unique, item)
	}
	duplicates := len(items) - len(unique)
	if duplicates == 0 {
		return 0, nil
	}

	if !c.DryRun {
		if err := client.Del(ctx, key).Err(); err != nil {
			return 0, fmt.Errorf("clear the queue %s: %w", key, err)
		}
		for index := len(unique) - 1; index >= 0; index-- {
			if err := client.LPush(ctx, key, unique[index]).Err(); err != nil {
				return 0, fmt.Errorf("rewrite the queue %s: %w", key, err)
			}
		}
	}

	return duplicates, nil
}

// cleanupCacheLocks deletes the locks that never expire, which a killed worker
// leaves behind.
func (c *CleanupRedis) cleanupCacheLocks(ctx context.Context, con *console.Console) (int, error) {
	connection := laravelconfig.From(ctx).Cache.RedisLockConnection
	if connection == "" {
		connection = "default"
	}

	client, err := redis.Manager(ctx).Client(connection)
	if err != nil {
		return 0, fmt.Errorf("open the Redis lock connection %s: %w", connection, err)
	}

	keys, err := j06ScanKeys(ctx, client, "*")
	if err != nil {
		return 0, err
	}

	cleaned := 0
	for _, key := range keys {
		if !strings.Contains(strings.ToLower(key), "overlap") {
			continue
		}

		ttl, err := client.TTL(ctx, key).Result()
		if err != nil {
			return cleaned, fmt.Errorf("read the TTL of %s: %w", key, err)
		}
		// -1 means the key exists without an expiration: a stale lock.
		if ttl != -1 {
			continue
		}

		if c.DryRun {
			con.Warnf("  Would delete STALE lock (no expiration): %s", key)
		} else if err := client.Del(ctx, key).Err(); err != nil {
			return cleaned, fmt.Errorf("delete the stale lock %s: %w", key, err)
		}
		cleaned++
	}

	return cleaned, nil
}

// cleanupStuckJobs marks the jobs of dead workers as failed. A restart fails
// every job that still runs; otherwise only a job over twelve hours is failed,
// and the long deployments and backups are left alone.
func (c *CleanupRedis) cleanupStuckJobs(ctx context.Context, client redis.Client, prefix string, con *console.Console) (int, error) {
	keys, err := j06ScanKeys(ctx, client, prefix+"*")
	if err != nil {
		return 0, err
	}

	cleaned := 0
	now := time.Now()
	for _, key := range keys {
		kind, err := client.Type(ctx, key).Result()
		if err != nil {
			return cleaned, fmt.Errorf("read the type of %s: %w", key, err)
		}
		if kind != "hash" {
			continue
		}

		data, err := client.HGetAll(ctx, key).Result()
		if err != nil {
			return cleaned, fmt.Errorf("read the job %s: %w", key, err)
		}
		status := data["status"]
		if status != "processing" && status != "reserved" {
			continue
		}

		reservedAt, _ := strconv.ParseInt(data["reserved_at"], 10, 64)
		createdAt, _ := strconv.ParseInt(data["created_at"], 10, 64)
		startedAt := reservedAt
		if startedAt == 0 {
			startedAt = createdAt
		}
		if startedAt == 0 {
			continue
		}
		processing := now.Unix() - startedAt

		jobClass := "Unknown"
		var payload map[string]any
		if err := json.Unmarshal([]byte(data["payload"]), &payload); err == nil {
			if displayName, ok := payload["displayName"].(string); ok {
				jobClass = displayName
			}
		}

		reason := ""
		if c.Restart {
			reason = "System restart - all workers terminated"
		} else if strings.Contains(jobClass, "ApplicationDeploymentJob") || strings.Contains(jobClass, "DatabaseBackupJob") {
			continue
		} else if processing > 43200 {
			reason = "Processing for more than 12 hours"
		}
		if reason == "" {
			continue
		}

		if c.DryRun {
			con.Warnf("  Would mark as FAILED: %s (processing for %.1f min) - %s", jobClass, float64(processing)/60, reason)
		} else {
			if err := client.HSet(ctx, key,
				"status", "failed",
				"failed_at", now.Unix(),
				"exception", "Job cleaned up by cleanup:redis - "+reason,
			).Err(); err != nil {
				return cleaned, fmt.Errorf("fail the job %s: %w", key, err)
			}
		}
		cleaned++
	}

	return cleaned, nil
}

// j06ScanKeys returns every key that matches the pattern.
func j06ScanKeys(ctx context.Context, client redis.Client, pattern string) ([]string, error) {
	keys := []string{}
	var cursor uint64
	for {
		batch, next, err := client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, fmt.Errorf("scan the Redis keys: %w", err)
		}
		keys = append(keys, batch...)
		cursor = next
		if cursor == 0 {
			return keys, nil
		}
	}
}

// j06HorizonPrefix is the Redis prefix plus the Horizon prefix of the PHP
// application.
func j06HorizonPrefix() string {
	env := laravelconfig.ReadEnv(laravelconfig.Root())
	app := str.SlugWith(env.String("APP_NAME", "laravel"), "_")

	return env.String("REDIS_PREFIX", app+"_database_") +
		env.String("HORIZON_PREFIX", app+"_horizon:")
}
