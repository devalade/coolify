package tests

import (
	"os"
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/tests/dbname"
)

func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	environment := map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	// RefreshDatabase keeps its copies beside the database DATABASE_URL names.
	// A per-checkout base keeps those copies per checkout too.
	if databaseURL := os.Getenv("DATABASE_URL"); databaseURL != "" {
		environment["DATABASE_URL"] = dbname.URL(databaseURL)
	}

	with = append([]laraveltest.Option{
		laraveltest.Env(environment),
		laraveltest.RefreshDatabase,
	}, with...)

	return laraveltest.New(t, bootstrap.Options(), with...)
}
