package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/internal/mcp"
	"app/middleware"
)

// x04bRestAction is one REST action of a RestActionTool: the method, the PHP
// path with its placeholders, and the Go handler of the same route. GoPath is
// empty when the port has no handler for the route yet, and the action then
// answers an explicit error instead of calling another route.
type x04bRestAction struct {
	Name        string
	Method      string
	Ability     string
	Confirm     bool
	Description string
	Path        string
	GoPath      string
	Handler     web.Handler
	// Variants holds the routes of an action that serves several resources,
	// such as environment variables of an application, database, or service.
	Variants []x04bRestVariant
}

// x04bRestVariant is one resource-specific route of an action.
type x04bRestVariant struct {
	Resource string
	PHPPath  string
	GoPath   string
	Handler  web.Handler
}

// x04bRestTool is one ported RestActionTool: the tool metadata and its actions.
type x04bRestTool struct {
	Name            string
	Description     string
	ReadOnly        bool
	Destructive     bool
	DataDescription string
	PathParamOrder  []string
	PathParams      map[string]string
	Actions         []x04bRestAction
}

// x04bRestPaths are the routes MCP never reaches, as CallsRestApi blocks them.
var x04bRestPaths = []string{
	"api/v1/enable",
	"api/v1/disable",
	"api/v1/mcp/",
	"api/v1/feedback",
	"api/v1/sentinel/",
	"api/v1/settings/",
	"api/v1/teams",
}

const (
	x04bMaxBodyBytes   = 1_048_576
	x04bDefaultPerPage = 50
	x04bMaxPerPage     = 100
)

// x04bPathSegment is the PHP safe path segment: a letter or digit, then up to
// 254 letters, digits, and _ . : -.
var x04bPathSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\-]{0,254}$`)

// x04bActionAllowed reports whether the action is available to the token.
func x04bActionAllowed(action x04bRestAction, actor mcp.Actor) bool {
	return actor.Can(action.Ability)
}

// x04bAvailableActions is the action table filtered to the token abilities, in
// the PHP order. PHP hides the whole tool when this is empty.
func x04bAvailableActions(tool x04bRestTool, actor mcp.Actor) []x04bRestAction {
	available := make([]x04bRestAction, 0, len(tool.Actions))
	for _, action := range tool.Actions {
		if x04bActionAllowed(action, actor) {
			available = append(available, action)
		}
	}

	return available
}

// x04bActionNames names the available actions for the PHP error message.
func x04bActionNames(actions []x04bRestAction) []string {
	names := make([]string, 0, len(actions))
	for _, action := range actions {
		names = append(names, action.Name)
	}

	return names
}

// x04bTool projects the table entry into the MCP tool registry.
func (tool x04bRestTool) tool() mcp.Tool {
	abilities := make([]string, 0, len(tool.Actions))
	seen := make(map[string]bool, len(tool.Actions))
	confirms := false
	for _, action := range tool.Actions {
		if !seen[action.Ability] {
			seen[action.Ability] = true
			abilities = append(abilities, action.Ability)
		}
		if action.Confirm {
			confirms = true
		}
	}

	return mcp.Tool{
		Name:        tool.Name,
		Description: tool.Description,
		ReadOnly:    tool.ReadOnly,
		Destructive: tool.Destructive || confirms,
		AnyAbility:  abilities,
		Schema:      tool.schema(),
		Run: func(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
			return tool.run(ctx, args)
		},
	}
}

// schema builds the input schema of the tool, as RestActionTool::schema does:
// the available actions (or every action when no actor is known) and the
// resource, path parameters, data object, and confirm flag.
func (tool x04bRestTool) schema() map[string]any {
	actions := tool.Actions
	actionLines := make([]string, 0, len(actions))
	confirms := false
	for _, action := range actions {
		line := action.Name + ": " + action.Description
		if action.Confirm {
			line += " (needs confirm=true)"
			confirms = true
		}
		actionLines = append(actionLines, line)
	}

	properties := map[string]any{
		"action": x04bEnum(strings.Join(actionLines, "; "), x04bActionNames(actions)...),
	}

	resources := []string{}
	seen := map[string]bool{}
	for _, action := range actions {
		for _, variant := range action.Variants {
			if !seen[variant.Resource] {
				seen[variant.Resource] = true
				resources = append(resources, variant.Resource)
			}
		}
	}
	if len(resources) > 0 {
		properties["resource"] = x04bEnum("Resource type for actions that support several ("+strings.Join(resources, " | ")+").", resources...)
	}

	for _, name := range tool.PathParamOrder {
		properties[name] = x04String(tool.PathParams[name])
	}

	if tool.DataDescription != "" {
		properties["data"] = map[string]any{"type": "object", "description": tool.DataDescription}
	}

	if confirms {
		properties["confirm"] = x04Boolean("Must be true for destructive actions.")
	}

	return x04Schema(properties)
}

func x04bEnum(description string, values ...string) map[string]any {
	items := make([]any, 0, len(values))
	for _, value := range values {
		items = append(items, value)
	}

	return map[string]any{"type": "string", "enum": items, "description": description}
}

// run executes one action, with the same order of checks as
// RestActionTool::handle.
func (tool x04bRestTool) run(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	actor, _ := mcp.ActorFrom(ctx)
	available := x04bAvailableActions(tool, actor)

	name, ok, _ := args.String("action")
	if !ok {
		return nil, fmt.Errorf("action must be one of: %s.", strings.Join(x04bActionNames(available), ", "))
	}

	var action *x04bRestAction
	for index := range tool.Actions {
		if tool.Actions[index].Name == name {
			action = &tool.Actions[index]
			break
		}
	}
	if action == nil {
		return nil, fmt.Errorf("action must be one of: %s.", strings.Join(x04bActionNames(available), ", "))
	}

	// A hidden action still names its ability, as PHP does: the agent learns
	// the missing permission, not an unknown action.
	if !x04bActionAllowed(*action, actor) {
		return nil, fmt.Errorf("Missing required permissions: %s", action.Ability)
	}

	if _, err := x04TeamID(ctx); err != nil {
		return nil, err
	}

	if action.Confirm && !args.Bool("confirm") {
		return nil, fmt.Errorf("%s %s requires confirm=true.", tool.Name, name)
	}

	phpPath := action.Path
	goPath := action.GoPath
	handler := action.Handler
	if len(action.Variants) > 0 {
		resource, ok, _ := args.String("resource")
		if !ok {
			return nil, fmt.Errorf("resource must be one of: %s.", x04bVariantNames(action.Variants))
		}
		found := false
		for _, variant := range action.Variants {
			if variant.Resource == resource {
				phpPath, goPath, handler = variant.PHPPath, variant.GoPath, variant.Handler
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("resource must be one of: %s.", x04bVariantNames(action.Variants))
		}
	}

	body, err := x04bDataArg(args)
	if err != nil {
		return nil, err
	}

	params := map[string]string{}
	for _, param := range tool.PathParamOrder {
		value, present, err := x04bPathParam(args, param)
		if err != nil {
			return nil, err
		}
		if present {
			params[param] = value
		}
	}

	if handler == nil {
		return x04bUnportedAction(ctx, tool.Name, name, args, params)
	}

	request := mcp.X04BRequestFromContext(ctx)
	if request == nil {
		return nil, errors.New("Invalid token.")
	}

	status, responseBody, err := x04bCallRest(request, handler, action.Method, phpPath, goPath, params, body)
	if err != nil {
		return nil, err
	}

	if status >= 400 {
		message := "Request failed."
		decoded, _ := responseBody.(map[string]any)
		if text, ok := decoded["message"].(string); ok && text != "" {
			message = text
		}
		if fields, ok := decoded["errors"]; ok && fields != nil {
			encoded, _ := json.Marshal(fields)
			message += " " + string(encoded)
		}
		if conflict, ok := decoded["conflict"]; ok && conflict != nil {
			encoded, _ := json.Marshal(map[string]any{"conflict": conflict})
			message += " " + string(encoded)
		}

		return nil, errors.New(message)
	}

	data := responseBody
	if data == nil {
		data = map[string]any{}
	}

	return &mcp.Result{Data: data}, nil
}

func x04bVariantNames(variants []x04bRestVariant) string {
	names := make([]string, 0, len(variants))
	for _, variant := range variants {
		names = append(names, variant.Resource)
	}

	return strings.Join(names, ", ")
}

// x04bDataArg reads the data object of an action. A list is not an object, as
// PHP rejects an array_is_list payload.
func x04bDataArg(args mcp.Args) (map[string]any, error) {
	value, ok := args.Lookup("data")
	if !ok || value == nil {
		return map[string]any{}, nil
	}

	object, ok := value.(map[string]any)
	if !ok {
		if list, isList := value.([]any); isList && len(list) == 0 {
			return map[string]any{}, nil
		}

		return nil, errors.New("data must be a JSON object.")
	}

	return object, nil
}

// x04bCallRest runs one REST route with the context of the MCP request. The
// route sees the same token, user, team, and access limits as /api/v1, and its
// handler applies its own validation and policy.
func x04bCallRest(request *web.Request, handler web.Handler, method, phpPath, goPath string, params map[string]string, body map[string]any) (int, any, error) {
	target, err := x04bResolvePath(phpPath, goPath, params)
	if err != nil {
		return 0, nil, err
	}
	if x04bBlockedPath(target) {
		return 0, nil, errors.New("This API route is not available through MCP.")
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("encode the request data: %w", err)
	}
	if len(encoded) > x04bMaxBodyBytes {
		return 0, nil, errors.New("Request data is too large.")
	}

	usesQuery := method == http.MethodGet || method == http.MethodDelete
	uri := "/api/v1" + target
	var reader io.Reader
	if usesQuery {
		if query := x04bQuery(body); query != "" {
			uri += "?" + query
		}
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader(encoded)
	}

	httpRequest := httptest.NewRequest(method, uri, reader)
	httpRequest = httpRequest.WithContext(request.Context())
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	for name, value := range params {
		httpRequest.SetPathValue(name, value)
	}

	sub := request.WithHTTP(httpRequest)

	var flags middleware.SensitiveFlags
	response := middleware.APISensitiveData{}.Handle(sub, func(next *web.Request) *web.Response {
		flags, _ = middleware.SensitiveFlagsFrom(next.Context())

		return handler(next)
	})

	if cause := response.Cause(); cause != nil {
		return x04bErrorResponse(sub, cause)
	}

	status := response.Status
	if status == 0 {
		status = http.StatusOK
	}
	if response.Body == nil || len(response.Body) == 0 {
		return status, map[string]any{}, nil
	}

	var decoded any
	if err := json.Unmarshal(response.Body, &decoded); err != nil {
		return status, map[string]any{"message": string(response.Body)}, nil
	}

	decoded = mcp.RemoveNeverReturned(decoded)
	if !flags.CanReadSensitive {
		decoded = mcp.ScrubSensitive(decoded, "id")
	}

	return status, decoded, nil
}

func x04bErrorResponse(r *web.Request, cause error) (int, any, error) {
	status := web.StatusOf(cause)
	body := map[string]any{"message": web.PublicMessage(r, cause)}

	var invalid *web.InputError
	if errors.As(cause, &invalid) {
		body["errors"] = invalid.Fields
	}

	return status, body, nil
}

func x04bResolvePath(phpPath, goPath string, params map[string]string) (string, error) {
	if goPath == "" {
		return "", fmt.Errorf("no route for %s.", phpPath)
	}

	phpNames := x04bPlaceholders(phpPath)
	goNames := x04bPlaceholders(goPath)
	if len(phpNames) != len(goNames) {
		return "", fmt.Errorf("the route %s does not match %s.", phpPath, goPath)
	}

	target := goPath
	for index, phpName := range phpNames {
		value, ok := params[phpName]
		if !ok {
			return "", fmt.Errorf("%s is missing or has invalid characters.", phpName)
		}
		if !x04bSafeSegment(value) {
			return "", fmt.Errorf("%s is missing or has invalid characters.", phpName)
		}
		target = strings.Replace(target, "{"+goNames[index]+"}", url.PathEscape(value), 1)
	}

	return target, nil
}

func x04bPlaceholders(path string) []string {
	names := []string{}
	for {
		start := strings.Index(path, "{")
		if start < 0 {
			break
		}
		end := strings.Index(path[start:], "}")
		if end < 0 {
			break
		}
		names = append(names, path[start+1:start+end])
		path = path[start+end+1:]
	}

	return names
}

func x04bSafeSegment(value string) bool {
	if value == "" {
		return false
	}

	return x04bPathSegment.MatchString(value) && !strings.Contains(value, "..")
}

func x04bBlockedPath(target string) bool {
	trimmed := strings.TrimPrefix(target, "/")
	for _, blocked := range x04bRestPaths {
		if strings.HasPrefix(trimmed, blocked) {
			return true
		}
	}

	return false
}

// x04bQuery encodes the GET and DELETE body the way PHP's http_build_query
// does: booleans become 1 and 0, nil is skipped, and a slice repeats its key.
func x04bQuery(body map[string]any) string {
	values := url.Values{}
	for name, value := range body {
		x04bAddQuery(values, name, value)
	}

	return values.Encode()
}

func x04bAddQuery(values url.Values, name string, value any) {
	switch typed := value.(type) {
	case nil:
		return
	case bool:
		if typed {
			values.Set(name, "1")
		} else {
			values.Set(name, "0")
		}
	case string:
		values.Set(name, typed)
	case float64:
		values.Set(name, strconv.FormatFloat(typed, 'f', -1, 64))
	case []any:
		for index, item := range typed {
			x04bAddQuery(values, fmt.Sprintf("%s[%d]", name, index), item)
		}
	default:
		encoded, _ := json.Marshal(typed)
		values.Set(name, string(encoded))
	}
}

// x04bPathParam reads a path parameter, which PHP accepts as any scalar and
// casts to a string.
func x04bPathParam(args mcp.Args, name string) (string, bool, error) {
	value, ok := args.Lookup(name)
	if !ok || value == nil {
		return "", false, nil
	}
	switch typed := value.(type) {
	case string:
		return typed, true, nil
	case bool:
		if typed {
			return "1", true, nil
		}

		return "0", true, nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true, nil
	case json.Number:
		return typed.String(), true, nil
	case int:
		return strconv.Itoa(typed), true, nil
	default:
		return "", false, fmt.Errorf("%s must be a string.", name)
	}
}

// x04bUnportedAction answers an action whose REST route this port does not
// serve yet. It runs the ownership check of the PHP controller, so an agent
// still learns that the resource is missing (or of another team) before the
// port tells it the action is not available.
func x04bUnportedAction(ctx context.Context, tool, action string, args mcp.Args, params map[string]string) (*mcp.Result, error) {
	if tool == "list_rollback_images" {
		// The PHP route catches a failed server read and answers the empty list.
		return &mcp.Result{Data: map[string]any{"current": nil, "images": []any{}}}, nil
	}
	if tool == "get_database_import" {
		return nil, errors.New("Not found.")
	}

	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	if uuid := params["uuid"]; uuid != "" {
		resourceType, _, _ := args.String("resource")
		if resourceType == "service_application" || resourceType == "service_database" {
			return nil, errors.New("Not found.")
		}
		if resourceType != "database" && resourceType != "service" {
			resourceType = "application"
		}
		if _, err := x04TeamResource(ctx, teamID, resourceType, uuid); err != nil {
			label := strings.ToUpper(resourceType[:1]) + resourceType[1:]

			return nil, errors.New(label + " not found.")
		}
	}

	return nil, fmt.Errorf("%s %s is not available over this port yet.", tool, action)
}
