package api_test

// A-21b: the routes that the recorded cases cannot reach. PHP answers them
// after a container, a queued job, or a file: the application start, the
// migrate of a development instance, and the backup uploads that carry a file.
// The recorded cases in tests/Fixtures/api/a21b hold the refusals.

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/jobs"
	"app/tests/api"
)

const (
	a21bDeployToken = "4|a21b-deploy-secret-00000000000000000000"
	a21bWriteToken  = "2|a21b-write-secret-000000000000000000000"
)

const a21bUploadID = "0b0f6b6e-7d8c-4a5e-9a37-2a9f1c0d5e11"

func a21bJSON(t *testing.T, response *webtest.Response) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatalf("status %d, body %s: %v", response.Status, response.Body, err)
	}

	return body
}

func a21bSameJSON(got, want string) bool {
	var left, right any
	if json.Unmarshal([]byte(got), &left) != nil || json.Unmarshal([]byte(want), &right) != nil {
		return false
	}

	return reflect.DeepEqual(left, right)
}

func TestA21bStartQueuesADeployment(t *testing.T) {
	databaseURL := api.A00Seed(t, "a21b")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))
	queued := queuetest.New(client)
	deploy := client.WithHeader("Authorization", "Bearer "+a21bDeployToken).WithHeader("Accept", "application/json")

	first := deploy.Post("/api/v1/applications/a21b-app/start", nil)
	if first.Status != 200 {
		t.Fatalf("start: status %d, body %s", first.Status, first.Body)
	}
	body := a21bJSON(t, first)
	deploymentUUID, _ := body["deployment_uuid"].(string)
	if body["message"] != "Deployment request queued." || len(deploymentUUID) != 24 {
		t.Fatalf("start answered %s", first.Body)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool {
		return job.Job.DeploymentQueueID > 0
	})

	// The same commit is already waiting, so PHP answers the earlier uuid.
	second := a21bJSON(t, deploy.Post("/api/v1/applications/a21b-app/start", nil))
	if second["message"] != "Deployment already queued for this commit." || second["deployment_uuid"] == "" {
		t.Fatalf("second start answered %v", second)
	}

	forced := a21bJSON(t, deploy.Post("/api/v1/applications/a21b-app/start?force=true", nil))
	if forced["message"] != "Deployment request queued." || forced["deployment_uuid"] == second["deployment_uuid"] {
		t.Fatalf("forced start answered %v", forced)
	}
}

func TestA21bMigrateIsNotFoundOutsideDevelopment(t *testing.T) {
	databaseURL := api.A00Seed(t, "a21b")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))
	write := client.WithHeader("Authorization", "Bearer "+a21bWriteToken).WithHeader("Accept", "application/json")

	for _, path := range []string{"/api/v1/applications/a21b-app/migrate", "/api/v1/services/a21b-service/migrate"} {
		response := write.PostJSON(path, map[string]any{"destination_uuid": "a21b-swarm-destination"})
		if response.Status != 404 || response.Body != `{"message":""}` {
			t.Errorf("%s: status %d, body %s", path, response.Status, response.Body)
		}
	}
}

func TestA21bMigrateChecksItsBodyOnADevelopmentInstance(t *testing.T) {
	databaseURL := api.A00Seed(t, "a21b")
	env := api.A00Env(databaseURL)
	env["APP_ENV"] = "local"
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
	write := client.WithHeader("Authorization", "Bearer "+a21bWriteToken).WithHeader("Accept", "application/json")

	for _, path := range []string{"/api/v1/applications/a21b-app/migrate", "/api/v1/services/a21b-service/migrate"} {
		missing := a21bJSON(t, write.PostJSON(path, map[string]any{"migrate_volumes": "maybe"}))
		errors, _ := missing["errors"].(map[string]any)
		if missing["message"] != "Validation failed." || errors["destination_uuid"] == nil || errors["migrate_volumes"] == nil {
			t.Errorf("%s without a destination answered %v", path, missing)
		}

		extra := a21bJSON(t, write.PostJSON(path, map[string]any{"destination_uuid": "x", "name": "y"}))
		errors, _ = extra["errors"].(map[string]any)
		if errors["name"] != "This field is not allowed." {
			t.Errorf("%s with an extra field answered %v", path, extra)
		}

		response := write.PostJSON(path, map[string]any{"destination_uuid": "x", "migrate_volumes": false})
		if response.Status != 501 {
			t.Errorf("%s with a valid body: status %d, body %s", path, response.Status, response.Body)
		}
	}
}

func a21bUploadClient(t *testing.T) (*laraveltest.Client, string) {
	t.Helper()

	databaseURL := api.A00Seed(t, "a21b")
	base := t.TempDir()
	env := api.A00Env(databaseURL)
	env["APP_BASE_PATH"] = base

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env)), base
}

func a21bChunk(client *laraveltest.Client, path, name string, index, total int, data []byte) *webtest.Response {
	fields := url.Values{"upload_id": {a21bUploadID}}
	if total > 1 {
		fields.Set("dzuuid", a21bUploadID)
		fields.Set("dzchunkindex", strconv.Itoa(index))
		fields.Set("dztotalchunkcount", strconv.Itoa(total))
	}

	return client.Upload(path, fields, webtest.File{Field: "file", Name: name, Content: data})
}

func TestA21bDatabaseUploadReceivesChunksAndKeepsTheFile(t *testing.T) {
	client, base := a21bUploadClient(t)
	write := client.WithHeader("Authorization", "Bearer "+a21bWriteToken).WithHeader("Accept", "application/json")
	path := "/api/v1/databases/a21b-postgres/imports/uploads"

	first := a21bChunk(write, path, "dump.sql", 0, 2, []byte("select 1;\n"))
	if first.Status != 200 {
		t.Fatalf("first chunk: status %d, body %s", first.Status, first.Body)
	}
	progress := a21bJSON(t, first)
	if progress["upload_id"] != a21bUploadID || progress["done"] != float64(50) || progress["status"] != true {
		t.Fatalf("first chunk answered %v", progress)
	}

	last := a21bChunk(write, path, "dump.sql", 1, 2, []byte("select 2;\n"))
	if last.Status != 201 {
		t.Fatalf("last chunk: status %d, body %s", last.Status, last.Body)
	}
	done := a21bJSON(t, last)
	if done["upload_id"] != a21bUploadID || done["filename"] != "dump.sql" || done["size"] != float64(20) || done["mime_type"] != "text/plain" {
		t.Fatalf("last chunk answered %v", done)
	}

	staged := filepath.Join(base, "storage", "app", "upload", "imports", "10", "a21b-postgres", a21bUploadID, "restore")
	content, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("read the staged file: %v", err)
	}
	if string(content) != "select 1;\nselect 2;\n" {
		t.Fatalf("staged file holds %q", content)
	}
}

func TestA21bDatabaseUploadRefusesWhatPHPRefuses(t *testing.T) {
	client, _ := a21bUploadClient(t)
	write := client.WithHeader("Authorization", "Bearer "+a21bWriteToken).WithHeader("Accept", "application/json")
	path := "/api/v1/databases/a21b-postgres/imports/uploads"

	badName := a21bChunk(write, path, "dump.exe", 0, 1, []byte("MZ"))
	if badName.Status != 422 || !a21bSameJSON(badName.Body, `{"message":"Validation failed.","errors":{"file":["Unsupported backup file extension."]}}`) {
		t.Errorf("a bad extension: status %d, body %s", badName.Status, badName.Body)
	}

	tooBig := write.Upload(path, url.Values{"upload_id": {a21bUploadID}, "dzTotalFilesize": {"10737418241"}},
		webtest.File{Field: "file", Name: "dump.sql", Content: []byte("a")})
	if tooBig.Status != 422 || !a21bSameJSON(tooBig.Body, `{"message":"Validation failed.","errors":{"file":["The backup exceeds the 10 GiB limit."]}}`) {
		t.Errorf("a declared size over the limit: status %d, body %s", tooBig.Status, tooBig.Body)
	}
}

func TestA21bServiceDatabaseUploadKeepsAWholeFile(t *testing.T) {
	client, base := a21bUploadClient(t)
	write := client.WithHeader("Authorization", "Bearer "+a21bWriteToken).WithHeader("Accept", "application/json")
	path := "/api/v1/services/a21b-service/databases/a21b-db-postgres/imports/uploads"

	response := a21bChunk(write, path, "dump.sql", 0, 1, []byte("select 1;\n"))
	if response.Status != 201 {
		t.Fatalf("upload: status %d, body %s", response.Status, response.Body)
	}
	body := a21bJSON(t, response)
	if body["filename"] != "dump.sql" || body["size"] != float64(10) {
		t.Fatalf("upload answered %v", body)
	}
	staged := filepath.Join(base, "storage", "app", "upload", "imports", "10", "a21b-db-postgres", a21bUploadID, "restore")
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("the staged file is missing: %v", err)
	}
}
