package jobs

// J-03: CleanupUnusedSshKeys is the Go port of CleanupUnusedSshKeys. Every
// server gets a private key file at ssh_key@<uuid>; the job removes the files
// of keys that no record uses, unless the key is rotating or the file is new.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/internal/ssh"
)

// j03SshKeyFile is the name of a key file on the ssh-keys disk.
var j03SshKeyFile = regexp.MustCompile(`\Assh_key@([a-zA-Z0-9_-]+)\z`)

// j03PrivateKeyRef is the metadata of a key. The cleanup never reads the key
// material itself.
type j03PrivateKeyRef struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
}

// CleanupUnusedSshKeys removes the key files that nothing references.
type CleanupUnusedSshKeys struct {
	// KeysDir is the ssh-keys disk root. Empty uses ssh.DefaultKeysDir.
	KeysDir string
	// Now is the clock. Nil uses the job clock.
	Now func() time.Time `json:"-"`
}

// JobOptions matches the PHP command entry: one try in the maintenance queue.
func (CleanupUnusedSshKeys) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: 5 * time.Minute}
}

// Handle removes the unused key files. A file that another process holds the
// lock of is skipped, so a writer never loses the file it is creating.
func (j CleanupUnusedSshKeys) Handle(ctx context.Context) error {
	keys, err := db.Select[j03PrivateKeyRef](ctx, "select id, uuid from private_keys")
	if err != nil {
		return fmt.Errorf("list the private keys: %w", err)
	}

	byUUID := make(map[string]j03PrivateKeyRef, len(keys))
	cacheKeys := make([]string, 0, len(keys))
	for _, key := range keys {
		byUUID[key.UUID] = key
		cacheKeys = append(cacheKeys, j03KeyRotationCacheKey(key.UUID))
	}

	rotationStates := map[string]KeyRotationState{}
	if len(cacheKeys) > 0 {
		rotationStates, err = cache.Many[KeyRotationState](ctx, cacheKeys...)
		if err != nil {
			return fmt.Errorf("read the key rotation states: %w", err)
		}
	}
	rotating := map[int64]bool{}
	for _, key := range keys {
		state, ok := rotationStates[j03KeyRotationCacheKey(key.UUID)]
		if !ok {
			continue
		}
		if state.Status == "queued" || state.Status == "running" {
			rotating[key.ID] = true
			if state.NewPrivateKeyID != 0 {
				rotating[state.NewPrivateKeyID] = true
			}
		}
	}

	inUse, err := j03KeyIDsInUse(ctx)
	if err != nil {
		return err
	}

	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	directory := j.KeysDir
	if directory == "" {
		directory = ssh.DefaultKeysDir
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		return fmt.Errorf("read the key directory %s: %w", directory, err)
	}

	cutoff := now().Add(-24 * time.Hour)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := j03SshKeyFile.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = lock.Close()

			continue
		}
		info, statErr := os.Stat(path)
		skip := statErr != nil || !info.ModTime().Before(cutoff)
		key := byUUID[match[1]]
		if !skip && key.ID != 0 && (rotating[key.ID] || inUse[key.ID]) {
			skip = true
		}
		if !skip {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				slog.WarnContext(ctx, "could not remove an unused SSH key file", "file", entry.Name(), "error", err)
			}
		}
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}

	return nil
}

// j03KeyRotationCacheKey is RotatePrivateKeyJob::cacheKey() for a key uuid.
func j03KeyRotationCacheKey(uuid string) string {
	return "private-key-rotation:" + uuid
}

// j03KeyIDsInUse are the ids of the keys that a server or a git source uses.
func j03KeyIDsInUse(ctx context.Context) (map[int64]bool, error) {
	inUse := map[int64]bool{}

	for _, table := range []string{"servers", "applications", "github_apps", "gitlab_apps", "gitea_apps"} {
		ids, err := j03DistinctKeyIDs(ctx, table)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			inUse[id] = true
		}
	}

	return inUse, nil
}

// j03DistinctKeyIDs are the private_key_id values that a table holds. The
// table name is one of the fixed names above.
func j03DistinctKeyIDs(ctx context.Context, table string) ([]int64, error) {
	ids, err := db.Select[int64](ctx, "select distinct private_key_id from "+table+" where private_key_id is not null")
	if err != nil {
		return nil, fmt.Errorf("list the used keys of %s: %w", table, err)
	}

	return ids, nil
}
