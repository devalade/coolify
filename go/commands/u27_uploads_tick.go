package commands

// U-27: the hourly cleanup of uploads. The Go container runs only the server,
// so the J-01 schedule never fires there; a framework Tick runs in the server
// process instead. It removes the chunks of abandoned uploads and, as
// cleanup:database-import-uploads of J-06 does, the staged backups that were
// not imported within a day.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"

	"app/internal/chunkupload"
)

// U27UploadsTickName names the tick in logs.
const U27UploadsTickName = "u27-uploads-clear"

// U27UploadsTickEvery is how often the tick runs.
const U27UploadsTickEvery = time.Hour

// U27ClearUploads deletes the chunks of uploads that no chunk reached for an
// hour and the staged imports that are older than a day. It is the Run of the
// tick, and it works without a console.
func U27ClearUploads(ctx context.Context) error {
	return u27ClearUploadsAt(ctx, config.From(ctx).App.StoragePath("app"), time.Now())
}

func u27ClearUploadsAt(ctx context.Context, appRoot string, now time.Time) error {
	chunks, err := (&chunkupload.Store{Root: filepath.Join(appRoot, "chunks")}).Clear(now, u27ChunkMaxAge)
	if err != nil {
		return fmt.Errorf("clear the abandoned chunks: %w", err)
	}

	// Run the J-06 cleanup even when the chunk pass failed halfway, so one bad
	// directory does not keep staged files for good.
	quiet := console.New(nil, io.Discard, io.Discard)
	if err := (&CleanupDatabaseImportUploads{Root: appRoot}).Run(ctx, quiet); err != nil {
		return fmt.Errorf("clear the staged imports: %w", err)
	}
	if chunks > 0 {
		slog.InfoContext(ctx, "cleared abandoned chunked uploads", "uploads", chunks)
	}

	return nil
}
