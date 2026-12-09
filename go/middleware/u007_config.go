package middleware

import laravelconfig "go.laravel.com/config"

// u007Settings holds the values the remaining PHP web middleware read from
// the environment. Configure fills them once at startup, like Laravel's
// read-only config repository.
type u007Settings struct {
	// MaintenanceDriver is app.maintenance.driver: "file" reads
	// storage/framework/down, anything else reads the maintenance store.
	MaintenanceDriver string
	// MaintenanceStore names the cache store of the maintenance flag. Empty
	// means the default cache store, which is what a Coolify install sets both
	// to (redis).
	MaintenanceStore string
	// ServerTiming is app.server_timing: whether to add the Server-Timing
	// headers.
	ServerTiming bool
	// PlainHTTPCookieNames enables the PHP cookie-name split for plain HTTP.
	// PHP applies it whenever SESSION_SECURE_COOKIE is unset, but the Go
	// framework's session and the U0-00 cross-stack gate read the configured
	// name, so an instance opts in.
	PlainHTTPCookieNames bool
}

var u007Config = u007Settings{MaintenanceDriver: "cache"}

// U007Configure reads the settings of app/config.php that only this task uses.
func U007Configure(env *laravelconfig.Env) {
	envName := env.String("APP_ENV", "production")

	u007Config = u007Settings{
		MaintenanceDriver:    env.String("APP_MAINTENANCE_DRIVER", "cache"),
		MaintenanceStore:     env.String("APP_MAINTENANCE_STORE", ""),
		ServerTiming:         env.Bool("SERVER_TIMING_ENABLED", envName == "local"),
		PlainHTTPCookieNames: env.Bool("SESSION_HTTP_COOKIE_NAMES", false),
	}
}
