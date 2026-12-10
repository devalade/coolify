package jobs

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/internal/servertransfer"
	"app/models"
)

// MigrateServerToInstance moves a server to another Coolify instance outside
// the web request, because a large import can take longer than the nginx
// request timeout.
type MigrateServerToInstance struct {
	Server      models.Server `queue:"model"`
	TargetURL   string
	TargetToken string
	// Migrator replaces the collaborators in a test. A worker leaves it nil.
	Migrator *servertransfer.Migrator `json:"-"`
}

// JobOptions matches the PHP job: one try on the high queue, and a timeout
// that covers the import and every status probe.
func (MigrateServerToInstance) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: servertransfer.MigrationTimeoutSeconds * time.Second}
}

// Handle runs the transfer and records its result on the source server.
func (j MigrateServerToInstance) Handle(ctx context.Context) error {
	migrator := j.Migrator
	if migrator == nil {
		migrator = e20dDefaultMigrator(ctx)
	}
	result, err := migrator.Migrate(ctx, &j.Server, j.TargetURL, j.TargetToken)
	if err != nil {
		return migrator.RecordMigration(ctx, &j.Server, "failed", map[string]any{"error": err.Error()})
	}

	return migrator.RecordMigration(ctx, &j.Server, "succeeded", map[string]any{
		"export_id":         result.ExportID,
		"warnings":          result.Warnings,
		"checklist":         result.Checklist,
		"target_server_url": result.TargetServerURL,
	})
}

// Failed records the result of a job that the worker stopped, for example at
// its timeout. The target can manage the server already, so the migrator asks
// the target before it records the result.
func (j MigrateServerToInstance) Failed(ctx context.Context, err error) error {
	migrator := j.Migrator
	if migrator == nil {
		migrator = e20dDefaultMigrator(ctx)
	}
	reason := "The transfer job stopped before it finished."
	if err != nil {
		reason = err.Error()
	}

	return migrator.RecordStoppedMigration(ctx, &j.Server, j.TargetURL, j.TargetToken, reason)
}

// StartMigrateServerToInstance runs the prechecks and queues the job. A failed
// precheck returns its error and writes the failed state.
func StartMigrateServerToInstance(ctx context.Context, server *models.Server, targetURL, targetToken string, migrator *servertransfer.Migrator) error {
	if migrator == nil {
		migrator = e20dDefaultMigrator(ctx)
	}
	result, err := migrator.Start(ctx, server, targetURL, targetToken)
	if err != nil {
		return err
	}
	fresh, err := model.Find[models.Server](ctx, result.ServerID)
	if err != nil {
		return fmt.Errorf("load server %d: %w", result.ServerID, err)
	}
	if _, err := queue.Dispatch(ctx, MigrateServerToInstance{Server: fresh, TargetURL: result.TargetURL, TargetToken: result.TargetToken}); err != nil {
		return err
	}

	return nil
}

// e20dDefaultMigrator builds the migrator of a worker from the instance
// settings and the environment.
func e20dDefaultMigrator(ctx context.Context) *servertransfer.Migrator {
	appURL := os.Getenv("APP_URL")
	instanceFQDN := ""
	if settings, err := models.InstanceSettingsFor(ctx); err == nil && settings != nil && settings.FQDN != nil {
		instanceFQDN = *settings.FQDN
	}
	exporter := servertransfer.NewExporter(servertransfer.ExporterOptions{
		CoolifyVersion:   e20dEnv("COOLIFY_VERSION", ""),
		AppName:          e20dEnv("APP_NAME", "Coolify"),
		AppURL:           appURL,
		InstanceFQDN:     instanceFQDN,
		InstanceID:       e20dEnv("APP_ID", ""),
		ExportedAt:       time.Now(),
		ExportID:         strings.ToLower(str.Random(24)),
		IncludeSensitive: true,
	})

	return servertransfer.NewMigrator(servertransfer.MigratorOptions{
		Exporter:       exporter,
		Marker:         servertransfer.DefaultTransferMarker,
		CoolifyVersion: e20dEnv("COOLIFY_VERSION", ""),
	})
}

func e20dEnv(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}

	return fallback
}
