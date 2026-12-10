package servertransfer_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/servertransfer"
	"app/models"
)

// TestE20eApplyDestinationMovesTheResource proves the last step of a resource
// migration: the destination changes, an application loses its added networks,
// a service reports its children as stopped, and a file storage is saved again.
func TestE20eApplyDestinationMovesTheResource(t *testing.T) {
	dsn := e20eDatabaseNamed(t, "coolify_e20e_finalize")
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
			{"id": 1, "uuid": "e20ekey0000000000000011", "name": "key", "private_key": "x", "team_id": 1},
		},
		"servers": {
			{"id": 1, "uuid": "e20eserver000000000011", "name": "old", "ip": "203.0.113.10", "team_id": 1, "private_key_id": 1},
			{"id": 2, "uuid": "e20eserver000000000012", "name": "new", "ip": "203.0.113.11", "team_id": 1, "private_key_id": 1},
		},
		"standalone_dockers": {
			{"id": 1, "uuid": "e20edocker000000000011", "name": "old", "network": "coolify", "server_id": 1},
			{"id": 2, "uuid": "e20edocker000000000012", "name": "new", "network": "coolify", "server_id": 2},
		},
		"projects": {
			{"id": 1, "uuid": "e20eproject00000000011", "name": "Acme", "team_id": 1},
		},
		"environments": {
			{"id": 1, "uuid": "e20eenv0000000000000011", "name": "production", "project_id": 1},
		},
		"applications": {
			{"id": 1, "uuid": "e20eapp0000000000000011", "name": "alpha", "git_repository": "acme/alpha", "git_branch": "main", "build_pack": "dockerfile", "environment_id": 1, "destination_type": "App\\Models\\StandaloneDocker", "destination_id": 1, "status": "running:healthy"},
		},
		"additional_destinations": {
			{"id": 1, "application_id": 1, "server_id": 2, "standalone_docker_id": 2, "status": "running"},
		},
		"services": {
			{"id": 1, "uuid": "e20eservice000000000011", "name": "stack", "environment_id": 1, "server_id": 1, "docker_compose_raw": "services: {}"},
		},
		"service_applications": {
			{"id": 1, "uuid": "e20esvcapp0000000000011", "name": "web", "service_id": 1, "status": "running"},
		},
		"service_databases": {
			{"id": 1, "uuid": "e20esvcdb00000000000011", "name": "db", "service_id": 1, "status": "running"},
		},
		"local_file_volumes": {
			{"id": 1, "uuid": "e20evolume0000000000011", "fs_path": "/data/coolify/applications/e20eapp0000000000000011/config.json", "fs_path_hash": "hash-1", "resource_type": "App\\Models\\Application", "resource_id": 1},
			{"id": 2, "uuid": "e20evolume0000000000012", "fs_path": "/etc/hosts", "fs_path_hash": "hash-2", "is_host_file": true, "resource_type": "App\\Models\\Application", "resource_id": 1},
		},
	})

	labels := make([]int64, 0)
	storages := make([]int64, 0)
	options := servertransfer.E20eFinalizeOptions{
		RegenerateLabels: func(_ context.Context, applicationID int64) error {
			labels = append(labels, applicationID)

			return nil
		},
		ResaveStorage: func(_ context.Context, fileVolumeID int64) error {
			storages = append(storages, fileVolumeID)

			return nil
		},
	}
	destination := servertransfer.E20eDestination{Type: models.StandaloneDockerMorphName, ID: 2, ServerID: 2}
	if err := servertransfer.E20eApplyDestination(ctx, "application", 1, destination, options); err != nil {
		t.Fatalf("apply the application destination: %v", err)
	}

	application, err := model.Find[models.Application](ctx, 1)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.DestinationID == nil || *application.DestinationID != 2 {
		t.Fatalf("destination_id = %v, want 2", application.DestinationID)
	}
	if application.DestinationType == nil || *application.DestinationType != models.StandaloneDockerMorphName {
		t.Fatalf("destination_type = %v", application.DestinationType)
	}
	if application.Status != "exited" {
		t.Fatalf("status = %q, want exited", application.Status)
	}
	if added, err := db.Table("additional_destinations").Where("application_id", "=", 1).Count(ctx); err != nil || added != 0 {
		t.Fatalf("added networks = %d (err %v), want 0", added, err)
	}
	if len(labels) != 1 || labels[0] != 1 {
		t.Fatalf("labels regenerated for %v, want [1]", labels)
	}
	if len(storages) != 1 || storages[0] != 1 {
		t.Fatalf("file storages saved = %v, want [1] (a host file is skipped)", storages)
	}

	if err := servertransfer.E20eApplyDestination(ctx, "service", 1, destination, options); err != nil {
		t.Fatalf("apply the service destination: %v", err)
	}
	service, err := model.Find[models.Service](ctx, 1)
	if err != nil {
		t.Fatalf("load the service: %v", err)
	}
	if service.DestinationID == nil || *service.DestinationID != 2 || service.ServerID == nil || *service.ServerID != 2 {
		t.Fatalf("service destination = %v server = %v, want 2 and 2", service.DestinationID, service.ServerID)
	}
	for _, table := range []string{"service_applications", "service_databases"} {
		status, err := db.Table(table).Where("service_id", "=", 1).Value[string](ctx, "status")
		if err != nil || status != "exited" {
			t.Fatalf("%s status = %q (err %v), want exited", table, status, err)
		}
	}
}
