package sharedenv

import (
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/envvars"
	"app/models"
	"app/policies"
)

// u09AddForm is the body of the add dialog.
type u09AddForm struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Comment     string `json:"comment"`
	IsMultiline string `json:"is_multiline"`
	IsLiteral   string `json:"is_literal"`
	IsRuntime   string `json:"is_runtime"`
	IsBuildtime string `json:"is_buildtime"`
	IsPreview   string `json:"is_preview"`
}

// u09UpdateForm is the body of the edit dialog.
type u09UpdateForm struct {
	ID             string `json:"id"`
	Key            string `json:"key"`
	Value          string `json:"value"`
	NewLockedValue string `json:"new_locked_value"`
	Comment        string `json:"comment"`
	IsMultiline    string `json:"is_multiline"`
	IsLiteral      string `json:"is_literal"`
	IsRuntime      string `json:"is_runtime"`
	IsBuildtime    string `json:"is_buildtime"`
	IsRequired     string `json:"is_required"`
}

// u09SettingsForm is the body of the settings card.
type u09SettingsForm struct {
	SortEnabled     string `json:"is_env_sorting_enabled"`
	BuildSecrets    string `json:"use_build_secrets"`
	IncludeDefaults string `json:"include_coolify_default_variables"`
	RedactAll       string `json:"redact_all_env_values_in_logs"`
}

// u09BulkForm is the body of the developer view.
type u09BulkForm struct {
	Variables        string `json:"variables"`
	VariablesPreview string `json:"variablesPreview"`
	View             string `json:"view"`
}

func (f u09BulkForm) WantsDevView() bool {
	return f.View == "dev"
}

// U09AddVariable answers POST .../environment-variables/add.
func U09AddVariable(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09AddForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	key, err := models.ValidateEnvironmentVariableKey(form.Key)
	if err != nil {
		return web.Invalid("key", err.Error())
	}
	isPreview := u09Bool(form.IsPreview, false)
	if isPreview && !page.Resource.SupportsPreview {
		isPreview = false
	}

	exists, err := models.EnvironmentVariablesForResourceKey(page.Resource.Morph, page.Resource.ID, isPreview, key).Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("check the variable %q: %w", key, err))
	}
	if exists {
		return web.Invalid("key", "Environment variable already exists.")
	}

	maxOrder, err := db.Table("environment_variables").
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		Max[*int32](r, "order")
	if err != nil {
		return web.Fail(fmt.Errorf("read the order of the variables of %s %d: %w", page.Resource.Type, page.Resource.ID, err))
	}
	var nextOrder int32 = 1
	if maxOrder != nil {
		nextOrder = *maxOrder + 1
	}

	morph := page.Resource.Morph
	resourceID := page.Resource.ID
	value := crypt.NewEncrypted(form.Value)
	comment := u09Nullable(form.Comment)
	variable := models.EnvironmentVariable{
		Key:              key,
		Value:            &value,
		Comment:          comment,
		IsMultiline:      u09Bool(form.IsMultiline, false),
		IsLiteral:        u09Bool(form.IsLiteral, false),
		IsRuntime:        u09Bool(form.IsRuntime, true),
		IsBuildtime:      u09Bool(form.IsBuildtime, true),
		IsPreview:        isPreview,
		Order:            u09Int32Pointer(nextOrder),
		ResourceableType: &morph,
		ResourceableID:   &resourceID,
	}
	if err := model.Create(r, &variable); err != nil {
		if db.IsUniqueViolation(err) {
			return web.Invalid("key", "Environment variable already exists.")
		}

		return web.Fail(fmt.Errorf("create the variable %q: %w", key, err))
	}
	if err := u09ApplyOffFlags(r, &variable, u09Bool(form.IsRuntime, true), u09Bool(form.IsBuildtime, true), u09Bool(form.IsLiteral, false)); err != nil {
		return web.Fail(err)
	}

	u09Flash(r, "success", "Environment variable added.")

	return u09Redirect(r, page)
}

// U09UpdateVariable answers POST .../environment-variables/update.
func U09UpdateVariable(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09UpdateForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	variable, failure := u09FindVariable(r, page, form.ID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironmentVariable(variable)); err != nil {
		return web.Fail(err)
	}

	key := models.NormalizeEnvironmentVariableKey(form.Key)
	storedKey := variable.Key
	if key == "" {
		return web.Invalid("key", "The key field is required.")
	}
	if _, err := models.ValidateEnvironmentVariableKey(key); err != nil {
		return web.Invalid("key", err.Error())
	}

	composeInfo := envvars.VariableInfo(page.Resource.DockerComposeRaw, storedKey)
	if composeInfo != nil && key != storedKey {
		return web.Invalid("key", "Compose-linked environment variable names cannot be changed.")
	}

	if key != storedKey {
		exists, err := models.EnvironmentVariablesForResourceKey(page.Resource.Morph, page.Resource.ID, variable.IsPreview, key).Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("check the variable %q: %w", key, err))
		}
		if exists {
			return web.Invalid("key", "Environment variable already exists.")
		}
	}

	isRequired := u09Bool(form.IsRequired, false)
	value := form.Value
	if variable.IsShownOnce {
		value = variable.PlainValue()
		if form.NewLockedValue != "" {
			value = form.NewLockedValue
		}
	}
	if isRequired && !variable.IsShared && strings.TrimSpace(value) == "" {
		return web.Invalid("value", "Required environment variables cannot be empty.")
	}

	values := db.Values{
		"key":          key,
		"value":        crypt.NewEncrypted(value),
		"comment":      u09Nullable(form.Comment),
		"is_multiline": u09Bool(form.IsMultiline, false),
		"is_literal":   u09Bool(form.IsLiteral, false),
		"is_runtime":   u09Bool(form.IsRuntime, true),
		"is_buildtime": u09Bool(form.IsBuildtime, true),
		"is_required":  isRequired,
	}
	if variable.IsShownOnce {
		values["is_shown_once"] = true
	}
	if err := model.Update(r, variable, values); err != nil {
		if db.IsUniqueViolation(err) {
			return web.Invalid("key", "Environment variable already exists.")
		}

		return web.Fail(fmt.Errorf("update the variable %q: %w", storedKey, err))
	}

	u09Flash(r, "success", "Environment variable updated.")

	return u09Redirect(r, page)
}

// U09LockVariable answers POST .../environment-variables/lock.
func U09LockVariable(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09UpdateForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	variable, failure := u09FindVariable(r, page, form.ID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironmentVariable(variable)); err != nil {
		return web.Fail(err)
	}

	if err := model.Update(r, variable, db.Values{"is_shown_once": true}); err != nil {
		return web.Fail(fmt.Errorf("lock the variable %q: %w", variable.Key, err))
	}

	u09Flash(r, "success", "Environment variable locked.")

	return u09Redirect(r, page)
}

// u09DeleteForm is the body of the delete confirmation.
type u09DeleteForm struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm"`
}

// U09DeleteVariable answers POST .../environment-variables/delete.
func U09DeleteVariable(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09DeleteForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	variable, failure := u09FindVariable(r, page, form.ID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteEnvironmentVariable(variable)); err != nil {
		return web.Fail(err)
	}
	if form.Confirm != variable.Key {
		return web.Invalid("confirm", "The environment variable name does not match.")
	}
	if u09IsMagicKey(variable.Key) {
		return web.Invalid("confirm", "Coolify manages this generated variable, so it cannot be deleted.")
	}

	duplicates, err := db.Table("environment_variables").
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		WhereEq("is_preview", variable.IsPreview).
		WhereEq("key", variable.Key).
		Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the copies of %q: %w", variable.Key, err))
	}
	if duplicates < 2 {
		if used, reason := u09UsedInCompose(page.Resource, variable.Key); used {
			return web.Invalid("confirm", reason)
		}
	}

	if err := model.Delete(r, variable); err != nil {
		return web.Fail(fmt.Errorf("delete the variable %q: %w", variable.Key, err))
	}

	u09Flash(r, "success", "Environment variable deleted successfully.")

	return u09Redirect(r, page)
}

// U09SaveSettings answers POST .../environment-variables/settings with the
// sorting, BuildKit, Coolify default variable, and log redaction toggles.
func U09SaveSettings(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09SettingsForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	if page.Resource.Type == "application" {
		if page.Resource.ApplicationSettings == nil {
			return web.Fail(fmt.Errorf("application %q has no settings row", page.Resource.UUID))
		}
		values := db.Values{
			"is_env_sorting_enabled":            u09Bool(form.SortEnabled, page.Resource.SortEnabled),
			"use_build_secrets":                 u09Bool(form.BuildSecrets, page.Resource.BuildSecrets),
			"include_coolify_default_variables": u09Bool(form.IncludeDefaults, page.Resource.IncludeDefaults),
			"redact_all_env_values_in_logs":     u09Bool(form.RedactAll, page.Resource.RedactAllInLogs),
		}
		if err := model.Update(r, page.Resource.ApplicationSettings, values); err != nil {
			return web.Fail(fmt.Errorf("update the settings of application %q: %w", page.Resource.UUID, err))
		}
	} else {
		values := db.Values{
			"include_coolify_default_variables": u09Bool(form.IncludeDefaults, page.Resource.IncludeDefaults),
			"redact_all_env_values_in_logs":     u09Bool(form.RedactAll, page.Resource.RedactAllInLogs),
		}
		if page.Resource.Service != nil {
			if err := model.Update(r, page.Resource.Service, values); err != nil {
				return web.Fail(fmt.Errorf("update the settings of service %q: %w", page.Resource.UUID, err))
			}
		} else {
			table := u09DatabaseTable(page.Resource.Type)
			if table == "" {
				return web.Abort(404)
			}
			if _, err := db.Table(table).WhereEq("id", page.Resource.ID).Update(r, values); err != nil {
				return web.Fail(fmt.Errorf("update the settings of %s %q: %w", page.Resource.Type, page.Resource.UUID, err))
			}
		}
	}

	u09Flash(r, "success", "Settings saved.")

	return u09Redirect(r, page)
}

func u09DatabaseTable(resourceType string) string {
	tables := map[string]string{
		"standalone-postgresql": "standalone_postgresqls",
		"standalone-mysql":      "standalone_mysqls",
		"standalone-mariadb":    "standalone_mariadbs",
		"standalone-mongodb":    "standalone_mongodbs",
		"standalone-redis":      "standalone_redis",
		"standalone-keydb":      "standalone_keydbs",
		"standalone-dragonfly":  "standalone_dragonflies",
		"standalone-clickhouse": "standalone_clickhouses",
		"standalone-sqlite":     "standalone_sqlites",
	}

	return tables[resourceType]
}

// U09BulkSave answers POST .../environment-variables/bulk with the developer
// view text.
func U09BulkSave(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if failure := u09RequireManage(r, page); failure != nil {
		return failure
	}

	form := u09BulkForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}

	flags := []envvars.Flag{
		{Name: "literal", Default: false},
		{Name: "buildtime", Default: true},
		{Name: "runtime", Default: true},
	}
	entries, err := envvars.ParseDevView(form.Variables, flags)
	if err != nil {
		return web.Invalid("variables", err.Error())
	}
	production, err := u09NormalizeEntries(entries)
	if err != nil {
		return web.Invalid("variables", err.Error())
	}

	preview := map[string]envvars.DevViewEntry{}
	if page.Resource.SupportsPreview {
		previewEntries, err := envvars.ParseDevView(form.VariablesPreview, flags)
		if err != nil {
			return web.Invalid("variablesPreview", "Preview deployments: "+err.Error())
		}
		preview, err = u09NormalizeEntries(previewEntries)
		if err != nil {
			return web.Invalid("variablesPreview", "Preview deployments: "+err.Error())
		}
	}

	changed, err := u09BulkApply(r, page, false, production)
	if err != nil {
		return web.Invalid("variables", err.Error())
	}
	if page.Resource.SupportsPreview {
		previewChanged, err := u09BulkApply(r, page, true, preview)
		if err != nil {
			return web.Invalid("variablesPreview", "Preview deployments: "+err.Error())
		}
		changed = changed || previewChanged
	}

	if changed {
		u09Flash(r, "success", "Environment variables updated.")
	}

	return u09RedirectView(r, page, form.WantsDevView())
}

func u09NormalizeEntries(entries []envvars.DevViewEntry) (map[string]envvars.DevViewEntry, error) {
	normalized := make(map[string]envvars.DevViewEntry, len(entries))
	for _, entry := range entries {
		key, err := models.ValidateEnvironmentVariableKey(entry.Key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Key, err)
		}
		if _, exists := normalized[key]; exists {
			return nil, fmt.Errorf("duplicate environment variable key after normalization: %s.", key)
		}
		entry.Key = key
		normalized[key] = entry
	}

	return normalized, nil
}

func u09BulkApply(r *web.Request, page *u09Page, preview bool, entries map[string]envvars.DevViewEntry) (bool, error) {
	rows, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		WhereEq("is_preview", preview).
		Get(r)
	if err != nil {
		return false, fmt.Errorf("load the variables of %s %d: %w", page.Resource.Type, page.Resource.ID, err)
	}

	changed := false
	for index := range rows {
		variable := &rows[index]
		if _, kept := entries[variable.Key]; kept {
			continue
		}
		if u09IsMagicKey(variable.Key) {
			continue
		}
		if used, reason := u09UsedInCompose(page.Resource, variable.Key); used {
			return false, fmt.Errorf("%s", reason)
		}
		if err := model.Delete(r, variable); err != nil {
			return false, fmt.Errorf("delete the variable %q: %w", variable.Key, err)
		}
		changed = true
	}

	byKey := make(map[string][]models.EnvironmentVariable, len(entries))
	for index := range rows {
		byKey[rows[index].Key] = append(byKey[rows[index].Key], rows[index])
	}

	order := int32(1)
	for _, key := range u09KeyOrder(rows, entries) {
		entry := entries[key]
		settings := entry.Settings
		for index := range byKey[key] {
			variable := &byKey[key][index]
			values := db.Values{"order": order}
			if !variable.IsShownOnce && !variable.IsMultiline {
				if variable.PlainValue() != entry.Value {
					values["value"] = crypt.NewEncrypted(entry.Value)
				}
				if entry.Comment != nil && (variable.Comment == nil || *variable.Comment != *entry.Comment) {
					values["comment"] = *entry.Comment
				}
			}
			for name, value := range u09SettingsValues(settings) {
				values[name] = value
			}
			if err := model.Update(r, variable, values); err != nil {
				return false, fmt.Errorf("update the variable %q: %w", key, err)
			}
		}
		if len(byKey[key]) == 0 {
			morph := page.Resource.Morph
			resourceID := page.Resource.ID
			value := crypt.NewEncrypted(entry.Value)
			variable := models.EnvironmentVariable{
				Key:              key,
				Value:            &value,
				Comment:          entry.Comment,
				IsPreview:        preview,
				IsRuntime:        u09Setting(settings, "runtime", true),
				IsBuildtime:      u09Setting(settings, "buildtime", true),
				IsLiteral:        u09Setting(settings, "literal", false),
				Order:            u09Int32Pointer(order),
				ResourceableType: &morph,
				ResourceableID:   &resourceID,
			}
			if err := model.Create(r, &variable); err != nil {
				if db.IsUniqueViolation(err) {
					return false, fmt.Errorf("the environment variable %q already exists", key)
				}

				return false, fmt.Errorf("create the variable %q: %w", key, err)
			}
			if err := u09ApplyOffFlags(r, &variable, u09Setting(settings, "runtime", true), u09Setting(settings, "buildtime", true), u09Setting(settings, "literal", false)); err != nil {
				return false, err
			}
		}
		order++
		changed = true
	}

	return changed, nil
}

func u09KeyOrder(rows []models.EnvironmentVariable, entries map[string]envvars.DevViewEntry) []string {
	keys := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, row := range rows {
		if _, kept := entries[row.Key]; kept && !seen[row.Key] {
			seen[row.Key] = true
			keys = append(keys, row.Key)
		}
	}
	newKeys := []string{}
	for key := range entries {
		if !seen[key] {
			newKeys = append(newKeys, key)
		}
	}
	sort.Strings(newKeys)

	return append(keys, newKeys...)
}

func u09SettingsValues(settings map[string]bool) db.Values {
	values := db.Values{}
	for name, value := range settings {
		switch name {
		case "is_literal", "is_buildtime", "is_runtime":
			values[name] = value
		}
	}

	return values
}

func u09Setting(settings map[string]bool, name string, fallback bool) bool {
	if value, ok := settings["is_"+name]; ok {
		return value
	}

	return fallback
}

// u09FindVariable loads a variable of the page resource by id.
func u09FindVariable(r *web.Request, page *u09Page, rawID string) (*models.EnvironmentVariable, *web.Response) {
	var id int64
	if _, err := fmt.Sscan(rawID, &id); err != nil || id <= 0 {
		return nil, web.Abort(404)
	}

	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("id", id).
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment variable %s: %w", rawID, err))
	}

	return &variable, nil
}

// u09UsedInCompose reports whether a Docker Compose file of the resource uses
// the key, which blocks a delete until the Compose file is changed.
func u09UsedInCompose(resource *u09Resource, key string) (bool, string) {
	if resource.Type != "service" && resource.BuildPack != "dockercompose" {
		return false, ""
	}
	if envvars.VariableInfo(resource.DockerComposeRaw, key) != nil {
		return true, fmt.Sprintf("Cannot delete environment variable '%s'. Please remove it from the Docker Compose file first.", key)
	}

	return false, ""
}

func u09RequireManage(r *web.Request, page *u09Page) *web.Response {
	if err := auth.Authorize(r.Context(), page.Resource.canManageEnv); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u09Redirect sends the browser back to the page with its state.
func u09Redirect(r *web.Request, page *u09Page) *web.Response {
	return u09RedirectView(r, page, u09ReadQuery(r).View == "dev")
}

func u09RedirectView(r *web.Request, page *u09Page, dev bool) *web.Response {
	target := fmt.Sprintf("%s/environment-variables", u09BaseHref(page))
	if dev {
		target += "?view=dev"
	}

	return web.Redirect(target)
}

func u09Flash(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u09Bool(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no":
		return false
	}

	return fallback
}

func u09Nullable(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}

func u09Int32Pointer(value int32) *int32 {
	return &value
}

// u09ApplyOffFlags writes the flags a model insert leaves out: a false value of
// a column whose default is true is not part of the insert, so a new row would
// otherwise start with the default.
func u09ApplyOffFlags(r *web.Request, variable *models.EnvironmentVariable, runtime, buildtime, literal bool) error {
	values := db.Values{}
	if !runtime {
		values["is_runtime"] = false
	}
	if !buildtime {
		values["is_buildtime"] = false
	}
	if literal {
		values["is_literal"] = true
	}
	if len(values) == 0 {
		return nil
	}
	if _, err := db.Table("environment_variables").WhereEq("id", variable.ID).Update(r, values); err != nil {
		return fmt.Errorf("write the flags of the variable %q: %w", variable.Key, err)
	}
	// The preview copy of an application starts with the column defaults, while
	// PHP copies the flags of the variable it copies.
	if !variable.IsPreview && variable.ResourceableType != nil && *variable.ResourceableType == models.ApplicationMorphName && variable.ResourceableID != nil {
		if _, err := db.Table("environment_variables").
			WhereEq("resourceable_type", models.ApplicationMorphName).
			WhereEq("resourceable_id", *variable.ResourceableID).
			WhereEq("is_preview", true).
			WhereEq("key", variable.Key).
			Update(r, values); err != nil {
			return fmt.Errorf("write the flags of the preview copy of %q: %w", variable.Key, err)
		}
	}

	return nil
}
