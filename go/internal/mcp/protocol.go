// Package mcp serves the Coolify MCP server: the Model Context Protocol over
// HTTP for a team API token, as App\Mcp\Servers\CoolifyServer does.
//
// The package holds the protocol (JSON-RPC 2.0), the tool registry, and the
// response shape that the PHP server returns ({data, _actions?, _pagination?}).
// Tools enforce the token team themselves, because an MCP tool may be called
// without an HTTP route of its own.
package mcp

import "encoding/json"

const (
	// ServerName is the name tools/list and initialize report.
	ServerName = "Coolify"
	// ServerVersion is the version of the MCP surface, not of Coolify.
	ServerVersion = "0.3.0"

	// LatestProtocolVersion is the protocol version this server speaks.
	LatestProtocolVersion = "2025-06-18"

	// SessionHeader carries the session id of a streamable HTTP client.
	SessionHeader = "Mcp-Session-Id"
	// ProtocolHeader carries the protocol version of a client request.
	ProtocolHeader = "MCP-Protocol-Version"
)

// supportedProtocols are the versions a client may negotiate. A client that
// asks for one of them keeps it, as the specification allows.
var supportedProtocols = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

// JSON-RPC 2.0 error codes, plus the ones the MCP specification reserves.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// Request is one JSON-RPC request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// IsNotification reports whether the request carries no id, so it expects no
// response at all.
func (r Request) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Error is a JSON-RPC error object.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Response is one JSON-RPC response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Content is one item of a tool result. The Coolify server answers every tool
// with one text item that holds JSON.
type Content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// CallResult is the result of tools/call.
type CallResult struct {
	Content []Content `json:"content"`
	IsError bool      `json:"isError"`
}

// TextResult builds a CallResult with one text item.
func TextResult(text string, isError bool) CallResult {
	return CallResult{Content: []Content{{Type: "text", Text: text}}, IsError: isError}
}
