// Package audit records audit events: a row in audit_events, plus a
// structured log line with the same redacted payload. Users, API tokens,
// webhooks, MCP tools, and the scheduler record through it.
//
// The database write is held until the surrounding transaction commits, so a
// rolled-back action leaves no event behind. A failure to record an event is
// logged and never interrupts the action it describes, as the PHP auditLog
// helper does.
package audit

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/models"
)

// Entry is one audit event to record.
type Entry struct {
	// Event is the dot-namespaced name, such as api.private_key.created.
	Event string
	// Context holds identifiers and outcome details. Credentials in it are
	// redacted before the metadata column and the log line are written.
	Context map[string]any
	// Changes maps a column to its old and new value for a model mutation.
	Changes map[string]models.AuditChange
	// Level is info, warning, or error. Any other value is recorded as info.
	Level string
	// TeamID is the team of the action when no token names one, such as the
	// team of the session. Events of the instance itself leave it nil.
	TeamID *int64
	// Request describes the HTTP request behind the event, when there is one.
	Request *Request
	// Token is the personal access token that made the request. When nil, a
	// token attached with WithToken is used.
	Token *models.PersonalAccessToken
	// MCPBridge marks an event that an MCP tool recorded through a REST
	// controller, so an api. event is recorded as mcp. instead.
	MCPBridge bool
}

// Request is the HTTP request that caused an event, when there is one.
type Request struct {
	IP        string
	UserAgent string
	Method    string
	Path      string
}

// FromRequest reads the request details that an audit event records.
func FromRequest(r *web.Request) *Request {
	request := &Request{
		UserAgent: r.Header.Get("User-Agent"),
		Method:    r.Method,
	}
	if r.URL != nil {
		request.Path = strings.TrimPrefix(r.URL.Path, "/")
	}
	if ip := r.IP(); ip != "" {
		request.IP = ip
	}

	return request
}

// Log records an event and returns nothing, because a failure to audit must
// not interrupt the action that it describes. It logs the failure instead.
func Log(ctx context.Context, event string, attrs map[string]any, level string) {
	if err := Record(ctx, Entry{Event: event, Context: attrs, Level: level}); err != nil {
		slog.WarnContext(ctx, "Audit event persistence failed", "event", event, "error", err)
	}
}

// LogRequest records an event with the IP, user agent, method, and path of the
// request that caused it.
func LogRequest(r *web.Request, event string, attrs map[string]any, level string) {
	request := FromRequest(r)

	if err := Record(WithRequest(r, request), Entry{
		Event:   event,
		Context: attrs,
		Level:   level,
		Request: request,
	}); err != nil {
		slog.WarnContext(r, "Audit event persistence failed", "event", event, "error", err)
	}
}

// LogWebhookFailure records a rejected webhook signature or authentication.
// The event name is webhook.{provider}.signature_failed.
func LogWebhookFailure(r *web.Request, provider, reason string, attrs map[string]any) {
	merged := make(map[string]any, len(attrs)+5)
	merged["reason"] = reason
	if r != nil {
		merged["method"] = r.Method
		if r.URL != nil {
			merged["path"] = strings.TrimPrefix(r.URL.Path, "/")
		}
		for _, header := range []string{"X-GitHub-Event", "X-Gitlab-Event", "X-Gitea-Event", "X-Forgejo-Event", "X-Event-Key"} {
			if _, present := r.Header[http.CanonicalHeaderKey(header)]; present {
				merged["event_header"] = r.Header.Get(header)

				break
			}
		}
	}
	for key, value := range attrs {
		merged[key] = value
	}

	LogRequest(r, "webhook."+provider+".signature_failed", merged, models.AuditLevelWarning)
}

// Record writes one event and returns an error when it could not. Repeated
// unauthenticated or permission failures within the deduplication window are
// recorded once, so a brute-force attempt does not fill the table.
func Record(ctx context.Context, entry Entry) error {
	event := entry.Event
	if entry.MCPBridge || mcpBridge(ctx) {
		if rest, ok := strings.CutPrefix(event, "api."); ok {
			event = "mcp." + rest
		}
	}

	request := entry.Request
	if request == nil {
		request = RequestFromContext(ctx)
	}
	entry.Request = request
	if !shouldRecord(ctx, event, entry.Context, request) {
		return nil
	}

	level := models.NormalizeLevel(entry.Level)
	actor := resolveActor(ctx, entry)

	logEvent(ctx, level, event, logPayload(event, entry.Context, request, actor))

	attributes, err := actor.attributes(ctx, entry, event, level)
	if err != nil {
		return fmt.Errorf("prepare audit event %s: %w", event, err)
	}

	if err := db.AfterCommit(ctx, func(ctx context.Context) error {
		return model.Create(ctx, &attributes)
	}); err != nil {
		return fmt.Errorf("record audit event %s: %w", event, err)
	}

	return nil
}

type actor struct {
	user  *models.User
	token *models.PersonalAccessToken
}

func resolveActor(ctx context.Context, entry Entry) actor {
	token := entry.Token
	if token == nil {
		token = TokenFromContext(ctx)
	}

	var user *models.User
	if auth.ID(ctx) != "" {
		user = models.CurrentUser(ctx)
	}

	return actor{user: user, token: token}
}

func (a actor) attributes(ctx context.Context, entry Entry, event, level string) (models.AuditEvent, error) {
	attrs := clone(entry.Context)
	if text, ok := attrs["team_id"].(string); ok && digits(text) {
		if teamID, err := strconv.ParseInt(text, 10, 64); err == nil {
			attrs["team_id"] = teamID
		}
	}

	teamID, err := a.teamID(ctx, attrs, entry.TeamID)
	if err != nil {
		return models.AuditEvent{}, err
	}

	parts := strings.Split(event, ".")
	source := parts[0]
	resourceType := textPointer(attrs["resource"])
	if resourceType == nil && len(parts) > 1 {
		resourceType = textPointer(parts[1])
	}
	action := textPointer(attrs["action"])
	if action == nil {
		if len(parts) > 0 && parts[len(parts)-1] != "" {
			action = textPointer(parts[len(parts)-1])
		} else {
			fallback := "event"
			action = &fallback
		}
	}

	resourceUUID := firstValue(attrs, resourceKey(resourceType, "uuid"), "_uuid")
	resourceName := firstValue(attrs, resourceKey(resourceType, "name"), "_name")

	attributes := models.AuditEvent{
		TeamID:       teamID,
		Event:        event,
		Source:       source,
		Action:       *action,
		Level:        models.NormalizeLevel(level),
		ActorType:    a.actorType(source),
		ActorID:      a.actorID(attrs),
		ActorName:    a.actorValue(attrs, "actor_name", func(user *models.User) *string { return &user.Name }),
		ActorEmail:   a.actorValue(attrs, "actor_email", func(user *models.User) *string { return &user.Email }),
		ResourceType: resourceType,
		ResourceUUID: textPointer(resourceUUID),
		ResourceName: textPointer(resourceName),
		Description:  description(attrs, resourceName, resourceType, *action),
		Metadata:     metadata(attrs),
		Changes:      changes(entry.Changes),
		IPAddress:    actorIP(attrs, entry.Request),
		UserAgent:    actorUserAgent(attrs, entry.Request),
	}
	if a.token != nil {
		attributes.ActorTokenID = &a.token.ID
		attributes.ActorTokenName = &a.token.Name
	}

	return attributes, nil
}

func (a actor) teamID(ctx context.Context, attrs map[string]any, explicit *int64) (*int64, error) {
	if a.token != nil {
		if teamID := tokenTeamID(a.token); teamID != nil {
			return teamID, nil
		}
	}
	if value, present := attrs["team_id"]; present {
		return int64Pointer(value), nil
	}
	if explicit != nil {
		return explicit, nil
	}

	return teamIDFromApplication(ctx, attrs)
}

func (a actor) actorType(source string) string {
	switch source {
	case "mcp", "webhook", "system", "scheduler":
		return source
	}
	if a.token != nil {
		return "api_token"
	}
	if a.user != nil {
		return "user"
	}

	return "system"
}

func (a actor) actorID(attrs map[string]any) *int64 {
	if value, present := attrs["actor_id"]; present {
		return int64Pointer(value)
	}
	if a.user != nil {
		return &a.user.ID
	}

	return nil
}

func (a actor) actorValue(attrs map[string]any, key string, fromUser func(*models.User) *string) *string {
	if value, present := attrs[key]; present {
		return textPointer(value)
	}
	if a.user != nil {
		return fromUser(a.user)
	}

	return nil
}

// teamIDFromApplication resolves the team of the application that an event
// names, for an event recorded outside a request and without a token. An
// application has no team column: its team is the team of the project that
// holds its environment.
func teamIDFromApplication(ctx context.Context, attrs map[string]any) (*int64, error) {
	uuid, ok := attrs["application_uuid"].(string)
	if !ok || uuid == "" {
		return nil, nil
	}

	teamID, err := db.Table("applications").
		Join("environments", "environments.id", "=", "applications.environment_id").
		Join("projects", "projects.id", "=", "environments.project_id").
		Where("applications.uuid", "=", uuid).
		Value[int64](ctx, "projects.team_id")
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the team of application %s: %w", uuid, err)
	}

	return &teamID, nil
}

func description(attrs map[string]any, resourceName any, resourceType *string, action string) string {
	if value, present := attrs["audit_description"]; present && value != nil {
		return fmt.Sprint(value)
	}

	prefix := ""
	if text := textPointer(resourceName); text != nil {
		prefix = *text
	} else if resourceType != nil {
		prefix = str.Headline(*resourceType)
	}

	return strings.TrimSpace(prefix + " " + str.Headline(action))
}

func metadata(attrs map[string]any) *db.JSON[any] {
	value := make(map[string]any, len(attrs))
	for key, item := range attrs {
		switch key {
		case "audit_changes", "actor_email", "actor_ip", "actor_user_agent":
			continue
		}
		value[key] = item
	}

	metadata := db.NewJSON[any](models.RedactContext(value))

	return &metadata
}

func changes(values map[string]models.AuditChange) *crypt.Encrypted[map[string]models.AuditChange] {
	if len(values) == 0 {
		return nil
	}

	encrypted := crypt.NewEncrypted(values)

	return &encrypted
}

func actorIP(attrs map[string]any, request *Request) *string {
	if value, present := attrs["actor_ip"]; present && value != nil {
		return textPointer(value)
	}
	if request != nil && request.IP != "" {
		return &request.IP
	}

	return nil
}

func actorUserAgent(attrs map[string]any, request *Request) *string {
	var value string
	if item, present := attrs["actor_user_agent"]; present && item != nil {
		value = fmt.Sprint(item)
	} else if request != nil {
		value = request.UserAgent
	}

	value = limitRunes(value, 200)
	if value == "" {
		return nil
	}

	return &value
}

func logPayload(event string, attrs map[string]any, request *Request, a actor) map[string]any {
	payload := make(map[string]any, len(attrs)+10)
	payload["event"] = event
	payload["ip"] = nil
	payload["ua"] = ""
	payload["user_id"] = nil
	payload["user_email"] = nil
	payload["team_id"] = nil
	payload["token_id"] = nil
	payload["token_name"] = nil
	payload["method"] = nil
	payload["path"] = nil

	if request != nil {
		if request.IP != "" {
			payload["ip"] = request.IP
		}
		payload["ua"] = limitBytes(request.UserAgent, 200)
		payload["method"] = request.Method
		payload["path"] = request.Path
	}
	if a.user != nil {
		payload["user_id"] = a.user.ID
		payload["user_email"] = a.user.Email
	}
	if a.token != nil {
		payload["team_id"] = a.token.TeamID
		payload["token_id"] = a.token.ID
		payload["token_name"] = a.token.Name
	}

	for key, value := range attrs {
		payload[key] = value
	}

	return models.RedactContext(payload)
}

func logEvent(ctx context.Context, level, event string, payload map[string]any) {
	slog.LogAttrs(ctx, slogLevel(level), event, slog.Any("audit", payload))
}

func slogLevel(level string) slog.Level {
	switch level {
	case models.AuditLevelWarning:
		return slog.LevelWarn
	case models.AuditLevelError:
		return slog.LevelError
	}

	return slog.LevelInfo
}

func tokenTeamID(token *models.PersonalAccessToken) *int64 {
	if token == nil || token.TeamID == "" {
		return nil
	}

	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return nil
	}

	return &teamID
}

func resourceKey(resourceType *string, suffix string) *string {
	if resourceType == nil {
		return nil
	}

	key := *resourceType + "_" + suffix

	return &key
}

// firstValue reads the preferred key when it holds a value, else the first key
// ending in suffix. Keys are visited in sorted order, because a Go map keeps
// no insertion order and the result must not vary between runs.
func firstValue(attrs map[string]any, preferred *string, suffix string) any {
	if preferred != nil {
		if value := attrs[*preferred]; filled(value) {
			return value
		}
	}

	for _, key := range sortedKeys(attrs) {
		if strings.HasSuffix(key, suffix) && filled(attrs[key]) {
			return attrs[key]
		}
	}

	return nil
}

func int64Pointer(value any) *int64 {
	switch value := value.(type) {
	case nil:
		return nil
	case int:
		parsed := int64(value)

		return &parsed
	case int32:
		parsed := int64(value)

		return &parsed
	case int64:
		return &value
	case float64:
		parsed := int64(value)

		return &parsed
	case float32:
		parsed := int64(value)

		return &parsed
	case string:
		if !digits(strings.TrimSpace(value)) {
			return nil
		}
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return nil
		}

		return &parsed
	}

	parsed, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if err != nil {
		return nil
	}

	return &parsed
}

func textPointer(value any) *string {
	switch value := value.(type) {
	case nil:
		return nil
	case string:
		return &value
	}

	text := fmt.Sprint(value)

	return &text
}

func filled(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case []any:
		return len(value) > 0
	case []string:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	}

	return true
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}

func clone(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = value
	}

	return cloned
}

func limitRunes(value string, length int) string {
	runes := []rune(value)
	if len(runes) <= length {
		return value
	}

	return string(runes[:length])
}

func limitBytes(value string, length int) string {
	if len(value) <= length {
		return value
	}

	return value[:length]
}
