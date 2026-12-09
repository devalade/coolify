package servers

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a05CloudflareFields are the settings a PATCH of the tunnel accepts.
var a05CloudflareFields = []string{"is_cloudflare_tunnel"}

// a05CloudflarePayload is ServerCloudflareTunnelController::transform().
func a05CloudflarePayload(server *models.Server, settings *models.ServerSetting) map[string]any {
	return map[string]any{
		"is_cloudflare_tunnel": settings.IsCloudflareTunnel,
		"ip":                   server.IP,
		"ip_previous":          server.IPPrevious,
	}
}

// a05LocalhostRefusal is the 422 a localhost server answers: its resources run
// on the Coolify host, which no tunnel can front.
func a05LocalhostRefusal(server *models.Server) *web.Response {
	if !server.IsLocalhost() {
		return nil
	}

	return web.JSON(map[string]any{
		"message": "Cloudflare Tunnel cannot be configured on the localhost server.",
	}).WithStatus(422)
}

// a05SetCloudflareTunnel stores the flag, and restores the previous IP when the
// tunnel is turned off.
func a05SetCloudflareTunnel(ctx context.Context, server *models.Server, settings *models.ServerSetting, enabled bool) error {
	if err := a05SaveSettings(ctx, settings, db.Values{"is_cloudflare_tunnel": enabled}); err != nil {
		return err
	}
	if enabled {
		return nil
	}
	if server.IPPrevious == nil || *server.IPPrevious == "" {
		return nil
	}
	// Server::Updating keeps the replaced address in ip_previous, so the row
	// remembers both ends of the switch.
	if err := model.Update(ctx, server, db.Values{"ip": *server.IPPrevious}); err != nil {
		return fmt.Errorf("restore the previous IP of server %d: %w", server.ID, err)
	}

	return nil
}

// A05ShowCloudflareTunnel answers GET /api/v1/servers/{uuid}/cloudflare-tunnel.
func A05ShowCloudflareTunnel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a05CloudflarePayload(server, settings))
}

// A05UpdateCloudflareTunnel answers PATCH /api/v1/servers/{uuid}/cloudflare-tunnel.
func A05UpdateCloudflareTunnel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	server, notFound := a05FindServer(r, teamID)
	if notFound != nil {
		return notFound
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}
	if response := a05LocalhostRefusal(server); response != nil {
		return response
	}

	errors := a03Errors{}
	if !a05Has(input, "is_cloudflare_tunnel") || input["is_cloudflare_tunnel"] == nil {
		errors.add("is_cloudflare_tunnel", "This field is required.")
	}
	a05AddBoolean(errors, input, "is_cloudflare_tunnel")
	a03RejectUnknownFields(errors, input, a05CloudflareFields)
	if errors.any() {
		return errors.response()
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	enabled := a04TruthyInput(input, "is_cloudflare_tunnel")
	if err := a05SetCloudflareTunnel(r.Context(), server, settings, enabled); err != nil {
		return web.Fail(err)
	}

	fresh, freshSettings, err := a05ReloadServerSettings(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.server.cloudflare_tunnel.updated", map[string]any{
		"team_id":              teamID,
		"server_uuid":          server.UUID,
		"server_name":          server.Name,
		"is_cloudflare_tunnel": enabled,
	}, "")

	return web.JSON(a05CloudflarePayload(fresh, freshSettings))
}

// A05EnableCloudflareTunnel answers POST /api/v1/servers/{uuid}/cloudflare-tunnel/enable.
func A05EnableCloudflareTunnel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}
	if response := a05LocalhostRefusal(server); response != nil {
		return response
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := a05SetCloudflareTunnel(r.Context(), server, settings, true); err != nil {
		return web.Fail(err)
	}

	fresh, freshSettings, err := a05ReloadServerSettings(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.server.cloudflare_tunnel.enabled", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}, "")

	payload := a05CloudflarePayload(fresh, freshSettings)
	payload["message"] = "Cloudflare Tunnel enabled."

	return web.JSON(payload)
}

// A05DisableCloudflareTunnel answers POST /api/v1/servers/{uuid}/cloudflare-tunnel/disable.
func A05DisableCloudflareTunnel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, failure := a05FindServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}
	if response := a05LocalhostRefusal(server); response != nil {
		return response
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	restores := server.IPPrevious != nil && *server.IPPrevious != ""
	if err := a05SetCloudflareTunnel(r.Context(), server, settings, false); err != nil {
		return web.Fail(err)
	}

	fresh, freshSettings, err := a05ReloadServerSettings(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.server.cloudflare_tunnel.disabled", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}, "")

	message := "Cloudflare Tunnel disabled."
	if restores {
		message += " Server IP restored to its previous IP address."
	} else {
		message += " Action required: Update the server IP address to its real IP address if needed."
	}

	payload := a05CloudflarePayload(fresh, freshSettings)
	payload["message"] = message

	return web.JSON(payload)
}
