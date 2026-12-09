package phpsession

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/date"
)

// This file holds the U0-06 session helpers: reading the active team that the
// PHP application stores under the currentTeam session key. PHP stores the
// Team model as a serialized object, which the session codec keeps as opaque
// bytes, so a plain map read misses it. These helpers read both shapes: the
// JSON object Laravel Go writes, and the serialized model PHP writes.

// u006TeamKey is the session key of the active team.
const u006TeamKey = "currentTeam"

// u006OpaqueKey is the key the session codec uses for raw PHP bytes.
const u006OpaqueKey = "__php_serialized"

// U006TeamID reads the id of the active team from a session value, whether
// Laravel Go wrote a JSON object or PHP wrote a serialized Team model.
func U006TeamID(value any) (int64, bool) {
	switch value := value.(type) {
	case map[string]any:
		if raw, ok := value[u006OpaqueKey].(string); ok {
			return u006ObjectID(raw)
		}
		if id, ok := value["id"]; ok {
			return u006Number(id)
		}
	}

	return 0, false
}

// U006SessionTeamID returns the id of the active team of the request's
// session, and false when the session has no active team.
func U006SessionTeamID(session map[string]any) (int64, bool) {
	return U006TeamID(session[u006TeamKey])
}

// u006Number converts a JSON number or a stored scalar to a team id. The root
// team is 0, so zero is a valid id and must not read as missing.
func u006Number(value any) (int64, bool) {
	switch value := value.(type) {
	case int64:
		return value, true
	case int:
		return int64(value), true
	case float64:
		return int64(value), true
	case json.Number:
		id, err := value.Int64()

		return id, err == nil
	case string:
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)

		return id, err == nil
	}

	return 0, false
}

// u006ObjectID reads the id member of a serialized Eloquent model. The first
// "id" member of a serialized model is its own key: the model's attributes
// come before any serialized relation.
func u006ObjectID(raw string) (int64, bool) {
	const marker = `s:2:"id";i:`

	at := strings.Index(raw, marker)
	if at < 0 {
		return 0, false
	}

	rest := raw[at+len(marker):]
	end := strings.IndexByte(rest, ';')
	if end < 0 {
		return 0, false
	}

	id, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil {
		return 0, false
	}

	return id, true
}

// U006StoredSessionTeamID reads the active team from the stored session row,
// as KeepConcurrentTeamSwitch does in PHP: another request may have switched
// the team after this request loaded its session. It reports false when the
// row is missing, expired, or has no active team.
func U006StoredSessionTeamID(ctx context.Context, id string) (int64, bool, error) {
	table, err := tableName(ctx)
	if err != nil {
		return 0, false, err
	}

	row, err := connection(ctx).SelectOne[sessionRow](ctx,
		"select payload, last_activity from "+table+" where id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if row.LastActivity < date.Now(ctx).Add(-config.From(ctx).Session.Lifetime).Unix() {
		return 0, false, nil
	}

	attributes, err := (&Store{}).decodePHP(ctx, row.Payload)
	if err != nil {
		// The PHP store starts an empty session for a payload it cannot read,
		// so a row this version cannot decode does not fail the request.
		return 0, false, nil
	}

	team, ok := U006TeamID(attributes[u006TeamKey])

	return team, ok, nil
}
