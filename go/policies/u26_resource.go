package policies

import (
	"context"

	"app/models"
)

// U26FindResource loads the application, service or standalone database that a
// PHP morph name and id point at, or nil when no such row exists. The instance
// database at id 0 is found too.
func U26FindResource(ctx context.Context, morph string, id int64) (models.Resource, error) {
	return findResourceByMorph(ctx, morph, id)
}
