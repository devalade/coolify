package servers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

// U15's cloud provider token page: App\Livewire\Server\CloudProviderToken\Show.

// U15CloudHTTP is the client of the provider calls, which a test replaces.
var U15CloudHTTP = &http.Client{Timeout: 10 * time.Second}

// U15CloudTokenView is one token of the page.
type U15CloudTokenView struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
	Active      bool   `json:"active"`
}

// U15CloudTokenProps is the cloud provider token page.
type U15CloudTokenProps struct {
	Server       U13ServerSummary    `json:"server"`
	Provider     string              `json:"provider"`
	ProviderName string              `json:"providerName"`
	HasCloud     bool                `json:"hasCloud"`
	Tokens       []U15CloudTokenView `json:"tokens"`
	CanManage    bool                `json:"canManage"`
}

// u15CloudProvider reads the provider and its label from the server ids.
func u15CloudProvider(server *models.Server) (string, string) {
	switch {
	case server.VultrInstanceID != nil && *server.VultrInstanceID != "":
		return "vultr", "Vultr"
	case server.DigitaloceanDropletID != nil:
		return "digitalocean", "DigitalOcean"
	case server.HostingerVirtualMachineID != nil:
		return "hostinger", "Hostinger"
	default:
		return "hetzner", "Hetzner"
	}
}

// u15HasCloudServer reports a server that a provider created.
func u15HasCloudServer(server *models.Server) bool {
	return (server.HetznerServerID != nil) || (server.VultrInstanceID != nil && *server.VultrInstanceID != "") ||
		server.DigitaloceanDropletID != nil || server.HostingerVirtualMachineID != nil
}

// U15CloudTokenShow answers GET /server/{server_uuid}/cloud-provider-token.
func U15CloudTokenShow(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	provider, providerName := u15CloudProvider(server)
	tokens, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", server.TeamID).
		WhereEq("provider", provider).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the %s tokens of team %d: %w", provider, server.TeamID, err))
	}
	views := make([]U15CloudTokenView, 0, len(tokens))
	for index := range tokens {
		token := &tokens[index]
		view := U15CloudTokenView{
			ID:          token.ID,
			Name:        u15String(token.Name),
			Description: u15String(token.Description),
			Active:      server.CloudProviderTokenID != nil && *server.CloudProviderTokenID == token.ID,
		}
		if token.CreatedAt != nil && view.Description == "" {
			view.CreatedAt = token.CreatedAt.UTC().Format(time.RFC3339)
		}
		views = append(views, view)
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/CloudProviderToken", inertia.Props{
		"server":       u13Summary(server),
		"provider":     provider,
		"providerName": providerName,
		"hasCloud":     u15HasCloudServer(server),
		"tokens":       views,
		"canManage":    canManage,
	})
}

// U15CloudTokenAssignRequest is the "use this token" form.
type U15CloudTokenAssignRequest struct {
	TokenID int64 `json:"tokenId"`
}

func (f *U15CloudTokenAssignRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.TokenID, rule.Required))
}

// U15CloudTokenAssign answers POST
// /server/{server_uuid}/cloud-provider-token/assign.
func U15CloudTokenAssign(r *web.Request) *web.Response {
	form, err := r.Validate[U15CloudTokenAssignRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	token, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", server.TeamID).
		WhereEq("id", form.TokenID).
		First(r)
	if err != nil {
		return web.Invalid("token", "You are not allowed to use this token.")
	}
	provider, providerName := u15CloudProvider(server)
	if token.Provider != provider {
		return web.Invalid("token", "This token belongs to another provider.")
	}
	if message := u15ValidateTokenForServer(r, server, &token); message != "" {
		return web.Invalid("token", message)
	}
	if err := models.F14Update(r.Context(), server, map[string]any{"cloud_provider_token_id": token.ID}); err != nil {
		return web.Fail(fmt.Errorf("assign cloud provider token %d to server %d: %w", token.ID, server.ID, err))
	}
	u15Audit(r, server, "ui.server.cloud_token_assigned", map[string]any{
		"cloud_token_uuid": token.UUID,
		"cloud_token_name": u15String(token.Name),
		"provider":         token.Provider,
	}, "")
	u13FlashToast(r, "success", providerName+" token updated successfully.")

	return web.Back()
}

// U15CloudTokenValidate answers POST
// /server/{server_uuid}/cloud-provider-token/validate.
func U15CloudTokenValidate(r *web.Request) *web.Response {
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	_, providerName := u15CloudProvider(server)
	if server.CloudProviderTokenID == nil {
		return web.Invalid("token", "No "+providerName+" token is associated with this server.")
	}
	token, err := model.Query[models.CloudProviderToken]().WhereEq("id", *server.CloudProviderTokenID).First(r)
	if err != nil {
		return web.Invalid("token", "No "+providerName+" token is associated with this server.")
	}
	valid, message := u15TokenAccount(r, &token)
	u15Audit(r, server, "ui.server.cloud_token_validated", map[string]any{
		"cloud_token_uuid": token.UUID,
		"cloud_token_name": u15String(token.Name),
		"provider":         token.Provider,
		"valid":            valid,
	}, "")
	if !valid {
		return web.Invalid("token", message)
	}
	u13FlashToast(r, "success", providerName+" token is valid and working.")

	return web.Back()
}

// u15ValidateTokenForServer checks the token and its access to the cloud
// server, as Show::validateTokenForServer does.
func u15ValidateTokenForServer(r *web.Request, server *models.Server, token *models.CloudProviderToken) string {
	if valid, message := u15TokenAccount(r, token); !valid {
		return message
	}
	id, endpoint, message := u15TokenServerEndpoint(server)
	if endpoint == "" {
		return ""
	}
	if err := u15TokenGet(r, token, endpoint); err != nil {
		return message
	}
	_ = id

	return ""
}

// u15TokenServerEndpoint is the endpoint of the cloud server and its failure
// message.
func u15TokenServerEndpoint(server *models.Server) (string, string, string) {
	if server.HetznerServerID != nil {
		return fmt.Sprint(*server.HetznerServerID),
			fmt.Sprintf("https://api.hetzner.cloud/v1/servers/%d", *server.HetznerServerID),
			"This token cannot access this server. It may belong to a different Hetzner project."
	}
	if server.VultrInstanceID != nil && *server.VultrInstanceID != "" {
		return *server.VultrInstanceID,
			"https://api.vultr.com/v2/instances/" + *server.VultrInstanceID,
			"This token cannot access this instance. It may belong to a different Vultr account."
	}
	if server.DigitaloceanDropletID != nil {
		return fmt.Sprint(*server.DigitaloceanDropletID),
			fmt.Sprintf("https://api.digitalocean.com/v2/droplets/%d", *server.DigitaloceanDropletID),
			"This token cannot access this droplet. It may belong to a different DigitalOcean account."
	}
	if server.HostingerVirtualMachineID != nil {
		return fmt.Sprint(*server.HostingerVirtualMachineID),
			fmt.Sprintf("https://developers.hostinger.com/api/vps/v1/virtual-machines/%d", *server.HostingerVirtualMachineID),
			"This token cannot access this VPS. It may belong to a different Hostinger account."
	}

	return "", "", ""
}

// u15TokenAccount checks the token against the account endpoint of its
// provider.
func u15TokenAccount(r *web.Request, token *models.CloudProviderToken) (bool, string) {
	endpoint := u15TokenAccountEndpoint(token.Provider)
	if err := u15TokenGet(r, token, endpoint); err != nil {
		return false, "This token is invalid or has insufficient permissions."
	}

	return true, ""
}

// u15TokenAccountEndpoint is Show::validationEndpoint.
func u15TokenAccountEndpoint(provider string) string {
	switch provider {
	case "vultr":
		return "https://api.vultr.com/v2/account"
	case "digitalocean":
		return "https://api.digitalocean.com/v2/account"
	case "hostinger":
		return "https://developers.hostinger.com/api/vps/v1/virtual-machines"
	default:
		return "https://api.hetzner.cloud/v1/servers"
	}
}

// u15TokenGet reads a provider endpoint with the token, and reports a failed
// request as an error.
func u15TokenGet(r *web.Request, token *models.CloudProviderToken, endpoint string) error {
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	value := token.Token.Value
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(value))
	request.Header.Set("Accept", "application/json")
	response, err := U15CloudHTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("the provider answered %d", response.StatusCode)
	}

	return nil
}
