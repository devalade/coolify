package servertransfer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// A06ImportCheck is one readiness check of an import, in the shape the API
// reports it. The importer keeps its own check type; this one is the exported
// view of it for handlers.
type A06ImportCheck struct {
	Field   string
	Label   string
	OK      bool
	Message *string
}

// A06ImportChecks runs the checks that the source instance shows before it
// transfers a server.
func A06ImportChecks(ctx context.Context, serverUUID, serverIP string, teamID int64, preserveUUIDs bool, port int64) ([]A06ImportCheck, error) {
	checks, err := e20cImportChecks(ctx, serverUUID, serverIP, teamID, preserveUUIDs, port)
	if err != nil {
		return nil, err
	}

	result := make([]A06ImportCheck, 0, len(checks))
	for _, check := range checks {
		result = append(result, A06ImportCheck{
			Field:   check.Field,
			Label:   check.Label,
			OK:      check.OK,
			Message: check.Message,
		})
	}

	return result, nil
}

// A06ValidationError is the validation failure of an import that PHP throws as
// a ValidationException: the field, its messages, and the summary that becomes
// the response message.
type A06ValidationError struct {
	Field    string
	Messages []string
}

// Error is the first message plus the count of the rest, as Laravel formats a
// ValidationException.
func (e *A06ValidationError) Error() string {
	if len(e.Messages) == 0 {
		return "Validation failed."
	}

	summary := e.Messages[0]
	if extra := len(e.Messages) - 1; extra > 0 {
		noun := "errors"
		if extra == 1 {
			noun = "error"
		}
		summary += fmt.Sprintf(" (and %d more %s)", extra, noun)
	}

	return summary
}

// Errors is the error bag that the response carries.
func (e *A06ValidationError) Errors() map[string][]string {
	return map[string][]string{e.Field: e.Messages}
}

// A06Import validates a bundle the way ServerTransferImporter::import does
// before it writes anything, and then imports it. A validation failure is an
// *A06ValidationError, so the handler can render the PHP error bag.
func A06Import(ctx context.Context, bundle map[string]any, opts ImportOptions) (*ImportResult, error) {
	// The API decodes the body with json.Number; the importer reads the plain
	// JSON types PHP hands it, where a number is a float64.
	plain, err := a06PlainJSON(bundle)
	if err != nil {
		return nil, err
	}
	bundle = plain

	validation := ValidateBundle(bundle, e20cBundleOptions(bundle, opts))
	if !validation.Valid {
		return nil, &A06ValidationError{Field: "bundle", Messages: validation.Errors}
	}

	if err := e20cValidateServerPayload(e20cMap(e20Get(bundle, "server"))); err != nil {
		field, message, found := strings.Cut(err.Error(), ": ")
		if !found {
			field = "server"
			message = err.Error()
		}

		return nil, &A06ValidationError{Field: field, Messages: []string{message}}
	}

	if opts.AdoptMode && !opts.PreserveUUIDs {
		message := "Adopt mode keeps the running containers, so it needs the original UUIDs. Import with preserve_uuids=true."

		return nil, &A06ValidationError{Field: "preserve_uuids", Messages: []string{message}}
	}

	serverUUID := e20cString(e20Get(bundle, "server.uuid"))
	serverIP := e20cString(e20Get(bundle, "server.ip"))
	port := e20cInt(e20Get(bundle, "server.port"))
	if port == 0 {
		port = 22
	}
	checks, err := e20cImportChecks(ctx, serverUUID, serverIP, opts.TeamID, opts.PreserveUUIDs, int64(port))
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if check.OK {
			continue
		}
		message := ""
		if check.Message != nil {
			message = *check.Message
		}

		return nil, &A06ValidationError{Field: check.Field, Messages: []string{message}}
	}

	return Import(ctx, bundle, opts)
}

// A06ValidateInstanceURL is ServerTransferMigrator::validateInstanceUrl: the
// rules for the URL of another Coolify instance that this instance sends
// credentials to. It returns the trimmed URL, or the message of the failure.
func A06ValidateInstanceURL(ctx context.Context, rawURL string) (string, error) {
	return validateInstanceURL(ctx, rawURL, nil)
}

// A06MarkTransferred is the database half of ServerTransferClaimer::
// markTransferred: it disables the automations of a server that another
// instance manages now. The claimer of E-20e replaces it, so this file only
// covers the source-side recovery endpoint of A-06 until then.
func A06MarkTransferred(ctx context.Context, server *models.Server, exportID *string, targetInstanceURL *string) (map[string]any, error) {
	if server.ID == 0 {
		return nil, fmt.Errorf("Cannot transfer the Coolify host itself.")
	}

	var result map[string]any
	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		settings, err := a06ServerSettings(tx, locked.ID)
		if err != nil {
			return err
		}
		if settings != nil {
			if err := models.F14Update(tx, settings, db.Values{
				"force_disabled":      true,
				"is_sentinel_enabled": false,
			}); err != nil {
				return fmt.Errorf("disable the automations of server %d: %w", locked.ID, err)
			}
		}

		metadata := a06CopyColumn(locked.ServerMetadata)
		transfer := map[string]any{}
		if existing, ok := metadata["transfer"].(map[string]any); ok {
			transfer = a06CopyValues(existing)
		}
		transfer["status"] = "transferred"
		if exportID != nil {
			transfer["export_id"] = *exportID
		}
		transfer["target_instance_url"] = targetInstanceURL
		transfer["claimed_by_marker"] = false
		transfer["transferred_at"] = time.Now().UTC().Format(time.RFC3339)
		delete(transfer, "finish")
		delete(transfer, "taken_back_at")
		delete(transfer, "owner_marker_conflict")
		metadata["transfer"] = transfer

		if err := models.F14Update(tx, &locked, db.Values{"server_metadata": db.NewJSON(metadata)}); err != nil {
			return fmt.Errorf("write the transfer metadata of server %d: %w", locked.ID, err)
		}

		if err := a06ReleaseGithubRunners(tx, locked.ID); err != nil {
			return err
		}

		result = map[string]any{
			"server_uuid": locked.UUID,
			"message":     "Server marked as transferred. Automations disabled on this instance.",
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

// a06PlainJSON rewrites a decoded request body with the JSON types of
// json.Unmarshal, so numbers are float64 as they are when PHP builds the array.
func a06PlainJSON(value map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode the bundle: %w", err)
	}
	plain := map[string]any{}
	if err := json.Unmarshal(raw, &plain); err != nil {
		return nil, fmt.Errorf("decode the bundle: %w", err)
	}

	return plain, nil
}

// a06CopyColumn copies a JSON object of a model column, so a caller can change
// it without changing the row in memory.
func a06CopyColumn(column *db.JSON[map[string]any]) map[string]any {
	if column == nil || column.V == nil {
		return map[string]any{}
	}

	return a06CopyValues(column.V)
}

// a06CopyValues is a shallow copy of a JSON object.
func a06CopyValues(source map[string]any) map[string]any {
	copied := make(map[string]any, len(source))
	for key, value := range source {
		copied[key] = value
	}

	return copied
}

// a06ServerSettings loads the settings row of a server, or nil when the server
// has none.
func a06ServerSettings(ctx context.Context, serverID int64) (*models.ServerSetting, error) {
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", serverID, err)
	}

	return &settings, nil
}

// a06ReleaseGithubRunners hands the runners of the server to the target: their
// config is disabled and every execution that was still active is cancelled
// without touching GitHub.
func a06ReleaseGithubRunners(ctx context.Context, serverID int64) error {
	if _, err := db.Table("github_runner_configs").
		Where("server_id", "=", serverID).
		Update(ctx, db.Values{"is_enabled": false}); err != nil {
		return fmt.Errorf("disable the runner config of server %d: %w", serverID, err)
	}

	active := make([]string, 0, len(models.ActiveRunnerStatuses()))
	for _, status := range models.ActiveRunnerStatuses() {
		active = append(active, string(status))
	}
	executions, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("server_id", serverID).
		WhereIn("status", active).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the active runners of server %d: %w", serverID, err)
	}

	const message = "The server was transferred to another Coolify instance. This instance stopped managing its runners."
	for index := range executions {
		if err := model.Update(ctx, &executions[index], db.Values{
			"status":        string(models.RunnerCancelled),
			"error_message": message,
			"completed_at":  time.Now().UTC(),
		}); err != nil {
			return fmt.Errorf("cancel runner execution %d: %w", executions[index].ID, err)
		}
	}

	return nil
}
