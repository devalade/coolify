package models

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Audit levels. NormalizeLevel maps every other value to AuditLevelInfo.
const (
	AuditLevelInfo    = "info"
	AuditLevelWarning = "warning"
	AuditLevelError   = "error"
)

// AuditFilterAll is the action and source value that keeps every row.
const AuditFilterAll = "all"

// auditPruneBatchSize bounds one DELETE, so pruning a large table does not
// lock it for the whole run.
const auditPruneBatchSize = 1000

// AuditChange is one column's before and after value in an audit event.
type AuditChange struct {
	Old any `json:"old"`
	New any `json:"new"`
}

// AuditEvent records one action for the audit log. Rows of the instance
// itself have a NULL team_id.
type AuditEvent struct {
	ID             int64                                    `json:"id"`
	TeamID         *int64                                   `json:"team_id"`
	Event          string                                   `json:"event"`
	Source         string                                   `json:"source"`
	Action         string                                   `json:"action"`
	ActorType      string                                   `json:"actor_type"`
	ActorID        *int64                                   `json:"actor_id"`
	ActorName      *string                                  `json:"actor_name"`
	ActorEmail     *string                                  `json:"actor_email"`
	ActorTokenID   *int64                                   `json:"actor_token_id"`
	ActorTokenName *string                                  `json:"actor_token_name"`
	ResourceType   *string                                  `json:"resource_type"`
	ResourceUUID   *string                                  `json:"resource_uuid"`
	ResourceName   *string                                  `json:"resource_name"`
	Description    string                                   `json:"description"`
	Metadata       *db.JSON[any]                            `json:"metadata"`
	IPAddress      *string                                  `json:"ip_address"`
	UserAgent      *string                                  `json:"user_agent"`
	CreatedAt      time.Time                                `json:"created_at" db:",default"`
	Changes        *crypt.Encrypted[map[string]AuditChange] `json:"-"`
	Level          string                                   `json:"level" db:",default"`
}

// VisibleToTeam keeps the events of teamID and, when asked, the events of the
// instance itself, which have no team.
func (AuditEvent) VisibleToTeam(q *model.Builder[AuditEvent], teamID int64, includeInstanceEvents bool) *model.Builder[AuditEvent] {
	return q.WhereGroup(func(q *model.Builder[AuditEvent]) *model.Builder[AuditEvent] {
		q = q.WhereEq("team_id", teamID)
		if includeInstanceEvents {
			q = q.OrWhereRaw("team_id is null")
		}

		return q
	})
}

// Filtered narrows the events to an action and a source, unless they are
// AuditFilterAll, and to the rows that hold search in their event,
// description, resource name, actor name, or (when asked) actor email.
func (AuditEvent) Filtered(q *model.Builder[AuditEvent], search, action, source string, searchSensitiveFields bool) *model.Builder[AuditEvent] {
	if action != AuditFilterAll {
		q = q.WhereEq("action", action)
	}
	if source != AuditFilterAll {
		q = q.WhereEq("source", source)
	}
	if search == "" {
		return q
	}

	pattern := "%" + search + "%"

	return q.WhereGroup(func(q *model.Builder[AuditEvent]) *model.Builder[AuditEvent] {
		q = q.WhereLike("event", pattern, false).
			OrWhereLike("description", pattern, false).
			OrWhereLike("resource_name", pattern, false).
			OrWhereLike("actor_name", pattern, false)
		if searchSensitiveFields {
			q = q.OrWhereLike("actor_email", pattern, false)
		}

		return q
	})
}

// LatestFirst sorts the newest event first, by creation time and then by id,
// so events recorded in the same second keep their order.
func (AuditEvent) LatestFirst(q *model.Builder[AuditEvent]) *model.Builder[AuditEvent] {
	return q.Latest("created_at").Latest("id")
}

// NormalizeLevel returns level when it is a known audit level, and
// AuditLevelInfo otherwise.
func NormalizeLevel(level string) string {
	switch level {
	case AuditLevelInfo, AuditLevelWarning, AuditLevelError:
		return level
	}

	return AuditLevelInfo
}

// PruneAuditEvents deletes the events older than 90 days in batches and
// returns how many rows it removed.
func PruneAuditEvents(ctx context.Context) (int, error) {
	olderThan := date.Now(ctx).AddDate(0, 0, -90)
	total := 0

	for {
		ids, err := db.Table("audit_events").
			Where("created_at", "<", olderThan).
			Limit(auditPruneBatchSize).
			Pluck[int64](ctx, "id")
		if err != nil {
			return total, fmt.Errorf("list audit events older than %s: %w", olderThan.Format(time.RFC3339), err)
		}
		if len(ids) == 0 {
			return total, nil
		}

		deleted, err := db.Table("audit_events").WhereIn("id", ids).Delete(ctx)
		if err != nil {
			return total, fmt.Errorf("delete %d audit events older than %s: %w", len(ids), olderThan.Format(time.RFC3339), err)
		}
		total += int(deleted)
	}
}

// AnonymizeUserEvents removes the personal data of a deleted user from the
// events that the user did, and from the events about the user (team member,
// impersonation, deletion).
func AnonymizeUserEvents(ctx context.Context, user *User) error {
	replacement := "[deleted user]"
	personalValues := map[string]bool{}
	for _, value := range []string{strings.ToLower(user.Email), strings.ToLower(user.Name)} {
		if value != "" {
			personalValues[value] = true
		}
	}

	id := strconv.FormatInt(user.ID, 10)
	events := model.Query[AuditEvent]().WhereGroup(func(q *model.Builder[AuditEvent]) *model.Builder[AuditEvent] {
		q = q.WhereGroup(func(q *model.Builder[AuditEvent]) *model.Builder[AuditEvent] {
			return q.WhereEq("actor_type", "user").WhereEq("actor_id", user.ID)
		})
		for _, column := range []string{"member_id", "target_user_id", "deleted_user_id"} {
			q = q.OrWhereRaw(`("metadata"->'`+column+`')::jsonb @> ?::jsonb`, id)
		}

		return q
	})

	for batch, err := range events.ChunkByID(ctx, auditPruneBatchSize) {
		if err != nil {
			return fmt.Errorf("list the audit events of user %d: %w", user.ID, err)
		}

		for _, event := range batch {
			values := db.Values{}

			if event.ActorType == "user" && event.ActorID != nil && *event.ActorID == user.ID {
				values["actor_name"] = replacement
				values["actor_email"] = nil
				values["ip_address"] = nil
				values["user_agent"] = nil
			}

			if event.ResourceName != nil && personalValues[strings.ToLower(*event.ResourceName)] {
				description := replacement
				if rest := len(event.Description) - len(*event.ResourceName); rest > 0 {
					description += event.Description[len(event.Description)-rest:]
				}
				values["description"] = description
				values["resource_name"] = replacement
			}

			if event.Metadata != nil {
				if replaced := replacePersonalValues(event.Metadata.V, personalValues, replacement); !reflect.DeepEqual(replaced, event.Metadata.V) {
					values["metadata"] = db.NewJSON[any](replaced)
				}
			}

			if len(values) == 0 {
				continue
			}

			if err := model.Update(ctx, &event, values); err != nil {
				return fmt.Errorf("anonymize audit event %d: %w", event.ID, err)
			}
		}
	}

	return nil
}

// replacePersonalValues replaces every string that matches a deleted user's
// name or email, at any depth of an audit metadata value.
func replacePersonalValues(value any, personalValues map[string]bool, replacement string) any {
	switch value := value.(type) {
	case string:
		if personalValues[strings.ToLower(value)] {
			return replacement
		}

		return value
	case map[string]any:
		replaced := make(map[string]any, len(value))
		for key, item := range value {
			replaced[key] = replacePersonalValues(item, personalValues, replacement)
		}

		return replaced
	case []any:
		replaced := make([]any, len(value))
		for i, item := range value {
			replaced[i] = replacePersonalValues(item, personalValues, replacement)
		}

		return replaced
	}

	return value
}

var (
	sensitiveAuditField = regexp.MustCompile(`(?i)password|secret|token|private_key|signature|credential|invitation_email|api_key|access_key|authorization|cookie|license_key`)
	auditKeySuffix      = regexp.MustCompile(`(?i)_(id|uuid|name)$`)
	urlCredentials      = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)[^/?#\s]+@`)
)

// sensitiveAuditValueFields are columns whose whole value is a secret even
// when the column name does not say so.
var sensitiveAuditValueFields = map[string]bool{
	"git_full_url":                        true,
	"install_command":                     true,
	"build_command":                       true,
	"start_command":                       true,
	"health_check_command":                true,
	"health_check_response_text":          true,
	"custom_docker_run_options":           true,
	"pre_deployment_command":              true,
	"post_deployment_command":             true,
	"docker_compose_custom_start_command": true,
	"docker_compose_custom_build_command": true,
	"custom_nginx_configuration":          true,
	"postgres_conf":                       true,
	"mysql_conf":                          true,
	"mariadb_conf":                        true,
	"mongo_conf":                          true,
	"redis_conf":                          true,
	"keydb_conf":                          true,
	"internal_db_url":                     true,
	"external_db_url":                     true,
	"init_scripts":                        true,
	"dockerfile":                          true,
	"docker_compose":                      true,
	"docker_compose_raw":                  true,
	"custom_labels":                       true,
	"last_saved_proxy_configuration":      true,
	"environment_variables":               true,
	"environment_variables_preview":       true,
	"validation_logs":                     true,
	"server_metadata":                     true,
	"logs":                                true,
	"configuration_snapshot":              true,
	"configuration_diff":                  true,
	"content":                             true,
	"file_storage_content":                true,
}

// IsSensitiveField reports whether an audit field holds a credential, either
// because the whole column is a secret or because its name says so.
func IsSensitiveField(field string) bool {
	return sensitiveAuditValueFields[field] || sensitiveAuditField.MatchString(field)
}

// RedactContext returns context with every credential replaced, for an audit
// event's metadata.
func RedactContext(context map[string]any) map[string]any {
	redacted, _ := Redact(context).(map[string]any)

	return redacted
}

// Redact returns value with every credential replaced by "[REDACTED]" and
// every URL stripped of its user info, at any depth. A key whose name says it
// holds a credential is redacted as a whole; a key ending in _id, _uuid, or
// _name is not.
func Redact(value any) any {
	return redactValue(value, "")
}

func redactValue(value any, key string) any {
	if key != "" && (sensitiveAuditValueFields[key] || isSensitiveKey(key)) {
		return "[REDACTED]"
	}

	switch value := value.(type) {
	case string:
		return stripURLCredentials(value)
	case map[string]any:
		redacted := make(map[string]any, len(value))
		for itemKey, item := range value {
			redacted[itemKey] = redactValue(item, itemKey)
		}

		return redacted
	case map[string]string:
		redacted := make(map[string]any, len(value))
		for itemKey, item := range value {
			redacted[itemKey] = redactValue(item, itemKey)
		}

		return redacted
	case []any:
		redacted := make([]any, len(value))
		for i, item := range value {
			redacted[i] = redactValue(item, "")
		}

		return redacted
	case []string:
		redacted := make([]any, len(value))
		for i, item := range value {
			redacted[i] = redactValue(item, "")
		}

		return redacted
	}

	return value
}

// stripURLCredentials removes the user info of URLs (https://user:token@host),
// so the audit keeps the URL without its credentials.
func stripURLCredentials(value string) string {
	return urlCredentials.ReplaceAllString(value, "$1")
}

func isSensitiveKey(key string) bool {
	if auditKeySuffix.MatchString(key) {
		return false
	}

	return sensitiveAuditField.MatchString(key)
}
