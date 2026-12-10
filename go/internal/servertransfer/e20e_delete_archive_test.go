package servertransfer_test

import (
	"context"
	"strconv"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/servertransfer"
	"app/models"
)

// TestE20eDeleteArchiveRemovesTheTransferredServer proves that deleting the
// archive of a transferred server removes its resources from Coolify only, and
// leaves the applications that only used the server as a second destination.
func TestE20eDeleteArchiveRemovesTheTransferredServer(t *testing.T) {
	dsn := e20eDatabaseNamed(t, "coolify_e20e_archive")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
	}))
	ctx := client.Context()
	e20bInsertRows(t, ctx, map[string][]db.Values{
		"teams": {
			{"id": 1, "name": "Acme", "personal_team": false},
		},
		"private_keys": {
			{"id": 1, "uuid": "e20ekey0000000000000021", "name": "key", "private_key": "x", "team_id": 1},
		},
		"servers": {
			{"id": 1, "uuid": "e20eserver000000000021", "name": "transferred", "ip": "203.0.113.20", "team_id": 1, "private_key_id": 1, "server_metadata": db.NewJSON(map[string]any{"transfer": map[string]any{"status": "transferred"}})},
			{"id": 2, "uuid": "e20eserver000000000022", "name": "other", "ip": "203.0.113.21", "team_id": 1, "private_key_id": 1},
		},
		"standalone_dockers": {
			{"id": 1, "uuid": "e20edocker000000000021", "name": "coolify", "network": "coolify", "server_id": 1},
			{"id": 2, "uuid": "e20edocker000000000022", "name": "coolify", "network": "coolify", "server_id": 2},
		},
		"projects": {
			{"id": 1, "uuid": "e20eproject00000000021", "name": "Acme", "team_id": 1},
		},
		"environments": {
			{"id": 1, "uuid": "e20eenv0000000000000021", "name": "production", "project_id": 1},
		},
		"applications": {
			{"id": 1, "uuid": "e20eapp0000000000000021", "name": "here", "git_repository": "acme/here", "git_branch": "main", "build_pack": "dockerfile", "environment_id": 1, "destination_type": "App\\Models\\StandaloneDocker", "destination_id": 1},
			{"id": 2, "uuid": "e20eapp0000000000000022", "name": "elsewhere", "git_repository": "acme/elsewhere", "git_branch": "main", "build_pack": "dockerfile", "environment_id": 1, "destination_type": "App\\Models\\StandaloneDocker", "destination_id": 2},
		},
		"additional_destinations": {
			{"id": 1, "application_id": 2, "server_id": 1, "standalone_docker_id": 1, "status": "running"},
		},
		"standalone_postgresqls": {
			{"id": 1, "uuid": "e20edb00000000000000021", "name": "db", "postgres_password": "x", "destination_type": "App\\Models\\StandaloneDocker", "destination_id": 1},
		},
		"services": {
			{"id": 1, "uuid": "e20eservice000000000021", "name": "stack", "environment_id": 1, "server_id": 1, "docker_compose_raw": "services: {}"},
		},
	})

	deleted := make([]string, 0)
	claimer := servertransfer.NewClaimer(servertransfer.ClaimerOptions{
		ClearLocalSSH: func(context.Context, *models.Server) {},
		DeleteResource: func(_ context.Context, kind string, id int64) error {
			deleted = append(deleted, kind+":"+strconv.FormatInt(id, 10))

			return nil
		},
	})
	server, err := model.Find[models.Server](ctx, 1)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if err := claimer.DeleteArchive(ctx, &server); err != nil {
		t.Fatalf("delete the archive: %v", err)
	}

	want := []string{"application:1", "standalone-postgresql:1", "service:1"}
	if len(deleted) != len(want) {
		t.Fatalf("deleted %v, want %v", deleted, want)
	}
	for index := range want {
		if deleted[index] != want[index] {
			t.Fatalf("deleted %v, want %v", deleted, want)
		}
	}
	if _, err := model.Find[models.Server](ctx, 1); !db.IsNotFound(err) {
		t.Fatalf("the archive still exists: %v", err)
	}
	if _, err := model.Find[models.Application](ctx, 2); err != nil {
		t.Fatalf("the application of another server was deleted: %v", err)
	}
	if added, err := db.Table("additional_destinations").Where("server_id", "=", 1).Count(ctx); err != nil || added != 0 {
		t.Fatalf("additional destinations = %d (err %v), want 0", added, err)
	}

	active, err := model.Find[models.Server](ctx, 2)
	if err != nil {
		t.Fatalf("load the other server: %v", err)
	}
	if err := claimer.DeleteArchive(ctx, &active); err == nil {
		t.Fatal("deleting a server that is not transferred away succeeded")
	}
}
