package servers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/dns"
	"app/internal/serveractions"
	"app/models"
)

// U15b's Cloudflare tunnel page: App\Livewire\Server\CloudflareTunnel.

// u15bDNSConflictSessionKey keeps the record that blocks the tunnel until the
// user confirms its replacement.
const u15bDNSConflictSessionKey = "u15b_cloudflare_dns_conflict"

// U15bTunnelTokenView is one tunnel-capable Cloudflare token.
type U15bTunnelTokenView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// U15bDNSConflictView is the record that blocks the tunnel.
type U15bDNSConflictView struct {
	RecordID string `json:"recordId"`
	Current  string `json:"current"`
	Hostname string `json:"hostname"`
	TokenID  int64  `json:"tokenId"`
}

// U15CloudflareTunnel answers GET /server/{server_uuid}/cloudflare-tunnel.
func U15CloudflareTunnel(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	if server.IsLocalhost() {
		return web.Redirect("/server/" + server.UUID)
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	tokens, err := u15bTunnelTokens(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	hasTokens, err := u15bHasCloudflareTokens(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	conflict, _ := r.Session().Pull[U15bDNSConflictView](u15bDNSConflictSessionKey)
	conflictView := (*U15bDNSConflictView)(nil)
	if conflict.TokenID != 0 {
		conflictView = &conflict
	}

	return inertia.Render("Server/CloudflareTunnel", inertia.Props{
		"server":        u13Summary(server),
		"canManage":     canManage,
		"enabled":       settings.IsCloudflareTunnel,
		"functional":    server.IsFunctional(),
		"tunnelId":      u15bOptionalText(settings.CloudflareTunnelID),
		"tunnelName":    serveractions.TunnelName(server),
		"port":          server.Port,
		"tokens":        tokens,
		"hasCloudflare": hasTokens,
		"ipPrevious":    u15bOptionalText(server.IPPrevious),
		"dnsConflict":   conflictView,
	})
}

// u15bTunnelTokens lists the Cloudflare tokens of the team that can manage
// tunnels.
func u15bTunnelTokens(ctx context.Context, teamID int64) ([]U15bTunnelTokenView, error) {
	rows, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		WhereEq("provider", models.IntegrationProviderCloudflare).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Cloudflare tokens of team %d: %w", teamID, err)
	}
	tokens := make([]U15bTunnelTokenView, 0, len(rows))
	for _, row := range rows {
		if !row.HasCapability("tunnel") {
			continue
		}
		tokens = append(tokens, U15bTunnelTokenView{ID: row.ID, Name: row.Name})
	}

	return tokens, nil
}

// u15bHasCloudflareTokens reports any Cloudflare token of the team.
func u15bHasCloudflareTokens(ctx context.Context, teamID int64) (bool, error) {
	count, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		WhereEq("provider", models.IntegrationProviderCloudflare).
		Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count the Cloudflare tokens of team %d: %w", teamID, err)
	}

	return count > 0, nil
}

// U15CloudflareTunnelToggle answers POST
// /server/{server_uuid}/cloudflare-tunnel/toggle: toggleCloudflareTunnels().
func U15CloudflareTunnelToggle(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	if err := server.AssertNotTransferredAway(); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if settings.CloudflareTunnelID != nil && *settings.CloudflareTunnelID != "" {
		dnsAPI := serveractions.NewCloudflareDNS()
		token := u15bTunnelToken(r.Context(), settings)
		client := serveractions.NewTunnelClient("")
		if token != nil {
			client = serveractions.NewTunnelClient(token.Token.Value)
		}
		for _, warning := range serveractions.TearDownTunnel(r.Context(), dnsAPI, client, exec, server) {
			u13FlashToast(r, "warning", warning)
		}
	} else {
		_, _ = exec.Execute(r.Context(), []string{"docker rm -f coolify-cloudflared"}, serveractions.ExecOptions{})
	}
	if err := a04ApplySettings(r.Context(), settings, db.Values{"is_cloudflare_tunnel": false}); err != nil {
		return web.Fail(fmt.Errorf("disable the tunnel of server %d: %w", server.ID, err))
	}
	u15bAudit(r, server, "ui.server.cloudflare_tunnel.disabled", nil)
	if server.IPPrevious != nil && *server.IPPrevious != "" {
		if err := models.F14Update(r.Context(), server, db.Values{"ip": *server.IPPrevious}); err != nil {
			return web.Fail(fmt.Errorf("restore the IP of server %d: %w", server.ID, err))
		}
		u13FlashToast(r, "success", "Cloudflare Tunnel disabled.<br><br>Manually updated the server IP address to its previous IP address.")
	} else {
		u13FlashToast(r, "warning", "Cloudflare Tunnel disabled. Action required: Update the server IP address to its real IP address in the Advanced settings.")
	}

	return web.Back()
}

// U15CloudflareTunnelManual answers POST
// /server/{server_uuid}/cloudflare-tunnel/manual: manualCloudflareConfig().
func U15CloudflareTunnelManual(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	if err := server.AssertNotTransferredAway(); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := a04ApplySettings(r.Context(), settings, db.Values{"is_cloudflare_tunnel": true}); err != nil {
		return web.Fail(fmt.Errorf("enable the tunnel of server %d: %w", server.ID, err))
	}
	u15bAudit(r, server, "ui.server.cloudflare_tunnel.enabled", nil)
	u13FlashToast(r, "success", "Cloudflare Tunnel enabled.")

	return web.Back()
}

// U15bTunnelRequest is the tunnel token form.
type U15bTunnelRequest struct {
	CloudflareToken string `json:"cloudflare_token"`
	SSHDomain       string `json:"ssh_domain"`
}

// U15CloudflareTunnelAutomated answers POST
// /server/{server_uuid}/cloudflare-tunnel/automated: automatedCloudflareConfig().
func U15CloudflareTunnelAutomated(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	if err := server.AssertNotTransferredAway(); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	form, err := r.Validate[U15bTunnelRequest]()
	if err != nil {
		return web.Fail(err)
	}
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := serveractions.ConfigureCloudflared(r.Context(), exec, strings.TrimSpace(form.CloudflareToken)); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	u15bAudit(r, server, "ui.server.cloudflare_tunnel.configuration_started", map[string]any{"ssh_domain": u15bNormalizeSSHDomain(form.SSHDomain)})
	u13FlashToast(r, "success", "Cloudflare Tunnel configuration started.")

	return web.Back()
}

// U15CloudflareTunnelUpdate answers POST
// /server/{server_uuid}/cloudflare-tunnel/update: updateCloudflareTunnel().
func U15CloudflareTunnelUpdate(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := serveractions.UpdateCloudflared(r.Context(), exec); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	u15bAudit(r, server, "ui.server.cloudflare_tunnel.update_started", nil)
	u13FlashToast(r, "success", "Cloudflare Tunnel update started.")

	return web.Back()
}

// U15bTunnelAPIRequest is the Cloudflare API form.
type U15bTunnelAPIRequest struct {
	TokenID   int64  `json:"cloudflareIntegrationTokenId"`
	SSHDomain string `json:"apiSshDomain"`
}

// U15CloudflareTunnelAPI answers POST
// /server/{server_uuid}/cloudflare-tunnel/api: apiCloudflareConfig().
func U15CloudflareTunnelAPI(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bTunnelAPIRequest]()
	if err != nil {
		return web.Fail(err)
	}
	hostname := u15bNormalizeSSHDomain(form.SSHDomain)
	invalid := validation.Errors{}
	hostnameErrors := a03Errors{}
	a04ValidateHostname(hostnameErrors, "apiSshDomain", hostname)
	for field, messages := range hostnameErrors {
		for _, message := range messages {
			invalid.Add(field, message)
		}
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	token := u15bTunnelTokenByID(r.Context(), server.TeamID, form.TokenID)
	if token == nil {
		return web.Invalid("cloudflareIntegrationTokenId", "Select a Cloudflare token of this server team with the Cloudflare Tunnel capability.")
	}

	return u15bStartTunnelSetup(r, server, token, hostname, nil)
}

// U15bTunnelReplaceRequest is the confirmation of an existing DNS record.
type U15bTunnelReplaceRequest struct {
	TokenID  int64  `json:"tokenId"`
	Hostname string `json:"hostname"`
	RecordID string `json:"recordId"`
	Current  string `json:"current"`
}

// U15CloudflareTunnelReplace answers POST
// /server/{server_uuid}/cloudflare-tunnel/replace-dns: replaceDnsAndConfigure().
func U15CloudflareTunnelReplace(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bTunnelReplaceRequest]()
	if err != nil {
		return web.Fail(err)
	}
	token := u15bTunnelTokenByID(r.Context(), server.TeamID, form.TokenID)
	if token == nil || form.RecordID == "" || form.Hostname == "" {
		u13FlashToast(r, "error", "The DNS conflict is no longer available. Set up the tunnel again.")

		return web.Back()
	}

	return u15bStartTunnelSetup(r, server, token, form.Hostname, &serveractions.TunnelConflict{
		RecordID: form.RecordID,
		Current:  form.Current,
	})
}

// u15bStartTunnelSetup sets up the API tunnel and keeps a DNS conflict for the
// confirmation form.
func u15bStartTunnelSetup(r *web.Request, server *models.Server, token *models.IntegrationToken, hostname string, conflict *serveractions.TunnelConflict) *web.Response {
	exec, err := u15bExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	dnsAPI := serveractions.NewCloudflareDNS()
	client := serveractions.NewTunnelClient(token.Token.Value)
	err = serveractions.SetUpTunnel(r.Context(), dnsAPI, client, exec, server, token, hostname, conflict)
	if err != nil {
		var recordConflict *dns.ConflictError
		if errors.As(err, &recordConflict) {
			r.Session().Put(u15bDNSConflictSessionKey, U15bDNSConflictView{
				RecordID: recordConflict.ProviderRecordID,
				Current:  recordConflict.CurrentValue,
				Hostname: hostname,
				TokenID:  token.ID,
			})
			u13FlashToast(r, "warning", hostname+" already has a DNS record. Replace it with the tunnel record to continue.")

			return web.Back()
		}
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	u15bAudit(r, server, "ui.server.cloudflare_tunnel.api_configuration_started", map[string]any{
		"ssh_domain":             hostname,
		"integration_token_uuid": token.UUID,
	})
	u13FlashToast(r, "success", "Cloudflare Tunnel configuration started.")

	return web.Back()
}

// u15bTunnelTokenByID finds a tunnel-capable Cloudflare token of the team.
func u15bTunnelTokenByID(ctx context.Context, teamID, tokenID int64) *models.IntegrationToken {
	token, err := model.Query[models.IntegrationToken]().
		WhereEq("id", tokenID).
		WhereEq("team_id", teamID).
		WhereEq("provider", models.IntegrationProviderCloudflare).
		First(ctx)
	if err != nil {
		return nil
	}
	if !token.HasCapability("tunnel") {
		return nil
	}

	return &token
}

// u15bTunnelToken finds the token that created the tunnel of a settings row.
func u15bTunnelToken(ctx context.Context, settings *models.ServerSetting) *models.IntegrationToken {
	if settings.CloudflareTunnelIntegrationTokenID == nil {
		return nil
	}
	token, err := model.Query[models.IntegrationToken]().WhereEq("id", *settings.CloudflareTunnelIntegrationTokenID).First(ctx)
	if err != nil {
		return nil
	}

	return &token
}

// u15bNormalizeSSHDomain strips the scheme, the path, and the case of a
// submitted hostname.
func u15bNormalizeSSHDomain(value string) string {
	value = strings.ReplaceAll(value, "https://", "")
	value = strings.ReplaceAll(value, "http://", "")
	value = strings.ReplaceAll(value, "/", "")

	return strings.ToLower(strings.TrimSpace(value))
}
