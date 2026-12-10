package servertransfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/secretmanagers"
	"app/internal/serverops"
	"app/models"
)

const (
	// ImportTimeoutSeconds is the time the target gets for one import request.
	ImportTimeoutSeconds = 300
	// StatusProbeAttempts and StatusProbeIntervalSeconds are how often and how
	// long to ask the target for the result after the import request failed.
	StatusProbeAttempts         = 20
	StatusProbeIntervalSeconds  = 15
	StatusRequestTimeoutSeconds = 15
	CheckTimeoutSeconds         = 15
	// MigrationTimeoutSeconds must cover the import request and every probe,
	// plus the export, so the worker does not stop the job after the target
	// took the server.
	MigrationTimeoutSeconds = 1500
	// TransferBackTokenSeconds is the lifetime of the token a transfer back
	// gives the other instance: the job timeout plus time in the queue.
	TransferBackTokenSeconds = 3600
	// StaleMigrationSeconds is longer than the job timeout, so a running state
	// older than this one is stale.
	StaleMigrationSeconds = 1800
	// MaxLogEntries is how many of the latest log lines the UI shows.
	MaxLogEntries = 100
)

// BundleExporter writes the bundle of a server transfer. The exporter of E-20b
// satisfies it.
type BundleExporter interface {
	Export(ctx context.Context, serverID int64) (map[string]any, error)
}

// TransferMarker takes management of a server on this instance. The claimer of
// E-20e satisfies it. A package sets DefaultTransferMarker before a transfer
// job runs, so this task does not depend on the file that declares the
// claimer.
type TransferMarker interface {
	MarkTransferred(ctx context.Context, server *models.Server, exportID *string, targetInstanceURL *string) (map[string]any, error)
}

// DefaultTransferMarker is the claimer that a transfer job uses when its own
// marker is nil. E-20e sets it from its own file.
var DefaultTransferMarker TransferMarker

// MigratorOptions carries the collaborators of one migrator.
type MigratorOptions struct {
	Exporter BundleExporter
	Marker   TransferMarker
	// Exec is the SSH transport of the prechecks. Nil reports the connection
	// as unknown.
	Exec serverops.Executor
	// HTTPClient replaces the outbound client. A nil client fails a public
	// target, because the migrator pins the resolved address.
	HTTPClient *http.Client
	// ResolveHost resolves the target host during validation. Nil uses the
	// system resolver.
	ResolveHost secretmanagers.Resolver
	// Now fixes the clock. Nil uses time.Now.
	Now func() time.Time
	// CoolifyVersion is config('constants.coolify.version').
	CoolifyVersion string
	// Sleep waits between status probes. Nil waits on the context.
	Sleep func(context.Context, time.Duration) error
}

// Migrator is the source side of a server transfer: it runs the prechecks,
// exports, imports on the target, claims, and records the progress in
// server_metadata.migration.
type Migrator struct {
	opts MigratorOptions

	// missingSystemSources is the last answer of the target check.
	missingSystemSources map[string][]string
}

// NewMigrator returns a migrator with the given options.
func NewMigrator(options MigratorOptions) *Migrator {
	return &Migrator{opts: options}
}

func (m *Migrator) now() time.Time {
	if m.opts.Now != nil {
		return m.opts.Now()
	}

	return time.Now()
}

func (m *Migrator) resolveHost() secretmanagers.Resolver {
	if m.opts.ResolveHost != nil {
		return m.opts.ResolveHost
	}

	return secretmanagers.SystemResolver
}

func (m *Migrator) sleep(ctx context.Context, duration time.Duration) error {
	if m.opts.Sleep != nil {
		return m.opts.Sleep(ctx, duration)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(duration):
		return nil
	}
}

func (m *Migrator) coolifyVersion() string {
	if m.opts.CoolifyVersion != "" {
		return m.opts.CoolifyVersion
	}

	return os.Getenv("COOLIFY_VERSION")
}

func (m *Migrator) marker() TransferMarker {
	if m.opts.Marker != nil {
		return m.opts.Marker
	}

	return DefaultTransferMarker
}

// StartResult is the queued transfer that Start leaves. The caller dispatches
// it, because the internal package cannot import the jobs package.
type StartResult struct {
	ServerID    int64
	TargetURL   string
	TargetToken string
	StartedAt   string
}

// MigrationResult is the outcome of a completed migrate().
type MigrationResult struct {
	ServerUUID      string         `json:"server_uuid"`
	ExportID        *string        `json:"export_id"`
	TargetURL       string         `json:"target_url"`
	Import          map[string]any `json:"import"`
	Complete        map[string]any `json:"complete"`
	Warnings        []string       `json:"warnings"`
	Checklist       []string       `json:"checklist"`
	TargetServerURL *string        `json:"target_server_url"`
	Message         string         `json:"message"`
}

// e20dCheck is one line of the precheck report.
type e20dCheck struct {
	Label   string
	OK      *bool
	Message *string
	At      string
}

func (m *Migrator) check(label string, ok *bool, message *string) e20dCheck {
	return e20dCheck{Label: label, OK: ok, Message: message, At: m.now().Format(e20dISOLayout)}
}

func e20dBool(value bool) *bool { return &value }

func e20dString(value string) *string { return &value }

// e20dISOLayout is PHP's now()->toIso8601String() for a UTC clock.
const e20dISOLayout = "2006-01-02T15:04:05-07:00"

func (c e20dCheck) logEntry() map[string]any {
	level := "info"
	message := ""
	switch {
	case c.OK == nil:
		level = "warning"
		detail := "unknown error"
		if c.Message != nil {
			detail = *c.Message
		}
		message = "NOT CHECKED: " + c.Label + ". " + detail
	case *c.OK:
		level = "success"
		message = "OK: " + c.Label + "."
	default:
		level = "error"
		detail := ""
		if c.Message != nil {
			detail = *c.Message
		}
		message = "FAILED: " + c.Label + ". " + detail
	}

	return map[string]any{"at": c.At, "level": level, "message": message}
}

func (m *Migrator) logEntry(message, level string) map[string]any {
	return map[string]any{"at": m.now().Format(e20dISOLayout), "level": level, "message": message}
}

// appendToLog keeps the latest MaxLogEntries lines.
func appendToLog(log []any, entry map[string]any) []any {
	log = append(log, entry)
	if len(log) > MaxLogEntries {
		log = log[len(log)-MaxLogEntries:]
	}

	return log
}

// log adds one line and fields to the running transfer state.
func (m *Migrator) Log(ctx context.Context, server *models.Server, message, level string, fields map[string]any) error {
	return db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return err
		}
		metadata := e20dMetadata(&locked)
		migration := e20dMigration(metadata)
		for key, value := range fields {
			migration[key] = value
		}
		migration["log"] = appendToLog(e20dLog(migration), m.logEntry(message, level))

		return e20dStoreMigration(tx, &locked, migration)
	})
}

// RecordMigration saves a final state of the transfer on the source server.
func (m *Migrator) RecordMigration(ctx context.Context, server *models.Server, status string, details map[string]any) error {
	var entry map[string]any
	switch status {
	case "succeeded":
		entry = m.logEntry("Transfer finished. The target instance manages the server now.", "success")
	case "unknown":
		entry = m.logEntry("Transfer result unknown: "+e20dDetailError(details), "warning")
	default:
		entry = m.logEntry("Transfer failed: "+e20dDetailError(details), "error")
	}

	return db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return err
		}
		migration := e20dMigration(e20dMetadata(&locked))
		for key, value := range details {
			migration[key] = value
		}
		migration["status"] = status
		migration["finished_at"] = m.now().Format(e20dISOLayout)
		migration["log"] = appendToLog(e20dLog(migration), entry)

		return e20dStoreMigration(tx, &locked, migration)
	})
}

func e20dDetailError(details map[string]any) string {
	if text, ok := details["error"].(string); ok && text != "" {
		return text
	}

	return "unknown error"
}

// RecordStoppedMigration records the result of a job that the worker stopped.
// When the export was already sent, it asks the target once, because the
// target can manage the server already.
func (m *Migrator) RecordStoppedMigration(ctx context.Context, server *models.Server, targetURL, targetToken, reason string) error {
	fresh, err := model.Find[models.Server](ctx, server.ID)
	if err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	exportID, _ := e20Get(e20dMetadata(&fresh), "migration.export_id").(string)
	if exportID == "" {
		return m.RecordMigration(ctx, server, "failed", map[string]any{"error": reason})
	}

	normalizedURL, err := e20dNormalizeTargetURL(ctx, targetURL, m.resolveHost())
	if err != nil {
		return err
	}
	token, err := e20dNormalizeToken(targetToken)
	if err != nil {
		return err
	}

	status := m.targetTransferStatus(ctx, normalizedURL, token, fresh.UUID, exportID)
	if status == "claimed" {
		marker := m.marker()
		if marker == nil {
			return m.RecordMigration(ctx, server, "unknown", map[string]any{
				"error": reason + " The target manages the server, but this instance could not mark it as transferred. Call POST /api/v1/servers/" + fresh.UUID + "/transfer/complete on this instance.",
			})
		}
		if _, claimErr := marker.MarkTransferred(ctx, &fresh, &exportID, &normalizedURL); claimErr != nil {
			return m.RecordMigration(ctx, server, "unknown", map[string]any{
				"error": reason + " The target manages the server, but this instance could not mark it as transferred. Call POST /api/v1/servers/" + fresh.UUID + "/transfer/complete on this instance.",
			})
		}

		return m.RecordMigration(ctx, server, "succeeded", map[string]any{
			"warnings": []any{"The transfer job stopped before it finished. The target status confirms that the target manages the server."},
		})
	}

	if status == "imported" || status == "absent" {
		return m.RecordMigration(ctx, server, "failed", map[string]any{"error": reason})
	}

	return m.RecordMigration(ctx, server, "unknown", map[string]any{
		"error": reason + " This instance could not ask " + normalizedURL + " whether it imported the server. Check the server on the target. If the target manages it, call POST /api/v1/servers/" + fresh.UUID + "/transfer/complete on this instance. If not, transfer again.",
	})
}

// Start runs the prechecks now, writes the running state, and returns the job
// that the caller dispatches. A failed check records the failure and returns
// the error.
func (m *Migrator) Start(ctx context.Context, server *models.Server, targetURL, targetToken string) (*StartResult, error) {
	fresh, err := model.Find[models.Server](ctx, server.ID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", server.ID, err)
	}
	normalizedURL, err := e20dNormalizeTargetURL(ctx, targetURL, m.resolveHost())
	if err != nil {
		return nil, err
	}
	token, err := e20dNormalizeToken(targetToken)
	if err != nil {
		return nil, err
	}
	if m.hasRunningMigration(ctx, &fresh) {
		return nil, errors.New("A transfer of this server is already running.")
	}

	startedAt := m.now().Format(e20dISOLayout)
	log := []any{m.logEntry("Running checks before the transfer to "+normalizedURL+".", "info")}
	checks := append([]e20dCheck{}, m.migrationChecks(ctx, &fresh)...)
	checks = append(checks, m.sshCheck(ctx, &fresh))
	checks = append(checks, m.targetChecks(ctx, &fresh, normalizedURL, token)...)

	failed := make([]e20dCheck, 0)
	for _, check := range checks {
		log = append(log, check.logEntry())
		if check.OK != nil && !*check.OK {
			failed = append(failed, check)
		}
	}
	for _, note := range append(m.sharedProjectNotes(ctx, &fresh), m.systemSourceNotes(ctx, &fresh)...) {
		log = append(log, m.logEntry(note, "info"))
	}

	if len(failed) > 0 {
		messages := make([]string, 0, len(failed))
		for _, check := range failed {
			if check.Message != nil {
				messages = append(messages, *check.Message)
			}
		}
		errorText := fmt.Sprintf("%d of %d checks failed: %s", len(failed), len(checks), strings.Join(messages, " "))
		log = append(log, m.logEntry(fmt.Sprintf("The transfer did not start, because %d check(s) failed. Fix them, then transfer again.", len(failed)), "error"))
		if writeErr := m.writeMigration(ctx, server.ID, map[string]any{
			"status":      "failed",
			"phase":       "checks",
			"target_url":  normalizedURL,
			"started_at":  startedAt,
			"finished_at": m.now().Format(e20dISOLayout),
			"error":       errorText,
			"log":         log,
		}); writeErr != nil {
			return nil, writeErr
		}

		return nil, errors.New(errorText)
	}

	log = append(log, m.logEntry("All checks passed. The transfer is queued.", "info"))
	err = db.Transaction(ctx, func(tx context.Context) error {
		locked, findErr := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if findErr != nil {
			return findErr
		}
		if m.hasRunningMigration(tx, &locked) {
			return errors.New("A transfer of this server is already running.")
		}

		return e20dStoreMigration(tx, &locked, map[string]any{
			"status":     "running",
			"target_url": normalizedURL,
			"started_at": startedAt,
			"log":        log,
		})
	})
	if err != nil {
		return nil, err
	}

	return &StartResult{ServerID: server.ID, TargetURL: normalizedURL, TargetToken: token, StartedAt: startedAt}, nil
}

// Migrate is one-shot: export here, import and claim on the target, then mark
// the server transferred here.
func (m *Migrator) Migrate(ctx context.Context, server *models.Server, targetURL, targetToken string) (*MigrationResult, error) {
	fresh, err := model.Find[models.Server](ctx, server.ID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if err := m.assertCanMigrate(ctx, &fresh); err != nil {
		return nil, err
	}
	normalizedURL, err := e20dNormalizeTargetURL(ctx, targetURL, m.resolveHost())
	if err != nil {
		return nil, err
	}
	token, err := e20dNormalizeToken(targetToken)
	if err != nil {
		return nil, err
	}

	if m.opts.Exporter == nil {
		return nil, errors.New("The server transfer exporter is not configured.")
	}
	if err := m.Log(ctx, &fresh, "Exporting the server configuration and its resources.", "info", nil); err != nil {
		return nil, err
	}
	bundle, err := m.opts.Exporter.Export(ctx, fresh.ID)
	if err != nil {
		return nil, err
	}
	exportID, _ := bundle["export_id"].(string)
	var exportIDPointer *string
	if exportID != "" {
		exportIDPointer = &exportID
	}
	warnings := e20dStringsFrom(bundle["warnings"])
	checklist := m.postTransferChecklist(bundle, normalizedURL)
	if err := m.Log(ctx, &fresh, "Export "+exportID+" created. Sending it to "+normalizedURL+". The target imports the server and takes over management.", "info", map[string]any{"export_id": exportID}); err != nil {
		return nil, err
	}

	importBody, err := m.postImportToTarget(ctx, &fresh, normalizedURL, token, bundle)
	if err != nil {
		return nil, err
	}
	if targetChecklist := e20dStringsFrom(importBody["checklist"]); len(targetChecklist) > 0 {
		checklist = targetChecklist
	}
	if importWarnings, ok := importBody["warnings"]; ok {
		warnings = e20dUniqueStrings(append(warnings, e20dStringsFrom(importWarnings)...))
	}

	if claimed, _ := importBody["claimed"].(bool); !claimed {
		return nil, errors.New("Server was imported on " + normalizedURL + ", but the target could not take management of it. " +
			"This instance still manages the server. Delete the imported server on the target, fix the problem, then transfer again. " +
			"Target warnings: " + e20dJoinOr(e20dStringsFrom(importBody["warnings"]), "none"))
	}

	if err := m.Log(ctx, &fresh, "The target imported the server and manages it now. Disabling management on this instance.", "success", nil); err != nil {
		return nil, err
	}

	marker := m.marker()
	if marker == nil {
		return nil, errors.New("Server was imported on " + normalizedURL + ", but this instance could not mark it as transferred: the transfer claimer is not configured. " +
			"Call POST /api/v1/servers/{uuid}/transfer/complete on this instance so automations stay disabled here. Do not re-import on the target.")
	}
	complete, err := marker.MarkTransferred(ctx, &fresh, exportIDPointer, &normalizedURL)
	if err != nil {
		return nil, errors.New("Server was imported on " + normalizedURL + ", but this instance could not mark it as transferred: " + e20dRemoveIIP(err.Error()) + ". " +
			"Call POST /api/v1/servers/{uuid}/transfer/complete on this instance so automations stay disabled here. Do not re-import on the target.")
	}

	result := &MigrationResult{
		ServerUUID: fresh.UUID,
		ExportID:   exportIDPointer,
		TargetURL:  normalizedURL,
		Import:     e20dRedactValue(importBody).(map[string]any),
		Complete:   complete,
		Warnings:   warnings,
		Checklist:  checklist,
		Message:    "Server migrated to " + normalizedURL + ". Automations disabled on this instance.",
	}
	if serverURL, ok := importBody["server_url"].(string); ok && IsLinkableURL(serverURL) {
		result.TargetServerURL = &serverURL
	}

	return result, nil
}

// assertCanMigrate refuses a server that a precheck refuses.
func (m *Migrator) assertCanMigrate(ctx context.Context, server *models.Server) error {
	for _, check := range m.migrationChecks(ctx, server) {
		if check.OK == nil || !*check.OK {
			message := ""
			if check.Message != nil {
				message = *check.Message
			}

			return errors.New(message)
		}
	}

	return nil
}

func (m *Migrator) postTransferChecklist(bundle map[string]any, targetURL string) []string {
	steps := e20dStringsFrom(bundle["post_transfer_checklist"])
	seen := map[string]bool{}
	out := make([]string, 0, len(steps))
	for _, step := range steps {
		step = strings.ReplaceAll(step, "{target_url}", targetURL)
		if seen[step] {
			continue
		}
		seen[step] = true
		out = append(out, step)
	}

	return out
}

// RequestTransferBack asks the instance that manages the server now to
// transfer it back. That instance runs its prechecks and a normal transfer;
// the import here replaces the archive.
func (m *Migrator) RequestTransferBack(ctx context.Context, archive *models.Server, user *models.User, managerURL, managerToken, thisInstanceURL string) error {
	if !archive.IsTransferredAway() {
		return errors.New("Only a server that was transferred to another instance can be transferred back.")
	}
	normalizedManager, err := e20dNormalizeTargetURL(ctx, managerURL, m.resolveHost())
	if err != nil {
		return err
	}
	token, err := e20dNormalizeToken(managerToken)
	if err != nil {
		return err
	}
	thisInstanceURL = strings.TrimRight(strings.TrimSpace(thisInstanceURL), "/")
	if !e20dValidURL(thisInstanceURL) {
		return errors.New("Enter the URL at which the other instance reaches this instance.")
	}

	expires := m.now().Add(TransferBackTokenSeconds * time.Second)
	importToken := models.PersonalAccessToken{
		TokenableType: models.UserMorphName,
		TokenableID:   user.ID,
		Name:          TransferBackTokenName(archive.UUID),
		Abilities:     &db.JSON[[]string]{V: []string{"write", "deploy"}},
		TeamID:        strconv.FormatInt(archive.TeamID, 10),
		ExpiresAt:     &expires,
	}
	secret := models.GenerateTokenSecret()
	importToken.Token = models.HashToken(secret)
	if err := model.Create(ctx, &importToken); err != nil {
		return err
	}
	plainToken := strconv.FormatInt(importToken.ID, 10) + "|" + secret
	dropToken := func() { _ = model.Delete(ctx, &importToken) }

	migrateURL := normalizedManager + "/api/v1/servers/" + url.PathEscape(archive.UUID) + "/migrate"
	status, body, requestErr := m.sendJSON(ctx, http.MethodPost, migrateURL, token, CheckTimeoutSeconds*4*time.Second, map[string]any{
		"target_url":   thisInstanceURL,
		"target_token": plainToken,
	})
	if requestErr != nil {
		dropToken()

		return errors.New("This instance cannot reach " + e20dRemoveIIP(normalizedManager) + ": " + e20dRemoveIIP(requestErr.Error()))
	}
	if status != http.StatusAccepted {
		dropToken()
		message := e20dRemoveIIP(e20dResponseMessage(body))
		switch status {
		case http.StatusUnauthorized:
			return errors.New("The other instance does not accept the API token.")
		case http.StatusForbidden:
			return errors.New("The API token of the other instance needs root, or read:sensitive and write, from an admin or owner. " + message)
		case http.StatusNotFound:
			return errors.New("The other instance does not know this server, or does not support transfers. " + message)
		default:
			return fmt.Errorf("The other instance did not start the transfer back (HTTP %d): %s", status, message)
		}
	}

	return db.Transaction(ctx, func(tx context.Context) error {
		locked, findErr := model.Query[models.Server]().WhereEq("id", archive.ID).LockForUpdate().First(tx)
		if findErr != nil {
			return findErr
		}
		metadata := e20dMetadata(&locked)
		transfer, _ := metadata["transfer"].(map[string]any)
		copied := e20dCopyMap(transfer)
		copied["transfer_back"] = map[string]any{
			"requested_at": m.now().Format(e20dISOLayout),
			"from":         normalizedManager,
		}
		metadata["transfer"] = copied

		return model.Update(tx, &locked, db.Values{"server_metadata": db.NewJSON(metadata)})
	})
}

/* ---------------------------------------------------------------- record */

// hasRunningMigration reports a running state that a stopped worker left. A
// state older than the job timeout does not block a new start.
func (m *Migrator) hasRunningMigration(ctx context.Context, server *models.Server) bool {
	migration := e20dMigration(e20dMetadata(server))
	status, _ := migration["status"].(string)
	startedAt, _ := migration["started_at"].(string)
	if status != "running" || startedAt == "" {
		return false
	}
	parsed, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return false
	}

	return parsed.After(m.now().Add(-StaleMigrationSeconds * time.Second))
}

func (m *Migrator) writeMigration(ctx context.Context, serverID int64, migration map[string]any) error {
	return db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", serverID).LockForUpdate().First(tx)
		if err != nil {
			return err
		}

		return e20dStoreMigration(tx, &locked, migration)
	})
}

func e20dStoreMigration(ctx context.Context, server *models.Server, migration map[string]any) error {
	metadata := e20dMetadata(server)
	metadata["migration"] = migration

	return model.Update(ctx, server, db.Values{"server_metadata": db.NewJSON(metadata)})
}

func e20dMetadata(server *models.Server) map[string]any {
	if server.ServerMetadata == nil || server.ServerMetadata.V == nil {
		return map[string]any{}
	}

	return e20dCopyMap(server.ServerMetadata.V)
}

func e20dMigration(metadata map[string]any) map[string]any {
	migration, _ := metadata["migration"].(map[string]any)

	return e20dCopyMap(migration)
}

func e20dLog(migration map[string]any) []any {
	log, _ := migration["log"].([]any)

	return append([]any{}, log...)
}

func e20dCopyMap(source map[string]any) map[string]any {
	copied := make(map[string]any, len(source))
	for key, value := range source {
		copied[key] = value
	}

	return copied
}

/* ------------------------------------------------------------------ http */

// targetChecks asks the target whether it accepts the token and can import
// this server, before the queued job starts.
func (m *Migrator) targetChecks(ctx context.Context, server *models.Server, targetURL, token string) []e20dCheck {
	checkURL := targetURL + "/api/v1/servers/import/check"
	reachLabel := "the target instance at " + e20dRemoveIIP(targetURL) + " can be reached"
	notChecked := func(label string) e20dCheck {
		return m.check("the checks on the target instance", nil, e20dString("They did not run, because \""+label+"\" failed."))
	}
	systemSources := m.systemSources(ctx, server)
	m.missingSystemSources = map[string][]string{"github": {}, "gitlab": {}}

	query := "?server_uuid=" + url.QueryEscape(server.UUID) +
		"&ip=" + url.QueryEscape(server.IP) +
		"&port=" + strconv.FormatInt(int64(server.Port), 10) +
		"&schema_version=" + strconv.Itoa(BundleSchemaVersion)
	for index, uuid := range e20dSortedKeys(systemSources["github"]) {
		query += "&system_github_apps%5B" + strconv.Itoa(index) + "%5D=" + url.QueryEscape(uuid)
	}
	for index, uuid := range e20dSortedKeys(systemSources["gitlab"]) {
		query += "&system_gitlab_apps%5B" + strconv.Itoa(index) + "%5D=" + url.QueryEscape(uuid)
	}

	status, body, err := m.sendJSON(ctx, http.MethodGet, checkURL+query, token, CheckTimeoutSeconds*time.Second, nil)
	if err != nil {
		return []e20dCheck{
			m.check(reachLabel, e20dBool(false), e20dString("This instance cannot reach the target instance: "+e20dRemoveIIP(err.Error()))),
			notChecked(reachLabel),
		}
	}

	checks := []e20dCheck{m.check(reachLabel, e20dBool(true), nil)}
	message := e20dRemoveIIP(e20dResponseMessage(body))
	gates := []struct {
		status  int
		label   string
		message string
	}{
		{http.StatusNotFound, "the target instance supports server transfer", "The target instance does not support server transfer. Upgrade it to Coolify " + m.coolifyVersion() + " or newer."},
		{http.StatusUnauthorized, "the target instance accepts the API token", "The target instance does not accept the API token. Create a new token on the target instance and paste it here."},
		{http.StatusForbidden, "the API token can create servers on the target instance", "Use a token with the root permission, or the write and deploy permissions, from an admin or owner. Target response: " + message},
	}
	for _, gate := range gates {
		if status == gate.status {
			return append(checks, m.check(gate.label, e20dBool(false), e20dString(gate.message)), notChecked(gate.label))
		}
		checks = append(checks, m.check(gate.label, e20dBool(true), nil))
	}

	for _, kind := range []string{"github", "gitlab"} {
		m.missingSystemSources[kind] = e20dStringsFrom(e20Get(body, "missing_system_sources."+kind))
	}

	remoteChecks, ok := e20Get(body, "checks").([]any)
	if (status != http.StatusOK && status != http.StatusUnprocessableEntity) || !ok {
		return append(checks, m.check("the target instance answered the checks", e20dBool(false), e20dString(fmt.Sprintf("The target instance answered with HTTP %d: %s", status, message))))
	}
	for _, raw := range remoteChecks {
		remote, _ := raw.(map[string]any)
		label, _ := remote["label"].(string)
		if label == "" {
			label = "unknown check"
		}
		okValue, _ := remote["ok"].(bool)
		var messagePointer *string
		if text, isString := remote["message"].(string); isString {
			sanitized := e20dRemoveIIP(text)
			messagePointer = &sanitized
		}
		checks = append(checks, m.check("on the target: "+label, e20dBool(okValue), messagePointer))
	}

	return checks
}

// postImportToTarget sends the bundle. A gateway error or timeout does not
// mean the import failed, so the target status is asked for the result.
func (m *Migrator) postImportToTarget(ctx context.Context, server *models.Server, targetURL, token string, bundle map[string]any) (map[string]any, error) {
	importURL := targetURL + "/api/v1/servers/import"
	status, body, err := m.sendJSON(ctx, http.MethodPost, importURL, token, ImportTimeoutSeconds*time.Second, map[string]any{
		"bundle":         bundle,
		"dry_run":        false,
		"preserve_uuids": true,
		"adopt_mode":     true,
	})
	if err != nil {
		if result := m.resultFromTargetStatus(ctx, server, targetURL, token, bundle, "the request could not reach the target or timed out"); result != nil {
			return result, nil
		}

		return nil, errors.New("Could not reach target instance at " + e20dRemoveIIP(importURL) + ": " + e20dRemoveIIP(err.Error()))
	}
	if status == http.StatusNotFound {
		return nil, errors.New("The target instance does not support server transfer. Upgrade it to Coolify " + m.coolifyVersion() + " or newer.")
	}
	if status >= 500 {
		if result := m.resultFromTargetStatus(ctx, server, targetURL, token, bundle, fmt.Sprintf("the target answered with HTTP %d", status)); result != nil {
			return result, nil
		}
	}
	if status < 200 || status >= 300 {
		message := e20dResponseMessage(body)
		if errorsValue, present := body["errors"]; present {
			message = e20dJSONString(errorsValue)
		}
		return nil, fmt.Errorf("Target import failed (HTTP %d): %s", status, e20dRemoveIIP(message))
	}

	return body, nil
}

// resultFromTargetStatus asks the target whether it imported this export.
func (m *Migrator) resultFromTargetStatus(ctx context.Context, server *models.Server, targetURL, token string, bundle map[string]any, reason string) map[string]any {
	serverUUID, _ := e20Get(bundle, "server.uuid").(string)
	exportID, _ := bundle["export_id"].(string)
	if err := m.Log(ctx, server, "The import request did not finish ("+reason+"). The target can still finish the import, so this instance asks the target for the result.", "warning", nil); err != nil {
		return nil
	}

	for attempt := 1; attempt <= StatusProbeAttempts; attempt++ {
		if err := m.sleep(ctx, StatusProbeIntervalSeconds*time.Second); err != nil {
			return nil
		}
		_ = m.Log(ctx, server, fmt.Sprintf("Asking the target for the import result (attempt %d of %d).", attempt, StatusProbeAttempts), "info", nil)

		status := m.targetTransferStatus(ctx, targetURL, token, serverUUID, exportID)
		if status == "rejected" {
			return nil
		}
		if status == "claimed" || status == "imported" {
			return map[string]any{
				"server_uuid": serverUUID,
				"export_id":   exportID,
				"claimed":     status == "claimed",
				"warnings":    []any{"The import request to the target timed out. The target status confirms the import."},
			}
		}
	}

	return nil
}

// targetTransferStatus asks the target once what it knows about this export.
func (m *Migrator) targetTransferStatus(ctx context.Context, targetURL, token, serverUUID, exportID string) string {
	statusURL := targetURL + "/api/v1/servers/" + url.PathEscape(serverUUID) + "/transfer"
	status, body, err := m.sendJSON(ctx, http.MethodGet, statusURL, token, StatusRequestTimeoutSeconds*time.Second, nil)
	if err != nil {
		return "unknown"
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "rejected"
	case http.StatusNotFound:
		return "absent"
	}
	if status < 200 || status >= 300 {
		return "unknown"
	}
	if transferExport, _ := e20Get(body, "transfer.export_id").(string); transferExport != exportID {
		return "absent"
	}
	transferStatus, _ := e20Get(body, "transfer.status").(string)
	if transferStatus == "claimed" || transferStatus == "imported" {
		return transferStatus
	}

	return "unknown"
}

// sendJSON sends one request and decodes its JSON body.
func (m *Migrator) sendJSON(ctx context.Context, method, rawURL, token string, timeout time.Duration, payload map[string]any) (int, map[string]any, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")

	client := m.opts.HTTPClient
	if client == nil {
		client, err = e20dPinnedClient(ctx, rawURL, timeout, m.resolveHost())
		if err != nil {
			return 0, nil, err
		}
	} else {
		cloned := *client
		cloned.Timeout = timeout
		client = &cloned
	}

	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, err
	}
	decoded := map[string]any{}
	if len(raw) > 0 {
		if jsonErr := json.Unmarshal(raw, &decoded); jsonErr != nil {
			decoded = map[string]any{"raw": string(raw)}
		}
	}

	return response.StatusCode, decoded, nil
}

func e20dResponseMessage(body map[string]any) string {
	if message, ok := body["message"].(string); ok && message != "" {
		return message
	}

	return "no details"
}

func e20dJSONString(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}

	return string(encoded)
}

/* --------------------------------------------------------------- helpers */
