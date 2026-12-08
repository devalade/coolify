package models

import (
	"context"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// SharedEnvironmentVariable is a variable of a whole team, project,
// environment, or server. A resource variable references it with
// {{type.KEY}}, and the reference resolves to this value.
type SharedEnvironmentVariable struct {
	ID            int64                   `json:"id"`
	Key           string                  `json:"key"`
	Value         crypt.Encrypted[string] `json:"-" db:"value"`
	IsShownOnce   bool                    `json:"is_shown_once" db:"is_shown_once,default"`
	Type          string                  `json:"type" db:"type,default"`
	TeamID        int64                   `json:"team_id"`
	ProjectID     *int64                  `json:"project_id"`
	EnvironmentID *int64                  `json:"environment_id"`
	CreatedAt     *time.Time              `json:"created_at"`
	UpdatedAt     *time.Time              `json:"updated_at"`
	IsMultiline   bool                    `json:"is_multiline" db:"is_multiline,default"`
	Version       string                  `json:"version" db:"version,default"`
	IsLiteral     bool                    `json:"is_literal" db:"is_literal,default"`
	Comment       *string                 `json:"comment"`
	ServerID      *int64                  `json:"server_id"`

	Team        *Team        `json:"team,omitzero" model:"belongs_to"`
	Project     *Project     `json:"project,omitzero" model:"belongs_to"`
	Environment *Environment `json:"environment,omitzero" model:"belongs_to"`
	Server      *Server      `json:"server,omitzero" model:"belongs_to"`
}

// Creating applies the PHP key setter and refuses a NUL byte in the value.
func (s *SharedEnvironmentVariable) Creating(_ context.Context) error {
	key, err := ValidateEnvironmentVariableKey(s.Key)
	if err != nil {
		return err
	}
	s.Key = key

	return rejectEnvironmentVariableValueNUL(s.Value.Value)
}

// Updating keeps a locked value locked, applies the PHP key setter, and
// refuses a NUL byte in a changed value.
func (s *SharedEnvironmentVariable) Updating(_ context.Context, values db.Values) error {
	if s.IsShownOnce {
		values["is_shown_once"] = true
	}

	if raw, changed := values["key"]; changed {
		key, ok := raw.(string)
		if !ok {
			return ErrInvalidEnvironmentVariableKey
		}
		normalized, err := ValidateEnvironmentVariableKey(key)
		if err != nil {
			return err
		}
		values["key"] = normalized
	}

	if raw, changed := values["value"]; changed {
		plain, isNull, ok := m06ValueString(raw)
		if !ok {
			return ErrEnvironmentVariableValueHasNUL
		}
		if !isNull {
			if err := rejectEnvironmentVariableValueNUL(plain); err != nil {
				return err
			}
		}
		values["value"] = m06NullString(plain, isNull)
	}

	return nil
}

// SharedEnvironmentVariablesOfTeam lists the shared variables of one team.
func SharedEnvironmentVariablesOfTeam(teamID int64) *model.Builder[SharedEnvironmentVariable] {
	return model.Query[SharedEnvironmentVariable]().WhereEq("team_id", teamID).OrderBy("key")
}

// SharedEnvironmentVariablesOfType lists the shared variables of a scope, for
// example every team variable. scopeID is the team, project, environment, or
// server id, whichever the type names.
func SharedEnvironmentVariablesOfType(variableType string, scopeID int64) *model.Builder[SharedEnvironmentVariable] {
	return model.Query[SharedEnvironmentVariable]().
		WhereEq("type", variableType).
		WhereEq(variableType+"_id", scopeID).
		OrderBy("key")
}

// IsLockedSharedVariable reports whether the variable hides its value.
func (s *SharedEnvironmentVariable) IsLockedSharedVariable() bool {
	return s.IsShownOnce
}

// ValueString is the decrypted value, for callers that only read it.
func (s *SharedEnvironmentVariable) ValueString() string {
	return s.Value.Value
}
