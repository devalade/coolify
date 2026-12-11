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

	"app/internal/serverops"
	"app/internal/servertransfer"
	"app/internal/ssh"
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
		migrator = e20dDefaultMigrator(ctx, &j.Server)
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
		migrator = e20dDefaultMigrator(ctx, &j.Server)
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
		migrator = e20dDefaultMigrator(ctx, server)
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
// settings and the environment, with the SSH transport of the server so its
// prechecks prove the connection instead of reporting an unknown error.
func e20dDefaultMigrator(ctx context.Context, server *models.Server) *servertransfer.Migrator {
	return servertransfer.NewMigrator(e20gMigratorOptions(ctx, server))
}

// e20gMigratorOptions are the collaborators of a worker's migrator.
func e20gMigratorOptions(ctx context.Context, server *models.Server) servertransfer.MigratorOptions {
	appURL := os.Getenv("APP_URL")
	exporter := servertransfer.NewExporter(servertransfer.ExporterOptions{
		CoolifyVersion:   e20dEnv("COOLIFY_VERSION", ""),
		AppName:          e20dEnv("APP_NAME", "Coolify"),
		AppURL:           appURL,
		InstanceFQDN:     e20gInstanceFQDN(ctx),
		InstanceID:       e20dEnv("APP_ID", ""),
		ExportedAt:       time.Now(),
		ExportID:         strings.ToLower(str.Random(24)),
		IncludeSensitive: true,
	})

	options := servertransfer.MigratorOptions{
		Exporter:       exporter,
		Marker:         servertransfer.DefaultTransferMarker,
		CoolifyVersion: e20dEnv("COOLIFY_VERSION", ""),
	}
	// The key and the host key check settings come from the relations. A server that a handler found has none of them.
	if err := e20fLoadServerRelations(ctx, server); err == nil {
		if exec, err := e20gExecutorFor(server); err == nil {
			options.Exec = exec
		}
	}

	return options
}

// e20fLoadServerRelations loads the settings and the private key of a server for its SSH transport. A test replaces
// it, so the migrator test does not need a database.
var e20fLoadServerRelations = func(ctx context.Context, server *models.Server) error {
	return model.LoadMissing(ctx, server, "settings", "private_key")
}

// e20gEnsureKeyFile writes the key file of a server. A test replaces it, so
// the migrator test does not need the storage path of the container.
var e20gEnsureKeyFile = e15EnsureKeyFile

// e20gInstanceFQDN is the FQDN of the instance in its exporter. A test
// replaces it, so the migrator test does not need a database.
var e20gInstanceFQDN = func(ctx context.Context) string {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings == nil || settings.FQDN == nil {
		return ""
	}

	return *settings.FQDN
}

// e20gExecutorFor is the SSH transport of the server that a transfer checks,
// as e17ExecutorFor is for the server actions.
func e20gExecutorFor(server *models.Server) (serverops.Executor, error) {
	keyPath, err := e20gEnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}, nil
}

func e20dEnv(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}

	return fallback
}
