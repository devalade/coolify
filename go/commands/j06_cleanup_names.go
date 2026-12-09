package commands

// J-06: CleanupNames is the Go port of cleanup:names. It removes the
// characters that a name may not hold from the name columns, so a record whose
// name came from an older, looser validation can be used again.

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
)

// j06InvalidNameCharacters is the opposite of ValidationPatterns::NAME_PATTERN:
// every character outside letters, marks, numbers, whitespace, and -_.@/&()#,:+.
var j06InvalidNameCharacters = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+`)

// j06NameSpaces collapses whitespace, as the command does after sanitizing.
var j06NameSpaces = regexp.MustCompile(`\s+`)

// j06NameModel is one model whose name column the command sanitizes.
type j06NameModel struct {
	Name  string
	Table string
}

// j06NameModels is CleanupNames::$modelsToClean, in the same order.
var j06NameModels = []j06NameModel{
	{Name: "Project", Table: "projects"},
	{Name: "Environment", Table: "environments"},
	{Name: "Application", Table: "applications"},
	{Name: "Service", Table: "services"},
	{Name: "Server", Table: "servers"},
	{Name: "Team", Table: "teams"},
	{Name: "StandalonePostgresql", Table: "standalone_postgresqls"},
	{Name: "StandaloneMysql", Table: "standalone_mysqls"},
	{Name: "StandaloneRedis", Table: "standalone_redis"},
	{Name: "StandaloneMongodb", Table: "standalone_mongodbs"},
	{Name: "StandaloneMariadb", Table: "standalone_mariadbs"},
	{Name: "StandaloneKeydb", Table: "standalone_keydbs"},
	{Name: "StandaloneDragonfly", Table: "standalone_dragonflies"},
	{Name: "StandaloneClickhouse", Table: "standalone_clickhouses"},
	{Name: "StandaloneSqlite", Table: "standalone_sqlites"},
	{Name: "S3Storage", Table: "s3_storages"},
	{Name: "Tag", Table: "tags"},
	{Name: "PrivateKey", Table: "private_keys"},
	{Name: "ScheduledTask", Table: "scheduled_tasks"},
}

// CleanupNames sanitizes the name columns of the models that the UI lists.
type CleanupNames struct {
	DryRun bool
	Model  string
	Backup bool
	// Force is part of the PHP signature; the PHP command never asks, so this
	// port does not either.
	Force bool

	changes        []j06NameChange
	totalProcessed int
	totalCleaned   int
}

// j06NameChange is one renamed record, as the cleanup log holds it.
type j06NameChange struct {
	Model     string    `json:"model"`
	ID        int64     `json:"id"`
	Original  string    `json:"original"`
	Sanitized string    `json:"sanitized"`
	Timestamp time.Time `json:"timestamp"`
}

func (*CleanupNames) Name() string { return "cleanup:names" }
func (*CleanupNames) Description() string {
	return "Sanitize name fields by removing dangerous characters"
}

func (c *CleanupNames) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.DryRun, "dry-run", false, "Preview changes without applying them")
	flags.StringVar(&c.Model, "model", "", "Clean a specific model, such as Project or Server")
	flags.BoolVar(&c.Backup, "backup", false, "Create a database backup before changes")
	flags.BoolVar(&c.Force, "force", false, "Skip the confirmation prompt")
}

func (c *CleanupNames) Run(ctx context.Context, con *console.Console) error {
	if c.Backup && !c.DryRun {
		c.createBackup(ctx, con)
	}

	models := j06NameModels
	if c.Model != "" {
		found := false
		for _, entry := range j06NameModels {
			if entry.Name == c.Model {
				models = []j06NameModel{entry}
				found = true

				break
			}
		}
		if !found {
			con.Errorf("Unknown model: %s", c.Model)
			names := make([]string, 0, len(j06NameModels))
			for _, entry := range j06NameModels {
				names = append(names, entry.Name)
			}
			con.Infof("Available models: %s", strings.Join(names, ", "))

			return console.Exit(1)
		}
	}

	for _, entry := range models {
		c.processModel(ctx, con, entry)
	}

	if !c.DryRun && c.totalCleaned > 0 {
		c.logChanges(ctx, con)
	}

	if c.DryRun {
		con.Infof("Name cleanup: would sanitize %d records", c.totalCleaned)
	} else {
		con.Infof("Name cleanup: sanitized %d records", c.totalCleaned)
	}

	return nil
}

func (c *CleanupNames) processModel(ctx context.Context, con *console.Console, entry j06NameModel) {
	type row struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}

	records, err := db.Table(entry.Table).Select("id", "name").Get[row](ctx)
	if err != nil {
		con.Errorf("Error processing %s: %v", entry.Name, err)

		return
	}

	for _, record := range records {
		c.totalProcessed++

		sanitized := j06SanitizeName(record.Name)
		if sanitized == record.Name {
			continue
		}

		c.changes = append(c.changes, j06NameChange{
			Model:     entry.Name,
			ID:        record.ID,
			Original:  record.Name,
			Sanitized: sanitized,
			Timestamp: time.Now(),
		})

		if !c.DryRun {
			if _, err := db.Table(entry.Table).WhereEq("id", record.ID).Update(ctx, db.Values{"name": sanitized}); err != nil {
				con.Errorf("Error processing %s: %v", entry.Name, err)

				return
			}
		}

		c.totalCleaned++

		if c.DryRun {
			con.Warnf("  🧹 %s #%d:", entry.Name, record.ID)
			con.Line("    From: " + j06Truncate(record.Name, 80))
			con.Line("    To:   " + j06Truncate(sanitized, 80))
		}
	}
}

// j06SanitizeName removes the characters that the name pattern forbids.
func j06SanitizeName(name string) string {
	sanitized := j06InvalidNameCharacters.ReplaceAllString(name, "")
	sanitized = j06NameSpaces.ReplaceAllString(sanitized, " ")
	sanitized = strings.TrimSpace(sanitized)
	if sanitized == "" {
		sanitized = "sanitized-item"
	}

	return sanitized
}

// logChanges appends the run to storage/logs/name-cleanup.log, as the PHP
// command keeps it.
func (c *CleanupNames) logChanges(ctx context.Context, con *console.Console) {
	file := filepath.Join(config.Root(), "storage", "logs", "name-cleanup.log")

	record, err := json.MarshalIndent(struct {
		Timestamp      string          `json:"timestamp"`
		TotalProcessed int             `json:"total_processed"`
		TotalCleaned   int             `json:"total_cleaned"`
		Changes        []j06NameChange `json:"changes"`
	}{
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		TotalProcessed: c.totalProcessed,
		TotalCleaned:   c.totalCleaned,
		Changes:        c.changes,
	}, "", "  ")
	if err != nil {
		con.Warnf("Could not encode the name cleanup log: %v", err)

		return
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		con.Warnf("Could not create the log directory: %v", err)

		return
	}
	handle, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		con.Warnf("Could not open the name cleanup log: %v", err)

		return
	}
	defer func() { _ = handle.Close() }()

	if _, err := handle.Write(append(record, '\n')); err != nil {
		con.Warnf("Could not write the name cleanup log: %v", err)

		return
	}

	slog.InfoContext(ctx, "Name Sanitization completed",
		"total_processed", c.totalProcessed,
		"total_sanitized", c.totalCleaned,
		"changes_count", len(c.changes),
	)
}

// createBackup dumps the database before the names change. A failed dump is
// logged and does not stop the cleanup, as in PHP.
func (c *CleanupNames) createBackup(ctx context.Context, con *console.Console) {
	env := config.ReadEnv(config.Root())

	directory := filepath.Join(config.Root(), "storage", "backups")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		con.Warnf("Name cleanup backup failed: %v", err)

		return
	}
	file := filepath.Join(directory, "name-cleanup-backup-"+time.Now().Format("2006-01-02-15-04-05")+".sql")

	handle, err := os.Create(file)
	if err != nil {
		con.Warnf("Name cleanup backup failed: %v", err)

		return
	}
	defer func() { _ = handle.Close() }()

	command := exec.CommandContext(ctx, "pg_dump",
		"-h", env.String("DB_HOST", "127.0.0.1"),
		"-p", env.String("DB_PORT", "5432"),
		"-U", env.String("DB_USERNAME", "coolify"),
		"-d", env.String("DB_DATABASE", "coolify"),
	)
	command.Stdout = handle
	command.Env = append(os.Environ(), "PGPASSWORD="+env.String("DB_PASSWORD", ""))
	if err := command.Run(); err != nil {
		con.Warnf("Name cleanup backup failed: %v", err)
	}
}

// j06Truncate cuts a name to length bytes, as PHP's substr() does, and marks
// the cut.
func j06Truncate(text string, length int) string {
	if len(text) <= length {
		return text
	}

	return strings.ToValidUTF8(text[:length], "") + "..."
}
