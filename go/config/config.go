// Package config reads Coolify's own settings from the environment.
//
// Laravel Go reads its framework configuration (server, session, cache, queue,
// mail) from the environment on its own, but Coolify's .env uses its own names
// and defaults that do not fit the framework types:
//
//   - cache.default comes from CACHE_DRIVER, not CACHE_STORE;
//   - app.port comes from APP_PORT, not SERVER_PORT;
//   - database.pgsql gains a read/write split from DB_READ_HOST and DB_WRITE_HOST;
//   - the session lasts 10080 minutes and is always encrypted;
//   - the queue waits 86400 seconds before retrying a deployed job;
//   - constants holds the image tags, CDN URLs, SSH limits, and file versions.
//
// The gate in config_test.go compares this package with Laravel's own config
// repository for the same .env file (testdata/coolify.env). PHP null maps to
// the Go zero value, and PHP's loosely typed env() values map to typed Go
// fields: "8000" is an int, "false" is a bool.
//
// One Laravel distinction does not survive: the framework's Env treats an
// empty value as unset, so `MAIL_HOST=` falls back to the default instead of
// overriding it with "". Coolify's shipped .env files rely on defaults rather
// than explicit empty overrides, so the values are the same in practice.
package config

import (
	"strings"

	laravelconfig "go.laravel.com/config"
)

// Config is Coolify's application configuration.
type Config struct {
	App          App          `json:"app"`
	API          API          `json:"api"`
	Cache        Cache        `json:"cache"`
	Constants    Constants    `json:"constants"`
	Database     Database     `json:"database"`
	Hashing      Hashing      `json:"hashing"`
	Mail         Mail         `json:"mail"`
	Queue        Queue        `json:"queue"`
	Session      Session      `json:"session"`
	Subscription Subscription `json:"subscription"`
}

// Load reads Coolify's configuration from env.
//
// root is the directory that holds release.json and upstream.json, which
// provide the Coolify and helper image versions. The PHP app reads them from
// the repository root through config/constants.php.
func Load(env *laravelconfig.Env, root string) (Config, error) {
	versions, err := loadVersions(root)
	if err != nil {
		return Config{}, err
	}

	return Config{
		App:          appFromEnv(env),
		API:          apiFromEnv(env),
		Cache:        cacheFromEnv(env),
		Constants:    constantsFromEnv(env, versions),
		Database:     databaseFromEnv(env),
		Hashing:      hashingFromEnv(env),
		Mail:         mailFromEnv(env),
		Queue:        queueFromEnv(env),
		Session:      sessionFromEnv(env),
		Subscription: subscriptionFromEnv(env),
	}, nil
}

// App holds the settings of config/app.php.
type App struct {
	ID             string      `json:"id"`
	Port           int         `json:"port"`
	Name           string      `json:"name"`
	Env            string      `json:"env"`
	Debug          bool        `json:"debug"`
	ServerTiming   bool        `json:"server_timing"`
	URL            string      `json:"url"`
	AssetURL       string      `json:"asset_url"`
	Timezone       string      `json:"timezone"`
	Locale         string      `json:"locale"`
	FallbackLocale string      `json:"fallback_locale"`
	FakerLocale    string      `json:"faker_locale"`
	Key            string      `json:"key"`
	Cipher         string      `json:"cipher"`
	Maintenance    Maintenance `json:"maintenance"`
}

// Maintenance names the store that holds the maintenance mode flag.
type Maintenance struct {
	Driver string `json:"driver"`
	Store  string `json:"store"`
}

func appFromEnv(env *laravelconfig.Env) App {
	envName := env.String("APP_ENV", "production")

	return App{
		ID:             env.String("APP_ID", ""),
		Port:           env.Int("APP_PORT", 8000),
		Name:           env.String("APP_NAME", "Coolify"),
		Env:            envName,
		Debug:          env.Bool("APP_DEBUG", false),
		ServerTiming:   env.Bool("SERVER_TIMING_ENABLED", envName == "local"),
		URL:            env.String("APP_URL", "http://localhost"),
		AssetURL:       env.String("ASSET_URL", ""),
		Timezone:       "UTC",
		Locale:         "en",
		FallbackLocale: "en",
		FakerLocale:    "en_US",
		Key:            env.String("APP_KEY", ""),
		Cipher:         "AES-256-CBC",
		Maintenance: Maintenance{
			Driver: env.String("APP_MAINTENANCE_DRIVER", "cache"),
			Store:  env.String("APP_MAINTENANCE_STORE", "redis"),
		},
	}
}

// API holds the API rate limits of config/api.php.
type API struct {
	RateLimit              int `json:"rate_limit"`
	FailedRequestRateLimit int `json:"failed_request_rate_limit"`
}

func apiFromEnv(env *laravelconfig.Env) API {
	return API{
		RateLimit:              env.Int("API_RATE_LIMIT", 200),
		FailedRequestRateLimit: env.Int("API_FAILED_REQUEST_RATE_LIMIT", 30),
	}
}

// Cache holds the default store and key prefix of config/cache.php.
type Cache struct {
	Default string `json:"default"`
	Prefix  string `json:"prefix"`
}

func cacheFromEnv(env *laravelconfig.Env) Cache {
	return Cache{
		Default: env.String("CACHE_DRIVER", "redis"),
		Prefix:  env.String("CACHE_PREFIX", slug(env.String("APP_NAME", "laravel"), "_")+"_cache_"),
	}
}

// Hashing holds the password hashing settings of config/hashing.php.
type Hashing struct {
	Driver string      `json:"driver"`
	Bcrypt Bcrypt      `json:"bcrypt"`
	Argon  ArgonHasher `json:"argon"`
}

// Bcrypt controls the cost of new password hashes.
type Bcrypt struct {
	Rounds int `json:"rounds"`
}

// ArgonHasher holds the Argon2 cost settings.
type ArgonHasher struct {
	Memory  int `json:"memory"`
	Threads int `json:"threads"`
	Time    int `json:"time"`
}

func hashingFromEnv(env *laravelconfig.Env) Hashing {
	return Hashing{
		Driver: "bcrypt",
		Bcrypt: Bcrypt{Rounds: env.Int("BCRYPT_ROUNDS", 10)},
		Argon:  ArgonHasher{Memory: 65536, Threads: 1, Time: 4},
	}
}

// Queue holds the queue connections of config/queue.php.
type Queue struct {
	Default  string        `json:"default"`
	Redis    RedisQueue    `json:"redis"`
	Database DatabaseQueue `json:"database"`
	Failed   FailedQueue   `json:"failed"`
}

// RedisQueue is the Redis queue connection. Its retry window is a day, longer
// than any deployment it may run.
type RedisQueue struct {
	Connection  string `json:"connection"`
	Queue       string `json:"queue"`
	RetryAfter  int    `json:"retry_after"`
	BlockFor    *int   `json:"block_for"`
	AfterCommit bool   `json:"after_commit"`
}

// DatabaseQueue is the database queue connection.
type DatabaseQueue struct {
	Table       string `json:"table"`
	Queue       string `json:"queue"`
	RetryAfter  int    `json:"retry_after"`
	AfterCommit bool   `json:"after_commit"`
}

// FailedQueue stores jobs that exhausted their retries.
type FailedQueue struct {
	Driver   string `json:"driver"`
	Database string `json:"database"`
	Table    string `json:"table"`
}

func queueFromEnv(env *laravelconfig.Env) Queue {
	return Queue{
		Default: env.String("QUEUE_CONNECTION", "redis"),
		Redis: RedisQueue{
			Connection:  "default",
			Queue:       env.String("REDIS_QUEUE", "default"),
			RetryAfter:  86400,
			AfterCommit: true,
		},
		Database: DatabaseQueue{
			Table:       "jobs",
			Queue:       "default",
			RetryAfter:  90,
			AfterCommit: false,
		},
		Failed: FailedQueue{
			Driver:   env.String("QUEUE_FAILED_DRIVER", "database-uuids"),
			Database: env.String("DB_CONNECTION", "pgsql"),
			Table:    "failed_jobs",
		},
	}
}

// Session holds the session settings of config/session.php.
type Session struct {
	Driver        string `json:"driver"`
	Lifetime      int    `json:"lifetime"`
	ExpireOnClose bool   `json:"expire_on_close"`
	Encrypt       bool   `json:"encrypt"`
	Connection    string `json:"connection"`
	Table         string `json:"table"`
	Store         string `json:"store"`
	Cookie        string `json:"cookie"`
	XSRFCookie    string `json:"xsrf_cookie"`
	Path          string `json:"path"`
	Domain        string `json:"domain"`
	// Secure is nil when SESSION_SECURE_COOKIE is unset, which leaves the
	// decision to the request scheme. False means the cookie is never secure.
	Secure   *bool  `json:"secure"`
	HTTPOnly bool   `json:"http_only"`
	SameSite string `json:"same_site"`
}

func sessionFromEnv(env *laravelconfig.Env) Session {
	return Session{
		Driver:        env.String("SESSION_DRIVER", "database"),
		Lifetime:      env.Int("SESSION_LIFETIME", 10080),
		ExpireOnClose: false,
		Encrypt:       true,
		Connection:    env.String("SESSION_CONNECTION", ""),
		Table:         "sessions",
		Store:         env.String("SESSION_STORE", ""),
		Cookie:        env.String("SESSION_COOKIE", slug(env.String("APP_NAME", "laravel"), "_")+"_session"),
		XSRFCookie:    "XSRF-TOKEN",
		Path:          "/",
		Domain:        env.String("SESSION_DOMAIN", ""),
		Secure:        nullableBool(env, "SESSION_SECURE_COOKIE"),
		HTTPOnly:      true,
		SameSite:      "lax",
	}
}

// Subscription holds the billing settings of config/subscription.php. Cloud
// builds only: a self-hosted instance leaves the Stripe values empty.
type Subscription struct {
	Provider                  string `json:"provider"`
	StripeAPIKey              string `json:"stripe_api_key"`
	StripeWebhookSecret       string `json:"stripe_webhook_secret"`
	StripeExcludedPlans       string `json:"stripe_excluded_plans"`
	StripePriceDynamicMonthly string `json:"stripe_price_id_dynamic_monthly"`
	StripePriceDynamicYearly  string `json:"stripe_price_id_dynamic_yearly"`
}

func subscriptionFromEnv(env *laravelconfig.Env) Subscription {
	return Subscription{
		Provider:                  env.String("SUBSCRIPTION_PROVIDER", ""),
		StripeAPIKey:              env.String("STRIPE_API_KEY", ""),
		StripeWebhookSecret:       env.String("STRIPE_WEBHOOK_SECRET", ""),
		StripeExcludedPlans:       env.String("STRIPE_EXCLUDED_PLANS", ""),
		StripePriceDynamicMonthly: env.String("STRIPE_PRICE_ID_DYNAMIC_MONTHLY", ""),
		StripePriceDynamicYearly:  env.String("STRIPE_PRICE_ID_DYNAMIC_YEARLY", ""),
	}
}

// nullableBool reports the PHP boolean meaning of a set value, or nil when the
// variable is unset. Laravel's env() already turned "true" and "false" into
// booleans, and PHP counts every other non-empty string except "0" as true.
func nullableBool(env *laravelconfig.Env, name string) *bool {
	raw, ok := env.Lookup(name)
	if !ok {
		return nil
	}

	value := phpBool(raw)

	return &value
}

func phpBool(value string) bool {
	switch strings.ToLower(value) {
	case "", "0", "false", "(false)":
		return false
	}

	return true
}

// slug mirrors Str::slug for the ASCII application names Coolify uses.
func slug(value, separator string) string {
	var b strings.Builder
	pending := false

	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pending && b.Len() > 0 {
				b.WriteString(separator)
			}
			pending = false
			b.WriteRune(r)

			continue
		}
		pending = true
	}

	return b.String()
}
