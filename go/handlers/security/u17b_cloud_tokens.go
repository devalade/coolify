package security

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
	"app/policies"
)

// u17bCloudProviders are the providers a cloud token can name, in the order the
// PHP picker lists them.
var u17bCloudProviders = []U17ScopeOption{
	{Value: "hetzner", Label: "Hetzner"},
	{Value: "digitalocean", Label: "DigitalOcean"},
	{Value: "vultr", Label: "Vultr"},
	{Value: "hostinger", Label: "Hostinger"},
}

// U17BValidateProviderToken asks a provider whether an API token works. It is
// a variable so a test can answer without the provider API, like the PHP page
// does after its own HTTP call.
var U17BValidateProviderToken = u17bProviderTokenValid

// U17BCloudToken is one row of the cloud tokens list and its editor.
type U17BCloudToken struct {
	UUID         string  `json:"uuid"`
	Name         string  `json:"name"`
	Provider     string  `json:"provider"`
	ProviderName string  `json:"providerName"`
	Description  *string `json:"description"`
	ServersCount int     `json:"serversCount"`
	CreatedAt    *string `json:"createdAt"`
	CanView      bool    `json:"canView"`
	CanUpdate    bool    `json:"canUpdate"`
	CanDelete    bool    `json:"canDelete"`
}

// U17BCloudTokenCreateRequest is the New token form.
type U17BCloudTokenCreateRequest struct {
	Provider    string  `json:"provider"`
	Name        string  `json:"name"`
	Token       string  `json:"token"`
	Description *string `json:"description"`
}

func (f *U17BCloudTokenCreateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Provider, rule.Required, rule.In("hetzner", "digitalocean", "vultr", "hostinger")),
		rule.Field(&f.Token, rule.Required),
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Description, rule.Max(1000)),
	)
}

// U17BCloudTokenUpdateRequest is the editor form. The provider and the token
// never change here; the token is validated, not replaced.
type U17BCloudTokenUpdateRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

func (f *U17BCloudTokenUpdateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Description, rule.Max(1000)),
	)
}

// U17BCloudTokens answers GET /security/cloud-tokens and the old show URL.
func U17BCloudTokens(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewAnyCloudProviderToken(teamID)); failure != nil {
		return failure
	}

	openUUID := r.PathValue("uuid")
	if openUUID != "" {
		if _, failure := u17bFindCloudToken(r, teamID, openUUID); failure != nil {
			return failure
		}
	}

	tokens, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the cloud tokens of team %d: %w", teamID, err))
	}

	rows := make([]U17BCloudToken, 0, len(tokens))
	for index := range tokens {
		row, err := u17bCloudTokenRow(r, &tokens[index])
		if err != nil {
			return web.Fail(err)
		}
		rows = append(rows, row)
	}

	canCreate, err := auth.Can(r, policies.CreateCloudProviderToken(teamID))
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Security/CloudTokens", inertia.Props{
		"tokens":    rows,
		"providers": u17bCloudProviders,
		"canCreate": canCreate,
		"openUuid":  openUUID,
	})
}

// U17BStoreCloudToken answers POST /security/cloud-tokens.
func U17BStoreCloudToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreateCloudProviderToken(teamID)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17BCloudTokenCreateRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if !U17BValidateProviderToken(r.Context(), form.Provider, form.Token) {
		u17FlashToast(r, u17ToastError, "Invalid API token. Please check your token and try again.")

		return web.Back()
	}

	name := form.Name
	token := models.CloudProviderToken{
		TeamID:      teamID,
		Provider:    form.Provider,
		Token:       integrationSecret(form.Token),
		Name:        &name,
		Description: u17NullableText(form.Description),
	}
	if err := model.Create(r, &token); err != nil {
		return web.Fail(fmt.Errorf("create a cloud token in team %d: %w", teamID, err))
	}

	audit.LogRequest(r, "ui.cloud_token.created", u17bCloudTokenAudit(token), "")

	u17FlashToast(r, u17ToastSuccess, "Cloud provider token added successfully.")

	return web.RedirectRoute("security.cloud-tokens")
}

// U17BUpdateCloudToken answers PATCH /security/cloud-tokens/{uuid}.
func U17BUpdateCloudToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17bFindCloudToken(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateCloudProviderToken(token)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17BCloudTokenUpdateRequest]()
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{
		"name":        form.Name,
		"description": u17NullableText(form.Description),
	}
	if err := model.Update(r, token, values); err != nil {
		return web.Fail(fmt.Errorf("update cloud token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.cloud_token.updated", u17bCloudTokenAudit(*token), "")

	u17FlashToast(r, u17ToastSuccess, "Cloud provider token updated.")

	return web.Back()
}

// U17BValidateCloudToken answers POST /security/cloud-tokens/{uuid}/validate.
func U17BValidateCloudToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17bFindCloudToken(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewCloudProviderToken(token)); failure != nil {
		return failure
	}

	valid := U17BValidateProviderToken(r.Context(), token.Provider, token.Token.Value)
	context := u17bCloudTokenAudit(*token)
	context["valid"] = valid
	audit.LogRequest(r, "ui.cloud_token.validated", context, "")

	name := u17bProviderName(token.Provider)
	if valid {
		u17FlashToast(r, u17ToastSuccess, name+" token is valid.")
	} else {
		u17FlashToast(r, u17ToastError, name+" token validation failed. Please check the token.")
	}

	return web.Back()
}

// U17BDestroyCloudToken answers DELETE /security/cloud-tokens/{uuid}.
func U17BDestroyCloudToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17bFindCloudToken(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.DeleteCloudProviderToken(token)); failure != nil {
		return failure
	}

	count, err := token.ServerCount(r)
	if err != nil {
		return web.Fail(err)
	}
	if count > 0 {
		u17FlashToast(r, u17ToastError, fmt.Sprintf("Cannot delete this token. It is used by %d server(s), or a server delete that uses it is still running. Reassign those servers to a different token, or try again when the delete is done.", count))

		return web.Back()
	}

	context := u17bCloudTokenAudit(*token)
	if err := model.Delete(r, token); err != nil {
		return web.Fail(fmt.Errorf("delete cloud token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.cloud_token.deleted", context, "")

	u17FlashToast(r, u17ToastSuccess, "Cloud provider token deleted successfully.")

	return web.RedirectRoute("security.cloud-tokens")
}

// u17bFindCloudToken loads one token of the team, or answers like the PHP page:
// a foreign row is a 404, a row the user cannot see is a 403.
func u17bFindCloudToken(r *web.Request, teamID int64, uuid string) (*models.CloudProviderToken, *web.Response) {
	token, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, u17NotFound("Cloud provider token not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find cloud token %q: %w", uuid, err))
	}
	if failure := u17Authorize(r, policies.ViewCloudProviderToken(&token)); failure != nil {
		return nil, failure
	}

	return &token, nil
}

func u17bCloudTokenRow(r *web.Request, token *models.CloudProviderToken) (U17BCloudToken, error) {
	canView, err := auth.Can(r, policies.ViewCloudProviderToken(token))
	if err != nil {
		return U17BCloudToken{}, err
	}
	canUpdate, err := auth.Can(r, policies.UpdateCloudProviderToken(token))
	if err != nil {
		return U17BCloudToken{}, err
	}
	canDelete, err := auth.Can(r, policies.DeleteCloudProviderToken(token))
	if err != nil {
		return U17BCloudToken{}, err
	}

	row := U17BCloudToken{
		UUID:         token.UUID,
		Provider:     token.Provider,
		ProviderName: u17bProviderName(token.Provider),
		Description:  token.Description,
		CanView:      canView,
		CanUpdate:    canUpdate,
		CanDelete:    canDelete,
	}
	if token.Name != nil {
		row.Name = *token.Name
	}
	if token.CreatedAt != nil {
		formatted := token.CreatedAt.Format("2006-01-02 15:04")
		row.CreatedAt = &formatted
	}

	count, err := token.ServerCount(r)
	if err != nil {
		return row, err
	}
	row.ServersCount = count

	return row, nil
}

func u17bCloudTokenAudit(token models.CloudProviderToken) map[string]any {
	context := map[string]any{
		"team_id":          token.TeamID,
		"cloud_token_uuid": token.UUID,
		"provider":         token.Provider,
	}
	if token.Name != nil {
		context["cloud_token_name"] = *token.Name
	} else {
		context["cloud_token_name"] = nil
	}

	return context
}

// u17bProviderName is the label the PHP page shows for a provider.
func u17bProviderName(provider string) string {
	switch provider {
	case "digitalocean":
		return "DigitalOcean"
	case "vultr":
		return "Vultr"
	case "hostinger":
		return "Hostinger"
	}

	return "Hetzner"
}

// u17bProviderTokenValid asks the provider whether the token works, as the PHP
// page does with a 10 second HTTP call. A failed call counts as an invalid
// token.
func u17bProviderTokenValid(ctx context.Context, provider, token string) bool {
	switch provider {
	case "hetzner":
		_, err := cloud.NewHetzner(token).GetServers(ctx)

		return err == nil
	case "digitalocean":
		_, err := cloud.NewDigitalOcean(token).GetAccount(ctx)

		return err == nil
	case "vultr":
		return u17bVultrAccount(ctx, token)
	case "hostinger":
		_, err := cloud.NewHostinger(token).GetVirtualMachines(ctx)

		return err == nil
	}

	return false
}

// u17bVultrAccount calls GET /v2/account, the endpoint the PHP page reads.
func u17bVultrAccount(ctx context.Context, token string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, cloud.VultrBaseURL+"/account", nil)
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")

	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()

	return response.StatusCode >= 200 && response.StatusCode < 300
}
