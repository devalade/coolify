package imagescan

import (
	"context"
	"log/slog"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// ImageRestore is what puts the old image back after an image update whose
// restart did not start. PHP runs the restart inline and restores in its
// catch block. A database or service restart here is a queued job, so the job
// carries the restore and applies it when its start fails, and the dispatch
// path applies it when the job cannot be queued. It is plain data, so it
// survives the queue payload.
type ImageRestore struct {
	// PinKeys are the cache keys of the pinned builds to forget.
	PinKeys []string `json:"pinKeys,omitempty"`
	// Images are the images of databases and service parts to set back.
	Images []RestoreImage `json:"images,omitempty"`
	// Compose is the compose file of a service to set back.
	Compose *RestoreCompose `json:"compose,omitempty"`
	// Variables are the environment variables to set back.
	Variables []RestoreVariable `json:"variables,omitempty"`
}

// RestoreImage is the image of a standalone database or a service part.
type RestoreImage struct {
	Type  string `json:"type"`
	ID    int64  `json:"id"`
	Image string `json:"image"`
}

// RestoreCompose is the compose file of a service.
type RestoreCompose struct {
	ServiceID int64  `json:"serviceId"`
	Raw       string `json:"raw"`
}

// RestoreVariable is the value a variable had before the update, or Created
// when the update added it.
type RestoreVariable struct {
	ResourceType string `json:"resourceType"`
	ResourceID   int64  `json:"resourceId"`
	Key          string `json:"key"`
	Value        string `json:"value"`
	Created      bool   `json:"created"`
}

// Apply puts everything back. It does not stop at the first failure, because
// a half-restored update is worse than a logged one.
func (r *ImageRestore) Apply(ctx context.Context) {
	if r == nil {
		return
	}
	for _, key := range r.PinKeys {
		_ = cache.Forget(ctx, key)
	}
	if r.Compose != nil {
		service, err := model.Find[models.Service](ctx, r.Compose.ServiceID)
		if err == nil {
			service.DockerComposeRaw = r.Compose.Raw
			err = model.Save(ctx, &service)
		}
		if err != nil {
			slog.ErrorContext(ctx, "restore the compose file of a service", "service", r.Compose.ServiceID, "error", err)
		}
	}
	for _, image := range r.Images {
		owner := ScanOwner{Type: image.Type, ID: image.ID}
		var err error
		if e21bIsStandaloneDatabase(image.Type) {
			err = e21bSaveStandaloneImage(ctx, owner, image.Image)
		} else {
			var part any
			if part, err = e21bLoadServicePart(ctx, owner); err == nil {
				err = e21bSaveServicePartImage(ctx, part, image.Image)
			}
		}
		if err != nil {
			slog.ErrorContext(ctx, "restore an image", "type", image.Type, "id", image.ID, "error", err)
		}
	}
	e21bRestoreVariables(ctx, r.Variables)
}

func e21bRestoreVariables(ctx context.Context, variables []RestoreVariable) {
	for _, variable := range variables {
		rows, err := models.EnvironmentVariablesForResourceKey(variable.ResourceType, variable.ResourceID, false, variable.Key).Get(ctx)
		if err != nil || len(rows) == 0 {
			if err != nil {
				slog.ErrorContext(ctx, "restore a variable", "key", variable.Key, "error", err)
			}

			continue
		}
		if variable.Created {
			_, err = model.Destroy[models.EnvironmentVariable](ctx, rows[0].ID)
		} else {
			err = model.Update(ctx, &rows[0], db.Values{"value": variable.Value})
		}
		if err != nil {
			slog.ErrorContext(ctx, "restore a variable", "key", variable.Key, "error", err)
		}
	}
}
