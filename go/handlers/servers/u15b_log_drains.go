package servers

import (
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/serveractions"
	"app/models"
)

// U15b's log drain page: App\Livewire\Server\LogDrains.

var (
	u15bLogDrainKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`)
	u15bCloudwatchRegion   = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d+$`)
	u15bCloudwatchGroup    = regexp.MustCompile(`^[\.\-_\/#A-Za-z0-9]{1,512}$`)
	u15bCloudwatchPrefix   = regexp.MustCompile(`^[A-Za-z0-9_\-\.\/#]*$`)
)

// U15bLogDrainSettings are the drain fields of the page, under the Livewire
// property names.
type U15bLogDrainSettings struct {
	NewRelicEnabled    bool   `json:"isLogDrainNewRelicEnabled"`
	NewRelicLicenseKey string `json:"logDrainNewRelicLicenseKey"`
	NewRelicBaseURI    string `json:"logDrainNewRelicBaseUri"`
	AxiomEnabled       bool   `json:"isLogDrainAxiomEnabled"`
	AxiomDatasetName   string `json:"logDrainAxiomDatasetName"`
	AxiomAPIKey        string `json:"logDrainAxiomApiKey"`
	AxiomDomain        string `json:"logDrainAxiomDomain"`
	CustomEnabled      bool   `json:"isLogDrainCustomEnabled"`
	CustomConfig       string `json:"logDrainCustomConfig"`
	CustomConfigParser string `json:"logDrainCustomConfigParser"`
	CloudwatchEnabled  bool   `json:"isLogDrainCloudwatchEnabled"`
	CloudwatchRegion   string `json:"logDrainCloudwatchRegion"`
	CloudwatchGroup    string `json:"logDrainCloudwatchGroup"`
	CloudwatchPrefix   string `json:"logDrainCloudwatchStreamPrefix"`
}

// U15LogDrains answers GET /server/{server_uuid}/log-drains.
func U15LogDrains(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/LogDrains", inertia.Props{
		"server":     u13Summary(server),
		"functional": server.IsFunctional(),
		"active":     server.IsLogDrainEnabled(),
		"settings":   u15bLogDrainView(settings, canManage),
		"canManage":  canManage,
	})
}

// u15bLogDrainForm reads every drain field of a settings row.
func u15bLogDrainForm(settings *models.ServerSetting) U15bLogDrainSettings {
	form := U15bLogDrainSettings{
		NewRelicEnabled:    settings.IsLogdrainNewrelicEnabled,
		NewRelicLicenseKey: u15bOptionalText(settings.LogdrainNewrelicLicenseKey),
		NewRelicBaseURI:    u15bOptionalText(settings.LogdrainNewrelicBaseURI),
		AxiomEnabled:       settings.IsLogdrainAxiomEnabled,
		AxiomDatasetName:   u15bOptionalText(settings.LogdrainAxiomDatasetName),
		AxiomAPIKey:        u15bOptionalText(settings.LogdrainAxiomAPIKey),
		AxiomDomain:        u15bOptionalText(settings.LogdrainAxiomDomain),
		CustomEnabled:      settings.IsLogdrainCustomEnabled,
		CustomConfig:       u15bEncryptedText(settings.LogdrainCustomConfig),
		CustomConfigParser: u15bOptionalText(settings.LogdrainCustomConfigParser),
		CloudwatchEnabled:  settings.IsLogdrainCloudwatchEnabled,
		CloudwatchRegion:   u15bOptionalText(settings.LogdrainCloudwatchRegion),
		CloudwatchGroup:    u15bOptionalText(settings.LogdrainCloudwatchGroup),
		CloudwatchPrefix:   u15bOptionalText(settings.LogdrainCloudwatchStreamPrefix),
	}
	if form.AxiomDomain == "" {
		form.AxiomDomain = serveractions.E17bDefaultAxiomDomain
	}

	return form
}

// u15bLogDrainView hides the secrets from a user who cannot change the server,
// as syncData() does.
func u15bLogDrainView(settings *models.ServerSetting, canManage bool) U15bLogDrainSettings {
	form := u15bLogDrainForm(settings)
	if !canManage {
		form.NewRelicLicenseKey = ""
		form.AxiomAPIKey = ""
		form.CustomConfig = ""
		form.CustomConfigParser = ""
	}

	return form
}

// u15bOptionalText dereferences a nullable column.
func u15bOptionalText(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u15bEncryptedText decrypts a nullable encrypted column.
func u15bEncryptedText(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

// U15LogDrainsSave answers POST /server/{server_uuid}/log-drains: submit().
func U15LogDrainsSave(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bLogDrainSettings]()
	if err != nil {
		return web.Fail(err)
	}
	if response := u15bValidateLogDrain(form, ""); response != nil {
		return response
	}
	if response := u15bSaveLogDrain(r, server, u15bLogDrainAllValues(form), "updated", ""); response != nil {
		return response
	}
	u13FlashToast(r, "success", "Settings saved.")

	return web.Back()
}

// U15LogDrainsInstant answers POST /server/{server_uuid}/log-drains/instant:
// instantSave() saves every drain and starts or stops the container.
func U15LogDrainsInstant(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bLogDrainSettings]()
	if err != nil {
		return web.Fail(err)
	}
	if response := u15bValidateLogDrain(form, ""); response != nil {
		return response
	}
	if response := u15bSaveLogDrain(r, server, u15bLogDrainAllValues(form), "updated", ""); response != nil {
		return response
	}
	if response := u15bApplyLogDrain(r, server); response != nil {
		return response
	}

	return web.Back()
}

// U15bLogDrainToggleRequest is the body of the provider switch.
type U15bLogDrainToggleRequest struct {
	Type string `json:"type"`
}

// U15LogDrainsToggle answers POST /server/{server_uuid}/log-drains/type:
// toggleLogDrain() switches one provider and restores the persisted flags when
// the runtime change fails.
func U15LogDrainsToggle(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	request, err := r.Validate[U15bLogDrainToggleRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if request.Type != "newrelic" && request.Type != "axiom" && request.Type != "custom" && request.Type != "cloudwatch" {
		return web.Abort(422)
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	previous := u15bLogDrainRestoreValues(*settings)
	form := u15bLogDrainForm(settings)
	enabled := !u15bLogDrainTypeEnabled(form, request.Type)
	form = u15bLogDrainSetType(form, request.Type, enabled)
	if enabled {
		if response := u15bValidateLogDrain(form, request.Type); response != nil {
			return response
		}
	}
	column := u15bLogDrainEnabledColumn(request.Type)
	values := db.Values{column: enabled}
	if response := u15bSaveLogDrain(r, server, values, map[bool]string{true: "enabled", false: "disabled"}[enabled], request.Type); response != nil {
		return response
	}
	if response := u15bApplyLogDrain(r, server); response != nil {
		if restoreErr := a04ApplySettings(r.Context(), settings, previous); restoreErr != nil {
			return web.Fail(fmt.Errorf("restore the log drain flags of server %d: %w", server.ID, restoreErr))
		}

		return response
	}

	return web.Back()
}

// u15bSaveLogDrain writes the columns and audits the action.
func u15bSaveLogDrain(r *web.Request, server *models.Server, values db.Values, action, kind string) *web.Response {
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(fmt.Errorf("update the log drain settings of server %d: %w", server.ID, err))
	}
	context := map[string]any{
		"team_id":     server.TeamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
		"provider":    kind,
	}
	audit.LogRequest(r, "ui.server.log_drain."+action, context, "")

	return nil
}

// u15bLogDrainAllValues are the columns of the whole form.
func u15bLogDrainAllValues(form U15bLogDrainSettings) db.Values {
	values := db.Values{
		"is_logdrain_newrelic_enabled":      form.NewRelicEnabled,
		"logdrain_newrelic_license_key":     u15bOptionalString(form.NewRelicLicenseKey),
		"logdrain_newrelic_base_uri":        u15bOptionalString(form.NewRelicBaseURI),
		"is_logdrain_axiom_enabled":         form.AxiomEnabled,
		"logdrain_axiom_dataset_name":       u15bOptionalString(form.AxiomDatasetName),
		"logdrain_axiom_api_key":            u15bOptionalString(form.AxiomAPIKey),
		"logdrain_axiom_domain":             u15bOptionalString(form.AxiomDomain),
		"is_logdrain_custom_enabled":        form.CustomEnabled,
		"logdrain_custom_config_parser":     u15bOptionalString(form.CustomConfigParser),
		"is_logdrain_cloudwatch_enabled":    form.CloudwatchEnabled,
		"logdrain_cloudwatch_region":        u15bOptionalString(form.CloudwatchRegion),
		"logdrain_cloudwatch_group":         u15bOptionalString(form.CloudwatchGroup),
		"logdrain_cloudwatch_stream_prefix": u15bOptionalString(form.CloudwatchPrefix),
	}
	if strings.TrimSpace(form.CustomConfig) == "" {
		values["logdrain_custom_config"] = nil
	} else {
		values["logdrain_custom_config"] = &crypt.Encrypted[string]{Value: form.CustomConfig}
	}

	return values
}

// u15bLogDrainRestoreValues are the enabled flags of a settings row.
func u15bLogDrainRestoreValues(settings models.ServerSetting) db.Values {
	return db.Values{
		"is_logdrain_newrelic_enabled":   settings.IsLogdrainNewrelicEnabled,
		"is_logdrain_axiom_enabled":      settings.IsLogdrainAxiomEnabled,
		"is_logdrain_custom_enabled":     settings.IsLogdrainCustomEnabled,
		"is_logdrain_cloudwatch_enabled": settings.IsLogdrainCloudwatchEnabled,
	}
}

// u15bLogDrainEnabledColumn is the column of one provider.
func u15bLogDrainEnabledColumn(kind string) string {
	switch kind {
	case "newrelic":
		return "is_logdrain_newrelic_enabled"
	case "axiom":
		return "is_logdrain_axiom_enabled"
	case "custom":
		return "is_logdrain_custom_enabled"
	case "cloudwatch":
		return "is_logdrain_cloudwatch_enabled"
	}

	return "is_logdrain_custom_enabled"
}

// u15bLogDrainTypeEnabled reports the flag of one provider.
func u15bLogDrainTypeEnabled(form U15bLogDrainSettings, kind string) bool {
	switch kind {
	case "newrelic":
		return form.NewRelicEnabled
	case "axiom":
		return form.AxiomEnabled
	case "custom":
		return form.CustomEnabled
	case "cloudwatch":
		return form.CloudwatchEnabled
	}

	return false
}

// u15bLogDrainSetType sets the flag of one provider.
func u15bLogDrainSetType(form U15bLogDrainSettings, kind string, enabled bool) U15bLogDrainSettings {
	switch kind {
	case "newrelic":
		form.NewRelicEnabled = enabled
	case "axiom":
		form.AxiomEnabled = enabled
	case "custom":
		form.CustomEnabled = enabled
	case "cloudwatch":
		form.CloudwatchEnabled = enabled
	}

	return form
}

// u15bValidateLogDrain applies the one-drain rule and the required fields of
// the enabled providers, as customValidation() does. A non-empty kind checks
// only that provider.
func u15bValidateLogDrain(form U15bLogDrainSettings, kind string) *web.Response {
	errors := validation.Errors{}
	enabled := []bool{form.NewRelicEnabled, form.AxiomEnabled, form.CustomEnabled, form.CloudwatchEnabled}
	enabledCount := 0
	for _, value := range enabled {
		if value {
			enabledCount++
		}
	}
	if enabledCount > 1 {
		errors.Add("logDrain", "Only one log drain can be enabled at a time. Disable the current log drain first.")

		return web.InvalidErrors(errors)
	}

	if form.NewRelicEnabled && (kind == "" || kind == "newrelic") {
		if strings.TrimSpace(form.NewRelicLicenseKey) == "" {
			errors.Add("logDrainNewRelicLicenseKey", "The New Relic license key field is required.")
		} else if !u15bLogDrainKeyPattern.MatchString(form.NewRelicLicenseKey) {
			errors.Add("logDrainNewRelicLicenseKey", "The New Relic license key field format is invalid.")
		}
		if strings.TrimSpace(form.NewRelicBaseURI) == "" {
			errors.Add("logDrainNewRelicBaseUri", "The New Relic endpoint field is required.")
		} else if !u15bValidURL(form.NewRelicBaseURI) {
			errors.Add("logDrainNewRelicBaseUri", "The New Relic endpoint field must be a valid URL.")
		}
	}
	if form.AxiomEnabled && (kind == "" || kind == "axiom") {
		if strings.TrimSpace(form.AxiomDatasetName) == "" {
			errors.Add("logDrainAxiomDatasetName", "The Axiom dataset name field is required.")
		} else if !u15bLogDrainKeyPattern.MatchString(form.AxiomDatasetName) {
			errors.Add("logDrainAxiomDatasetName", "The Axiom dataset name field format is invalid.")
		}
		if strings.TrimSpace(form.AxiomAPIKey) == "" {
			errors.Add("logDrainAxiomApiKey", "The Axiom API key field is required.")
		} else if !u15bLogDrainKeyPattern.MatchString(form.AxiomAPIKey) {
			errors.Add("logDrainAxiomApiKey", "The Axiom API key field format is invalid.")
		}
		if strings.TrimSpace(form.AxiomDomain) == "" {
			errors.Add("logDrainAxiomDomain", "The Axiom edge domain field is required.")
		} else {
			hostname := a03Errors{}
			a04ValidateHostname(hostname, "logDrainAxiomDomain", form.AxiomDomain)
			for field, messages := range hostname {
				for _, message := range messages {
					errors.Add(field, message)
				}
			}
		}
	}
	if form.CustomEnabled && (kind == "" || kind == "custom") {
		if strings.TrimSpace(form.CustomConfig) == "" {
			errors.Add("logDrainCustomConfig", "The Fluent Bit configuration field is required.")
		} else {
			configErrors := a03Errors{}
			a04ValidateFluentBitConfig(configErrors, "logDrainCustomConfig", form.CustomConfig, false)
			for field, messages := range configErrors {
				for _, message := range messages {
					errors.Add(field, message)
				}
			}
		}
		if strings.TrimSpace(form.CustomConfigParser) != "" {
			parserErrors := a03Errors{}
			a04ValidateFluentBitConfig(parserErrors, "logDrainCustomConfigParser", form.CustomConfigParser, true)
			for field, messages := range parserErrors {
				for _, message := range messages {
					errors.Add(field, message)
				}
			}
		}
	}
	if form.CloudwatchEnabled && (kind == "" || kind == "cloudwatch") {
		if strings.TrimSpace(form.CloudwatchRegion) == "" {
			errors.Add("logDrainCloudwatchRegion", "The CloudWatch region field is required.")
		} else {
			if len(form.CloudwatchRegion) > 64 {
				errors.Add("logDrainCloudwatchRegion", "The CloudWatch region field must not be greater than 64 characters.")
			}
			if !u15bCloudwatchRegion.MatchString(form.CloudwatchRegion) {
				errors.Add("logDrainCloudwatchRegion", "The CloudWatch region field format is invalid.")
			}
		}
		if strings.TrimSpace(form.CloudwatchGroup) == "" {
			errors.Add("logDrainCloudwatchGroup", "The CloudWatch log group field is required.")
		} else if !u15bCloudwatchGroup.MatchString(form.CloudwatchGroup) {
			errors.Add("logDrainCloudwatchGroup", "The CloudWatch log group field format is invalid.")
		}
		if form.CloudwatchPrefix != "" {
			if len(form.CloudwatchPrefix) > 256 {
				errors.Add("logDrainCloudwatchStreamPrefix", "The CloudWatch log stream prefix field must not be greater than 256 characters.")
			}
			if !u15bCloudwatchPrefix.MatchString(form.CloudwatchPrefix) {
				errors.Add("logDrainCloudwatchStreamPrefix", "The CloudWatch log stream prefix field format is invalid.")
			}
		}
	}
	if len(errors) > 0 {
		return web.InvalidErrors(errors)
	}

	return nil
}

// u15bApplyLogDrain starts or stops the drain container after a save and
// reports the toast of instantSave().
func u15bApplyLogDrain(r *web.Request, server *models.Server) *web.Response {
	fresh, err := a04Reload(r.Context(), server.TeamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if fresh.IsLogDrainEnabled() {
		networks, err := serveractions.LogDrainNetworks(r.Context(), fresh)
		if err != nil {
			return web.Fail(err)
		}
		if _, err := serveractions.StartLogDrain(r.Context(), exec, fresh, serveractions.E17bLogDrainOptions{
			Networks:       networks,
			BaseConfigPath: u14BaseConfigPath(),
		}); err != nil {
			u13FlashToast(r, "error", err.Error())

			return web.Back()
		}
		u13FlashToast(r, "success", "Log drain service started.")

		return nil
	}
	serveractions.StopLogDrain(r.Context(), exec)
	u13FlashToast(r, "success", "Log drain service stopped.")

	return nil
}
