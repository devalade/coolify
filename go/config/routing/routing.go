// Package routing splits requests between the Go application and the PHP
// application while the port is in progress.
//
// GO_ROUTE_PREFIXES lists the path prefixes that Go answers, one prefix per
// entry, each flagged independently. When GO_ROUTE_UPSTREAM names the PHP
// application, every other request is forwarded to it, so one entrypoint
// serves both stacks. Both variables are unset by default: Go then answers
// every request itself.
package routing

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"
)

const (
	// PrefixesVariable holds the comma-separated path prefixes Go answers.
	PrefixesVariable = "GO_ROUTE_PREFIXES"
	// UpstreamVariable holds the base URL of the PHP application.
	UpstreamVariable = "GO_ROUTE_UPSTREAM"
)

// Config is the split between the two applications.
type Config struct {
	// Prefixes are the paths Go answers, such as "/api/v1" and "/webhooks".
	Prefixes []string
	// Upstream is the PHP application that receives every other request.
	// When nil, the Go application answers alone.
	Upstream *url.URL
}

// FromEnv reads the split from GO_ROUTE_PREFIXES and GO_ROUTE_UPSTREAM. A
// malformed upstream is recorded on env, so the application reports it at
// startup, and leaves the proxy off rather than forwarding to nowhere.
func FromEnv(env *config.Env) Config {
	return Config{
		Prefixes: env.List(PrefixesVariable),
		Upstream: env.Value(UpstreamVariable, (*url.URL)(nil), parseUpstream),
	}
}

func parseUpstream(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil {
		return nil, fmt.Errorf("isn't a URL: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("isn't an absolute URL such as http://coolify:8080")
	}

	return parsed, nil
}

// RoutesToGo reports whether path belongs to the Go application. A prefix
// matches whole path segments only, so "/api/v1" matches "/api/v1/teams" but
// not "/api/v10". A prefix of "/" sends every path to Go.
func (c Config) RoutesToGo(path string) bool {
	path = "/" + strings.Trim(path, "/")

	for _, prefix := range c.Prefixes {
		prefix = "/" + strings.Trim(prefix, "/")
		if prefix == "/" || path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}

	return false
}

// Middleware returns the middleware that forwards requests outside the Go
// prefixes to the PHP application, or nil when no upstream is set.
func (c Config) Middleware() web.Middleware {
	if c.Upstream == nil {
		return nil
	}

	return Proxy{Config: c}
}
