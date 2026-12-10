package s3storages

import (
	"context"

	"app/models"
)

// U23TestConnection proves that the storage answers with its saved settings.
// The storage screens of U-23 run the same test as the REST API.
func U23TestConnection(ctx context.Context, storage *models.S3Storage) error {
	return a16TestConnection(ctx, storage)
}
