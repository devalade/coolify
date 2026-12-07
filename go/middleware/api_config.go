// Package middleware holds the API gateway of the Coolify REST API: Sanctum
// token authentication, the team and access of a token, token abilities, the
// instance API switch with its IP allowlist, the sensitive-data flags, and the
// throttle for clients that keep failing.
//
// The middleware run under /api/v1, in the order PHP applies them:
// auth:sanctum, api.token.team, ApiAllowed, api.sensitive, api.ability.
package middleware

import laravelconfig "go.laravel.com/config"

// apiSettings holds the values the API middleware read from the environment.
// Configure fills them once at startup, before any request is served, like
// Laravel's read-only config repository.
type apiSettings struct {
	// Cloud is true when this instance runs on Coolify Cloud, where the
	// instance API switch and the IP allowlist do not apply.
	Cloud bool
	// FailedRequestRateLimit is how many failed requests one client may send
	// per minute before it gets 429. Zero turns the throttle off.
	FailedRequestRateLimit int
	// FailedTokenNotifier warns the team of a token that keeps failing, once a
	// day. The notifications wave fills it in; nil sends nothing.
	FailedTokenNotifier FailedTokenNotifier
}

var settings = apiSettings{FailedRequestRateLimit: 30}

// Configure reads the API settings from env.
func Configure(env *laravelconfig.Env) {
	settings = apiSettings{
		Cloud:                  !env.Bool("SELF_HOSTED", true),
		FailedRequestRateLimit: env.Int("API_FAILED_REQUEST_RATE_LIMIT", 30),
	}
}

// SetFailedTokenNotifier installs the once-a-day warning for a team whose API
// token keeps failing, and returns the previous notifier.
func SetFailedTokenNotifier(notify FailedTokenNotifier) FailedTokenNotifier {
	previous := settings.FailedTokenNotifier
	settings.FailedTokenNotifier = notify

	return previous
}
