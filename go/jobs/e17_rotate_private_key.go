package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/audit"
	"app/internal/serveractions"
	"app/models"
)

// Key rotation results, as the PHP jobs store them in the rotation state.
const (
	KeyRotationMovedOldPending    = "moved_old_pending"
	KeyRotationMovedOldNotRemoved = "moved_old_not_removed"
	KeyRotationFailed             = "failed"
	KeyRotationOldKeyNotFound     = "old_key_not_found"
	KeyRotationUnreachable        = "unreachable"
	KeyRotationSkipped            = "skipped"
)

// keyRotationResultTTL is how long the UI can read the rotation state.
const keyRotationResultTTL = 24 * time.Hour

// KeyRotationState is the cached result of one rotation.
type KeyRotationState struct {
	Status          string                       `json:"status"`
	NewPrivateKeyID int64                        `json:"new_private_key_id,omitempty"`
	Error           string                       `json:"error,omitempty"`
	Servers         map[string]KeyRotationServer `json:"servers,omitempty"`
}

// KeyRotationServer is one server row of the rotation state.
type KeyRotationServer struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// RotatePrivateKeyCacheKey is RotatePrivateKeyJob::cacheKey().
func RotatePrivateKeyCacheKey(privateKey *models.PrivateKey) string {
	return "private-key-rotation:" + privateKey.UUID
}

// RotatePrivateKey moves every server that uses the old key to the new key. A
// server moves only after the new key logs in; a server that fails stays on the
// old key, so the rotation can run again.
type RotatePrivateKey struct {
	OldPrivateKeyID int64
	NewPrivateKeyID int64
	StartedByUserID *int64
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
}

// JobOptions matches the PHP job: one try, 30 minutes.
func (RotatePrivateKey) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 30 * time.Minute}
}

// Handle rotates the servers of the old key.
func (j RotatePrivateKey) Handle(ctx context.Context) error {
	oldKeyValue, err := model.Find[models.PrivateKey](ctx, j.OldPrivateKeyID)
	if err != nil {
		return nil
	}
	oldKey := &oldKeyValue
	newKeyValue, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", oldKey.TeamID).
		Find(ctx, j.NewPrivateKeyID)
	if err != nil {
		j.store(ctx, oldKey, KeyRotationState{Status: KeyRotationFailed, Error: "The new key does not exist anymore."})

		return nil
	}

	newKey := &newKeyValue
	state := j.load(ctx, oldKey)
	state.Status = "running"
	state.NewPrivateKeyID = newKey.ID
	state.Servers = map[string]KeyRotationServer{}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", oldKey.TeamID).
		WhereEq("private_key_id", oldKey.ID).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the servers of key %d: %w", oldKey.ID, err)
	}

	for index := range servers {
		server := &servers[index]
		result := j.rotateServer(ctx, server, oldKey, newKey)
		state.Servers[server.UUID] = KeyRotationServer{Name: server.Name, Status: result.Status, Message: result.Message}
		j.store(ctx, oldKey, state)

		level := "warning"
		if result.Status == "moved" || result.Status == KeyRotationMovedOldPending {
			level = "info"
		}
		audit.Log(ctx, "system.server.ssh_key_rotated", map[string]any{
			"team_id":              oldKey.TeamID,
			"server_uuid":          server.UUID,
			"server_name":          server.Name,
			"old_private_key_uuid": oldKey.UUID,
			"new_private_key_uuid": newKey.UUID,
			"result":               result.Status,
		}, level)
	}

	state.Status = "finished"
	j.store(ctx, oldKey, state)

	counts := map[string]int{}
	unfinished := false
	for _, server := range state.Servers {
		counts[server.Status]++
		if server.Status != "moved" && server.Status != KeyRotationMovedOldPending {
			unfinished = true
		}
	}
	level := "info"
	if unfinished {
		level = "warning"
	}
	audit.Log(ctx, "system.private_key.rotated", map[string]any{
		"team_id":              oldKey.TeamID,
		"private_key_uuid":     oldKey.UUID,
		"private_key_name":     oldKey.Name,
		"new_private_key_uuid": newKey.UUID,
		"started_by_user_id":   j.StartedByUserID,
		"servers":              counts,
	}, level)

	return nil
}

// rotateServer moves one server and returns its result.
func (j RotatePrivateKey) rotateServer(ctx context.Context, server *models.Server, oldKey, newKey *models.PrivateKey) KeyRotationServer {
	if server.IsTransferredAway() {
		return KeyRotationServer{Status: KeyRotationSkipped, Message: "Another Coolify instance manages this server now."}
	}
	if !serveractions.CanRunOn(server) {
		return KeyRotationServer{Status: KeyRotationUnreachable, Message: "The server is disabled or has no IP address."}
	}

	oldBody, err := oldKey.PublicKeyBody()
	if err != nil {
		return KeyRotationServer{Status: KeyRotationFailed, Message: "The old key cannot be read."}
	}
	newLine, err := newKey.AuthorizedKeysLine(e17InstanceID(ctx))
	if err != nil {
		return KeyRotationServer{Status: KeyRotationFailed, Message: "The new key cannot be read."}
	}

	exec, err := j.executorFor(server)
	if err != nil {
		return KeyRotationServer{Status: KeyRotationUnreachable, Message: "Could not connect: " + err.Error()}
	}
	if err := serveractions.Add(ctx, exec, server, serveractions.AddOptions{AuthorizedKeysLine: newLine, OldPublicKeyBody: oldBody}); err != nil {
		if strings.Contains(err.Error(), "The old key is not in ~/.ssh/authorized_keys") {
			return KeyRotationServer{Status: KeyRotationOldKeyNotFound, Message: "The old key is not in ~/.ssh/authorized_keys of the SSH user, so Coolify cannot replace it there. Add the new key on the server yourself."}
		}
		if strings.Contains(err.Error(), "Could not resolve hostname") || strings.Contains(err.Error(), "Connection refused") || strings.Contains(err.Error(), "Permission denied") {
			return KeyRotationServer{Status: KeyRotationUnreachable, Message: "Could not connect: " + RotatePrivateKeyErrorWithoutHost(server, err)}
		}

		return KeyRotationServer{Status: KeyRotationFailed, Message: "Could not add the new key: " + RotatePrivateKeyErrorWithoutHost(server, err)}
	}

	probe := *server
	probe.PrivateKeyID = newKey.ID
	probe.PrivateKey = newKey
	probeExec, probeErr := j.executorFor(&probe)
	if probeErr != nil {
		newBody, _ := newKey.PublicKeyBody()
		_ = serveractions.UndoAdd(ctx, exec, server, serveractions.UndoAddOptions{AuthorizedKeysLine: newLine, OldPublicKeyBody: oldBody, UsedOnSameHost: serveractions.UsedOnSameHost(ctx, server, newBody, &newKey.ID)})

		return KeyRotationServer{Status: KeyRotationFailed, Message: "The new key could not log in. Check the AuthorizedKeysFile setting of sshd."}
	}
	if _, probeErr = probeExec.Execute(ctx, []string{"ls /"}, serveractions.ExecOptions{DisableMultiplexing: true, MaxAttempts: 1}); probeErr != nil {
		newBody, _ := newKey.PublicKeyBody()
		_ = serveractions.UndoAdd(ctx, exec, server, serveractions.UndoAddOptions{AuthorizedKeysLine: newLine, OldPublicKeyBody: oldBody, UsedOnSameHost: serveractions.UsedOnSameHost(ctx, server, newBody, &newKey.ID)})

		return KeyRotationServer{Status: KeyRotationFailed, Message: "The new key could not log in. Check the AuthorizedKeysFile setting of sshd."}
	}

	if err := models.F14Update(ctx, server, db.Values{"private_key_id": newKey.ID}); err != nil {
		return KeyRotationServer{Status: KeyRotationFailed, Message: "The new key works, but the server settings could not be saved."}
	}

	delay := RemoveRotatedAuthorizedKeyDelay(server)
	if _, err := queue.Delay(time.Duration(delay)*time.Second).Dispatch(ctx, RemoveRotatedAuthorizedKey{
		ServerID:          server.ID,
		OldPrivateKeyID:   oldKey.ID,
		OldPrivateKeyUUID: oldKey.UUID,
		OldPublicKeyBody:  oldBody,
	}); err != nil {
		slog.WarnContext(ctx, "could not queue the old key removal", "server_id", server.ID, "error", err)
	}

	return KeyRotationServer{
		Status:  KeyRotationMovedOldPending,
		Message: "Moved to the new key. The old key is removed from the server in " + e17HumanDelay(delay) + ", when jobs that started before the rotation have finished.",
	}
}

func (j RotatePrivateKey) executorFor(server *models.Server) (serveractions.Executor, error) {
	if j.Exec != nil {
		return j.Exec, nil
	}

	return e17ExecutorFor(server)
}

func (j RotatePrivateKey) load(ctx context.Context, key *models.PrivateKey) KeyRotationState {
	state, ok, err := cache.Get[KeyRotationState](ctx, RotatePrivateKeyCacheKey(key))
	if err != nil || !ok {
		return KeyRotationState{}
	}

	return state
}

func e17InstanceID(context.Context) string {
	if id := os.Getenv("APP_ID"); id != "" {
		return id
	}
	if url := os.Getenv("APP_URL"); url != "" {
		return url
	}

	return "http://localhost"
}

func (j RotatePrivateKey) store(ctx context.Context, key *models.PrivateKey, state KeyRotationState) {
	if err := cache.Put(ctx, RotatePrivateKeyCacheKey(key), state, keyRotationResultTTL); err != nil {
		slog.WarnContext(ctx, "could not store the key rotation state", "private_key", key.UUID, "error", err)
	}
}

// RotatePrivateKeyErrorWithoutHost removes the address from an SSH error,
// because the UI shows server names only.
func RotatePrivateKeyErrorWithoutHost(server *models.Server, err error) string {
	message := strings.ReplaceAll(err.Error(), server.IP, "the server")
	message = regexpSSHErrorPrefix.ReplaceAllString(message, "")

	return strings.TrimSpace(message)
}

// RemoveRotatedAuthorizedKey removes the old key from a server some time after
// a rotation moved the server to the new key, so deployments that started
// before the rotation can finish.
type RemoveRotatedAuthorizedKey struct {
	ServerID          int64
	OldPrivateKeyID   int64
	OldPrivateKeyUUID string
	OldPublicKeyBody  string
}

// JobOptions matches the PHP job: three tries with a backoff, five minutes.
func (RemoveRotatedAuthorizedKey) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 3, Timeout: 5 * time.Minute, Backoff: []time.Duration{5 * time.Minute, 30 * time.Minute}}
}

// Handle removes the old key when the server no longer uses it.
func (j RemoveRotatedAuthorizedKey) Handle(ctx context.Context) error {
	serverValue, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		return nil
	}
	server := &serverValue
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return err
	}
	if j.serverUsesOldKey(ctx, server) {
		j.report(ctx, server, KeyRotationMovedOldNotRemoved, "The old key stays on the server, because the server uses it again.")

		return nil
	}
	if !serveractions.CanRunOn(server) {
		j.report(ctx, server, KeyRotationMovedOldNotRemoved, "The old key stays on the server, because Coolify does not run commands on it.")

		return nil
	}
	exec, err := e17ExecutorFor(server)
	if err != nil {
		j.report(ctx, server, KeyRotationMovedOldNotRemoved, "The old key was not removed: "+err.Error())

		return nil
	}
	usedOnSameHost := serveractions.UsedOnSameHost(ctx, server, j.OldPublicKeyBody, &j.OldPrivateKeyID)
	if err := serveractions.RemovePublicKey(ctx, exec, server, j.OldPublicKeyBody, usedOnSameHost); err != nil {
		j.report(ctx, server, KeyRotationMovedOldNotRemoved, "The old key was not removed: "+RotatePrivateKeyErrorWithoutHost(server, err))

		return nil
	}
	if usedOnSameHost {
		j.report(ctx, server, KeyRotationMovedOldNotRemoved, "The old key stays on the server, because another server for this host uses it.")

		return nil
	}
	j.report(ctx, server, "moved", "Moved to the new key. The old key was removed.")

	return nil
}

// serverUsesOldKey reports whether the server's current key is still the old
// one, by id or by fingerprint.
func (j RemoveRotatedAuthorizedKey) serverUsesOldKey(ctx context.Context, server *models.Server) bool {
	if server.PrivateKeyID == j.OldPrivateKeyID {
		return true
	}
	if server.PrivateKey == nil {
		return false
	}
	oldFingerprint := serveractions.Fingerprint(j.OldPublicKeyBody)
	if oldFingerprint == "" {
		return false
	}
	current := ""
	if server.PrivateKey.Fingerprint != nil {
		current = *server.PrivateKey.Fingerprint
	} else if server.PrivateKey.PrivateKey != nil {
		current, _ = models.GenerateFingerprint(server.PrivateKey.PrivateKey.Value)
	}

	return current == oldFingerprint
}

// report audits the result and updates the rotation state while the rotation
// still waits for this job.
func (j RemoveRotatedAuthorizedKey) report(ctx context.Context, server *models.Server, status, message string) {
	level := "warning"
	if status == "moved" {
		level = "info"
	}
	audit.Log(ctx, "system.server.ssh_key_old_removed", map[string]any{
		"team_id":              server.TeamID,
		"server_uuid":          server.UUID,
		"server_name":          server.Name,
		"old_private_key_uuid": j.OldPrivateKeyUUID,
		"result":               status,
	}, level)

	key := &models.PrivateKey{UUID: j.OldPrivateKeyUUID}
	state, ok, err := cache.Get[KeyRotationState](ctx, RotatePrivateKeyCacheKey(key))
	if err != nil || !ok {
		return
	}
	current, exists := state.Servers[server.UUID]
	if !exists || current.Status != KeyRotationMovedOldPending {
		return
	}
	current.Status = status
	current.Message = message
	state.Servers[server.UUID] = current
	if err := cache.Put(ctx, RotatePrivateKeyCacheKey(key), state, keyRotationResultTTL); err != nil {
		slog.WarnContext(ctx, "could not store the key rotation state", "private_key", key.UUID, "error", err)
	}
}

// RemoveRotatedAuthorizedKeyDelay is RemoveRotatedAuthorizedKeyJob::delaySeconds().
func RemoveRotatedAuthorizedKeyDelay(server *models.Server) int {
	timeout := int32(0)
	if server.Settings != nil {
		timeout = server.Settings.DynamicTimeout
	}
	delay := int(timeout) + 300
	if delay < 3600 {
		delay = 3600
	}

	return delay
}

// e17HumanDelay renders the wait of the rotation message with two parts, like
// CarbonInterval::forHumans(['parts' => 2]).
func e17HumanDelay(seconds int) string {
	parts := []string{}
	days := seconds / 86400
	seconds %= 86400
	hours := seconds / 3600
	seconds %= 3600
	minutes := seconds / 60
	seconds %= 60
	appendPart := func(value int, singular, plural string) {
		if value == 0 || len(parts) == 2 {
			return
		}
		name := plural
		if value == 1 {
			name = singular
		}
		parts = append(parts, fmt.Sprintf("%d %s", value, name))
	}
	appendPart(days, "day", "days")
	appendPart(hours, "hour", "hours")
	appendPart(minutes, "minute", "minutes")
	appendPart(seconds, "second", "seconds")
	if len(parts) == 0 {
		return "0 seconds"
	}

	return strings.Join(parts, " ")
}

var regexpSSHErrorPrefix = regexp.MustCompile(`(?i)^ssh: connect to host the server port \d+:\s*`)
