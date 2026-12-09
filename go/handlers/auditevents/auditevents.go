// Package auditevents serves the audit log of the REST API.
package auditevents

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/middleware"
	"app/models"
)

// a19Sources are the values the source filter accepts.
var a19Sources = []string{"all", "ui", "api", "mcp", "webhook", "system", "scheduler"}

// Index lists the audit events of the token team, newest first.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return apiresponse.A19Unauthenticated()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return apiresponse.A19Message(http.StatusForbidden, "Only team admins and owners can view audit logs.")
	}

	filters, failure := a19Filters(r)
	if failure != nil {
		return failure
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	query := model.Query[models.AuditEvent]()
	query = models.AuditEvent{}.VisibleToTeam(query, teamID, false)
	query = models.AuditEvent{}.Filtered(query, filters.search, filters.action, filters.source, flags.CanReadSensitive)
	query = models.AuditEvent{}.LatestFirst(query)

	events, err := query.Paginate(r, r.Page(filters.perPage))
	if err != nil {
		return web.Fail(err)
	}

	rows := events.Map(func(event models.AuditEvent) map[string]any {
		return a19Row(&event, flags.CanReadSensitive)
	})

	return web.JSON(rows)
}

// a19Row serializes one audit event with the columns that were read.
func a19Row(event *models.AuditEvent, sensitive bool) map[string]any {
	row := map[string]any{
		"id":            event.ID,
		"team_id":       event.TeamID,
		"event":         event.Event,
		"source":        event.Source,
		"action":        event.Action,
		"level":         event.Level,
		"actor_type":    event.ActorType,
		"actor_id":      event.ActorID,
		"actor_name":    event.ActorName,
		"resource_type": event.ResourceType,
		"resource_uuid": event.ResourceUUID,
		"resource_name": event.ResourceName,
		"description":   event.Description,
		"created_at":    event.CreatedAt,
	}
	if !sensitive {
		return row
	}

	row["actor_email"] = event.ActorEmail
	row["actor_token_id"] = event.ActorTokenID
	row["actor_token_name"] = event.ActorTokenName
	var metadata any
	if event.Metadata != nil {
		metadata = event.Metadata.V
	}
	row["metadata"] = metadata
	var changes any
	if event.Changes != nil {
		changes = event.Changes.Value
	}
	row["changes"] = changes
	row["ip_address"] = event.IPAddress
	row["user_agent"] = event.UserAgent

	return row
}

type a19FilterValues struct {
	perPage int
	search  string
	action  string
	source  string
}

// a19Filters validates the query of the list the way AuditEventsController
// validates it, and reads the filters.
func a19Filters(r *web.Request) (a19FilterValues, *web.Response) {
	query := r.URL.Query()
	fields := map[string][]string{}
	values := a19FilterValues{perPage: 25, action: "all", source: "all"}

	if raw, present := a19QueryValue(query, "per_page"); present {
		number, err := strconv.Atoi(raw)
		switch {
		case err != nil:
			a19Add(fields, "per_page", "The per page field must be an integer.")
		case number < 1:
			a19Add(fields, "per_page", "The per page field must be at least 1.")
		case number > 100:
			a19Add(fields, "per_page", "The per page field must not be greater than 100.")
		default:
			values.perPage = number
		}
	}
	if raw, present := a19QueryValue(query, "page"); present {
		number, err := strconv.Atoi(raw)
		switch {
		case err != nil:
			a19Add(fields, "page", "The page field must be an integer.")
		case number < 1:
			a19Add(fields, "page", "The page field must be at least 1.")
		}
	}
	if raw, present := a19QueryValue(query, "search"); present {
		if utf8.RuneCountInString(raw) > 255 {
			a19Add(fields, "search", "The search field must not be greater than 255 characters.")
		} else {
			values.search = strings.TrimSpace(raw)
		}
	}
	if raw, present := a19QueryValue(query, "action"); present {
		if utf8.RuneCountInString(raw) > 255 {
			a19Add(fields, "action", "The action field must not be greater than 255 characters.")
		} else {
			values.action = raw
		}
	}
	if raw, present := a19QueryValue(query, "source"); present {
		if !a19Contains(a19Sources, raw) {
			a19Add(fields, "source", "The selected source is invalid.")
		} else {
			values.source = raw
		}
	}

	if len(fields) > 0 {
		return values, apiresponse.A19ValidationFailed(fields)
	}

	return values, nil
}

func a19QueryValue(values map[string][]string, key string) (string, bool) {
	raw, present := values[key]
	if !present || len(raw) == 0 {
		return "", false
	}

	return raw[0], true
}

func a19Contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func a19Add(errors map[string][]string, field, message string) {
	errors[field] = append(errors[field], message)
}
