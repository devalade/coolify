package config

import (
	laravelconfig "go.laravel.com/config"
)

// Database holds the default connection, the PostgreSQL connections, and the
// Redis connections of config/database.php.
type Database struct {
	Default    string `json:"default"`
	Migrations string `json:"migrations"`
	Pgsql      Pgsql  `json:"pgsql"`
	Redis      Redis  `json:"redis"`
}

// Pgsql is the pgsql connection. Read and Write are set only when DB_READ_HOST
// asks for the read/write split.
type Pgsql struct {
	Driver          string   `json:"driver"`
	URL             string   `json:"url"`
	Host            string   `json:"host"`
	Port            int      `json:"port"`
	Database        string   `json:"database"`
	Username        string   `json:"username"`
	Password        string   `json:"password"`
	Charset         string   `json:"charset"`
	Prefix          string   `json:"prefix"`
	PrefixIndexes   bool     `json:"prefix_indexes"`
	SearchPath      string   `json:"search_path"`
	Timezone        string   `json:"timezone"`
	SSLMode         string   `json:"sslmode"`
	DisablePrepares bool     `json:"disable_prepares"`
	Read            *Replica `json:"read"`
	Write           *Replica `json:"write"`
	Sticky          bool     `json:"sticky"`
}

// Replica is one side of the read/write split.
type Replica struct {
	Host     []string `json:"host"`
	Port     int      `json:"port"`
	Username string   `json:"username"`
	Password string   `json:"password"`
}

// Redis holds the two Redis connections. The cache connection keeps its own
// database so flushing the cache leaves queue and session keys alone.
type Redis struct {
	Client  string          `json:"client"`
	Cluster string          `json:"cluster"`
	Prefix  string          `json:"prefix"`
	Default RedisConnection `json:"default"`
	Cache   RedisConnection `json:"cache"`
}

// RedisConnection is one Redis server and database.
type RedisConnection struct {
	URL      string `json:"url"`
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
	Port     int    `json:"port"`
	Database int    `json:"database"`
}

func databaseFromEnv(env *laravelconfig.Env) Database {
	return Database{
		Default:    env.String("DB_CONNECTION", "pgsql"),
		Migrations: "migrations",
		Pgsql:      pgsqlFromEnv(env),
		Redis: Redis{
			Client:  env.String("REDIS_CLIENT", "phpredis"),
			Cluster: env.String("REDIS_CLUSTER", "redis"),
			Prefix:  slug(env.String("APP_NAME", "laravel"), "_") + "_database_",
			Default: redisConnection(env, "REDIS_DB", 0),
			Cache:   redisConnection(env, "REDIS_CACHE_DB", 1),
		},
	}
}

func pgsqlFromEnv(env *laravelconfig.Env) Pgsql {
	host := env.String("DB_HOST", "coolify-db")
	port := env.Int("DB_PORT", 5432)
	username := env.String("DB_USERNAME", "coolify")
	password := env.String("DB_PASSWORD", "")

	pgsql := Pgsql{
		Driver:          "pgsql",
		URL:             env.String("DATABASE_URL", ""),
		Host:            host,
		Port:            port,
		Database:        env.String("DB_DATABASE", "coolify"),
		Username:        username,
		Password:        password,
		Charset:         "utf8",
		Prefix:          "",
		PrefixIndexes:   true,
		SearchPath:      "public",
		Timezone:        "UTC",
		SSLMode:         "prefer",
		DisablePrepares: env.Bool("DB_DISABLE_PREPARES", false),
	}

	if env.String("DB_READ_HOST", "") == "" {
		return pgsql
	}

	pgsql.Read = &Replica{
		Host:     hostList(env, "DB_READ_HOST", host),
		Port:     env.Int("DB_READ_PORT", port),
		Username: env.String("DB_READ_USERNAME", username),
		Password: env.String("DB_READ_PASSWORD", password),
	}
	pgsql.Write = &Replica{
		Host:     hostList(env, "DB_WRITE_HOST", host),
		Port:     env.Int("DB_WRITE_PORT", port),
		Username: env.String("DB_WRITE_USERNAME", username),
		Password: env.String("DB_WRITE_PASSWORD", password),
	}
	pgsql.Sticky = env.Bool("DB_STICKY", true)

	return pgsql
}

// hostList reads a comma-separated host list, falling back to a single host
// the way config/database.php does: an empty list means "use DB_HOST".
func hostList(env *laravelconfig.Env, name, fallback string) []string {
	if hosts := env.List(name); len(hosts) > 0 {
		return hosts
	}

	return []string{fallback}
}

func redisConnection(env *laravelconfig.Env, databaseVar string, database int) RedisConnection {
	return RedisConnection{
		URL:      env.String("REDIS_URL", ""),
		Host:     env.String("REDIS_HOST", "coolify-redis"),
		Username: env.String("REDIS_USERNAME", ""),
		Password: env.String("REDIS_PASSWORD", ""),
		Port:     env.Int("REDIS_PORT", 6379),
		Database: env.Int(databaseVar, database),
	}
}
