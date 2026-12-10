// Package mcpserver serves the Coolify MCP server at /mcp: the tools, prompts,
// and resources of App\Mcp, over the Model Context Protocol.
//
// The route authenticates a team API token with the same middleware as
// /api/v1. Every tool then enforces the token team on its own, because the MCP
// surface and the REST API must never disagree about who may read what.
package mcpserver

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/mcp"
	"app/middleware"
	"app/models"
)

// X04MaxBodyBytes caps one MCP request body, which carries only a tool call.
const X04MaxBodyBytes = 1_048_576

// X04Endpoint answers POST /mcp with one JSON-RPC exchange.
func X04Endpoint(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return x04JSON(http.StatusMethodNotAllowed, map[string]any{"message": "Use POST for MCP requests."})
	}

	if version := r.Header.Get(mcp.ProtocolHeader); version != "" && !x04SupportedProtocol(version) {
		return x04JSON(http.StatusBadRequest, map[string]any{"message": "Unsupported MCP protocol version: " + version})
	}

	body, err := x04ReadBody(r)
	if err != nil {
		return x04JSON(http.StatusRequestEntityTooLarge, map[string]any{"message": err.Error()})
	}

	actor, err := x04Actor(r)
	if err != nil {
		return x04JSON(http.StatusUnauthorized, map[string]any{"message": err.Error()})
	}

	ctx := mcp.WithActor(r.Context(), actor)
	ctx = mcp.X04BWithRequest(ctx, r)
	ctx = audit.WithToken(ctx, middleware.CurrentAPIToken(r.Context()))
	ctx = audit.WithRequest(ctx, audit.FromRequest(r))

	result := x04Server().Handle(ctx, body)

	response := &web.Response{
		Status: result.Status,
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
	if result.Status != http.StatusAccepted {
		response.Body = result.Body
	}
	if result.SessionID != "" {
		response.Header.Set(mcp.SessionHeader, result.SessionID)
	}

	return response
}

func x04SupportedProtocol(version string) bool {
	switch version {
	case "2025-06-18", "2025-03-26", "2024-11-05":
		return true
	}

	return false
}

func x04ReadBody(r *web.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}

	limited := io.LimitReader(r.Body, X04MaxBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read the MCP request: %w", err)
	}
	if len(body) > X04MaxBodyBytes {
		return nil, fmt.Errorf("Request data is too large.")
	}

	return body, nil
}

// x04Actor reads the token, its team, and the access the token covers.
func x04Actor(r *web.Request) (mcp.Actor, error) {
	user := models.CurrentUser(r.Context())
	token := middleware.CurrentAPIToken(r.Context())
	if user == nil || token == nil {
		return mcp.Actor{}, fmt.Errorf("Unauthenticated.")
	}

	teamID, ok := middleware.A16TeamID(r.Context())
	if !ok {
		return mcp.Actor{}, fmt.Errorf("Invalid token.")
	}

	wholeTeam, err := middleware.X04CoversWholeTeam(r.Context())
	if err != nil {
		return mcp.Actor{}, fmt.Errorf("check the access of API token %d: %w", token.ID, err)
	}

	abilities := []string{}
	if token.Abilities != nil {
		abilities = token.Abilities.V
	}

	return mcp.Actor{UserID: user.ID, TeamID: teamID, Abilities: abilities, WholeTeam: wholeTeam}, nil
}

func x04JSON(status int, body any) *web.Response {
	return web.JSON(body).WithStatus(status)
}

// x04Server builds the tool registry once: it is stateless, so one value
// serves every request.
var (
	x04Instance *mcp.Server
	x04Once     sync.Once
)

func x04Server() *mcp.Server {
	x04Once.Do(func() {
		x04Instance = x04BuildServer()
	})

	return x04Instance
}

func x04BuildServer() *mcp.Server {
	server := &mcp.Server{
		Instructions: strings.TrimSpace(x04Instructions),
		Prompts:      x04Prompts(),
		Resources:    x04Resources(),
	}
	server.Tools = x04Tools()

	return server
}
