package notifications_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// n05Application is the application the PHP fixture builds: shop in the
// Production environment of the Acme Platform project.
func n05Application(fqdn ...*string) *models.Application {
	domain := n05StringPtr("shop.example.com")
	if len(fqdn) > 0 {
		domain = fqdn[0]
	}

	return &models.Application{
		ID:              1,
		UUID:            "application-uuid",
		Name:            "shop",
		FQDN:            domain,
		GitRepository:   "https://github.com/acme/shop.git",
		GitBranch:       "main",
		RestartCount:    4,
		MaxRestartCount: 5,
		Environment: &models.Environment{
			ID:      1,
			Name:    "production",
			UUID:    "environment-uuid",
			Project: &models.Project{ID: 1, UUID: "project-uuid", Name: "Acme Platform"},
		},
	}
}

// n05Preview is pull request 12 of the application.
func n05Preview(application *models.Application) *models.ApplicationPreview {
	return &models.ApplicationPreview{
		ID:              7,
		UUID:            "preview-uuid",
		PullRequestID:   12,
		FQDN:            n05StringPtr("pr-12.example.com"),
		RestartCount:    4,
		MaxRestartCount: 3,
		ApplicationID:   application.ID,
		Application:     application,
	}
}

// n05Deployment is one deployment row with the commit details of the fixture.
func n05Deployment(uuid, status, commit, message string) *models.ApplicationDeploymentQueue {
	return &models.ApplicationDeploymentQueue{
		ID:             1,
		ApplicationID:  "1",
		DeploymentUUID: uuid,
		Commit:         commit,
		CommitMessage:  n05StringPtr(message),
		Status:         models.ApplicationDeploymentStatus(status),
	}
}

// n05Server is the production server of the fixture.
func n05Server() *models.Server {
	return &models.Server{ID: 1, UUID: "server-uuid", Name: "production"}
}

// n05Recipient is a team whose email settings decide the commit details.
func n05Recipient(commitDetails bool) *notifications.Recipient {
	return &notifications.Recipient{
		Settings: models.TeamNotificationSettings{
			Email: &models.EmailNotificationSettings{
				DeploymentCommitDetailsEmailNotifications: commitDetails,
			},
		},
	}
}

// n05JSON wraps a gate result as the deployment model stores it.
func n05JSON(value map[string]any) *db.JSON[map[string]any] {
	column := db.NewJSON(value)

	return &column
}

// n05StringPtr returns a pointer to value.
func n05StringPtr(value string) *string { return &value }

// n05IntPtr returns a pointer to value.
func n05IntPtr(value int64) *int64 { return &value }

// n05PrepareDatabase builds a database of this task's own with the GitHub App
// that the source scenario reads, and returns its URL.
func n05PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the notification fixture test")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n05")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	if _, err := db.Exec(ctx, "drop table if exists github_apps cascade"); err != nil {
		t.Fatalf("drop github_apps: %v", err)
	}
	ddl, err := n05CreateTableSQL(string(dump), "github_apps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, ddl); err != nil {
		t.Fatalf("create github_apps: %v", err)
	}
	if _, err := db.Exec(ctx, "alter table github_apps add primary key (id)"); err != nil {
		t.Fatalf("add the github_apps primary key: %v", err)
	}
	if err := db.Table("github_apps").Insert(ctx, db.Values{
		"id":       1,
		"uuid":     "github-app-uuid",
		"name":     "Acme",
		"api_url":  "https://api.github.com",
		"html_url": "https://github.com",
		"team_id":  1,
	}); err != nil {
		t.Fatalf("insert the GitHub App: %v", err)
	}

	return targetURL.String()
}

// n05CreateTableSQL cuts one CREATE TABLE out of the PHP schema.
func n05CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}
