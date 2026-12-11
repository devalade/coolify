package bootstrap

import (
	"net/url"
	"testing"

	"go.laravel.com/config"
)

// A password that install.sh could generate, plus every character a URL
// treats as a separator.
const j10HardPassword = "a/b+c=d@e:f?g#h%i j"

func TestJ10TheDatabaseURLKeepsAPasswordWithReservedCharacters(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"DB_HOST":     "coolify-db",
		"DB_USERNAME": "coolify",
		"DB_PASSWORD": j10HardPassword,
	})

	built := j10DatabaseURL(env)
	parsed, err := url.Parse(built)
	if err != nil {
		t.Fatalf("parse %q: %v", built, err)
	}
	if password, _ := parsed.User.Password(); password != j10HardPassword || parsed.User.Username() != "coolify" {
		t.Fatalf("user = %q password = %q, want the original password back", parsed.User.Username(), password)
	}
	if parsed.Scheme != "postgres" || parsed.Host != "coolify-db:5432" || parsed.Path != "/coolify" {
		t.Fatalf("url = %q, want PHP's defaults for the port and the database name", built)
	}
}

func TestJ10TheRedisURLKeepsAPasswordWithReservedCharacters(t *testing.T) {
	env := config.NewEnv(map[string]string{"REDIS_PASSWORD": j10HardPassword})

	built := j10RedisURL(env)
	parsed, err := url.Parse(built)
	if err != nil {
		t.Fatalf("parse %q: %v", built, err)
	}
	if password, _ := parsed.User.Password(); password != j10HardPassword || parsed.Host != "coolify-redis:6379" {
		t.Fatalf("url = %q, want host coolify-redis:6379 and the original password", built)
	}
}

func TestJ10AGivenURLOrNoPHPVariablesLeavesTheFrameworkAlone(t *testing.T) {
	given := config.NewEnv(map[string]string{"DATABASE_URL": "postgres://x@y/z", "DB_PASSWORD": "p", "REDIS_URL": "redis://r", "REDIS_PASSWORD": "p"})
	if j10DatabaseURL(given) != "" || j10RedisURL(given) != "" {
		t.Fatal("a DATABASE_URL or REDIS_URL that is set must win")
	}

	none := config.NewEnv(map[string]string{})
	if j10DatabaseURL(none) != "" || j10RedisURL(none) != "" {
		t.Fatal("without any DB_* or REDIS_* variable nothing is built")
	}
}

func TestJ10ThePHPPortsAndNamesAreUsed(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"DB_HOST": "db.internal", "DB_PORT": "6432", "DB_DATABASE": "app", "DB_USERNAME": "u",
		"REDIS_HOST": "cache.internal", "REDIS_PORT": "6380",
	})
	if got := j10DatabaseURL(env); got != "postgres://u:@db.internal:6432/app" {
		t.Fatalf("database url = %q", got)
	}
	if got := j10RedisURL(env); got != "redis://cache.internal:6380" {
		t.Fatalf("redis url = %q", got)
	}
}
