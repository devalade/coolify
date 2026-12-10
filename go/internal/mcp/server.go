package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"app/internal/audit"
	"app/models"
)

// Prompt is one MCP prompt: a guided workflow an agent may ask for.
type Prompt struct {
	Name        string
	Description string
	Arguments   []PromptArgument
	Render      func(args map[string]string) string
}

// PromptArgument is one argument of a prompt.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// Resource is one MCP resource, fixed or templated.
type Resource struct {
	URI         string
	Template    string
	Name        string
	Description string
	MIMEType    string
	Read        func(ctx context.Context, uri string) (string, error)
}

// Server is the Coolify MCP server: its tools, prompts, and resources.
type Server struct {
	Instructions string
	Tools        []Tool
	Prompts      []Prompt
	Resources    []Resource
}

// HTTPResult is the body and status a transport answers with.
type HTTPResult struct {
	// Status is the HTTP status. 202 means the request was a notification.
	Status int
	// Body is the JSON-RPC response. Empty for a notification.
	Body []byte
	// SessionID is the session a client should repeat, on initialize only.
	SessionID string
}

// Handle reads one JSON-RPC payload, which may be a batch, and answers it.
func (s *Server) Handle(ctx context.Context, body []byte) HTTPResult {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return HTTPResult{Status: 200, Body: jsonrpcError(nil, CodeParseError, "Parse error", nil)}
	}

	if strings.HasPrefix(trimmed, "[") {
		var batch []Request
		if err := json.Unmarshal(body, &batch); err != nil {
			return HTTPResult{Status: 200, Body: jsonrpcError(nil, CodeParseError, "Parse error", nil)}
		}

		responses := make([]Response, 0, len(batch))
		for _, request := range batch {
			if request.IsNotification() {
				s.dispatch(ctx, request)
				continue
			}
			responses = append(responses, s.answer(ctx, request))
		}
		if len(responses) == 0 {
			return HTTPResult{Status: 202}
		}

		return HTTPResult{Status: 200, Body: mustMarshal(responses)}
	}

	var request Request
	if err := json.Unmarshal(body, &request); err != nil {
		return HTTPResult{Status: 200, Body: jsonrpcError(nil, CodeParseError, "Parse error", nil)}
	}
	if request.IsNotification() {
		s.dispatch(ctx, request)

		return HTTPResult{Status: 202}
	}

	response := s.answer(ctx, request)

	sessionID := ""
	if request.Method == "initialize" {
		sessionID = newSessionID()
	}

	return HTTPResult{Status: 200, Body: mustMarshal(response), SessionID: sessionID}
}

// answer runs one request and wraps its result or error.
func (s *Server) answer(ctx context.Context, request Request) Response {
	result, rpcErr := s.dispatch(ctx, request)
	if rpcErr != nil {
		return Response{JSONRPC: "2.0", ID: request.ID, Error: rpcErr}
	}

	return Response{JSONRPC: "2.0", ID: request.ID, Result: result}
}

// dispatch calls the method of one request. A notification returns no result.
func (s *Server) dispatch(ctx context.Context, request Request) (any, *Error) {
	switch request.Method {
	case "initialize":
		return s.initialize(request.Params), nil
	case "notifications/initialized", "notifications/cancelled", "notifications/roots/list_changed":
		return nil, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.listTools(ctx, request.Params)
	case "tools/call":
		return s.callTool(ctx, request.Params)
	case "prompts/list":
		return s.listPrompts(request.Params)
	case "prompts/get":
		return s.getPrompt(request.Params)
	case "resources/list":
		return s.listResources(), nil
	case "resources/templates/list":
		return s.listResourceTemplates(), nil
	case "resources/read":
		return s.readResource(ctx, request.Params)
	}

	return nil, &Error{Code: CodeMethodNotFound, Message: "Method not found: " + request.Method}
}

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

func (s *Server) initialize(params json.RawMessage) any {
	requested := initializeParams{}
	_ = json.Unmarshal(params, &requested)

	version := LatestProtocolVersion
	if supportedProtocols[requested.ProtocolVersion] {
		version = requested.ProtocolVersion
	}

	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
			"resources": map[string]any{"listChanged": false, "subscribe": false},
		},
		"serverInfo":   map[string]any{"name": ServerName, "version": ServerVersion},
		"instructions": s.Instructions,
	}
}

// VisibleTools lists the tools the actor may use: a tool needs its ability,
// and a team-level tool needs a token that covers the whole team.
func (s *Server) VisibleTools(actor Actor) []Tool {
	tools := make([]Tool, 0, len(s.Tools))
	for _, tool := range s.Tools {
		if tool.TeamLevel && !actor.WholeTeam {
			continue
		}
		if !actor.Can(tool.RequiredAbility()) {
			continue
		}
		tools = append(tools, tool)
	}

	return tools
}

// FindTool returns a tool the actor may use.
func (s *Server) FindTool(actor Actor, name string) (Tool, bool) {
	for _, tool := range s.VisibleTools(actor) {
		if tool.Name == name {
			return tool, true
		}
	}

	return Tool{}, false
}

type listParams struct {
	Cursor string `json:"cursor"`
}

func (s *Server) listTools(ctx context.Context, params json.RawMessage) (any, *Error) {
	actor, _ := ActorFrom(ctx)

	tools := s.VisibleTools(actor)
	offset, err := parseCursor(params)
	if err != nil {
		return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
	}
	if offset > len(tools) {
		offset = len(tools)
	}

	end := offset + PageSize
	next := ""
	if end < len(tools) {
		next = strconv.Itoa(end)
	} else {
		end = len(tools)
	}

	page := make([]map[string]any, 0, end-offset)
	for _, tool := range tools[offset:end] {
		schema := tool.Schema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		page = append(page, map[string]any{
			"name":        tool.Name,
			"description": tool.Description,
			"inputSchema": schema,
			"annotations": tool.Annotation(),
		})
	}

	result := map[string]any{"tools": page}
	if next != "" {
		result["nextCursor"] = next
	}

	return result, nil
}

// PageSize is how many tools one tools/list page holds. The Coolify server
// returns its whole catalog in one page.
const PageSize = 100

func parseCursor(params json.RawMessage) (int, error) {
	list := listParams{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &list); err != nil {
			return 0, fmt.Errorf("cursor is invalid: %w", err)
		}
	}
	if list.Cursor == "" {
		return 0, nil
	}

	offset, err := strconv.Atoi(list.Cursor)
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("cursor is invalid.")
	}

	return offset, nil
}

type callParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *Error) {
	call := callParams{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &call); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: "Invalid params: " + err.Error()}
		}
	}
	if call.Name == "" {
		return nil, &Error{Code: CodeInvalidParams, Message: "Tool name is required."}
	}

	actor, _ := ActorFrom(ctx)
	tool, ok := s.FindTool(actor, call.Name)
	if !ok {
		return nil, &Error{Code: CodeInvalidParams, Message: "Unknown tool: " + call.Name}
	}

	if !actor.Can(tool.RequiredAbility()) {
		s.auditTool(ctx, actor, tool.Name, "denied", map[string]any{
			"reason":           "missing_ability",
			"required_ability": tool.RequiredAbility(),
		})

		return TextResult("Missing required permissions: "+tool.RequiredAbility(), true), nil
	}

	result, err := tool.Run(ctx, Args(call.Arguments))
	if err != nil {
		s.auditTool(ctx, actor, tool.Name, "error", map[string]any{"reason": err.Error()})

		return TextResult(err.Error(), true), nil
	}

	visible := make(map[string]bool, len(s.Tools))
	for _, candidate := range s.VisibleTools(actor) {
		visible[candidate.Name] = true
	}

	s.auditTool(ctx, actor, tool.Name, "success", nil)

	payload, err := json.Marshal(result.Payload(func(name string) bool { return visible[name] }))
	if err != nil {
		return nil, &Error{Code: CodeInternalError, Message: "Encoding the tool result failed."}
	}

	return TextResult(string(payload), false), nil
}

func (s *Server) auditTool(ctx context.Context, actor Actor, tool, outcome string, extra map[string]any) {
	context := map[string]any{
		"tool":    tool,
		"team_id": actor.TeamID,
		"outcome": outcome,
	}
	for key, value := range extra {
		context[key] = value
	}

	level := models.AuditLevelInfo
	if outcome != "success" {
		level = models.AuditLevelWarning
	}

	audit.Log(ctx, "mcp.tool.called", context, level)
}

func (s *Server) listPrompts(params json.RawMessage) (any, *Error) {
	prompts := make([]map[string]any, 0, len(s.Prompts))
	for _, prompt := range s.Prompts {
		entry := map[string]any{"name": prompt.Name, "description": prompt.Description}
		if len(prompt.Arguments) > 0 {
			entry["arguments"] = prompt.Arguments
		}
		prompts = append(prompts, entry)
	}

	return map[string]any{"prompts": prompts}, nil
}

type getPromptParams struct {
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments"`
}

func (s *Server) getPrompt(params json.RawMessage) (any, *Error) {
	request := getPromptParams{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &request); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: "Invalid params: " + err.Error()}
		}
	}

	for _, prompt := range s.Prompts {
		if prompt.Name != request.Name {
			continue
		}

		return map[string]any{
			"description": prompt.Description,
			"messages": []map[string]any{{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": prompt.Render(request.Arguments)},
			}},
		}, nil
	}

	return nil, &Error{Code: CodeInvalidParams, Message: "Unknown prompt: " + request.Name}
}

func (s *Server) listResources() any {
	resources := make([]map[string]any, 0, len(s.Resources))
	for _, resource := range s.Resources {
		if resource.Template != "" {
			continue
		}
		resources = append(resources, map[string]any{
			"uri":         resource.URI,
			"name":        resource.Name,
			"description": resource.Description,
			"mimeType":    resource.MIMEType,
		})
	}

	return map[string]any{"resources": resources}
}

func (s *Server) listResourceTemplates() any {
	templates := make([]map[string]any, 0, len(s.Resources))
	for _, resource := range s.Resources {
		if resource.Template == "" {
			continue
		}
		templates = append(templates, map[string]any{
			"uriTemplate": resource.Template,
			"name":        resource.Name,
			"description": resource.Description,
			"mimeType":    resource.MIMEType,
		})
	}

	return map[string]any{"resourceTemplates": templates}
}

type readResourceParams struct {
	URI string `json:"uri"`
}

func (s *Server) readResource(ctx context.Context, params json.RawMessage) (any, *Error) {
	request := readResourceParams{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &request); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: "Invalid params: " + err.Error()}
		}
	}
	if request.URI == "" {
		return nil, &Error{Code: CodeInvalidParams, Message: "uri is required."}
	}

	for _, resource := range s.Resources {
		if resource.Read == nil || !matchesURI(resource, request.URI) {
			continue
		}

		text, err := resource.Read(ctx, request.URI)
		if err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
		}

		return map[string]any{"contents": []map[string]any{{
			"uri":      request.URI,
			"mimeType": resource.MIMEType,
			"text":     text,
		}}}, nil
	}

	return nil, &Error{Code: CodeInvalidParams, Message: "Resource not found: " + request.URI}
}

func matchesURI(resource Resource, uri string) bool {
	if resource.URI != "" {
		return resource.URI == uri
	}
	if resource.Template == "" {
		return false
	}

	prefix, suffix, found := strings.Cut(resource.Template, "{")
	if !found {
		return resource.Template == uri
	}
	_, tail, found := strings.Cut(suffix, "}")
	if !found {
		return false
	}
	if !strings.HasPrefix(uri, prefix) || !strings.HasSuffix(uri, tail) {
		return false
	}

	return len(uri) > len(prefix)+len(tail)
}

// TemplateArgument returns the {name} value of a templated resource URI.
func TemplateArgument(resource Resource, uri string) string {
	prefix, suffix, found := strings.Cut(resource.Template, "{")
	if !found {
		return ""
	}
	_, tail, found := strings.Cut(suffix, "}")
	if !found {
		return ""
	}

	trimmed := strings.TrimSuffix(strings.TrimPrefix(uri, prefix), tail)

	return trimmed
}

func mustMarshal(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		return jsonrpcError(nil, CodeInternalError, "Encoding the response failed.", nil)
	}

	return encoded
}

func jsonrpcError(id json.RawMessage, code int, message string, data any) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}

	return mustMarshal(Response{JSONRPC: "2.0", ID: id, Error: &Error{Code: code, Message: message, Data: data}})
}
