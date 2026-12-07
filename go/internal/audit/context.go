package audit

import (
	"context"

	"app/models"
)

type tokenKey struct{}
type requestKey struct{}
type mcpBridgeKey struct{}

// WithToken attaches the personal access token that made the request, so an
// event recorded further down the call chain names its actor. The API
// middleware attaches it once the token is authenticated.
func WithToken(ctx context.Context, token *models.PersonalAccessToken) context.Context {
	return context.WithValue(ctx, tokenKey{}, token)
}

// TokenFromContext returns the token attached with WithToken, or nil.
func TokenFromContext(ctx context.Context) *models.PersonalAccessToken {
	token, _ := ctx.Value(tokenKey{}).(*models.PersonalAccessToken)

	return token
}

// WithRequest attaches the request details of an event, for a lookup that has
// no *web.Request of its own.
func WithRequest(ctx context.Context, request *Request) context.Context {
	return context.WithValue(ctx, requestKey{}, request)
}

// RequestFromContext returns the request attached with WithRequest, or nil.
func RequestFromContext(ctx context.Context) *Request {
	request, _ := ctx.Value(requestKey{}).(*Request)

	return request
}

// WithMCPBridge marks an event that an MCP tool recorded through a REST
// controller, so an api. event is recorded as mcp. instead.
func WithMCPBridge(ctx context.Context) context.Context {
	return context.WithValue(ctx, mcpBridgeKey{}, true)
}

func mcpBridge(ctx context.Context) bool {
	marked, _ := ctx.Value(mcpBridgeKey{}).(bool)

	return marked
}
