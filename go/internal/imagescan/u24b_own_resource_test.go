package imagescan_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"go.laravel.com/web"

	"app/internal/imagescan"
	"app/models"
)

// TestU24bAnImageUpdateOfCoolifyItselfIsForbidden: PHP refuses with an
// AuthorizationException (403) when the resource has the key 0, or when the
// service it belongs to has. The refusal comes before any lookup, so no
// database is needed.
func TestU24bAnImageUpdateOfCoolifyItselfIsForbidden(t *testing.T) {
	service := &models.Service{ID: 7}
	coolifyService := &models.Service{ID: 0}
	cases := map[string]any{
		"application 0":              &models.Application{ID: 0},
		"database 0":                 &models.StandalonePostgresql{ID: 0},
		"service 0":                  coolifyService,
		"service application 0":      &models.ServiceApplication{ID: 0, ServiceID: 7, Service: service},
		"service database 0":         &models.ServiceDatabase{ID: 0, ServiceID: 7, Service: service},
		"part of service 0":          &models.ServiceApplication{ID: 3, ServiceID: 0, Service: coolifyService},
		"database part of service 0": &models.ServiceDatabase{ID: 3, ServiceID: 0, Service: coolifyService},
	}
	for name, resource := range cases {
		err := imagescan.UpdateResourceImage(context.Background(), imagescan.ImageUpdateDeps{}, resource, "nginx:1.28", nil)
		if !errors.Is(err, imagescan.ErrCoolifyOwnResource) {
			t.Errorf("%s: err = %v, want ErrCoolifyOwnResource", name, err)

			continue
		}
		if status := web.StatusOf(err); status != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, status)
		}
	}

	err := imagescan.UpdateResourceImageParts(context.Background(), imagescan.ImageUpdateDeps{}, coolifyService, nil, nil)
	if !errors.Is(err, imagescan.ErrCoolifyOwnResource) {
		t.Errorf("merged update of service 0: err = %v, want ErrCoolifyOwnResource", err)
	}
}
