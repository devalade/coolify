package jobs

// U-24b: a queued restart of an image update puts the old image back when it
// does not start, as the inline restart of PHP does in its catch block.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/internal/imagescan"
	"app/models"
)

// u24bFailingTransport fails every remote call, as a server that cannot be
// reached.
type u24bFailingTransport struct{ a12bTransport }

func (t *u24bFailingTransport) Run(context.Context, []string) (string, error) {
	return "", errors.New("connection refused")
}

func (t *u24bFailingTransport) WriteFile(context.Context, string, string) error {
	return errors.New("connection refused")
}

func u24bServiceImage(t *testing.T, ctx context.Context, table string, id int64) string {
	t.Helper()

	rows, err := db.Select[string](ctx, "select image from "+table+" where id = ?", id)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read the image of %s %d: %v (%d rows)", table, id, err, len(rows))
	}

	return rows[0]
}

func u24bUpdatedService(t *testing.T, ctx context.Context) (*imagescan.ImageRestore, string) {
	t.Helper()

	a12bSeedStack(t, ctx)
	oldCompose := "services:\n  web:\n    image: nginx:1.27-alpine\n  postgres:\n    image: postgres:16-alpine\n"
	newCompose := strings.Replace(oldCompose, "nginx:1.27-alpine", "nginx:1.28-alpine", 1)
	if _, err := db.Exec(ctx, "update service_applications set image = ? where id = 1000", "nginx:1.28-alpine"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "update services set docker_compose_raw = ? where id = 100", newCompose); err != nil {
		t.Fatal(err)
	}

	return &imagescan.ImageRestore{
		Compose: &imagescan.RestoreCompose{ServiceID: 100, Raw: oldCompose},
		Images:  []imagescan.RestoreImage{{Type: models.ServiceApplicationMorphName, ID: 1000, Image: "nginx:1.27-alpine"}},
	}, oldCompose
}

func TestU24bAFailedServiceRestartPutsTheOldImageBack(t *testing.T) {
	ctx := a12bDatabase(t)
	restore, oldCompose := u24bUpdatedService(t, ctx)

	job := A12bServiceLifecycle{ServiceID: 100, Action: "restart", PullLatest: true, Restore: restore, Exec: &u24bFailingTransport{}}
	if err := job.Handle(ctx); err == nil {
		t.Fatal("the restart on an unreachable server did not fail")
	}

	if image := u24bServiceImage(t, ctx, "service_applications", 1000); image != "nginx:1.27-alpine" {
		t.Fatalf("image of the application after the failed restart = %q, want the old one", image)
	}
	compose, err := db.Select[string](ctx, "select docker_compose_raw from services where id = 100")
	if err != nil || len(compose) != 1 || compose[0] != oldCompose {
		t.Fatalf("compose file after the failed restart = %q, %v; want the old one", compose, err)
	}
}

func TestU24bAServiceRestartThatStartsKeepsTheNewImage(t *testing.T) {
	ctx := a12bDatabase(t)
	restore, _ := u24bUpdatedService(t, ctx)

	transport := &a12bTransport{inspect: `{"Config":{"Labels":{"coolify.serviceUuid":"a12bserviceaaaaaaaaaaaaa","coolify.service.subUuid":"a12bappaaaaaaaaaaaaaaaaa","com.docker.compose.service":"web"}},"State":{"Status":"running","Health":{"Status":"healthy"}}}`}
	job := A12bServiceLifecycle{ServiceID: 100, Action: "restart", PullLatest: true, Restore: restore, Exec: transport}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("restart: %v", err)
	}

	if image := u24bServiceImage(t, ctx, "service_applications", 1000); image != "nginx:1.28-alpine" {
		t.Fatalf("image of the application after a restart that started = %q, want the new one", image)
	}
}

func TestU24bADatabaseRestartThatCannotStartPutsTheOldImageBack(t *testing.T) {
	ctx := a12bDatabase(t)
	// A destination of an unknown kind has no server: PHP answers
	// "Server is not functional" and restores.
	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id": 1, "uuid": "u24bdbaaaaaaaaaaaaaaaaaa", "name": "Database", "environment_id": 1,
		"destination_id": 0, "destination_type": "none",
		"image": "postgres:16.4-alpine", "status": "running:healthy",
		"postgres_user": "postgres", "postgres_password": crypt.NewEncrypted("secret"), "postgres_db": "postgres",
	}); err != nil {
		t.Fatalf("seed the database: %v", err)
	}

	job := DatabaseLifecycle{
		Kind: "standalone-postgresql", ID: 1, Action: "restart",
		Restore: &imagescan.ImageRestore{
			PinKeys: []string{"image-scan:start-pin:test"},
			Images:  []imagescan.RestoreImage{{Type: models.StandalonePostgresqlMorphName, ID: 1, Image: "postgres:16.1-alpine"}},
		},
	}
	if err := job.Handle(ctx); err == nil {
		t.Fatal("the restart of a database without a server did not fail")
	}

	if image := u24bServiceImage(t, ctx, "standalone_postgresqls", 1); image != "postgres:16.1-alpine" {
		t.Fatalf("image of the database after the failed restart = %q, want the old one", image)
	}
}
