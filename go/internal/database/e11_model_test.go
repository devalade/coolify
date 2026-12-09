package database

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"

	"app/models"
)

// TestE11ModelAdaptersBuildTheEngineCommand proves that the model adapters
// pass the engine settings of the three models to the start engine: the
// command, the password and the environment list of each engine. The golden
// transcript covers the engine itself; this covers the rows it reads.
func TestE11ModelAdaptersBuildTheEngineCommand(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	server := &models.Server{UUID: "goldenserver000000000001", Name: "golden-server", IP: "10.0.0.1", User: "root"}
	environment := &models.Environment{Name: "production", Project: &models.Project{Name: "Golden Project"}}

	cases := []struct {
		name     string
		resource E11Resource
		command  string
		password string
	}{
		{
			name: "redis",
			resource: RedisResource(&models.StandaloneRedis{
				UUID:                           "goldenredis0000000000001",
				Name:                           "golden-redis",
				Image:                          "redis:7.4-alpine",
				LimitsMemory:                   "0",
				HealthCheckEnabled:             true,
				HealthCheckInterval:            15,
				HealthCheckTimeout:             5,
				HealthCheckRetries:             5,
				HealthCheckStartPeriod:         5,
				IncludeCoolifyDefaultVariables: true,
			}, server, environment, "coolify",
				[]models.LocalPersistentVolume{{Name: "redis-data-goldenredis0000000000001", MountPath: "/data"}},
				nil, nil,
				[]models.EnvironmentVariable{
					{Key: "REDIS_PASSWORD", Value: &crypt.Encrypted[string]{Value: "fixture-redis-password"}},
					{Key: "REDIS_USERNAME", Value: &crypt.Encrypted[string]{Value: "default"}},
				}, now),
			command:  "redis-server --requirepass 'fixture-redis-password' --appendonly yes",
			password: "fixture-redis-password",
		},
		{
			name: "keydb",
			resource: KeydbResource(&models.StandaloneKeydb{
				UUID:                           "goldenkeydb0000000000001",
				Name:                           "golden-keydb",
				Image:                          "eqalpha/keydb:latest",
				KeydbPassword:                  crypt.Encrypted[string]{Value: "fixture-keydb-password"},
				LimitsMemory:                   "0",
				HealthCheckEnabled:             true,
				HealthCheckInterval:            15,
				HealthCheckTimeout:             5,
				HealthCheckRetries:             5,
				HealthCheckStartPeriod:         5,
				IncludeCoolifyDefaultVariables: true,
			}, server, environment, "coolify",
				[]models.LocalPersistentVolume{{Name: "keydb-data-goldenkeydb0000000000001", MountPath: "/data"}},
				nil, nil, nil, now),
			command:  "keydb-server --requirepass 'fixture-keydb-password' --appendonly yes",
			password: "fixture-keydb-password",
		},
		{
			name: "dragonfly",
			resource: DragonflyResource(&models.StandaloneDragonfly{
				UUID:                           "goldendragonfly000000001",
				Name:                           "golden-dragonfly",
				Image:                          "docker.dragonflydb.io/dragonflydb/dragonfly",
				DragonflyPassword:              crypt.Encrypted[string]{Value: "fixture-dragonfly-password"},
				LimitsMemory:                   "0",
				HealthCheckEnabled:             true,
				HealthCheckInterval:            15,
				HealthCheckTimeout:             5,
				HealthCheckRetries:             5,
				HealthCheckStartPeriod:         5,
				IncludeCoolifyDefaultVariables: true,
			}, server, environment, "coolify",
				[]models.LocalPersistentVolume{{Name: "dragonfly-data-goldendragonfly000000001", MountPath: "/data"}},
				nil, nil, nil, now),
			command:  "dragonfly --requirepass 'fixture-dragonfly-password'",
			password: "fixture-dragonfly-password",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			kind, err := e11KindOf(testCase.resource.Type)
			if err != nil {
				t.Fatal(err)
			}
			if testCase.resource.ProjectName != "Golden Project" || testCase.resource.EnvironmentName != "production" {
				t.Fatalf("project %q, environment %q", testCase.resource.ProjectName, testCase.resource.EnvironmentName)
			}

			variables, password, fromSecretManager := e11Environment(testCase.resource, kind)
			if password != testCase.password {
				t.Fatalf("password %q, want %q", password, testCase.password)
			}
			if !e08HasKey(variables, "REDIS_PASSWORD") {
				t.Fatalf("no REDIS_PASSWORD in %v", variables)
			}

			compose, err := e11ComposeFile(testCase.resource, kind, variables, password, fromSecretManager)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(compose, "command: \""+testCase.command+"\"") {
				t.Fatalf("compose has no command %q:\n%s", testCase.command, compose)
			}
			if !strings.Contains(compose, "REDIS_PASSWORD="+testCase.password) {
				t.Fatalf("compose has no REDIS_PASSWORD:\n%s", compose)
			}
		})
	}
}

// TestE11StartRefusesAnotherEngine keeps a misrouted action from starting a
// database with the command of another engine.
func TestE11StartRefusesAnotherEngine(t *testing.T) {
	_, err := StartRedis(nil, nil, E11Resource{Type: E11KeydbType})
	if err == nil || !strings.Contains(err.Error(), "start redis") {
		t.Fatalf("StartRedis started a keydb database: %v", err)
	}
}
