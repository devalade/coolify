package commands

// J-08: Dev is the Go port of dev --init, the helper that the development
// container runs on startup, and Seeder is start:seeder, the production
// container's seeder entry point.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/jobs"
	"app/models"
)

// Dev prepares a development instance: the key, the storage link, the seed,
// and the rows that a killed worker left behind.
type Dev struct {
	Init bool
}

func (*Dev) Name() string { return "dev" }

func (*Dev) Description() string { return "Helper commands for development." }

func (d *Dev) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&d.Init, "init", false, "Generate the key and storage link, seed the database, and clean up after a crash")
}

func (d *Dev) Run(ctx context.Context, con *console.Console) error {
	if !d.Init {
		return nil
	}

	if err := j08EnsureAppKey(ctx, con); err != nil {
		return err
	}
	if err := j08EnsureStorageLink(ctx, con); err != nil {
		return err
	}
	if err := j08EnsureInstance(ctx, con); err != nil {
		return err
	}

	con.Info("Cleaning up Redis (stuck jobs and stale locks)...")
	if err := j08RedisCleanup(ctx, con); err != nil {
		con.Errorf("Redis cleanup failed: %v", err)
	} else {
		con.Info("Redis cleanup completed.")
	}

	if err := j08FailStuckExecutions(ctx, con, "scheduled_task_executions", "stuck scheduled task executions"); err != nil {
		con.Errorf("Could not clean up stuck scheduled task executions: %v", err)
	}
	if err := j08FailStuckExecutions(ctx, con, "scheduled_database_backup_executions", "stuck database backup executions"); err != nil {
		con.Errorf("Could not clean up stuck database backup executions: %v", err)
	}

	return j08DispatchHelperImage(ctx)
}

// j08RunAppCommand runs one of the application's own commands. PHP calls
// Artisan::call, which this reads as a new run of the same binary.
var j08RunAppCommand = func(ctx context.Context, con *console.Console, args ...string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the application binary: %w", err)
	}
	// A test binary is the Go test runner, not the application: running it
	// again would run the test suite instead of the command.
	if strings.HasSuffix(filepath.Base(executable), ".test") {
		return fmt.Errorf("refusing to run %q from the test binary", strings.Join(args, " "))
	}

	command := exec.CommandContext(ctx, executable, args...)
	command.Stdout = con.Stdout()
	command.Stderr = con.Stderr()
	command.Stdin = os.Stdin
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}

	return nil
}

// j08RedisCleanup is Artisan::call('cleanup:redis', ['--restart' => true,
// '--clear-locks' => true]), which the PHP command wraps in a try/catch.
var j08RedisCleanup = func(ctx context.Context, con *console.Console) error {
	return (&CleanupRedis{Restart: true, ClearLocks: true}).Run(ctx, con)
}

// j08DispatchHelperImage is CheckHelperImageJob::dispatch().
var j08DispatchHelperImage = func(ctx context.Context) error {
	_, err := queue.Dispatch(ctx, jobs.CheckHelperImage{})

	return err
}

// j08EnsureAppKey is Artisan::call('key:generate') when the key is missing.
func j08EnsureAppKey(ctx context.Context, con *console.Console) error {
	if laravelconfig.From(ctx).App.Key != "" {
		return nil
	}

	con.Info("Generating APP_KEY.")

	return j08RunAppCommand(ctx, con, "key:generate")
}

// j08EnsureStorageLink is Artisan::call('storage:link'): public/storage points
// at storage/app/public.
func j08EnsureStorageLink(ctx context.Context, con *console.Console) error {
	app := laravelconfig.From(ctx).App
	public := app.PublicPath("storage")
	if _, err := os.Lstat(public); err == nil {
		return nil
	}

	con.Info("Generating storage link.")

	target := app.StoragePath("app", "public")
	if err := os.MkdirAll(filepath.Dir(public), 0o777); err != nil {
		return fmt.Errorf("create the public directory: %w", err)
	}
	if err := os.MkdirAll(target, 0o777); err != nil {
		return fmt.Errorf("create the storage directory: %w", err)
	}
	if err := os.Symlink(target, public); err != nil {
		return fmt.Errorf("link %s to %s: %w", public, target, err)
	}

	return nil
}

// j08EnsureInstance seeds a fresh instance, as the PHP command calls
// Artisan::call('migrate --seed') when the settings row 0 is missing.
func j08EnsureInstance(ctx context.Context, con *console.Console) error {
	_, err := model.Find[models.InstanceSettings](ctx, 0)
	if err == nil {
		con.Info("Instance already initialized.")

		return nil
	}
	if !db.IsNotFound(err) {
		return fmt.Errorf("read the instance settings: %w", err)
	}

	con.Info("Initializing instance, seeding database.")

	return j08RunAppCommand(ctx, con, "migrate", "--seed")
}

// j08FailStuckExecutions marks the runs that a killed worker left as running.
func j08FailStuckExecutions(ctx context.Context, con *console.Console, table, label string) error {
	now := date.Now(ctx)
	updated, err := db.Table(table).WhereEq("status", "running").Update(ctx, db.Values{
		"status":      "failed",
		"message":     "Marked as failed during Coolify startup - job was interrupted",
		"finished_at": now,
		"updated_at":  now,
	})
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}

	if updated > 0 {
		con.Infof("Marked %d %s as failed.", updated, label)
	}

	return nil
}

// Seeder runs the production seeder when the instance enables it.
type Seeder struct{}

func (*Seeder) Name() string { return "start:seeder" }

func (*Seeder) Description() string { return "Start Seeder" }

func (*Seeder) Run(ctx context.Context, con *console.Console) error {
	if !j08SeederEnabled() {
		con.Info("Seeder is disabled on this server.")

		return nil
	}

	con.Info("Seeder is enabled on this server.")

	return j08RunAppCommand(ctx, con, "db:seed", "production", "--force")
}

// j08SeederEnabled is constants.seeder.is_seeder_enabled: SEEDER_ENABLED,
// default true.
func j08SeederEnabled() bool {
	return laravelconfig.ReadEnv(laravelconfig.Root()).Bool("SEEDER_ENABLED", true)
}
