package commands

// U-27: the cleanup of uploads in one call. It removes the chunks of abandoned
// uploads and, as cleanup:database-import-uploads of J-06 does, the staged
// backups that were not imported within a day.
//
// J-10: this was an hourly framework Tick of the server process while no
// scheduler ran in production. A tick runs in every web replica and every
// worker, and the J-01 schedule now holds both halves as hourly tasks
// (uploads:clear and cleanup:database-import-uploads), run by the single
// scheduler leader, so the tick is gone and nothing runs the work twice. The
// function stays for the U-27 test.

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

// U27ClearUploads deletes the chunks of uploads that no chunk reached for an
// hour and the staged imports that are older than a day. It works without a
// console.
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
