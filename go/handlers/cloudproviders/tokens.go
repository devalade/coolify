package cloudproviders

import (
	"context"
	"errors"
	"net/http"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
)

const (
	a18TokenNotFoundMessage = "Cloud provider token not found."
	a18TokenDeletedMessage  = "Cloud provider token deleted."
	a18TokenUsedMessage     = "Cannot delete token that is used by servers, or by a server delete that is still running. Try again when the delete is done."
)

// a18TokenFields are the fields a create payload may carry.
var a18TokenFields = map[string]bool{
	"provider": true,
	"token":    true,
	"name":     true,
}

// TokensIndex answers GET /api/v1/cloud-tokens.
func TokensIndex(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}
	if failure := a18IndexAdmin(r, teamID); failure != nil {
		return failure
	}

	tokens, err := model.Query[models.CloudProviderToken]().WhereEq("team_id", teamID).Get(r)
	if err != nil {
		return web.Fail(err)
	}

	reveal := a18Sensitive(r, teamID)
	payloads := make([]map[string]any, 0, len(tokens))
	for _, token := range tokens {
		payload, err := a18TokenPayload(r.Context(), token, reveal)
		if err != nil {
			return web.Fail(err)
		}
		payloads = append(payloads, payload)
	}

	return web.JSON(payloads)
}

// TokensShow answers GET /api/v1/cloud-tokens/{uuid}.
func TokensShow(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "", r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18TokenNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	payload, err := a18TokenPayload(r.Context(), token, a18Sensitive(r, token.TeamID))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// TokensStore answers POST /api/v1/cloud-tokens.
func TokensStore(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}
	if failure := a18RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	input, bad := a18Body(r)
	if bad != nil {
		return bad
	}

	if errors := a18TokenCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	provider, _ := a18StringValue(input, "provider")
	tokenValue, _ := a18StringValue(input, "token")
	valid, message := a18ValidateProviderToken(r.Context(), provider, tokenValue)
	if !valid {
		return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusBadRequest)
	}

	name := a18Text(input, "name")
	token := models.CloudProviderToken{
		TeamID:   teamID,
		Provider: provider,
		Token:    crypt.Encrypted[string]{Value: tokenValue},
		Name:     &name,
	}
	if err := model.Create(r, &token); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.cloud_token.created", map[string]any{
		"team_id":          teamID,
		"cloud_token_uuid": token.UUID,
		"cloud_token_name": a18AuditName(token.Name),
		"provider":         token.Provider,
	}, "info")

	return web.JSON(map[string]string{"uuid": token.UUID}).WithStatus(http.StatusCreated)
}

// TokensUpdate answers PATCH /api/v1/cloud-tokens/{uuid}.
func TokensUpdate(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	input, bad := a18Body(r)
	if bad != nil {
		return bad
	}
	if errors := a18TokenUpdateErrors(input); !errors.empty() {
		return errors.response()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "", r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18TokenNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	name := a18Text(input, "name")
	if err := model.Update(r, &token, db.Values{"name": name}); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.cloud_token.updated", map[string]any{
		"team_id":          teamID,
		"cloud_token_uuid": token.UUID,
		"cloud_token_name": a18AuditName(token.Name),
		"provider":         token.Provider,
		"changed_fields":   []string{"name"},
	}, "info")

	return web.JSON(map[string]string{"uuid": token.UUID})
}

// TokensDestroy answers DELETE /api/v1/cloud-tokens/{uuid}.
func TokensDestroy(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}
	if r.PathValue("uuid") == "" {
		return web.JSON(map[string]string{"message": "UUID is required."}).WithStatus(http.StatusUnprocessableEntity)
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "", r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18TokenNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	used, err := token.HasServers(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if used {
		return web.JSON(map[string]string{"message": a18TokenUsedMessage}).WithStatus(http.StatusBadRequest)
	}

	uuid, name, provider := token.UUID, token.Name, token.Provider
	if err := model.Delete(r, &token); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.cloud_token.deleted", map[string]any{
		"team_id":          teamID,
		"cloud_token_uuid": uuid,
		"cloud_token_name": a18AuditName(name),
		"provider":         provider,
	}, "info")

	return web.JSON(map[string]string{"message": a18TokenDeletedMessage})
}

// TokensValidate answers POST /api/v1/cloud-tokens/{uuid}/validate.
func TokensValidate(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "", r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18TokenNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	valid, message := a18ValidateProviderToken(r.Context(), token.Provider, token.Token.Value)
	responseMessage := "Token is valid."
	if !valid {
		responseMessage = message
	}

	audit.LogRequest(r, "api.cloud_token.validated", map[string]any{
		"team_id":          teamID,
		"cloud_token_uuid": token.UUID,
		"cloud_token_name": a18AuditName(token.Name),
		"provider":         token.Provider,
		"valid":            valid,
	}, "info")

	return web.JSON(map[string]any{
		"valid":   valid,
		"message": responseMessage,
	})
}

// a18IndexAdmin is the explicit admin check of the token list, which answers
// with its own body instead of the policy body.
func a18IndexAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a18InvalidToken()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a18Unauthorized()
	}

	return nil
}

// a18TokenPayload serializes one token with the server count, without its id.
func a18TokenPayload(ctx context.Context, token models.CloudProviderToken, reveal bool) (map[string]any, error) {
	payload := a18Models(token, reveal)
	delete(payload, "id")

	count, err := db.Table("servers").
		WhereEq("cloud_provider_token_id", token.ID).
		WhereNull("deleted_at").
		Count(ctx)
	if err != nil {
		return nil, err
	}
	payload["servers_count"] = count

	return payload, nil
}

func a18TokenCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}

	if !a18Filled(input, "provider") {
		a18Required(errors, "provider")
	} else if provider, isText := a18StringValue(input, "provider"); !isText {
		a18MustBeString(errors, "provider")
	} else if provider != "hetzner" && provider != "digitalocean" && provider != "vultr" && provider != "hostinger" {
		a18MustBeIn(errors, "provider")
	}

	if !a18Filled(input, "token") {
		a18Required(errors, "token")
	} else if _, isText := a18StringValue(input, "token"); !isText {
		a18MustBeString(errors, "token")
	}

	if !a18Filled(input, "name") {
		a18Required(errors, "name")
	} else if name, isText := a18StringValue(input, "name"); !isText {
		a18MustBeString(errors, "name")
	} else if len([]rune(name)) > 255 {
		a18MustNotExceedCharacters(errors, "name", 255)
	}

	for field := range input {
		if !a18TokenFields[field] {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}

func a18TokenUpdateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}

	if !a18Filled(input, "name") {
		a18Required(errors, "name")
	} else if name, isText := a18StringValue(input, "name"); !isText {
		a18MustBeString(errors, "name")
	} else if len([]rune(name)) > 255 {
		a18MustNotExceedCharacters(errors, "name", 255)
	}

	for field := range input {
		if field != "name" {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}

// a18ValidateProviderToken asks the provider whether the token works, as
// CloudProviderTokensController::validateProviderToken does.
func a18ValidateProviderToken(ctx context.Context, provider, token string) (bool, string) {
	var err error
	switch provider {
	case "hetzner":
		_, err = a18Hetzner(token).GetServers(ctx)
	case "digitalocean":
		_, err = a18DigitalOcean(token).GetAccount(ctx)
	case "vultr":
		err = a18VultrAccount(ctx, token)
	case "hostinger":
		_, err = a18Hostinger(token).GetVirtualMachines(ctx)
	default:
		return false, "Unsupported provider."
	}

	if err == nil {
		return true, ""
	}

	var apiError *cloud.APIError
	var hostingerError *cloud.HostingerError
	if errors.As(err, &apiError) || errors.As(err, &hostingerError) {
		return false, "Invalid " + provider + " token. Please check your API token."
	}

	return false, "Failed to validate token with provider API."
}

// a18AuditName logs the token name as PHP does: the string, or null when unset.
func a18AuditName(name *string) any {
	if name == nil {
		return nil
	}
	return *name
}
