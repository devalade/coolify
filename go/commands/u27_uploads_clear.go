package commands

// U-27: uploads:clear of the Pion chunk package. It removes the chunks of
// uploads that were abandoned: no chunk arrived for an hour (config/chunk-upload.php,
// clear.timestamp "-1 HOURS"). The J-01 schedule runs it hourly on the
// scheduler leader (J-10).

import (
	"context"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"

	"app/internal/chunkupload"
)

// u27ChunkMaxAge is the age after which the chunks of an upload are abandoned.
const u27ChunkMaxAge = time.Hour

// UploadsClear deletes the chunks of abandoned uploads.
type UploadsClear struct {
	// Root overrides the chunk directory. Empty uses storage/app/chunks.
	Root string
}

func (*UploadsClear) Name() string { return "uploads:clear" }

func (*UploadsClear) Description() string {
	return "Delete the chunks of uploads that no chunk reached for an hour"
}

func (c *UploadsClear) Run(ctx context.Context, con *console.Console) error {
	root := c.Root
	if root == "" {
		root = laravelconfig.From(ctx).App.StoragePath("app", "chunks")
	}

	removed, err := (&chunkupload.Store{Root: root}).Clear(time.Now(), u27ChunkMaxAge)
	if err != nil {
		return err
	}
	con.Infof("Cleared %d abandoned upload(s).", removed)

	return nil
}

func init() {
	All = append(All, &UploadsClear{})
	j01Runners["uploads:clear"] = func(ctx context.Context) error {
		return (&UploadsClear{}).Run(ctx, j06Console())
	}
}
