package sharedenv

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/secretmanagers"
	"app/models"
	"app/policies"
)

// u09SourceForm is the body of the secret manager source card. The settings
// fields are flat so one form serves every provider.
type u09SourceForm struct {
	IntegrationTokenUUID string `json:"integration_token_uuid"`
	SettingsProject      string `json:"settings_project"`
	SettingsConfig       string `json:"settings_config"`
	SettingsProjectID    string `json:"settings_project_id"`
	SettingsEnvironment  string `json:"settings_environment"`
	SettingsSecretPath   string `json:"settings_secret_path"`
	SettingsMount        string `json:"settings_mount"`
	SettingsPath         string `json:"settings_path"`
}

// u09SecretManagerProps reads the linked source, the tokens the user can link,
// and the key names that a previous request loaded.
func u09SecretManagerProps(r *web.Request, page *u09Page, canUpdate, canManage bool, keys []string) (u09SecretManager, error) {
	result := u09SecretManager{Tokens: []u09SecretManagerToken{}, Keys: []string{}, InvalidKeys: []string{}, CanUpdate: canUpdate && canManage}

	canViewTokens, err := auth.Allows(r.Context(), page.User, policies.ViewAnyIntegrationToken(page.TeamID))
	if err != nil {
		return result, err
	}
	result.CanViewTokens = canViewTokens

	tokens, err := model.Query[models.IntegrationToken]().WhereEq("team_id", page.TeamID).OrderBy("id").Get(r)
	if err != nil {
		return result, fmt.Errorf("load the integration tokens of team %d: %w", page.TeamID, err)
	}

	link, err := u09LinkOf(r, page)
	if err != nil {
		return result, err
	}
	var linkedID *int64
	if link != nil {
		linkedID = &link.IntegrationTokenID
	}
	teamWide, err := auth.Allows(r.Context(), page.User, policies.UseTeamCredentials(page.TeamID))
	if err != nil {
		return result, err
	}
	for _, token := range secretmanagers.AvailableTokens(tokens, linkedID, teamWide) {
		result.Tokens = append(result.Tokens, u09SecretManagerToken{
			UUID:         token.UUID,
			Name:         token.Name,
			Provider:     token.Provider,
			ProviderName: token.ProviderName(),
		})
	}

	if link != nil {
		token := u09LinkToken(tokens, link.IntegrationTokenID)
		view := &u09SecretManagerLink{Settings: map[string]string{}, TokenUUID: ""}
		if token != nil {
			view.Provider = token.Provider
			view.ProviderName = token.ProviderName()
			view.TokenName = token.Name
			view.TokenUUID = token.UUID
			result.DopplerTokenType = u09String(token.DopplerTokenType())
		}
		view.Summary = link.SourceSummary()
		for key, value := range link.SettingsMap() {
			if text, ok := value.(string); ok {
				view.Settings[key] = text
			}
		}
		result.Link = view
	}

	if keys != nil {
		result.Keys = keys
		result.KeysLoaded = true
		for _, key := range keys {
			if !models.IsValidEnvironmentVariableKey(key) {
				result.InvalidKeys = append(result.InvalidKeys, key)
			}
		}
	}

	return result, nil
}

func u09LinkOf(r *web.Request, page *u09Page) (*models.SecretManagerLink, error) {
	link, err := model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		With("integration_token").
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the secret manager link of %s %d: %w", page.Resource.Type, page.Resource.ID, err)
	}

	return &link, nil
}

func u09LinkToken(tokens []models.IntegrationToken, id int64) *models.IntegrationToken {
	for index := range tokens {
		if tokens[index].ID == id {
			return &tokens[index]
		}
	}

	return nil
}

// U09SecretManagerSelect answers POST .../environment-variables/secret-manager
// with the token of the source. The settings fields are optional on a token
// change, as the PHP component saves a token before its settings.
func U09SecretManagerSelect(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}

	form := u09SourceForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	token, failure := u09SourceToken(r, page, form.IntegrationTokenUUID)
	if failure != nil {
		return failure
	}

	settings, failure := u09SourceSettings(form, token.Provider, token.DopplerTokenType(), false)
	if failure != nil {
		return failure
	}

	if err := u09StoreLink(r, page, token, settings); err != nil {
		return web.Fail(err)
	}
	u09SourceAudit(r, page, "source_updated", map[string]any{
		"integration_token_uuid": token.UUID,
		"provider":               token.Provider,
	})

	u09Flash(r, "success", "Secret manager source saved. References resolve at the next deployment.")

	return u09Redirect(r, page)
}

// U09SecretManagerSaveSettings answers POST .../environment-variables/secret-manager/settings.
func U09SecretManagerSaveSettings(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r.Context(), policies.UseTeamCredentials(page.TeamID)); err != nil {
		return web.Fail(err)
	}

	link, err := u09LinkOf(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return web.Abort(404)
	}
	token, err := model.Query[models.IntegrationToken]().WhereEq("team_id", page.TeamID).WhereEq("id", link.IntegrationTokenID).First(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load integration token %d: %w", link.IntegrationTokenID, err))
	}

	form := u09SourceForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	settings, failure := u09SourceSettings(form, token.Provider, token.DopplerTokenType(), true)
	if failure != nil {
		return failure
	}

	values := db.Values{"settings": nil}
	if column := u09SettingsColumn(settings); column != nil {
		values["settings"] = column
	}
	if err := model.Update(r, link, values); err != nil {
		return web.Fail(fmt.Errorf("update the settings of the secret manager link %d: %w", link.ID, err))
	}
	u09SourceAudit(r, page, "settings_updated", nil)

	u09Flash(r, "success", "Secret manager settings saved.")

	return u09Redirect(r, page)
}

// U09SecretManagerRemove answers POST .../environment-variables/secret-manager/remove.
func U09SecretManagerRemove(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}

	link, err := u09LinkOf(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return web.Abort(404)
	}
	if err := model.Delete(r, link); err != nil {
		return web.Fail(fmt.Errorf("delete the secret manager link of %s %d: %w", page.Resource.Type, page.Resource.ID, err))
	}
	u09SourceAudit(r, page, "source_removed", nil)

	u09Flash(r, "success", "Secret manager source removed. Existing {{vault.*}} references will fail the next deployment until they are removed too.")

	return u09Redirect(r, page)
}

// U09SecretManagerKeys answers POST .../environment-variables/secret-manager/keys
// with the key names of the linked source. Only key names leave the provider.
func U09SecretManagerKeys(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}

	link, err := u09LinkOf(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return web.Abort(404)
	}

	source, failure := u09Source(r, page, link)
	if failure != nil {
		return failure
	}
	keys, err := source.KeyNames(r)
	if err != nil {
		u09Flash(r, "error", "Could not fetch keys: "+err.Error())

		return u09Redirect(r, page)
	}
	u09SourceAudit(r, page, "keys_viewed", map[string]any{"key_count": len(keys)})
	if keys == nil {
		keys = []string{}
	}

	return u09Render(r, page, u09ReadQuery(r), keys)
}

// u09ReferenceForm is the body of "Add as variable".
type u09ReferenceForm struct {
	Key string `json:"key"`
}

// U09SecretManagerAddReference answers POST .../environment-variables/secret-manager/reference.
func U09SecretManagerAddReference(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}

	form := u09ReferenceForm{}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	link, err := u09LinkOf(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return web.Abort(404)
	}

	source, failure := u09Source(r, page, link)
	if failure != nil {
		return failure
	}
	keys, err := source.KeyNames(r)
	if err != nil {
		u09Flash(r, "error", "Could not fetch keys: "+err.Error())

		return u09Redirect(r, page)
	}
	if !u09Contains(keys, form.Key) {
		return web.Invalid("key", form.Key+" is not a key of the secret manager source.")
	}

	existing, err := u09ExistingKeys(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if err := secretmanagers.ReferenceKeyError(form.Key, existing); err != nil {
		return web.Invalid("key", err.Error())
	}
	if err := u09CreateReference(r, page, form.Key); err != nil {
		return web.Fail(err)
	}
	u09SourceAudit(r, page, "reference_created", map[string]any{"secret_key": form.Key})

	u09Flash(r, "success", "Added "+form.Key+" as "+secretmanagers.ReferenceValue(form.Key)+".")

	return u09Redirect(r, page)
}

// U09SecretManagerImport answers POST .../environment-variables/secret-manager/import.
func U09SecretManagerImport(r *web.Request) *web.Response {
	page, failure := u09Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), page.Resource.canUpdate); err != nil {
		return web.Fail(err)
	}

	link, err := u09LinkOf(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return web.Abort(404)
	}
	source, failure := u09Source(r, page, link)
	if failure != nil {
		return failure
	}
	keys, err := source.KeyNames(r)
	if err != nil {
		u09Flash(r, "error", "Could not fetch keys: "+err.Error())

		return u09Redirect(r, page)
	}
	existing, err := u09ExistingKeys(r, page)
	if err != nil {
		return web.Fail(err)
	}
	plan := secretmanagers.PlanImport(keys, existing)
	for _, key := range plan.Imported {
		if err := u09CreateReference(r, page, key); err != nil {
			return web.Fail(err)
		}
	}
	u09SourceAudit(r, page, "references_imported", map[string]any{
		"key_count":         len(plan.Imported),
		"secret_keys":       plan.Imported,
		"skipped_key_count": len(plan.Skipped),
	})

	u09Flash(r, "success", u09ImportMessage(plan.Imported, plan.Skipped))

	return u09Redirect(r, page)
}

func u09ImportMessage(imported, skipped []string) string {
	if len(imported) == 0 && len(skipped) == 0 {
		return "All remote keys already exist as variables."
	}
	message := "No keys imported."
	if len(imported) > 0 {
		message = fmt.Sprintf("Imported %d keys as {{vault.KEY}} references.", len(imported))
	}
	if len(skipped) == 0 {
		return message
	}
	shown := skipped
	if len(shown) > 10 {
		shown = shown[:10]
	}
	names := strings.Join(shown, ", ")
	if more := len(skipped) - len(shown); more > 0 {
		names += fmt.Sprintf(" and %d more", more)
	}
	if len(skipped) == 1 {
		return message + " Skipped 1 key that is not a valid variable name: " + names + "."
	}

	return fmt.Sprintf("%s Skipped %d keys that are not valid variable names: %s.", message, len(skipped), names)
}

func u09Source(r *web.Request, page *u09Page, link *models.SecretManagerLink) (secretmanagers.Source, *web.Response) {
	token, err := model.Query[models.IntegrationToken]().WhereEq("id", link.IntegrationTokenID).First(r)
	if db.IsNotFound(err) {
		return secretmanagers.Source{}, web.Abort(404)
	}
	if err != nil {
		return secretmanagers.Source{}, web.Fail(fmt.Errorf("load integration token %d: %w", link.IntegrationTokenID, err))
	}

	return secretmanagers.SourceFor(&token, link.SettingsMap(), &page.TeamID), nil
}

func u09SourceToken(r *web.Request, page *u09Page, uuid string) (*models.IntegrationToken, *web.Response) {
	tokens, err := model.Query[models.IntegrationToken]().WhereEq("team_id", page.TeamID).Get(r)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the integration tokens of team %d: %w", page.TeamID, err))
	}
	token := secretmanagers.FindToken(tokens, uuid)
	if token == nil {
		return nil, web.Invalid("integration_token_uuid", "The selected token could not be found.")
	}

	return token, nil
}

func u09SourceSettings(form u09SourceForm, provider string, dopplerTokenType *string, required bool) (map[string]any, *web.Response) {
	settings := map[string]any{}
	switch provider {
	case models.IntegrationProviderDoppler:
		if dopplerTokenType != nil && *dopplerTokenType == "service_account" {
			settings["project"] = form.SettingsProject
			settings["config"] = form.SettingsConfig
		}
	case models.IntegrationProviderInfisical:
		settings["project_id"] = form.SettingsProjectID
		settings["environment"] = form.SettingsEnvironment
		settings["secret_path"] = form.SettingsSecretPath
	case models.IntegrationProviderVault:
		settings["mount"] = form.SettingsMount
		settings["path"] = form.SettingsPath
	}
	if required {
		fields := map[string]string{}
		switch provider {
		case models.IntegrationProviderDoppler:
			if dopplerTokenType != nil && *dopplerTokenType == "service_account" {
				fields = map[string]string{"settings_project": "settings.project", "settings_config": "settings.config"}
			}
		case models.IntegrationProviderInfisical:
			fields = map[string]string{"settings_project_id": "settings.project_id", "settings_environment": "settings.environment"}
		case models.IntegrationProviderVault:
			fields = map[string]string{"settings_mount": "settings.mount", "settings_path": "settings.path"}
		}
		for field, label := range fields {
			if strings.TrimSpace(u09FormValue(form, field)) == "" {
				return nil, web.Invalid(field, "The "+label+" field is required.")
			}
		}
	}

	normalized := secretmanagers.NormalizeSettings(settings)

	return normalized, nil
}

func u09FormValue(form u09SourceForm, field string) string {
	switch field {
	case "settings_project":
		return form.SettingsProject
	case "settings_config":
		return form.SettingsConfig
	case "settings_project_id":
		return form.SettingsProjectID
	case "settings_environment":
		return form.SettingsEnvironment
	case "settings_secret_path":
		return form.SettingsSecretPath
	case "settings_mount":
		return form.SettingsMount
	case "settings_path":
		return form.SettingsPath
	}

	return ""
}

func u09StoreLink(r *web.Request, page *u09Page, token *models.IntegrationToken, settings map[string]any) error {
	link, err := u09LinkOf(r, page)
	if err != nil {
		return err
	}
	if link == nil {
		link = &models.SecretManagerLink{
			ResourceableType:   page.Resource.Morph,
			ResourceableID:     page.Resource.ID,
			IntegrationTokenID: token.ID,
		}
		if settings != nil {
			link.Settings = u09SettingsColumn(settings)
		}

		if err := model.Create(r, link); err != nil {
			return fmt.Errorf("create the secret manager link of %s %d: %w", page.Resource.Type, page.Resource.ID, err)
		}

		return nil
	}

	values := db.Values{"integration_token_id": token.ID, "settings": nil}
	if column := u09SettingsColumn(settings); column != nil {
		values["settings"] = column
	}
	if err := model.Update(r, link, values); err != nil {
		return fmt.Errorf("update the secret manager link %d: %w", link.ID, err)
	}

	return nil
}

func u09SettingsColumn(settings map[string]any) *db.JSON[any] {
	if len(settings) == 0 {
		return nil
	}
	column := db.NewJSON[any](settings)

	return &column
}

func u09ExistingKeys(r *web.Request, page *u09Page) (map[string]struct{}, error) {
	rows, err := db.Table("environment_variables").
		WhereEq("resourceable_type", page.Resource.Morph).
		WhereEq("resourceable_id", page.Resource.ID).
		WhereEq("is_preview", false).
		Select("key").
		Get[struct {
		Key string `db:"key"`
	}](r)
	if err != nil {
		return nil, fmt.Errorf("load the variable keys of %s %d: %w", page.Resource.Type, page.Resource.ID, err)
	}
	keys := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		keys[row.Key] = struct{}{}
	}

	return keys, nil
}

func u09CreateReference(r *web.Request, page *u09Page, key string) error {
	morph := page.Resource.Morph
	resourceID := page.Resource.ID
	value := crypt.NewEncrypted(secretmanagers.ReferenceValue(key))
	variable := models.EnvironmentVariable{
		Key:              key,
		Value:            &value,
		ResourceableType: &morph,
		ResourceableID:   &resourceID,
	}
	if err := model.Create(r, &variable); err != nil {
		return fmt.Errorf("create the reference variable %q: %w", key, err)
	}

	return nil
}

func u09SourceAudit(r *web.Request, page *u09Page, action string, extra map[string]any) {
	ref := secretmanagers.ResourceRef{
		Type:   strings.ReplaceAll(page.Resource.Type, "-", "_"),
		UUID:   page.Resource.UUID,
		Name:   page.Resource.Name,
		TeamID: page.TeamID,
	}
	event, attrs := secretmanagers.AuditEvent("ui", ref, action, extra)
	audit.LogRequest(r, event, attrs, models.AuditLevelInfo)
}

func u09Contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
