package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Tool is one MCP tool of the server. The Coolify server hides a tool that the
// token cannot use, and a team-level tool from a token limited to some
// projects, environments, or resources.
type Tool struct {
	// Name is the tool name an agent calls.
	Name string
	// Description is what tools/list returns.
	Description string
	// Schema is the JSON schema object of the tool's arguments.
	Schema map[string]any
	// ReadOnly marks a tool that changes nothing.
	ReadOnly bool
	// Destructive marks a tool that can stop or change a running resource, so
	// its annotation tells the client to ask first.
	Destructive bool
	// Ability is the token ability the tool requires: read, read:sensitive,
	// deploy, write, or delete. Empty means read.
	Ability string
	// AnyAbility holds the abilities of a tool that groups several actions.
	// The tool is visible when the token holds any one of them, and each
	// action still checks its own ability when it runs.
	AnyAbility []string
	// TeamLevel marks a tool for team-level objects, which a token limited to
	// some projects, environments, or resources may not use.
	TeamLevel bool
	// Run executes the tool.
	Run func(ctx context.Context, args Args) (*Result, error)
}

// RequiredAbility is the ability the tool needs, with read as the default.
func (t Tool) RequiredAbility() string {
	if t.Ability == "" {
		return "read"
	}

	return t.Ability
}

// UsableBy reports whether the token may see the tool. A tool with AnyAbility
// is visible when the token holds any of its abilities; a plain tool needs its
// one ability.
func (t Tool) UsableBy(actor Actor) bool {
	if len(t.AnyAbility) > 0 {
		for _, ability := range t.AnyAbility {
			if actor.Can(ability) {
				return true
			}
		}

		return false
	}

	return actor.Can(t.RequiredAbility())
}

// Annotation is what tools/list reports about a tool's side effects.
func (t Tool) Annotation() map[string]any {
	annotation := map[string]any{"readOnlyHint": t.ReadOnly}
	if t.Destructive {
		annotation["destructiveHint"] = true
	}

	return annotation
}

// Action is a HATEOAS-style suggestion of a follow-up tool call.
type Action struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	Hint string         `json:"hint"`
}

// Pagination is the _pagination block of a list tool.
type Pagination struct {
	Page       int       `json:"page"`
	PerPage    int       `json:"per_page"`
	Total      int       `json:"total"`
	TotalPages int       `json:"total_pages"`
	Next       *NextPage `json:"next,omitempty"`
}

// NextPage names the tool and arguments of the next page.
type NextPage struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

// Result is what a tool returns: the data, optional follow-up actions, and
// pagination for a list.
type Result struct {
	Data       any
	Actions    []Action
	Pagination *Pagination
}

// Payload builds the {data, _actions?, _pagination?} object the PHP server
// returns. Actions that name a tool the token cannot see are dropped, so an
// agent does not call a hidden tool.
func (r *Result) Payload(visible func(name string) bool) map[string]any {
	payload := map[string]any{"data": r.Data}
	if r.Data == nil {
		payload["data"] = []any{}
	}

	if actions := filterActions(r.Actions, visible); len(actions) > 0 {
		payload["_actions"] = actions
	}
	if r.Pagination != nil {
		payload["_pagination"] = r.Pagination
	}

	return payload
}

func filterActions(actions []Action, visible func(name string) bool) []Action {
	kept := make([]Action, 0, len(actions))
	for _, action := range actions {
		if visible == nil || visible(action.Tool) {
			kept = append(kept, action)
		}
	}

	return kept
}

// DefaultPerPage and MaxPerPage are the pagination limits of every list tool.
const (
	DefaultPerPage = 50
	MaxPerPage     = 100
)

// Paged is one page of a list that the tool paginates itself.
type Paged struct {
	Page    int
	PerPage int
	Offset  int
}

// Args reads the arguments of a tool call.
type Args map[string]any

// Lookup returns a raw argument and whether the caller sent it.
func (a Args) Lookup(name string) (any, bool) {
	value, ok := a[name]

	return value, ok
}

// String returns an argument that must be a non-empty string, and reports
// whether the caller sent it. A present argument of another type is not a
// string, which the caller reports as a tool error.
func (a Args) String(name string) (string, bool, bool) {
	value, ok := a[name]
	if !ok || value == nil {
		return "", false, true
	}

	text, isString := value.(string)

	return text, isString && text != "", isString
}

// Int returns an integer argument, or def when it is absent.
func (a Args) Int(name string, def int) (int, error) {
	value, ok := a[name]
	if !ok || value == nil {
		return def, nil
	}

	switch number := value.(type) {
	case float64:
		if math.Trunc(number) != number {
			return 0, fmt.Errorf("%s must be an integer.", name)
		}

		return int(number), nil
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer.", name)
		}

		return int(parsed), nil
	case int:
		return number, nil
	}

	return 0, fmt.Errorf("%s must be an integer.", name)
}

// Bool returns a boolean argument. It accepts the strings the PHP
// filter_var(FILTER_VALIDATE_BOOLEAN) accepts, so an agent that sends "true"
// still works.
func (a Args) Bool(name string) bool {
	value, ok := a[name]
	if !ok || value == nil {
		return false
	}

	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	case float64:
		return typed != 0
	}

	return false
}

// Page reads page and per_page with the limits every list tool applies.
func (a Args) Page() (Paged, error) {
	page, err := a.Int("page", 1)
	if err != nil {
		return Paged{}, err
	}
	if page < 1 {
		page = 1
	}

	perPage, err := a.Int("per_page", DefaultPerPage)
	if err != nil {
		return Paged{}, err
	}
	if perPage < 1 {
		perPage = 1
	}
	if perPage > MaxPerPage {
		perPage = MaxPerPage
	}

	return Paged{Page: page, PerPage: perPage, Offset: (page - 1) * perPage}, nil
}

// Meta builds the _pagination block of a list tool, naming the next page when
// there is one. extra repeats the filters of the current call, so the next
// call keeps them.
func (p Paged) Meta(tool string, total int, extra map[string]any) *Pagination {
	totalPages := int(math.Ceil(float64(total) / float64(max(1, p.PerPage))))

	meta := &Pagination{Page: p.Page, PerPage: p.PerPage, Total: total, TotalPages: totalPages}
	if p.Page < totalPages {
		next := map[string]any{"page": p.Page + 1, "per_page": p.PerPage}
		for name, value := range extra {
			if value != nil {
				next[name] = value
			}
		}
		meta.Next = &NextPage{Tool: tool, Args: next}
	}

	return meta
}

// Filter returns the extra arguments as an ordered, nil-free map, so a
// _pagination next call is stable from one request to the next.
func Filter(values map[string]any) map[string]any {
	kept := make(map[string]any, len(values))
	for name, value := range values {
		if value != nil {
			kept[name] = value
		}
	}

	return kept
}
