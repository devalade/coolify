package commands_test

// J-06b: cleanup:stucked-resources and services:delete ask E-26's DeleteResource
// job to remove a resource, so the rows of the resource and of its parts go away
// instead of staying behind as orphans.

import (
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/models"
)

func TestJ06bCleanupStuckedResourcesDeletesTheResources(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j06Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": "project-1", "name": "Project", "team_id": 1})
	j06Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": "environment-1", "name": "production", "project_id": 1})

	// A soft-deleted application with the rows that it owns.
	j06Insert(t, ctx, "applications", db.Values{
		"id": 900, "uuid": "application-900", "name": "Deleted app", "environment_id": 1,
		"git_repository": "https://example.com/repo.git", "git_branch": "main", "build_pack": "nixpacks",
		"deleted_at": time.Now(),
	})
	j06Insert(t, ctx, "application_settings", db.Values{"id": 900, "application_id": 900})
	j06Insert(t, ctx, "environment_variables", db.Values{
		"id": 900, "uuid": "variable-900", "key": "APP_ENV", "value": "production",
		"resourceable_type": models.ApplicationMorphName, "resourceable_id": 900,
	})
	j06Insert(t, ctx, "local_persistent_volumes", db.Values{
		"id": 900, "uuid": "volume-900", "name": "app-data", "mount_path": "/data",
		"resource_type": models.ApplicationMorphName, "resource_id": 900,
	})
	j06Insert(t, ctx, "application_previews", db.Values{
		"id": 901, "uuid": "preview-901", "pull_request_id": 7,
		"pull_request_html_url": "https://example.com/pull/7", "application_id": 900,
	})
	// A preview whose application is already gone.
	j06Insert(t, ctx, "application_previews", db.Values{
		"id": 903, "uuid": "preview-903", "pull_request_id": 8,
		"pull_request_html_url": "https://example.com/pull/8", "application_id": 9999,
	})

	// A soft-deleted service with one container of each kind.
	j06Insert(t, ctx, "services", db.Values{
		"id": 950, "uuid": "service-950", "name": "Deleted service", "environment_id": 1,
		"docker_compose_raw": "services: {}", "deleted_at": time.Now(),
	})
	j06Insert(t, ctx, "service_applications", db.Values{"id": 951, "uuid": "service-app-951", "name": "web", "service_id": 950})
	j06Insert(t, ctx, "service_databases", db.Values{"id": 952, "uuid": "service-db-952", "name": "db", "service_id": 950})

	// A soft-deleted standalone database with a volume and a variable.
	j06Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 970, "uuid": "database-970", "name": "Deleted database", "postgres_password": "secret",
		"environment_id": 1, "destination_type": "", "destination_id": 0, "deleted_at": time.Now(),
	})
	j06Insert(t, ctx, "local_persistent_volumes", db.Values{
		"id": 971, "uuid": "volume-971", "name": "database-data", "mount_path": "/data",
		"resource_type": models.StandalonePostgresqlMorphName, "resource_id": 970,
	})
	j06Insert(t, ctx, "environment_variables", db.Values{
		"id": 972, "uuid": "variable-972", "key": "POSTGRES_DB", "value": "app",
		"resourceable_type": models.StandalonePostgresqlMorphName, "resourceable_id": 970,
	})

	client.Command("cleanup:stucked-resources").
		AssertSuccessful().
		AssertOutputContains("Deleting stuck application: Deleted app").
		AssertOutputContains("Deleting stuck service: Deleted service").
		AssertOutputContains("Deleting stuck standalone-postgresql: Deleted database")

	for _, table := range []string{
		"applications",
		"application_settings",
		"application_previews",
		"services",
		"service_applications",
		"service_databases",
		"standalone_postgresqls",
		"environment_variables",
		"local_persistent_volumes",
	} {
		if count := j06Count(t, ctx, table, ""); count != 0 {
			t.Fatalf("%s still has %d rows after the cleanup", table, count)
		}
	}
}

func TestJ06bServicesDeleteDeletesTheResources(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j06Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": "project-1", "name": "Project", "team_id": 1})
	j06Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": "environment-1", "name": "production", "project_id": 1})

	for _, application := range []struct {
		id   int64
		name string
	}{{960, "Doomed app"}, {961, "Kept app"}} {
		j06Insert(t, ctx, "applications", db.Values{
			"id": application.id, "uuid": "application-" + application.name, "name": application.name,
			"environment_id": 1, "git_repository": "https://example.com/repo.git",
			"git_branch": "main", "build_pack": "nixpacks",
		})
		j06Insert(t, ctx, "application_settings", db.Values{"id": application.id, "application_id": application.id})
	}
	j06Insert(t, ctx, "environment_variables", db.Values{
		"id": 962, "uuid": "variable-962", "key": "APP_ENV", "value": "production",
		"resourceable_type": models.ApplicationMorphName, "resourceable_id": 960,
	})

	j06Insert(t, ctx, "services", db.Values{
		"id": 950, "uuid": "service-950", "name": "Doomed service", "environment_id": 1,
		"docker_compose_raw": "services: {}",
	})
	j06Insert(t, ctx, "service_applications", db.Values{"id": 951, "uuid": "service-app-951", "name": "web", "service_id": 950})

	j06Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 970, "uuid": "database-970", "name": "Doomed database", "postgres_password": "secret",
		"environment_id": 1, "destination_type": "", "destination_id": 0,
	})

	client.Command("services:delete",
		laraveltest.Answer("What service do you want to delete?", "Application"),
		laraveltest.Answer("What application do you want to delete?", "Doomed app"),
		laraveltest.Answer("Are you sure you want to delete all selected resources?", "yes"),
	).AssertSuccessful()

	if count := j06Count(t, ctx, "applications", "id = 960"); count != 0 {
		t.Fatal("the selected application was kept")
	}
	if count := j06Count(t, ctx, "applications", "id = 961"); count != 1 {
		t.Fatal("the application that was not selected was deleted")
	}
	if count := j06Count(t, ctx, "environment_variables", "id = 962"); count != 0 {
		t.Fatal("the variables of the deleted application were kept")
	}

	client.Command("services:delete",
		laraveltest.Answer("What service do you want to delete?", "Service"),
		laraveltest.Answer("What service do you want to delete?", "Doomed service"),
		laraveltest.Answer("Are you sure you want to delete all selected resources?", "yes"),
	).AssertSuccessful()

	if count := j06Count(t, ctx, "services", "id = 950"); count != 0 {
		t.Fatal("the selected service was kept")
	}
	if count := j06Count(t, ctx, "service_applications", "id = 951"); count != 0 {
		t.Fatal("the container of the deleted service was kept")
	}

	client.Command("services:delete",
		laraveltest.Answer("What service do you want to delete?", "Database"),
		laraveltest.Answer("What database do you want to delete?", "Doomed database (PostgreSQL)"),
		laraveltest.Answer("Are you sure you want to delete all selected resources?", "yes"),
	).AssertSuccessful()

	if count := j06Count(t, ctx, "standalone_postgresqls", "id = 970"); count != 0 {
		t.Fatal("the selected database was kept")
	}
}
