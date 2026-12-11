package bootstrap

// J-10: the framework reads DATABASE_URL and REDIS_URL, and the PHP .env has
// the parts (DB_HOST, DB_PASSWORD, REDIS_PASSWORD, ...). The URLs are built in
// code, with url.UserPassword, because the generated passwords are base64 and
// contain / + = characters that break a URL put together by string
// interpolation in a compose file.

import (
	"net"
	"net/url"
	"strconv"

	"go.laravel.com/config"

	"app/middleware"
)

// j10Present reports whether any of the variables is set in the environment.
func j10Present(env *config.Env, names ...string) bool {
	for _, name := range names {
		if _, ok := env.Lookup(name); ok {
			return true
		}
	}

	return false
}

// j10DatabaseURL builds the Postgres URL from the PHP variables and their
// defaults (config/database.php). It returns "" when DATABASE_URL is set or no
// DB_* variable is, so the framework keeps its own handling.
func j10DatabaseURL(env *config.Env) string {
	if env.String("DATABASE_URL", "") != "" ||
		!j10Present(env, "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD") {
		return ""
	}

	target := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(env.String("DB_USERNAME", "coolify"), env.String("DB_PASSWORD", "")),
		Host:   net.JoinHostPort(env.String("DB_HOST", "coolify-db"), strconv.Itoa(env.Int("DB_PORT", 5432))),
		Path:   "/" + env.String("DB_DATABASE", "coolify"),
	}

	return target.String()
}

// j10RedisURL builds the Redis URL from REDIS_HOST, REDIS_PORT, REDIS_USERNAME
// and REDIS_PASSWORD. It returns "" when REDIS_URL is set or none of them is.
func j10RedisURL(env *config.Env) string {
	if env.String("REDIS_URL", "") != "" ||
		!j10Present(env, "REDIS_HOST", "REDIS_PORT", "REDIS_USERNAME", "REDIS_PASSWORD") {
		return ""
	}

	target := url.URL{
		Scheme: "redis",
		Host:   net.JoinHostPort(env.String("REDIS_HOST", "coolify-redis"), strconv.Itoa(env.Int("REDIS_PORT", 6379))),
	}
	username, password := env.String("REDIS_USERNAME", ""), env.String("REDIS_PASSWORD", "")
	if username != "" || password != "" {
		target.User = url.UserPassword(username, password)
	}

	return target.String()
}

// j10ApplyConnectionURLs fills the database and Redis URLs the framework did
// not get, and adds the connection that keeps PHP's cache database.
func j10ApplyConnectionURLs(cfg *config.Config, env *config.Env) {
	if built := j10DatabaseURL(env); built != "" {
		cfg.Database.Connection.URL = built
	}

	if built := j10RedisURL(env); built != "" {
		for name, connection := range cfg.Redis.Connections {
			connection.URL = built
			cfg.Redis.Connections[name] = connection
		}
	}

	// The queue and the locks use database 0 and the Go cache REDIS_CACHE_DB
	// (2 in the compose file), because PHP's optimize:clear flushes database
	// 1 at every start. The maintenance flag that PHP's `artisan down` writes
	// lives in PHP's cache, database 1.
	cfg.Redis.Connections[middleware.J10PHPCacheConnection] = config.RedisConnection{
		URL: cfg.Redis.Connections["default"].URL,
		DB:  env.Int("REDIS_PHP_CACHE_DB", 1),
	}
}
