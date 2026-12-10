package teampages

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/web"

	"app/models"
)

// U18Pagination describes the page of a list: the numbers the footer shows.
type U18Pagination struct {
	Page     int `json:"page"`
	LastPage int `json:"lastPage"`
	PerPage  int `json:"perPage"`
	Total    int `json:"total"`
	From     int `json:"from"`
	To       int `json:"to"`
}

func u18Pagination[T any](paginator *pagination.Paginator[T]) U18Pagination {
	page := U18Pagination{
		Page:     paginator.CurrentPage(),
		LastPage: max(paginator.LastPage(), 1),
		PerPage:  paginator.PerPage(),
		Total:    paginator.Total(),
	}
	if page.Total > 0 {
		page.From = (page.Page-1)*page.PerPage + 1
		page.To = min(page.Page*page.PerPage, page.Total)
	}

	return page
}

// u18PerPage reads the page size, kept between min and max.
func u18PerPage(r *web.Request, fallback, lowest, highest int) int {
	size, err := strconv.Atoi(r.URL.Query().Get("perPage"))
	if err != nil {
		return fallback
	}

	return min(max(size, lowest), highest)
}

// u18Headline is Str::headline(): "team_member" becomes "Team Member", and
// "ui.team_member.removed" "Ui Team Member Removed".
func u18Headline(value string) string {
	words := strings.FieldsFunc(value, func(c rune) bool { return c == '_' || c == '-' || c == '.' || c == ' ' })
	for index, word := range words {
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}

	return strings.Join(words, " ")
}

// U18AuditEventRow is one row of the audit log.
type U18AuditEventRow struct {
	ID         int64                   `json:"id"`
	ActorName  string                  `json:"actorName"`
	ActorEmail *string                 `json:"actorEmail"`
	ActorToken *string                 `json:"actorToken"`
	Activity   string                  `json:"activity"`
	Event      string                  `json:"event"`
	Source     string                  `json:"source"`
	Action     string                  `json:"action"`
	ActionName string                  `json:"actionName"`
	CreatedAt  time.Time               `json:"createdAt"`
	Changes    []U18AuditChangeDisplay `json:"changes"`
}

// U18AuditChangeDisplay is one changed field, with both values as text.
type U18AuditChangeDisplay struct {
	Field string `json:"field"`
	Old   string `json:"old"`
	New   string `json:"new"`
}

// u18AuditSortColumns are the sortable columns, by the prefix of the sort value.
var u18AuditSortColumns = map[string]string{
	"time":     "created_at",
	"actor":    "actor_name",
	"activity": "description",
	"source":   "source",
}

// U18AuditLog answers GET /team/audit-log.
func U18AuditLog(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if !page.role.IsAdmin() {
		return web.Abort(403)
	}

	query := r.URL.Query()
	search := strings.TrimSpace(query.Get("search"))
	action := u18FilterValue(query.Get("action"))
	source := u18FilterValue(query.Get("source"))
	order := query.Get("sort")
	column, direction, _ := strings.Cut(order, "-")
	sortColumn, known := u18AuditSortColumns[column]
	if !known || (direction != "asc" && direction != "desc") {
		order, sortColumn, direction = "time-desc", "created_at", "desc"
	}
	perPage := u18PerPage(r, 25, 10, 100)

	instanceAdmin, err := page.user.IsInstanceAdmin(r)
	if err != nil {
		return web.Fail(fmt.Errorf("read the instance role of user %d: %w", page.user.ID, err))
	}
	includeInstance := page.team.ID == models.RootTeamID && instanceAdmin

	actions, err := models.AuditEvent{}.VisibleToTeam(model.Query[models.AuditEvent](), page.team.ID, includeInstance).
		Select("action").
		Distinct().
		OrderBy("action").
		Pluck[string](r, "action")
	if err != nil {
		return web.Fail(fmt.Errorf("list the audit actions of team %d: %w", page.team.ID, err))
	}
	actionOptions := []map[string]string{{"value": "all", "label": "All actions"}}
	for _, name := range actions {
		actionOptions = append(actionOptions, map[string]string{"value": name, "label": u18Headline(name)})
	}

	events := models.AuditEvent{}.VisibleToTeam(model.Query[models.AuditEvent](), page.team.ID, includeInstance)
	events = models.AuditEvent{}.Filtered(events, search, action, source, true)
	if order != "time-desc" {
		if direction == "desc" {
			events = events.OrderByDesc(sortColumn)
		} else {
			events = events.OrderBy(sortColumn)
		}
	}
	events = models.AuditEvent{}.LatestFirst(events)

	paginator, err := events.Paginate(r, r.Page(perPage))
	if err != nil {
		return web.Fail(fmt.Errorf("list the audit events of team %d: %w", page.team.ID, err))
	}

	rows := make([]U18AuditEventRow, 0, len(paginator.Items()))
	for index := range paginator.Items() {
		rows = append(rows, u18AuditRow(&paginator.Items()[index]))
	}

	return page.render(r, "Team/AuditLog", inertia.Props{
		"events":        rows,
		"pagination":    u18Pagination(paginator),
		"actionOptions": actionOptions,
		"filters": map[string]any{
			"search": search,
			"action": action,
			"source": source,
			"sort":   order,
		},
	})
}

func u18FilterValue(value string) string {
	if value == "" {
		return models.AuditFilterAll
	}

	return value
}

func u18AuditRow(event *models.AuditEvent) U18AuditEventRow {
	actor := u18Headline(event.ActorType)
	if event.ActorName != nil && *event.ActorName != "" {
		actor = *event.ActorName
	}

	row := U18AuditEventRow{
		ID:         event.ID,
		ActorName:  actor,
		ActorEmail: event.ActorEmail,
		ActorToken: event.ActorTokenName,
		Activity:   event.Description,
		Event:      event.Event,
		Source:     event.Source,
		Action:     event.Action,
		ActionName: u18Headline(event.Action),
		CreatedAt:  event.CreatedAt,
		Changes:    []U18AuditChangeDisplay{},
	}
	if event.Changes != nil {
		fields := make([]string, 0, len(event.Changes.Value))
		for field := range event.Changes.Value {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		for _, field := range fields {
			change := event.Changes.Value[field]
			row.Changes = append(row.Changes, U18AuditChangeDisplay{
				Field: u18Headline(field),
				Old:   u18ChangeText(change.Old),
				New:   u18ChangeText(change.New),
			})
		}
	}

	return row
}

// u18ChangeText shows a changed value the way the PHP view does: JSON for a
// list or map, True and False for a boolean, None for null.
func u18ChangeText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case bool:
		if typed {
			return "True"
		}

		return "False"
	case string:
		return typed
	case map[string]any, []any:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}

		return string(encoded)
	default:
		return fmt.Sprint(typed)
	}
}
