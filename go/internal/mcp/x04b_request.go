package mcp

import (
	"context"

	"go.laravel.com/web"
)

// x04bRequestKey carries the MCP HTTP request, so a tool that runs a REST
// route can build the subrequest from the same kernel, session, and config as
// /mcp itself.
type x04bRequestKey struct{}

// X04BWithRequest attaches the HTTP request of the MCP call.
func X04BWithRequest(ctx context.Context, request *web.Request) context.Context {
	return context.WithValue(ctx, x04bRequestKey{}, request)
}

// X04BRequestFromContext returns the HTTP request of the MCP call.
func X04BRequestFromContext(ctx context.Context) *web.Request {
	request, _ := ctx.Value(x04bRequestKey{}).(*web.Request)

	return request
}
