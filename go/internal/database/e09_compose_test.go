package database_test

import (
	"strings"
	"testing"

	"app/internal/database"
)

// TestMysqlEnvironmentKeepsUserVariables proves the branches that the golden
// fixtures do not reach: a user-defined MYSQL_ROOT_PASSWORD wins over the
// column in the environment and in the health check, a user-defined Coolify
// variable wins over the default, and a dollar sign is escaped for Compose.
func TestMysqlEnvironmentKeepsUserVariables(t *testing.T) {
	resource := database.MysqlResource{
		Resource: database.Resource{
			UUID:            "goldenmysql0000000000001",
			Name:            "golden-mysql",
			Image:           "mysql:8.4",
			ProjectName:     "Golden Project",
			EnvironmentName: "production",
			Network:         "coolify",
			HealthCheck:     database.HealthCheck{Enabled: true, Interval: 15, Timeout: 5, Retries: 5, StartPeriod: 5},
			EnvironmentVariables: []database.Variable{
				{Key: "MYSQL_ROOT_PASSWORD", Value: "user$root"},
				{Key: "COOLIFY_APP_NAME", Value: "custom"},
			},
			IncludeCoolifyDefaultVariables: true,
		},
		MysqlRootPassword: "column-root",
		MysqlUser:         "golden",
		MysqlDatabase:     "golden",
		MysqlPassword:     "column-password",
	}

	environment := resource.Environment()

	assertExactlyOne(t, environment, "MYSQL_ROOT_PASSWORD=user$$root")
	assertExactlyOne(t, environment, "COOLIFY_APP_NAME=custom")
	for _, variable := range environment {
		if strings.HasPrefix(variable, "MYSQL_ROOT_PASSWORD=") && !strings.Contains(variable, "user$$root") {
			t.Errorf("the health check root password must follow the environment variable, got %q", variable)
		}
		if strings.HasPrefix(variable, "COOLIFY_APP_NAME=") && !strings.Contains(variable, "custom") {
			t.Errorf("a user-defined Coolify variable must win, got %q", variable)
		}
	}

	compose, err := database.MysqlComposeFile(resource)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(compose, "-puser$$root") {
		t.Errorf("the health check must use the user-defined root password, got:\n%s", compose)
	}
}

// TestMysqlComposeWithoutHealthcheck proves that a database with the health
// check turned off has no healthcheck block.
func TestMysqlComposeWithoutHealthcheck(t *testing.T) {
	resource := database.MysqlResource{
		Resource: database.Resource{
			UUID:            "goldenmysql0000000000001",
			Name:            "golden-mysql",
			Image:           "mysql:8.4",
			ProjectName:     "Golden Project",
			EnvironmentName: "production",
			Network:         "coolify",
			HealthCheck:     database.HealthCheck{Enabled: false, Interval: 15, Timeout: 5, Retries: 5, StartPeriod: 5},
		},
		MysqlRootPassword: "root",
		MysqlDatabase:     "golden",
	}

	compose, err := database.MysqlComposeFile(resource)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if strings.Contains(compose, "healthcheck:") {
		t.Errorf("a disabled health check must not be written, got:\n%s", compose)
	}
}

func assertExactlyOne(t *testing.T, values []string, expected string) {
	t.Helper()

	count := 0
	for _, value := range values {
		if value == expected {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected %q exactly once in %v, found %d", expected, values, count)
	}
}
