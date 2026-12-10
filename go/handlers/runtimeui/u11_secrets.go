package runtimeui

import (
	"context"
	"fmt"

	"go.laravel.com/model"

	"app/internal/scheduledjobs"
	"app/models"
)

// Secrets is EnvironmentVariable::logRedactionSecretsFor(): the values that an
// exported log must hide. A shown-once variable and the resource's own
// passwords are always hidden; the other variables only when the resource
// redacts every environment value. Shared-variable references and remote
// secret resolution are not covered.
func (s *U11Subject) Secrets(ctx context.Context, includePreview bool) (scheduledjobs.Secrets, error) {
	secrets := scheduledjobs.Secrets{}
	for _, value := range s.LockedValues {
		if value != "" {
			secrets.Locked = append(secrets.Locked, value)
		}
	}

	query := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", s.Morph).
		WhereEq("resourceable_id", s.ID)
	if !includePreview {
		query = query.WhereEq("is_preview", false)
	}
	variables, err := query.Get(ctx)
	if err != nil {
		return secrets, fmt.Errorf("list the variables of %s %s: %w", s.Kind, s.UUID, err)
	}
	for index := range variables {
		value := variables[index].PlainValue()
		if value == "" {
			continue
		}
		switch {
		case variables[index].IsShownOnce:
			secrets.Locked = append(secrets.Locked, value)
		case s.RedactAll:
			secrets.Known = append(secrets.Known, value)
		}
	}

	return secrets, nil
}
