package models

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
)

// F14Delete removes m's row by its primary key. For a non-zero key it calls
// model.Delete, so the framework runs the Deleting hook inside the transaction
// of the delete and dispatches Deleted. For key 0, which model.Delete refuses,
// it does the same by hand: in one transaction it runs the Deleting hook,
// deletes the row with the query builder, and dispatches model.Deleted.
//
// Use it for every delete that can reach a row Coolify seeds at id 0.
func F14Delete[T any](ctx context.Context, m *T) error {
	key, ok := f14Key(m)
	if !ok || key != 0 {
		return model.Delete(ctx, m)
	}

	table := f14TableOf[T]()

	return db.Transaction(ctx, func(ctx context.Context) error {
		if hook, ok := any(m).(model.DeletingHook); ok {
			if err := hook.Deleting(ctx); err != nil {
				return err
			}
		}

		deleted, err := db.Table(table).Where("id", "=", 0).Delete(ctx)
		if err != nil {
			return fmt.Errorf("delete %s row 0: %w", table, err)
		}
		if deleted == 0 {
			return &db.NotFoundError{Table: table}
		}

		return event.Dispatch(ctx, model.Deleted[T]{Model: *m})
	})
}
