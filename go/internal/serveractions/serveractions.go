// Package serveractions ports the server actions of app/Actions/Server that
// are not validation and installation: Docker cleanup, Sentinel, SSH key
// rotation, the Cloudflare tunnel, package updates and automatic security
// updates.
//
// An action builds the same remote command batch as its PHP action and runs it
// through an Executor, so a golden test records the calls without a server.
package serveractions

import (
	"context"
	"encoding/base64"
	"strconv"
	"time"

	"app/internal/proxy"
	"app/models"
)

// ExecOptions change one remote call. The zero value sends the batch as root
// with the configured timeout, like instant_remote_process().
type ExecOptions struct {
	// NoSudo leaves the sudo prefix off on a non-root server.
	NoSudo bool
	// DisableMultiplexing opens a new connection for this call.
	DisableMultiplexing bool
	// MaxAttempts limits the connection retries. 1 makes one attempt only.
	MaxAttempts int
	// Timeout bounds the whole call. Zero uses the configured timeout.
	Timeout time.Duration
}

// Executor runs one batch of commands on a server and returns the trimmed
// stdout. An error means the remote command exited non-zero.
type Executor interface {
	Execute(ctx context.Context, commands []string, options ExecOptions) (string, error)
}

// quote wraps a value in single quotes the way escapeshellarg does.
func quote(value string) string {
	return proxy.ShellQuote(value)
}

// base64Encode is PHP's base64_encode.
func base64Encode(value string) string {
	return base64.StdEncoding.EncodeToString([]byte(value))
}

// itoa renders an integer the way PHP casts ints to strings.
func itoa(value int) string {
	return strconv.Itoa(value)
}

// ProxyPath is Server::proxyPath(): the proxy directory of the server.
func ProxyPath(server *models.Server, basePath string) string {
	path := basePath + "/proxy"

	switch server.ProxyType() {
	case models.ProxyTraefik:
		path += "/"
	case models.ProxyCaddy:
		path += "/caddy"
	case models.ProxyNginx:
		path += "/nginx"
	}

	return path
}
