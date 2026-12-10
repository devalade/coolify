package servers

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// Index answers GET /api/v1/servers.
func Index(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	servers, err := a03ServersOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}

	payloads := make([]map[string]any, 0, len(servers))
	for index := range servers {
		server := &servers[index]
		if server.Settings == nil {
			continue
		}
		payload, err := a03ServerListPayload(r.Context(), server, server.Settings)
		if err != nil {
			return web.Fail(err)
		}
		payloads = append(payloads, payload)
	}

	return web.JSON(payloads)
}

// Show answers GET /api/v1/servers/{uuid}. With ?resources, it also lists the
// resources of the server.
func Show(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	payload, err := a03ServerPayload(r.Context(), server, server.Settings)
	if err != nil {
		return web.Fail(err)
	}
	if value := r.URL.Query().Get("resources"); value != "" && value != "0" {
		resources, err := a03DefinedResources(r.Context(), server)
		if err != nil {
			return web.Fail(err)
		}
		payload["resources"] = a03ResourcePayloads(resources)
	}

	payload["unreachable_notification_sent"], err = a03UnreachableNotificationSent(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// Resources answers GET /api/v1/servers/{uuid}/resources.
func Resources(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}

	resources, err := a03DefinedResources(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a03ResourcePayloads(resources))
}

// Domains answers GET /api/v1/servers/{uuid}/domains.
func Domains(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}

	if uuid := r.URL.Query().Get("uuid"); uuid != "" {
		application, err := a03ApplicationByUUID(r.Context(), teamID, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if application == nil {
			return web.JSON(map[string]any{"message": "Application not found."}).WithStatus(404)
		}

		return web.JSON(a03FQDNs(application.FQDN))
	}

	domains, err := a03Domains(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(domains)
}

// Store answers POST /api/v1/servers.
func Store(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}
	if response := a03Authorize(r, teamID, true); response != nil {
		return response
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}
	if errors := a03CreateErrors(input); errors.any() {
		return errors.response()
	}

	if response := a03LegacyRoleConflict(input); response != nil {
		return response
	}

	role, response := a03ServerRoleOf(input, nil)
	if response != nil {
		return response
	}
	if *role == models.ServerRoleDeployment {
		build, err := a03BuildServersExist(r.Context(), teamID, nil)
		if err != nil {
			return web.Fail(err)
		}
		if !build {
			return a03Errors{"server_role": {"Add a usable build server before you set this server to deployments only."}}.response()
		}
	}

	name, _, filled := a03String(input, "name")
	if !filled {
		name = strings.ToLower(str.Random(10))
	}
	user, _, filled := a03String(input, "user")
	if !filled {
		user = "root"
	}
	port := int32(22)
	if value, isInt, present := a03Int(input, "port"); present && isInt {
		port = int32(value)
	}
	ip, _, _ := a03String(input, "ip")

	proxyType := models.ProxyTraefik
	if value, _, filled := a03String(input, "proxy_type"); filled {
		proxyType = models.ProxyType(strings.ToUpper(value))
		switch proxyType {
		case models.ProxyNone, models.ProxyTraefik, models.ProxyNginx, models.ProxyCaddy:
		default:
			return web.JSON(map[string]any{"message": "Invalid proxy type."}).WithStatus(422)
		}
	}

	keyUUID, _, _ := a03String(input, "private_key_uuid")
	privateKey, err := a03PrivateKeyByUUID(r.Context(), teamID, keyUUID)
	if err != nil {
		return web.Fail(err)
	}
	if privateKey == nil {
		return web.JSON(map[string]any{"message": "Private key not found."}).WithStatus(404)
	}

	inUse, err := models.SSHEndpointInUse(r.Context(), &ip, &port, nil)
	if err != nil {
		return web.Fail(err)
	}
	if inUse {
		return web.JSON(map[string]any{"message": "A server with this IP/Domain and SSH port is already in use."}).WithStatus(400)
	}

	instantValidate, _, _ := a03Boolean(input, "instant_validate")
	description, _, hasDescription := a03String(input, "description")

	if response := a03EnsureServerCapacity(r.Context(), teamID); response != nil {
		return response
	}

	server := models.Server{
		Name:         name,
		IP:           ip,
		Port:         port,
		User:         user,
		TeamID:       teamID,
		PrivateKeyID: privateKey.ID,
	}
	if hasDescription {
		server.Description = &description
	}

	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		if err := model.Create(ctx, &server); err != nil {
			return err
		}
		server.Proxy = &db.JSON[map[string]any]{V: map[string]any{
			"type":             string(proxyType),
			"status":           "exited",
			"redirect_enabled": true,
		}}
		if err := models.F14Update(ctx, &server, db.Values{"proxy": server.Proxy}); err != nil {
			return err
		}
		if err := a03CreateServerSettings(ctx, &server, *role); err != nil {
			return err
		}
		if err := a03CreateServerDefaults(ctx, &server); err != nil {
			return err
		}
		if raw, present := input["ssh_host_key"]; present && raw != nil {
			return a03ApplySSHHostKey(ctx, &server, raw)
		}

		return nil
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create server of team %d: %w", teamID, err))
	}

	audit.LogRequest(r, "api.server.created", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
		"ip":          server.IP,
		"server_role": string(*role),
	}, "")

	if instantValidate {
		// ValidateServer::dispatch runs the SSH checks of task E-15 on the
		// queue, so a create with instant_validate starts them.
	}

	return web.JSON(map[string]any{"uuid": server.UUID}).WithStatus(201)
}

// Update answers PATCH /api/v1/servers/{uuid}.
func Update(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}
	if errors := a03UpdateErrors(input); errors.any() {
		return errors.response()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	if server.IsTransferredAway() {
		if errors := a03TransferredConnectionChanges(r.Context(), input, server); errors.any() {
			return errors.response()
		}
	}

	newIP := server.IP
	if value, _, filled := a03String(input, "ip"); filled {
		newIP = models.NormalizeServerIP(value)
	}
	newPort := int64(server.Port)
	if value, isInt, present := a03Int(input, "port"); present && isInt {
		newPort = value
	}
	if models.NormalizeServerIP(newIP) != models.NormalizeServerIP(server.IP) || int32(newPort) != server.Port {
		port := int32(newPort)
		inUse, err := models.SSHEndpointInUse(r.Context(), &newIP, &port, &server.ID)
		if err != nil {
			return web.Fail(err)
		}
		if inUse {
			return web.JSON(map[string]any{"message": "A server with this IP/Domain and SSH port is already in use."}).WithStatus(400)
		}
	}

	proxyType := models.ProxyType("")
	if value, _, filled := a03String(input, "proxy_type"); filled {
		proxyType = models.ProxyType(strings.ToUpper(value))
		switch proxyType {
		case models.ProxyNone, models.ProxyTraefik, models.ProxyNginx, models.ProxyCaddy:
		default:
			return web.JSON(map[string]any{"message": "Invalid proxy type."}).WithStatus(422)
		}
	}

	updates := db.Values{}
	for _, field := range []string{"name", "description", "ip", "user"} {
		if value, present := input[field]; present {
			if text, ok := value.(string); ok {
				updates[field] = text
			} else if value == nil {
				updates[field] = nil
			}
		}
	}
	if value, isInt, present := a03Int(input, "port"); present && isInt {
		updates["port"] = int32(value)
	}
	if keyUUID, _, filled := a03String(input, "private_key_uuid"); filled {
		privateKey, err := a03PrivateKeyByUUID(r.Context(), teamID, keyUUID)
		if err != nil {
			return web.Fail(err)
		}
		if privateKey == nil {
			return web.JSON(map[string]any{"message": "Private key not found."}).WithStatus(404)
		}
		updates["private_key_id"] = privateKey.ID
	}

	if raw, present := input["server_disk_usage_check_frequency"]; present && raw != nil {
		if value, ok := raw.(string); ok && !a03ValidCron(value) {
			return a03Errors{"server_disk_usage_check_frequency": {"Invalid Cron / Human expression for Disk Usage Check Frequency."}}.response()
		}
	}

	if response := a03LegacyRoleConflict(input); response != nil {
		return response
	}
	role, response := a03ServerRoleOf(input, server)
	if response != nil {
		return response
	}
	if role != nil {
		switch *role {
		case models.ServerRoleBuild:
			hasResources, err := a03HasResources(r.Context(), server)
			if err != nil {
				return web.Fail(err)
			}
			if !server.IsBuildServer() && hasResources {
				return a03Errors{"server_role": {"A server with existing resources cannot be configured as build only."}}.response()
			}
		case models.ServerRoleDeployment:
			runners, err := a03HasEnabledGithubRunners(r.Context(), server.ID)
			if err != nil {
				return web.Fail(err)
			}
			if runners {
				return a03Errors{"server_role": {"Disable the GitHub runners before you set this server to deployments only."}}.response()
			}
			build, err := a03BuildServersExist(r.Context(), teamID, &server.ID)
			if err != nil {
				return web.Fail(err)
			}
			if !build {
				return a03Errors{"server_role": {"Add a usable build server before you set this server to deployments only."}}.response()
			}
		}
	}

	proxyTypeChanged := false
	if value, _, filled := a03String(input, "proxy_type"); filled {
		proxyTypeChanged = strings.ToLower(value) != strings.ToLower(string(server.ProxyType()))
	}
	if proxyTypeChanged {
		if !a03HasDeployAbility(r) {
			return web.JSON(map[string]any{"message": "Missing required permissions: deploy. Changing the proxy type starts the new proxy on the server, so it needs a token with the deploy permission."}).WithStatus(403)
		}
	}

	if len(updates) > 0 {
		if err := models.F14Update(r.Context(), server, updates); err != nil {
			return web.Fail(fmt.Errorf("update server %d: %w", server.ID, err))
		}
	}

	settings, err := a03SettingsOf(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if role != nil {
		settings.ServerRole = role
		settings.IsBuildServer = *role == models.ServerRoleBuild
		if err := models.F14Update(r.Context(), settings, db.Values{
			"server_role":     *role,
			"is_build_server": settings.IsBuildServer,
		}); err != nil {
			return web.Fail(err)
		}
	}
	if enabled, ok, present := a03Boolean(input, "is_terminal_enabled"); present && ok {
		if err := models.F14Update(r.Context(), settings, db.Values{"is_terminal_enabled": enabled}); err != nil {
			return web.Fail(err)
		}
	}
	if err := a03UpdateAdvancedSettings(r.Context(), settings, input); err != nil {
		return web.Fail(err)
	}
	if _, present := input["wildcard_domain"]; present {
		var wildcard *string
		if value, ok := input["wildcard_domain"].(string); ok && value != "" {
			wildcard = &value
		}
		if err := models.F14Update(r.Context(), settings, db.Values{"wildcard_domain": wildcard}); err != nil {
			return web.Fail(err)
		}
	}
	if !server.IsLocalhost() {
		publicUpdates := db.Values{}
		for _, field := range []string{"public_ipv4", "public_ipv6"} {
			if value, present := input[field]; present {
				if text, ok := value.(string); ok && text != "" {
					publicUpdates[field] = models.NormalizeServerIP(text)
				} else {
					publicUpdates[field] = nil
				}
			}
		}
		if len(publicUpdates) > 0 {
			if err := models.F14Update(r.Context(), settings, publicUpdates); err != nil {
				return web.Fail(err)
			}
		}
	}

	// Changing the proxy writes the new type and clears the saved
	// configuration, as Server::changeProxy does. Starting it on the server is
	// task E-14.
	if proxyTypeChanged {
		proxy := map[string]any{}
		if server.Proxy != nil {
			for key, value := range server.Proxy.V {
				proxy[key] = value
			}
		}
		proxy["type"] = string(proxyType)
		proxy["status"] = "exited"
		proxy["last_saved_proxy_configuration"] = nil
		proxy["last_saved_settings"] = nil
		proxy["last_applied_settings"] = nil
		proxy["certificates_restart_required"] = false
		server.Proxy = &db.JSON[map[string]any]{V: proxy}
		if err := models.F14Update(r.Context(), server, db.Values{
			"proxy":                    server.Proxy,
			"detected_traefik_version": nil,
			"traefik_outdated_info":    nil,
		}); err != nil {
			return web.Fail(fmt.Errorf("change the proxy of server %d: %w", server.ID, err))
		}
	}

	if instant, _, _ := a03Boolean(input, "instant_validate"); instant {
		// ValidateServer runs the SSH checks of task E-15 on the queue.
	}

	changed := make([]string, 0, len(input))
	for field := range input {
		changed = append(changed, field)
	}
	audit.LogRequest(r, "api.server.updated", map[string]any{
		"team_id":        teamID,
		"server_uuid":    server.UUID,
		"server_name":    server.Name,
		"changed_fields": changed,
	}, "")

	return web.JSON(map[string]any{"uuid": server.UUID}).WithStatus(201)
}

// Destroy answers DELETE /api/v1/servers/{uuid}.
func Destroy(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	query := r.URL.Query()
	force := a03LooseBool(query.Get("force"), false)
	deleteFromProvider, ok := a03StrictBool(query.Get("delete_from_provider"), false)
	if !ok {
		return web.JSON(map[string]any{"message": "delete_from_provider must be a boolean."}).WithStatus(422)
	}
	removeSSHKey, ok := a03StrictBool(query.Get("remove_ssh_key"), false)
	if !ok {
		return web.JSON(map[string]any{"message": "remove_ssh_key must be a boolean."}).WithStatus(422)
	}
	// remove_resources_from_server decides whether DeleteServer also removes
	// the containers of the resources; that job is task E-26.
	if _, ok := a03StrictBool(query.Get("remove_resources_from_server"), true); !ok {
		return web.JSON(map[string]any{"message": "remove_resources_from_server must be a boolean."}).WithStatus(422)
	}

	if server.IsTransferredAway() {
		if deleteFromProvider || removeSSHKey {
			return web.JSON(map[string]any{"message": "This server is managed by another Coolify instance. Delete its cloud server or SSH key from that instance."}).WithStatus(422)
		}
		if err := a03DeleteArchive(r.Context(), server); err != nil {
			return web.Fail(err)
		}
		audit.LogRequest(r, "api.server.deleted", map[string]any{
			"team_id":     teamID,
			"server_uuid": server.UUID,
			"server_name": server.Name,
			"ip":          server.IP,
			"archive":     true,
		}, "")

		return web.JSON(map[string]any{"message": "Server deleted."})
	}

	hasResources, err := a03HasResources(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if hasResources && !force {
		return web.JSON(map[string]any{"message": "Server has resources. Use ?force=true to delete all resources and the server, or delete resources manually first."}).WithStatus(400)
	}
	if server.IsCoolifyHost() {
		return web.JSON(map[string]any{"message": "Local server cannot be deleted."}).WithStatus(400)
	}

	if deleteFromProvider {
		providers := a03LinkedProviders(server)
		if len(providers) == 0 {
			return web.JSON(map[string]any{"message": "Server is not linked to a cloud provider."}).WithStatus(422)
		}
		for _, provider := range providers {
			exists, err := db.Table("cloud_provider_tokens").
				WhereEq("team_id", server.TeamID).
				WhereEq("provider", provider).
				Exists(r.Context())
			if err != nil {
				return web.Fail(err)
			}
			if !exists {
				return web.JSON(map[string]any{"message": fmt.Sprintf("No %s token found for this team. Add one before deleting the server from the cloud provider.", provider)}).WithStatus(422)
			}
		}
	}

	if (force || deleteFromProvider) && !a03HasDeployAbility(r) {
		return web.JSON(map[string]any{"message": "Missing required permissions: deploy. Deleting the resources or the cloud server needs a token with the deploy permission."}).WithStatus(403)
	}

	if removeSSHKey && !deleteFromProvider {
		if hasResources {
			return web.JSON(map[string]any{"message": "Delete the resources of the server first, then delete the server with remove_ssh_key."}).WithStatus(422)
		}
		// Removing the key runs task E-17's AuthorizedKeys action. Until it is
		// ported, the server stays, as a failed removal leaves it.
		return web.JSON(map[string]any{"message": "The SSH key was not removed from the server, so the server was not deleted: removing the authorized key is not ported yet."}).WithStatus(422)
	}

	// The containers of additional applications stay on their other servers,
	// unless the caller asked to remove the resources of this server.
	if _, err := db.Table("additional_destinations").WhereEq("server_id", server.ID).Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("detach the additional applications of server %d: %w", server.ID, err))
	}

	uuid, name, ip := server.UUID, server.Name, server.IP
	if _, err := model.Query[models.Server]().WhereEq("id", server.ID).Update(r.Context(), db.Values{"deleted_at": date.Now(r.Context())}); err != nil {
		return web.Fail(fmt.Errorf("delete server %d: %w", server.ID, err))
	}
	// DeleteServer removes the containers, the proxy, and the cloud server of
	// the queue; task E-26 ports it.

	audit.LogRequest(r, "api.server.deleted", map[string]any{
		"team_id":              teamID,
		"server_uuid":          uuid,
		"server_name":          name,
		"ip":                   ip,
		"force":                force,
		"delete_from_provider": deleteFromProvider,
		"remove_ssh_key":       removeSSHKey,
	}, "")

	return web.JSON(map[string]any{"message": "Server deleted."})
}

// Validate answers POST /api/v1/servers/{uuid}/validate.
func Validate(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	if !server.CanBeValidated() {
		return web.JSON(map[string]any{"message": "This server was transferred to another Coolify instance and cannot be revalidated here."}).WithStatus(422)
	}

	input, err := a03ObjectBody(r)
	if err != nil {
		input = map[string]any{}
	}
	errors := a03Errors{}
	a03ValidateBooleanField(errors, input, "install")
	if errors.any() {
		return errors.response()
	}

	install, _, _ := a03Boolean(input, "install")
	if install && !a03HasDeployAbility(r) {
		return web.JSON(map[string]any{"message": "Missing required permissions: deploy. Installing the server runs commands on it and starts the proxy, so it needs a token with the deploy permission."}).WithStatus(403)
	}

	// The SSH checks run in the ValidateServer and ValidateAndInstallServerJob
	// jobs, which task E-15 ports on the queue.
	audit.LogRequest(r, "api.server.validated", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
		"install":     install,
	}, "")

	message := "Validation started."
	if install {
		message = "Validation and installation started."
	}

	return web.JSON(map[string]any{"message": message}).WithStatus(201)
}

// ResetHostKey answers POST /api/v1/servers/{uuid}/host-key/reset.
func ResetHostKey(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	if !server.CanBeValidated() {
		return web.JSON(map[string]any{"message": "This server was transferred to another Coolify instance."}).WithStatus(422)
	}

	input, err := a03ObjectBody(r)
	if err != nil {
		input = map[string]any{}
	}
	errors := a03Errors{}
	a03ValidateSSHHostKey(errors, input)
	var hostKey *string
	if raw, present := input["ssh_host_key"]; present && raw != nil {
		if text, ok := raw.(string); ok && text != "" {
			hostKey = models.NormalizeSSHHostKeys(&text)
			if hostKey == nil {
				errors.add("ssh_host_key", "The SSH host key must contain public key lines (\"type base64\") or known_hosts lines.")
			}
		}
	}
	if errors.any() {
		return errors.response()
	}

	settings, err := a03SettingsOf(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	previous := models.SSHHostKeyFingerprints(settings.SSHHostKey)
	values := db.Values{
		"ssh_host_key":            hostKey,
		"ssh_host_key_pending":    nil,
		"ssh_host_key_source":     nil,
		"ssh_host_key_trusted_at": nil,
	}
	if hostKey != nil {
		values["ssh_host_key_source"] = "manual"
		values["ssh_host_key_trusted_at"] = date.Now(r.Context())
	}
	if err := models.F14Update(r.Context(), settings, values); err != nil {
		return web.Fail(fmt.Errorf("reset the host key of server %d: %w", server.ID, err))
	}
	// The mux file is removed and the connection is checked by
	// SshMultiplexingHelper and ServerConnectionCheckJob (task P-01/E-06).

	fingerprints := a03Strings(models.SSHHostKeyFingerprints(hostKey))
	audit.LogRequest(r, "api.server.ssh_host_key.reset", map[string]any{
		"team_id":               teamID,
		"server_uuid":           server.UUID,
		"server_name":           server.Name,
		"previous_fingerprints": previous,
		"fingerprints":          fingerprints,
	}, "")

	return web.JSON(map[string]any{
		"message":                   "Host key reset.",
		"ssh_host_key_fingerprints": fingerprints,
	})
}

// a03TeamID returns the team of the API token.
func a03TeamID(r *web.Request) (int64, bool) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, false
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, false
	}

	return teamID, true
}

// a03HasDeployAbility reports whether the token may start work on a server.
func a03HasDeployAbility(r *web.Request) bool {
	token := middleware.CurrentAPIToken(r.Context())

	return token != nil && (token.Can("deploy") || token.Can("root"))
}

// a03Authorize checks the server policy: only an admin of the team may create,
// update, or delete a server, and a member of the team may view one.
func a03Authorize(r *web.Request, teamID int64, create bool) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a03InvalidToken()
	}
	if create {
		if response := a03RequireTeamAdmin(r, teamID); response != nil {
			return response
		}

		return nil
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if role == "" {
		return a03Forbidden()
	}
	if r.Method != "GET" {
		return a03RequireTeamAdmin(r, teamID)
	}

	return nil
}

// a03RequireTeamAdmin answers 403 unless the user is an admin or owner of the
// team, as ServerPolicy::create, update, and delete do.
func a03RequireTeamAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a03InvalidToken()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a03Forbidden()
	}

	return nil
}

// a03EnsureServerCapacity enforces the plan server limit of Coolify Cloud. A
// self-hosted instance has no limit.
func a03EnsureServerCapacity(ctx context.Context, teamID int64) *web.Response {
	if a03SelfHosted() {
		return nil
	}

	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		return web.Fail(err)
	}
	limit := int64(2)
	if team.CustomServerLimit != nil {
		limit = int64(*team.CustomServerLimit)
	}
	count, err := db.Table("servers").WhereEq("team_id", teamID).WhereNull("deleted_at").Count(ctx)
	if err != nil {
		return web.Fail(err)
	}
	if int64(count) >= limit {
		return web.JSON(map[string]any{"message": "Server limit reached for your subscription."}).WithStatus(400)
	}

	return nil
}

// a03SelfHosted reports whether this instance is self-hosted, which has no
// plan limits. SELF_HOSTED defaults to true, as config/constants.php does.
func a03SelfHosted() bool {
	value, found := os.LookupEnv("SELF_HOSTED")
	if !found || strings.TrimSpace(value) == "" {
		return true
	}

	return a03LooseBool(value, true)
}

// a03SettingsOf loads the settings row of a server.
func a03SettingsOf(ctx context.Context, serverID int64) (*models.ServerSetting, error) {
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", serverID, err)
	}

	return &settings, nil
}

// a03CreateServerSettings writes the settings row a new server needs.
func a03CreateServerSettings(ctx context.Context, server *models.Server, role models.ServerRole) error {
	settings := models.ServerSetting{
		ServerID:      server.ID,
		ServerRole:    &role,
		IsBuildServer: role == models.ServerRoleBuild,
	}
	if err := model.Create(ctx, &settings); err != nil {
		return fmt.Errorf("create the settings of server %d: %w", server.ID, err)
	}

	return nil
}

// a03CreateServerDefaults writes the destination and the server variables that
// the PHP model creates with every server.
func a03CreateServerDefaults(ctx context.Context, server *models.Server) error {
	docker := models.StandaloneDocker{Name: "coolify", Network: "coolify", ServerID: server.ID}
	if err := model.Create(ctx, &docker); err != nil {
		return fmt.Errorf("create the destination of server %d: %w", server.ID, err)
	}

	for _, variable := range []struct{ key, value string }{
		{"COOLIFY_SERVER_UUID", server.UUID},
		{"COOLIFY_SERVER_NAME", server.Name},
	} {
		serverID := server.ID
		entry := models.SharedEnvironmentVariable{
			Key:       variable.key,
			Value:     crypt.Encrypted[string]{Value: variable.value},
			Type:      "server",
			ServerID:  &serverID,
			TeamID:    server.TeamID,
			IsLiteral: true,
		}
		if err := model.Create(ctx, &entry); err != nil {
			return fmt.Errorf("create variable %s of server %d: %w", variable.key, server.ID, err)
		}
	}

	return nil
}

// a03ApplySSHHostKey stores the key a create request pinned, if it is valid.
func a03ApplySSHHostKey(ctx context.Context, server *models.Server, raw any) error {
	text, ok := raw.(string)
	if !ok || text == "" {
		return nil
	}
	key := models.NormalizeSSHHostKeys(&text)
	if key == nil {
		return nil
	}
	settings, err := a03SettingsOf(ctx, server.ID)
	if err != nil {
		return err
	}
	if err := models.F14Update(ctx, settings, db.Values{
		"ssh_host_key":            key,
		"ssh_host_key_source":     "manual",
		"ssh_host_key_trusted_at": date.Now(ctx),
	}); err != nil {
		return fmt.Errorf("store the host key of server %d: %w", server.ID, err)
	}

	return nil
}

// a03UpdateAdvancedSettings writes the numeric and schedule settings a PATCH
// sends.
func a03UpdateAdvancedSettings(ctx context.Context, settings *models.ServerSetting, input map[string]any) error {
	integers := []string{
		"concurrent_builds",
		"dynamic_timeout",
		"deployment_queue_limit",
		"server_disk_usage_notification_threshold",
		"server_disk_usage_notification_interval_hours",
		"connection_timeout",
		"backup_compression_cpu_percentage",
	}
	values := db.Values{}
	for _, field := range integers {
		if value, isInt, present := a03Int(input, field); present && isInt {
			values[field] = int32(value)
		}
	}
	for _, field := range []string{"server_disk_usage_check_frequency", "server_timezone"} {
		if value, _, filled := a03String(input, field); filled {
			values[field] = value
		}
	}
	if len(values) == 0 {
		return nil
	}
	if err := models.F14Update(ctx, settings, values); err != nil {
		return fmt.Errorf("update the settings of server %d: %w", settings.ServerID, err)
	}

	return nil
}

// a03LegacyRoleConflict rejects a request where the deprecated
// is_build_server flag disagrees with server_role.
func a03LegacyRoleConflict(input map[string]any) *web.Response {
	buildOnly, _, hasBuild := a03Boolean(input, "is_build_server")
	role, _, hasRole := a03String(input, "server_role")
	if !hasBuild || !hasRole {
		return nil
	}
	if buildOnly == (role == string(models.ServerRoleBuild)) {
		return nil
	}

	return a03Errors{"is_build_server": {"is_build_server is deprecated and conflicts with server_role. Send only server_role."}}.response()
}

// a03ServerRoleOf returns the role a request sets, and nil when it changes no
// role. current is the server being updated, or nil on create.
func a03ServerRoleOf(input map[string]any, current *models.Server) (*models.ServerRole, *web.Response) {
	var role models.ServerRole
	switch {
	case a03Filled(input, "server_role"):
		value, _, _ := a03String(input, "server_role")
		role = models.ServerRole(value)
	case a03Filled(input, "is_build_server"):
		build, _, _ := a03Boolean(input, "is_build_server")
		switch {
		case build:
			role = models.ServerRoleBuild
		case current == nil || current.IsBuildServer():
			// A legacy false turns a build-only server back into a regular
			// one, and a new server is a regular one.
			role = models.ServerRoleBoth
		default:
			return nil, nil
		}
	default:
		if current != nil {
			return nil, nil
		}
		role = models.ServerRoleBoth
	}

	return &role, nil
}

// a03Filled reports whether a field is present and not empty, as Laravel's
// filled() does.
func a03Filled(input map[string]any, field string) bool {
	raw, present := input[field]
	if !present || raw == nil {
		return false
	}
	if text, ok := raw.(string); ok {
		return text != ""
	}

	return true
}

// a03TransferredConnectionChanges lists the connection fields of a transferred
// server that a request tries to change.
func a03TransferredConnectionChanges(ctx context.Context, input map[string]any, server *models.Server) a03Errors {
	errors := a03Errors{}
	if value, _, filled := a03String(input, "ip"); filled && models.NormalizeServerIP(value) != models.NormalizeServerIP(server.IP) {
		errors.add("ip", "This field cannot be changed on a transferred server.")
	}
	if value, _, filled := a03String(input, "user"); filled && value != server.User {
		errors.add("user", "This field cannot be changed on a transferred server.")
	}
	if value, isInt, present := a03Int(input, "port"); present && isInt && int32(value) != server.Port {
		errors.add("port", "This field cannot be changed on a transferred server.")
	}
	if value, _, filled := a03String(input, "private_key_uuid"); filled {
		key, err := a03PrivateKeyByUUID(ctx, server.TeamID, value)
		if err == nil && (key == nil || key.ID != server.PrivateKeyID) {
			errors.add("private_key_uuid", "This field cannot be changed on a transferred server.")
		}
	}

	return errors
}

// a03LinkedProviders lists the cloud providers a server was created by.
func a03LinkedProviders(server *models.Server) []string {
	providers := make([]string, 0, 3)
	if server.HetznerServerID != nil {
		providers = append(providers, "hetzner")
	}
	if server.VultrInstanceID != nil {
		providers = append(providers, "vultr")
	}
	if server.DigitaloceanDropletID != nil {
		providers = append(providers, "digitalocean")
	}

	return providers
}

// a03DeleteArchive deletes the archive of a server that another instance
// manages, without touching the host or its cloud server. The DNS records and
// the resources of the archive are cleaned by task E-20/E-26.
func a03DeleteArchive(ctx context.Context, server *models.Server) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Table("additional_destinations").WhereEq("server_id", server.ID).Delete(ctx); err != nil {
			return fmt.Errorf("detach the additional applications of server %d: %w", server.ID, err)
		}
		for _, table := range []string{
			"standalone_dockers",
			"swarm_dockers",
			"github_runner_configs",
			"github_runner_executions",
			"server_settings",
			"ssl_certificates",
		} {
			if _, err := db.Table(table).WhereEq("server_id", server.ID).Delete(ctx); err != nil {
				return fmt.Errorf("delete %s of server %d: %w", table, server.ID, err)
			}
		}
		if _, err := db.Table("notification_throttles").
			WhereEq("notifiable_type", "App\\Models\\Server").
			WhereEq("notifiable_id", server.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("delete the notification throttles of server %d: %w", server.ID, err)
		}
		if _, err := db.Table("image_scan_policies").
			WhereEq("scope_type", "App\\Models\\Server").
			WhereEq("scope_id", server.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("delete the image scan policies of server %d: %w", server.ID, err)
		}
		if _, err := db.Table("servers").WhereEq("id", server.ID).Delete(ctx); err != nil {
			return fmt.Errorf("delete the archive of server %d: %w", server.ID, err)
		}

		return nil
	})
}

// a03UnreachableNotificationSent reports whether the unreachable notification
// was already sent for the server.
func a03UnreachableNotificationSent(ctx context.Context, server *models.Server) (bool, error) {
	return models.NotificationWasSent(ctx, "App\\Models\\Server", server.ID, "App\\Notifications\\Server\\Unreachable")
}

// a03LooseBool reads a query flag as filter_var FILTER_VALIDATE_BOOLEAN does:
// a value it cannot read is false.
func a03LooseBool(value string, fallback bool) bool {
	if value == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no", "":
		return false
	}

	return false
}

// a03StrictBool reads a query flag as FILTER_VALIDATE_BOOLEAN with
// FILTER_NULL_ON_FAILURE does, and reports false when it cannot read it.
func a03StrictBool(value string, fallback bool) (bool, bool) {
	if value == "" {
		return fallback, true
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no", "":
		return false, true
	}

	return false, false
}

// a03InvalidToken is the body PHP sends when the token has no team of its
// owner.
func a03InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(400)
}

// a03ServerNotFound is the body PHP sends for a server of another team.
func a03ServerNotFound() *web.Response {
	return web.JSON(map[string]any{"message": "Server not found."}).WithStatus(404)
}

// a03Forbidden is Laravel's body for a policy denial.
func a03Forbidden() *web.Response {
	return web.JSON(map[string]any{"message": "This action is unauthorized."}).WithStatus(403)
}
