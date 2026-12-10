package models

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// F-14: Coolify seeds several rows at id 0: the root user, the root team, the
// localhost server, the settings of that server, and the instance settings.
// The model package treats a zero ID as an unsaved model, so model.Update,
// model.Save, model.Delete, and model.Attach refuse those rows. This helper
// writes them by key with the query builder instead.

// F14Update writes values to m's row by its primary key. For a non-zero key it
// calls model.Update, so the framework keeps its dirty check, hooks, refresh,
// and Updated event. For key 0 it runs the model's Updating hook, writes the
// values with the query builder, sets updated_at when the model has that
// column, and reloads m from the stored row.
//
// Use it for every write that can reach a row Coolify seeds at id 0.
func F14Update[T any](ctx context.Context, m *T, values db.Values) error {
	key, ok := f14Key(m)
	if !ok || key != 0 {
		return model.Update(ctx, m, values)
	}

	values = maps.Clone(values)
	if hook, ok := any(m).(model.UpdatingHook); ok {
		if err := hook.Updating(ctx, values); err != nil {
			return err
		}
	}
	if len(values) == 0 {
		return nil
	}
	if _, set := values["updated_at"]; !set && f14HasUpdatedAt[T]() {
		values["updated_at"] = date.Now(ctx)
	}

	table := f14TableOf[T]()
	matched, err := db.Table(table).Where("id", "=", 0).Update(ctx, values)
	if err != nil {
		return fmt.Errorf("update %s row 0: %w", table, err)
	}
	if matched == 0 {
		return &db.NotFoundError{Table: table}
	}

	stored, err := model.Find[T](ctx, 0)
	if err != nil {
		return fmt.Errorf("reload %s row 0: %w", table, err)
	}
	*m = stored

	return nil
}

// F14Users is the authentication provider of User. It stores password and
// verification changes with F14Update so the root account at id 0 can sign in
// and have its hash upgraded: the default provider calls model.Update, which
// refuses a zero ID.
type F14Users struct {
	auth.ModelUsers[User]
}

// UpdatePassword stores the new bcrypt hash of user, including the root user
// at id 0.
func (F14Users) UpdatePassword(ctx context.Context, user *User, hash string) error {
	return F14Update(ctx, user, db.Values{"password": hash})
}

// MarkEmailAsVerified sets email_verified_at on user, including the root user
// at id 0.
func (F14Users) MarkEmailAsVerified(ctx context.Context, user *User) error {
	return F14Update(ctx, user, db.Values{"email_verified_at": date.Now(ctx)})
}

// f14Key reads the ID field of m. It reports false when m has no int ID, which
// lets F14Update hand the write to model.Update for its own error.
func f14Key[T any](m *T) (int64, bool) {
	value := reflect.ValueOf(m)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return 0, false
	}
	field := value.Elem().FieldByName("ID")
	if !field.IsValid() {
		return 0, false
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return field.Int(), true
	default:
		return 0, false
	}
}

// f14TableOf returns the table of model T, honouring a TableName method the
// way the model package does.
func f14TableOf[T any]() string {
	var sample T
	if named, ok := any(&sample).(interface{ TableName() string }); ok {
		return named.TableName()
	}

	return db.TableName(reflect.TypeFor[T]().Name())
}

// f14HasUpdatedAt reports whether model T has an UpdatedAt field, so a table
// without the column is never given one.
func f14HasUpdatedAt[T any]() bool {
	t := reflect.TypeFor[T]()
	if t.Kind() != reflect.Struct {
		return false
	}
	_, ok := t.FieldByName("UpdatedAt")

	return ok
}
