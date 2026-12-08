package secretmanagers

import (
	"fmt"
	"slices"

	"app/models"
)

// SecretManagerProviders are the providers that can hold a resource's secrets.
var SecretManagerProviders = []string{
	models.IntegrationProviderDoppler,
	models.IntegrationProviderInfisical,
	models.IntegrationProviderVault,
}

// IsSecretManagerProvider reports whether a provider is a secret manager.
func IsSecretManagerProvider(provider string) bool {
	return slices.Contains(SecretManagerProviders, provider)
}

// SettingsRules returns the validation rules for the provider settings of a
// link, keyed by field as the PHP service returns them. A Doppler service
// account token is not pinned to a config, so it asks for one; a service token
// is, so it asks for nothing.
func SettingsRules(provider string, dopplerTokenType *string) map[string][]string {
	switch provider {
	case models.IntegrationProviderDoppler:
		if dopplerTokenType != nil && *dopplerTokenType == "service_account" {
			return map[string][]string{
				"settings.project": {"required", "string"},
				"settings.config":  {"required", "string"},
			}
		}

		return map[string][]string{}
	case models.IntegrationProviderInfisical:
		return map[string][]string{
			"settings.project_id":  {"required", "string"},
			"settings.environment": {"required", "string"},
			"settings.secret_path": {"nullable", "string"},
		}
	case models.IntegrationProviderVault:
		return map[string][]string{
			"settings.mount": {"required", "string"},
			"settings.path":  {"required", "string"},
		}
	default:
		return map[string][]string{}
	}
}

// AvailableTokens filters the secret manager tokens of a team to the ones a
// user may link. Without write access on the whole team, only the token the
// resource already links is offered, so the user cannot point it at another
// token.
func AvailableTokens(tokens []models.IntegrationToken, linkedTokenID *int64, teamWide bool) []models.IntegrationToken {
	available := make([]models.IntegrationToken, 0, len(tokens))
	for _, token := range tokens {
		if !token.IsSecretManager() {
			continue
		}
		if !teamWide && (linkedTokenID == nil || token.ID != *linkedTokenID) {
			continue
		}
		if !token.HasCapability("secrets") {
			continue
		}
		available = append(available, token)
	}

	return available
}

// FindToken returns the secret-capable token of a team with the given public
// id, or nil.
func FindToken(tokens []models.IntegrationToken, uuid string) *models.IntegrationToken {
	for index := range tokens {
		token := &tokens[index]
		if token.UUID == uuid && token.HasCapability("secrets") {
			return token
		}
	}

	return nil
}

// NormalizeSettings drops the settings entries that are blank, because the
// column stays NULL for a token-scoped source.
func NormalizeSettings(settings map[string]any) map[string]any {
	normalized := make(map[string]any, len(settings))
	for key, value := range settings {
		if !filledValue(value) {
			continue
		}
		normalized[key] = value
	}
	if len(normalized) == 0 {
		return nil
	}

	return normalized
}

// ReferenceValue is the value of the {{vault.KEY}} variable that reads one
// remote secret at deployment time.
func ReferenceValue(key string) string {
	return "{{vault." + key + "}}"
}

// ReferenceKeyError reports a key that cannot become a reference variable.
func ReferenceKeyError(key string, existing map[string]struct{}) error {
	if !models.IsValidEnvironmentVariableKey(key) {
		return fmt.Errorf("%s is not a valid variable name.", key)
	}
	if _, ok := existing[key]; ok {
		return fmt.Errorf("A variable with the key %s already exists.", key)
	}

	return nil
}

// ImportResult is the outcome of a reference import. Imported holds the keys a
// new variable was made for, and Skipped the remote names that are not valid
// variable keys, which are never renamed.
type ImportResult struct {
	Imported []string
	Skipped  []string
}

// PlanImport decides which remote keys need a reference variable. A key that
// already has a variable is left alone and appears in neither list.
func PlanImport(remoteKeys []string, existing map[string]struct{}) ImportResult {
	keys := slices.Clone(remoteKeys)
	slices.Sort(keys)

	result := ImportResult{Imported: []string{}, Skipped: []string{}}
	for _, key := range keys {
		if !models.IsValidEnvironmentVariableKey(key) {
			result.Skipped = append(result.Skipped, key)

			continue
		}
		if _, ok := existing[key]; ok {
			continue
		}
		result.Imported = append(result.Imported, key)
	}

	return result
}

// ResourceRef names the resource a link belongs to, for the audit context.
type ResourceRef struct {
	// Type is the snake form of the PHP class basename, such as
	// application or standalone_postgresql.
	Type   string
	UUID   string
	Name   string
	TeamID int64
}

// AuditEvent builds the event name and context that a secret manager action
// records, matching ResourceSecretManager::audit.
func AuditEvent(source string, resource ResourceRef, action string, extra map[string]any) (string, map[string]any) {
	event := fmt.Sprintf("%s.%s.secret_manager.%s", source, resource.Type, action)

	attrs := map[string]any{
		"team_id":               resource.TeamID,
		resource.Type + "_uuid": resource.UUID,
		resource.Type + "_name": resource.Name,
	}
	for key, value := range extra {
		attrs[key] = value
	}

	return event, attrs
}

// filledValue is Laravel's filled() for a settings value.
func filledValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case bool:
		return value
	case float64:
		return value != 0
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	default:
		return true
	}
}
