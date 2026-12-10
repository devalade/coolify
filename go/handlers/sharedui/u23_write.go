package sharedui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/envvars"
	"app/models"
	"app/policies"
)

// U23VariableForm is the form of one shared variable. A locked variable sends
// no value; an empty value then keeps the stored one.
type U23VariableForm struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Comment     string `json:"comment"`
	IsMultiline bool   `json:"isMultiline"`
	IsLiteral   bool   `json:"isLiteral"`
	IsShownOnce bool   `json:"isShownOnce"`
}

// Rules has no rules: the handler validates with the PHP messages.
func (f *U23VariableForm) Rules() validation.Rules {
	return validation.For(f)
}

// u23CheckForm validates the form as Add and Show do, and returns the
// normalized key.
func u23CheckForm(form *U23VariableForm) (string, validation.Errors) {
	var errs validation.Errors
	key := models.NormalizeEnvironmentVariableKey(form.Key)
	switch {
	case key == "":
		errs.Add("key", "The key field is required.")
	case utf8.RuneCountInString(key) > 255:
		errs.Add("key", "The key must not be greater than 255 characters.")
	case !models.IsValidEnvironmentVariableKey(key):
		errs.Add("key", models.ErrInvalidEnvironmentVariableKey.Error())
	}
	if utf8.RuneCountInString(form.Comment) > 256 {
		errs.Add("comment", "The comment must not be greater than 256 characters.")
	}
	if strings.Contains(form.Value, "\x00") {
		errs.Add("value", models.ErrEnvironmentVariableValueHasNUL.Error())
	}

	return key, errs
}

func u23HasErrors(errs validation.Errors) bool {
	for range errs.All() {
		return true
	}

	return false
}

func u23Comment(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// u23KeyTaken reports whether the owner already has a variable of the key,
// other than the one with exceptID.
func u23KeyTaken(ctx context.Context, scope *u23Scope, key string, exceptID int64) (bool, error) {
	query := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", scope.kind).
		WhereEq("team_id", scope.teamID).
		WhereEq(scope.column, scope.ownerID()).
		WhereEq("key", key)
	if exceptID != 0 {
		query = query.Where("id", "!=", exceptID)
	}
	count, err := query.Count(ctx)
	if err != nil {
		return false, fmt.Errorf("look for the key %s: %w", key, err)
	}

	return count > 0, nil
}

// u23Columns are the owner columns of a new variable.
func u23Columns(scope *u23Scope) db.Values {
	values := db.Values{"type": scope.kind, "team_id": scope.teamID}
	if scope.kind != ScopeTeam {
		values[scope.column] = scope.ownerID()
	}

	return values
}

func u23Create(scope *u23Scope, key, value, comment string, multiline, literal bool) models.SharedEnvironmentVariable {
	variable := models.SharedEnvironmentVariable{
		Key: key, TeamID: scope.teamID, Type: scope.kind, IsMultiline: multiline, IsLiteral: literal,
	}
	variable.Value.Value = value
	if comment != "" {
		variable.Comment = &comment
	}
	id := scope.ownerID()
	switch scope.kind {
	case ScopeProject:
		variable.ProjectID = &id
	case ScopeEnvironment:
		variable.EnvironmentID = &id
	case ScopeServer:
		variable.ServerID = &id
	}

	return variable
}

func u23Store(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, scope.update); failure != nil {
		return failure
	}
	form, err := r.Validate[U23VariableForm]()
	if err != nil {
		return web.Fail(err)
	}
	key, errs := u23CheckForm(&form)
	if u23HasErrors(errs) {
		return web.InvalidErrors(errs)
	}
	if u23IsBuiltIn(scope, key) {
		return web.Invalid("key", "Cannot create predefined variable.")
	}
	taken, err := u23KeyTaken(r, scope, key, 0)
	if err != nil {
		return web.Fail(err)
	}
	if taken {
		return web.Invalid("key", "Variable already exists.")
	}

	variable := u23Create(scope, key, form.Value, form.Comment, form.IsMultiline, form.IsLiteral)
	if err := model.Create(r, &variable); err != nil {
		return web.Fail(fmt.Errorf("create the %s variable %s: %w", kind, key, err))
	}
	u23Toast(r, "success", "Environment variable added.")

	return web.Back()
}

// u23FindVariable loads a variable of the owner. A variable of another owner
// or team is a 404.
func u23FindVariable(r *web.Request, scope *u23Scope) (*models.SharedEnvironmentVariable, *web.Response) {
	id, err := r.PathInt("variable_id")
	if err != nil {
		return nil, web.Abort(404)
	}
	variable, err := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("id", id).
		WhereEq("type", scope.kind).
		WhereEq("team_id", scope.teamID).
		WhereEq(scope.column, scope.ownerID()).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(err)
	}

	return &variable, nil
}

func u23Update(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	variable, failure := u23FindVariable(r, scope)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.UpdateSharedEnvironmentVariable(variable)); failure != nil {
		return failure
	}
	if u23IsBuiltIn(scope, variable.Key) {
		return web.Abort(403)
	}
	form, err := r.Validate[U23VariableForm]()
	if err != nil {
		return web.Fail(err)
	}
	key, errs := u23CheckForm(&form)
	if u23HasErrors(errs) {
		return web.InvalidErrors(errs)
	}
	if u23IsBuiltIn(scope, key) {
		return web.Invalid("key", "Cannot create predefined variable.")
	}
	taken, err := u23KeyTaken(r, scope, key, variable.ID)
	if err != nil {
		return web.Fail(err)
	}
	if taken {
		return web.Invalid("key", "Variable already exists.")
	}

	values := db.Values{
		"key":          key,
		"comment":      u23Comment(form.Comment),
		"is_multiline": form.IsMultiline,
		"is_literal":   form.IsLiteral,
	}
	if variable.IsShownOnce {
		// The page never holds a locked value; a new one replaces it.
		if form.Value != "" {
			values["value"] = form.Value
		}
	} else {
		values["value"] = form.Value
		values["is_shown_once"] = form.IsShownOnce
	}
	if err := model.Update(r, variable, values); err != nil {
		return web.Fail(fmt.Errorf("update the %s variable %d: %w", kind, variable.ID, err))
	}
	u23Toast(r, "success", "Environment variable updated.")

	return web.Back()
}

func u23Destroy(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	variable, failure := u23FindVariable(r, scope)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.DeleteSharedEnvironmentVariable(variable)); failure != nil {
		return failure
	}
	if u23IsBuiltIn(scope, variable.Key) {
		return web.Abort(403)
	}
	if err := model.Delete(r, variable); err != nil {
		return web.Fail(fmt.Errorf("delete the %s variable %d: %w", kind, variable.ID, err))
	}
	u23Toast(r, "success", "Environment variable deleted.")

	return web.Back()
}

type u23BulkForm struct {
	Variables string `json:"variables"`
}

// Rules has no rules: any text is a developer view.
func (f *u23BulkForm) Rules() validation.Rules {
	return validation.For(f)
}

func u23Bulk(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, scope.update); failure != nil {
		return failure
	}
	form, err := r.Validate[u23BulkForm]()
	if err != nil {
		return web.Fail(err)
	}
	// Parse before anything is saved, so that an invalid "# coolify:" line
	// changes nothing.
	entries, err := envvars.ParseDevView(form.Variables, []envvars.Flag{{Name: "literal", Default: false}})
	if err != nil {
		return web.Invalid("variables", err.Error())
	}

	changed := false
	err = db.Transaction(r, func(ctx context.Context) error {
		var txErr error
		changed, txErr = u23ApplyBulk(ctx, scope, entries)

		return txErr
	})
	var invalid *u23BulkInvalid
	if errors.As(err, &invalid) {
		return web.Invalid("variables", invalid.message)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("save the %s variables: %w", kind, err))
	}
	if changed {
		u23Toast(r, "success", "Environment variables updated.")
	}

	return web.Back()
}

type u23BulkInvalid struct{ message string }

func (e *u23BulkInvalid) Error() string { return e.message }

// u23ApplyBulk deletes the variables that the text no longer has, updates the
// ones it changes, and creates the new ones. A locked or multiline variable
// keeps its value, as the developer view cannot show it.
func u23ApplyBulk(ctx context.Context, scope *u23Scope, entries []envvars.DevViewEntry) (bool, error) {
	existing, err := scope.variables(ctx)
	if err != nil {
		return false, err
	}
	keys := make([]string, 0, len(entries))
	for index := range entries {
		keys = append(keys, entries[index].Key)
	}

	changed := false
	byKey := map[string]*models.SharedEnvironmentVariable{}
	for index := range existing {
		variable := &existing[index]
		byKey[variable.Key] = variable
		if slices.Contains(keys, variable.Key) || u23IsBuiltIn(scope, variable.Key) {
			continue
		}
		if err := model.Delete(ctx, variable); err != nil {
			return false, fmt.Errorf("delete %s: %w", variable.Key, err)
		}
		changed = true
	}

	for index := range entries {
		entry := &entries[index]
		if u23IsBuiltIn(scope, entry.Key) {
			continue
		}
		var comment string
		if scope.kind == ScopeServer && entry.Comment != nil {
			comment = *entry.Comment
		}
		found := byKey[entry.Key]
		if found == nil {
			literal := entry.Settings["is_literal"]
			variable := u23Create(scope, entry.Key, entry.Value, comment, false, literal)
			if err := model.Create(ctx, &variable); err != nil {
				if errors.Is(err, models.ErrInvalidEnvironmentVariableKey) || errors.Is(err, models.ErrEnvironmentVariableValueHasNUL) {
					return false, &u23BulkInvalid{message: entry.Key + ": " + err.Error()}
				}

				return false, fmt.Errorf("create %s: %w", entry.Key, err)
			}
			changed = true

			continue
		}
		if found.IsShownOnce || found.IsMultiline {
			continue
		}
		if _, ok := envvars.FormatValue(found.Value.Value); !ok {
			continue
		}

		values := db.Values{}
		if found.Value.Value != entry.Value {
			values["value"] = entry.Value
		}
		if literal, set := entry.Settings["is_literal"]; set && literal != found.IsLiteral {
			values["is_literal"] = literal
		}
		if scope.kind == ScopeServer {
			current := ""
			if found.Comment != nil {
				current = *found.Comment
			}
			if current != comment {
				values["comment"] = u23Comment(comment)
			}
		}
		if len(values) == 0 {
			continue
		}
		if err := model.Update(ctx, found, values); err != nil {
			return false, fmt.Errorf("update %s: %w", entry.Key, err)
		}
		changed = true
	}

	return changed, nil
}

// Store, Update, Destroy, and Bulk of each scope.

func TeamStore(r *web.Request) *web.Response         { return u23Store(r, ScopeTeam) }
func ProjectStore(r *web.Request) *web.Response      { return u23Store(r, ScopeProject) }
func EnvironmentStore(r *web.Request) *web.Response  { return u23Store(r, ScopeEnvironment) }
func ServerStore(r *web.Request) *web.Response       { return u23Store(r, ScopeServer) }
func TeamUpdate(r *web.Request) *web.Response        { return u23Update(r, ScopeTeam) }
func ProjectUpdate(r *web.Request) *web.Response     { return u23Update(r, ScopeProject) }
func EnvironmentUpdate(r *web.Request) *web.Response { return u23Update(r, ScopeEnvironment) }
func ServerUpdate(r *web.Request) *web.Response      { return u23Update(r, ScopeServer) }
func TeamDestroy(r *web.Request) *web.Response       { return u23Destroy(r, ScopeTeam) }
func ProjectDestroy(r *web.Request) *web.Response    { return u23Destroy(r, ScopeProject) }
func EnvironmentDestroy(r *web.Request) *web.Response {
	return u23Destroy(r, ScopeEnvironment)
}
func ServerDestroy(r *web.Request) *web.Response   { return u23Destroy(r, ScopeServer) }
func TeamBulk(r *web.Request) *web.Response        { return u23Bulk(r, ScopeTeam) }
func ProjectBulk(r *web.Request) *web.Response     { return u23Bulk(r, ScopeProject) }
func EnvironmentBulk(r *web.Request) *web.Response { return u23Bulk(r, ScopeEnvironment) }
func ServerBulk(r *web.Request) *web.Response      { return u23Bulk(r, ScopeServer) }
