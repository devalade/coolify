package servertransfer

import (
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// exportPrivateKey is the payload of one SSH key, with its material in
// plaintext.
func (x *e20bExport) exportPrivateKey(key models.PrivateKey) map[string]any {
	material := ""
	if key.PrivateKey != nil {
		material = key.PrivateKey.Value
	}

	return map[string]any{
		"uuid":           key.UUID,
		"name":           key.Name,
		"description":    key.Description,
		"private_key":    material,
		"is_git_related": key.IsGitRelated,
		"fingerprint":    key.Fingerprint,
	}
}

// exportServer is the payload of the server row and its settings.
func (x *e20bExport) exportServer() map[string]any {
	settings := e20bAttributes(reflect.ValueOf(x.server.Settings), func(column string) bool {
		return !e20bSkipServerSettings[column]
	})
	if x.server.Settings != nil {
		settings["cloudflare_tunnel_integration_token_uuid"] = x.tunnelTokenUUID()
	}

	role := ""
	if x.server.Settings != nil {
		role = string(x.server.Settings.EffectiveServerRole())
	}
	port := x.server.Port
	if port == 0 {
		port = 22
	}
	proxy := any([]any{})
	if x.server.Proxy != nil && len(x.server.Proxy.V) > 0 {
		proxy = e20bValue(reflect.ValueOf(x.server.Proxy))
	}

	var cloudProviderUUID any
	if x.server.CloudProviderTokenID != nil {
		token, err := e20bFirst(x.ctx, model.Query[models.CloudProviderToken]().WhereEq("id", *x.server.CloudProviderTokenID))
		if err == nil && token != nil {
			cloudProviderUUID = token.UUID
		}
	}

	return map[string]any{
		"uuid":                         x.server.UUID,
		"name":                         x.server.Name,
		"description":                  x.server.Description,
		"ip":                           x.server.IP,
		"port":                         port,
		"user":                         x.server.User,
		"proxy":                        proxy,
		"server_role":                  role,
		"is_build_server":              x.server.IsBuildServer(),
		"cloud_provider_token_uuid":    cloudProviderUUID,
		"hetzner_server_id":            x.server.HetznerServerID,
		"vultr_instance_id":            x.server.VultrInstanceID,
		"digitalocean_droplet_id":      x.server.DigitaloceanDropletID,
		"hostinger_virtual_machine_id": x.server.HostingerVirtualMachineID,
		"proxy_error_page":             x.server.ProxyErrorPage,
		"swarm_cluster":                x.server.SwarmCluster,
		"settings":                     settings,
	}
}

// tunnelTokenUUID returns the uuid of the Cloudflare tunnel token, or nil.
func (x *e20bExport) tunnelTokenUUID() any {
	if x.server.Settings == nil || x.server.Settings.CloudflareTunnelIntegrationTokenID == nil {
		return nil
	}
	token, err := e20bFirst(x.ctx, model.Query[models.IntegrationToken]().WhereEq("id", *x.server.Settings.CloudflareTunnelIntegrationTokenID))
	if err != nil || token == nil {
		return nil
	}

	return token.UUID
}

// exportRunnerConfig is the payload of the GitHub runner config, or nil.
func (x *e20bExport) exportRunnerConfig() any {
	if x.runner == nil {
		return nil
	}
	runner := x.runner
	labels := e20bStringList(runner.Labels.V)
	isEnabled := runner.IsEnabled != nil && *runner.IsEnabled
	var dockerMode any
	if runner.DockerMode != "" {
		dockerMode = string(runner.DockerMode)
	}
	var githubAppUUID any
	if runner.GithubApp != nil {
		githubAppUUID = runner.GithubApp.UUID
	}

	return map[string]any{
		"uuid":                  runner.UUID,
		"github_app_uuid":       githubAppUUID,
		"labels":                labels,
		"is_enabled":            isEnabled,
		"is_dedicated":          runner.IsDedicated,
		"allow_pull_requests":   runner.AllowPullRequests,
		"max_runners":           runner.MaxRunners,
		"docker_mode":           dockerMode,
		"runner_image":          runner.RunnerImage,
		"cpu_limit":             runner.CPULimit,
		"memory_limit":          runner.MemoryLimit,
		"capacity_wait_timeout": runner.CapacityWaitTimeout,
		"idle_timeout":          runner.IdleTimeout,
		"job_timeout":           runner.JobTimeout,
	}
}

// exportGithubApp is the payload of a GitHub App. A team App is never
// system-wide, whatever the source row says.
func (x *e20bExport) exportGithubApp(app models.GithubApp) map[string]any {
	var clientSecret, webhookSecret any
	if app.ClientSecret != nil {
		clientSecret = app.ClientSecret.Value
	}
	if app.WebhookSecret != nil {
		webhookSecret = app.WebhookSecret.Value
	}
	var privateKeyUUID any
	if app.PrivateKeyID != nil {
		key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("id", *app.PrivateKeyID))
		if err == nil && key != nil {
			privateKeyUUID = key.UUID
		}
	}
	var webhookEvents any = []any{}
	if app.WebhookEvents != nil {
		webhookEvents = e20bStringList(app.WebhookEvents.V)
	}

	return map[string]any{
		"uuid":                             app.UUID,
		"name":                             app.Name,
		"organization":                     app.Organization,
		"api_url":                          app.APIURL,
		"html_url":                         app.HTMLURL,
		"custom_user":                      app.CustomUser,
		"custom_port":                      app.CustomPort,
		"app_id":                           app.AppID,
		"installation_id":                  app.InstallationID,
		"installation_account":             app.InstallationAccount,
		"client_id":                        app.ClientID,
		"client_secret":                    clientSecret,
		"webhook_secret":                   webhookSecret,
		"is_system_wide":                   false,
		"is_public":                        app.IsPublic,
		"contents":                         app.Contents,
		"metadata":                         app.Metadata,
		"pull_requests":                    app.PullRequests,
		"deployments":                      app.Deployments,
		"administration":                   app.Administration,
		"organization_self_hosted_runners": app.OrganizationSelfHostedRunners,
		"actions":                          app.Actions,
		"webhook_events":                   webhookEvents,
		"runner_group_id":                  app.RunnerGroupID,
		"private_key_uuid":                 privateKeyUUID,
		"webhook_url_hint":                 "/webhooks/source/github/events",
	}
}

// exportGitlabApp is the payload of a GitLab App.
func (x *e20bExport) exportGitlabApp(app models.GitlabApp) map[string]any {
	var appSecret, clientSecret, accessToken, refreshToken, webhookToken any
	if app.AppSecret != nil {
		appSecret = app.AppSecret.Value
	}
	if app.ClientSecret != nil {
		clientSecret = app.ClientSecret.Value
	}
	if app.AccessToken != nil {
		accessToken = app.AccessToken.Value
	}
	if app.RefreshToken != nil {
		refreshToken = app.RefreshToken.Value
	}
	webhookToken = app.WebhookTokenRaw
	var privateKeyUUID any
	if app.PrivateKeyID != nil {
		key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("id", *app.PrivateKeyID))
		if err == nil && key != nil {
			privateKeyUUID = key.UUID
		}
	}

	return map[string]any{
		"uuid":             app.UUID,
		"name":             app.Name,
		"organization":     app.Organization,
		"api_url":          app.APIURL,
		"html_url":         app.HTMLURL,
		"custom_port":      app.CustomPort,
		"custom_user":      app.CustomUser,
		"is_system_wide":   false,
		"is_public":        app.IsPublic,
		"app_id":           app.AppID,
		"app_secret":       appSecret,
		"oauth_id":         app.OauthID,
		"client_id":        app.ClientID,
		"client_secret":    clientSecret,
		"access_token":     accessToken,
		"refresh_token":    refreshToken,
		"expires_at":       app.ExpiresAt,
		"redirect_uri":     app.RedirectURI,
		"group_name":       app.GroupName,
		"public_key":       app.PublicKey,
		"webhook_token":    webhookToken,
		"deploy_key_id":    app.DeployKeyID,
		"private_key_uuid": privateKeyUUID,
		"webhook_url_hint": "/webhooks/source/gitlab/events",
	}
}

// exportGiteaApp is the payload of a Gitea App.
func (x *e20bExport) exportGiteaApp(app models.GiteaApp) map[string]any {
	var clientSecret, accessToken, refreshToken, webhookSecret any
	if app.ClientSecret != nil {
		clientSecret = app.ClientSecret.Value
	}
	if app.AccessToken != nil {
		accessToken = app.AccessToken.Value
	}
	if app.RefreshToken != nil {
		refreshToken = app.RefreshToken.Value
	}
	if app.WebhookSecret != nil {
		webhookSecret = app.WebhookSecret.Value
	}
	var privateKeyUUID any
	if app.PrivateKeyID != nil {
		key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("id", *app.PrivateKeyID))
		if err == nil && key != nil {
			privateKeyUUID = key.UUID
		}
	}

	return map[string]any{
		"uuid":             app.UUID,
		"name":             app.Name,
		"organization":     app.Organization,
		"api_url":          app.APIURL,
		"html_url":         app.HTMLURL,
		"custom_port":      app.CustomPort,
		"custom_user":      app.CustomUser,
		"is_system_wide":   false,
		"is_public":        app.IsPublic,
		"client_id":        app.ClientID,
		"client_secret":    clientSecret,
		"access_token":     accessToken,
		"refresh_token":    refreshToken,
		"expires_at":       app.ExpiresAt,
		"redirect_uri":     app.RedirectURI,
		"webhook_secret":   webhookSecret,
		"private_key_uuid": privateKeyUUID,
		"webhook_url_hint": "/webhooks/source/gitea/events",
	}
}

// exportS3Storage is the payload of a backup storage.
func (x *e20bExport) exportS3Storage(storage models.S3Storage) map[string]any {
	var privateKeyUUID any
	if storage.PrivateKeyID != nil {
		key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("id", *storage.PrivateKeyID))
		if err == nil && key != nil {
			privateKeyUUID = key.UUID
		}
	}

	return map[string]any{
		"uuid":                    storage.UUID,
		"type":                    string(storage.StorageType()),
		"name":                    storage.Name,
		"description":             storage.Description,
		"region":                  storage.Region,
		"key":                     storage.Key.Value,
		"secret":                  storage.Secret.Value,
		"bucket":                  storage.Bucket,
		"endpoint":                storage.Endpoint,
		"use_path_style_endpoint": storage.UsePathStyleEndpoint,
		"private_key_uuid":        privateKeyUUID,
		"sftp_host_key":           storage.SftpHostKey,
		"skip_tls_verification":   storage.SkipTLSVerification,
		"is_usable":               storage.IsUsable,
	}
}

// exportCloudProviderToken is the payload of a cloud provider token.
func (x *e20bExport) exportCloudProviderToken(token models.CloudProviderToken) map[string]any {
	return map[string]any{
		"uuid":        token.UUID,
		"provider":    token.Provider,
		"token":       token.Token.Value,
		"name":        token.Name,
		"description": token.Description,
	}
}

// exportIntegrationToken is the payload of an integration token, with its
// token in plaintext like the other credentials.
func (x *e20bExport) exportIntegrationToken(token models.IntegrationToken) map[string]any {
	var metadata any
	if token.Metadata != nil {
		metadata = e20bValue(reflect.ValueOf(token.Metadata))
	}

	return map[string]any{
		"uuid":         token.UUID,
		"provider":     token.Provider,
		"name":         token.Name,
		"token":        token.Token.Value,
		"capabilities": e20bStringList(token.Capabilities.V),
		"metadata":     metadata,
	}
}

// exportDnsZones is the payload of the zones that the exported DNS records
// use.
func (x *e20bExport) exportDnsZones() []any {
	out := []any{}
	seen := map[int64]bool{}
	for _, record := range x.managedDNS.records {
		if record.Zone == nil || seen[record.Zone.ID] {
			continue
		}
		seen[record.Zone.ID] = true
		zone := record.Zone
		var tokenUUID any
		if zone.IntegrationToken != nil {
			tokenUUID = zone.IntegrationToken.UUID
		}
		out = append(out, map[string]any{
			"uuid":                   zone.UUID,
			"integration_token_uuid": tokenUUID,
			"provider_zone_id":       zone.ProviderZoneID,
			"name":                   zone.Name,
			"account_id":             zone.AccountID,
			"account_name":           zone.AccountName,
		})
	}

	return out
}

// exportManagedDnsRecords is the payload of the managed DNS records, with the
// ownership comment that proves this instance created them.
func (x *e20bExport) exportManagedDnsRecords() []any {
	out := make([]any, 0, len(x.managedDNS.records))
	for _, record := range x.managedDNS.records {
		var tokenUUID, zoneUUID any
		if record.IntegrationToken != nil {
			tokenUUID = record.IntegrationToken.UUID
		}
		if record.Zone != nil {
			zoneUUID = record.Zone.UUID
		}
		references := []any{}
		for _, reference := range record.References {
			ref := x.managedDNS.resourceKey[reference.ResourceType+":"+itoa64(reference.ResourceID)]
			if ref == nil {
				continue
			}
			references = append(references, map[string]any{"kind": ref.kind, "uuid": ref.uuid})
		}
		out = append(out, map[string]any{
			"uuid":                   record.UUID,
			"integration_token_uuid": tokenUUID,
			"dns_provider_zone_uuid": zoneUUID,
			"provider_record_id":     record.ProviderRecordID,
			"type":                   record.Type,
			"name":                   record.Name,
			"content":                record.Content,
			"owned":                  record.Owned,
			"ownership_comment":      record.OwnershipComment(x.exporter.Options.InstanceID),
			"references":             references,
		})
	}

	return out
}

// serverSharedEnvVars is the server-scope shared environment of the bundle.
func (x *e20bExport) serverSharedEnvVars() ([]map[string]any, error) {
	variables, err := e20bList(x.ctx, model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", "server").
		WhereEq("server_id", x.server.ID).
		OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load the shared variables of server %d: %w", x.server.ID, err)
	}

	return x.exportSharedEnvVars(variables), nil
}

// exportSharedEnvVars renders shared variables, skipping the automatic
// COOLIFY_SERVER_* values that a new server row makes again.
func (x *e20bExport) exportSharedEnvVars(variables []models.SharedEnvironmentVariable) []map[string]any {
	out := make([]map[string]any, 0, len(variables))
	for _, variable := range variables {
		if variable.Key == "COOLIFY_SERVER_UUID" || variable.Key == "COOLIFY_SERVER_NAME" {
			continue
		}
		out = append(out, map[string]any{
			"key":           variable.Key,
			"value":         variable.Value.Value,
			"is_multiline":  variable.IsMultiline,
			"is_literal":    variable.IsLiteral,
			"is_shown_once": variable.IsShownOnce,
			"comment":       variable.Comment,
		})
	}

	return out
}

// referencedTeamSharedEnvVars selects the team variables that an exported value
// references as {{team.KEY}}.
func (x *e20bExport) referencedTeamSharedEnvVars(serverVariables []map[string]any, projects []any) ([]map[string]any, error) {
	values := []string{}
	for _, variable := range serverVariables {
		if text, ok := variable["value"].(string); ok {
			values = append(values, text)
		}
	}
	for _, segments := range [][]string{
		{"*", "shared_environment_variables", "*", "value"},
		{"*", "environments", "*", "shared_environment_variables", "*", "value"},
		{"*", "environments", "*", "applications", "*", "environment_variables", "*", "value"},
		{"*", "environments", "*", "applications", "*", "environment_variables_preview", "*", "value"},
		{"*", "environments", "*", "databases", "*", "environment_variables", "*", "value"},
		{"*", "environments", "*", "services", "*", "environment_variables", "*", "value"},
		{"*", "environments", "*", "services", "*", "applications", "*", "environment_variables", "*", "value"},
	} {
		for _, value := range e20bPluck(projects, segments) {
			if text, ok := value.(string); ok {
				values = append(values, text)
			}
		}
	}

	keys := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		for _, match := range e20bTeamReferencePattern.FindAllStringSubmatch(value, -1) {
			if !seen[match[1]] {
				seen[match[1]] = true
				keys = append(keys, match[1])
			}
		}
	}
	if len(keys) == 0 {
		return []map[string]any{}, nil
	}

	variables, err := e20bList(x.ctx, model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", "team").
		WhereEq("team_id", x.server.TeamID).
		WhereIn("key", keys).
		OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load the team variables: %w", err)
	}

	return x.exportSharedEnvVars(variables), nil
}

// e20bPluck reads every value at a path of wildcard segments, like
// data_get($value, '*.environments.*').
func e20bPluck(value any, segments []string) []any {
	if len(segments) == 0 {
		return []any{value}
	}
	segment := segments[0]
	if segment == "*" {
		out := []any{}
		switch typed := value.(type) {
		case []any:
			for _, item := range typed {
				out = append(out, e20bPluck(item, segments[1:])...)
			}
		case []map[string]any:
			for _, item := range typed {
				out = append(out, e20bPluck(item, segments[1:])...)
			}
		}

		return out
	}
	switch typed := value.(type) {
	case map[string]any:
		next, present := typed[segment]
		if !present {
			return nil
		}

		return e20bPluck(next, segments[1:])
	}

	return nil
}

// buildWarnings is the list of manual checks that the bundle shows.
func (x *e20bExport) buildWarnings() ([]string, error) {
	warnings := []string{}

	for _, key := range x.dependency.privateKeys {
		if key.PrivateKey == nil || key.PrivateKey.Value == "" {
			continue
		}
		if message := models.PrivateKeyValidationError(key.PrivateKey.Value, true); message != "" {
			warnings = append(warnings, "SSH key "+key.Name+": "+message+" The key moves unchanged. Rotate it to an Ed25519 key after the transfer.")
		}
	}

	for _, provider := range []struct {
		morph string
		label string
		check func(int64) (bool, error)
	}{
		{models.GithubAppMorphName, "GitHub", func(id int64) (bool, error) {
			app, err := e20bFirst(x.ctx, model.Query[models.GithubApp]().WhereEq("id", id))

			return app != nil && app.IsSystemWide, err
		}},
		{models.GitlabAppMorphName, "GitLab", func(id int64) (bool, error) {
			app, err := e20bFirst(x.ctx, model.Query[models.GitlabApp]().WhereEq("id", id))

			return app != nil && app.IsSystemWide, err
		}},
		{models.GiteaAppMorphName, "Gitea", func(id int64) (bool, error) {
			app, err := e20bFirst(x.ctx, model.Query[models.GiteaApp]().WhereEq("id", id))

			return app != nil && app.IsSystemWide, err
		}},
	} {
		used := false
		for _, application := range x.applications {
			if application.SourceType == nil || *application.SourceType != provider.morph || application.SourceID == nil {
				continue
			}
			systemWide, err := provider.check(*application.SourceID)
			if err != nil {
				return nil, err
			}
			if systemWide {
				used = true

				break
			}
		}
		if used {
			warnings = append(warnings, "Some applications use a system-wide "+provider.label+
				" App, which is not exported. On import, Coolify will re-link to a matching system-wide "+provider.label+
				" App on the target instance (by UUID) if one exists.")
		}
	}

	applicationIDs := make([]int64, 0, len(x.applications))
	for _, application := range x.applications {
		applicationIDs = append(applicationIDs, application.ID)
	}
	activePreviews := false
	if len(applicationIDs) > 0 {
		var err error
		activePreviews, err = db.Table("application_deployment_queues").
			WhereIn("application_id", e20bNumberStrings(applicationIDs)).
			Where("pull_request_id", "!=", 0).
			WhereNotNull("github_deployment_id").
			WhereGroup(func(q *db.Query) *db.Query {
				return q.WhereNull("github_deployment_state").OrWhere("github_deployment_state", "!=", "inactive")
			}).
			Exists(x.ctx)
		if err != nil {
			return nil, fmt.Errorf("check the preview deployments of the applications: %w", err)
		}
	}
	if activePreviews {
		warnings = append(warnings, "Deployment history is not transferred, so the target instance cannot mark the GitHub Deployments of current preview deployments as inactive when their pull requests close. Mark them as inactive on GitHub, or redeploy the previews on the target instance.")
	}

	if len(x.dependency.s3Storages) > 0 {
		warnings = append(warnings, "S3 storage credentials were exported. Confirm endpoint access from the target instance and that bucket policies still apply.")
	}

	return warnings, nil
}

// postTransferChecklist is the list of manual steps after the transfer.
// {target_url} stands for the URL of the target instance.
func (x *e20bExport) postTransferChecklist() []string {
	steps := []string{}

	manualWebhookApps := []string{}
	for _, application := range x.applications {
		if application.BuildPack == models.BuildPackDockerImage || application.GitRepository == "" {
			continue
		}
		publicSource := true
		if application.SourceType != nil && application.SourceID != nil {
			switch *application.SourceType {
			case models.GithubAppMorphName:
				app, err := e20bFirst(x.ctx, model.Query[models.GithubApp]().WhereEq("id", *application.SourceID))
				publicSource = err != nil || app == nil || app.IsPublic
			case models.GitlabAppMorphName:
				app, err := e20bFirst(x.ctx, model.Query[models.GitlabApp]().WhereEq("id", *application.SourceID))
				publicSource = err != nil || app == nil || app.IsPublic
			case models.GiteaAppMorphName:
				app, err := e20bFirst(x.ctx, model.Query[models.GiteaApp]().WhereEq("id", *application.SourceID))
				publicSource = err != nil || app == nil || app.IsPublic
			}
		}
		if publicSource {
			manualWebhookApps = append(manualWebhookApps, application.Name)
		}
	}
	if len(manualWebhookApps) > 0 {
		steps = append(steps, "If a repository of these applications has a manual webhook to Coolify, change its URL to the target: "+
			strings.Join(manualWebhookApps, ", ")+". Use {target_url}/webhooks/source/github/events/manual, "+
			"{target_url}/webhooks/source/gitlab/events/manual, {target_url}/webhooks/source/bitbucket/events/manual, "+
			"or {target_url}/webhooks/source/gitea/events/manual.")
	}
	for _, app := range x.dependency.githubApps {
		steps = append(steps, "On GitHub, open the settings of GitHub App "+app.Name+". Set the Webhook URL to {target_url}/webhooks/source/github/events, "+
			"the Setup URL to {target_url}/webhooks/source/github/install, and the Callback URL to {target_url}/login/github/app.")
	}
	for _, app := range x.dependency.gitlabApps {
		steps = append(steps, "In GitLab, open Settings > Webhooks of every project that uses GitLab App "+app.Name+", and set the webhook URL to {target_url}/webhooks/source/gitlab/events.")
	}
	for _, app := range x.dependency.giteaApps {
		steps = append(steps, "In Gitea, open the OAuth2 application of Gitea App "+app.Name+" and set the redirect URI to {target_url}/webhooks/source/gitea/redirect. "+
			"Then set the webhook URL of every repository that uses it to {target_url}/webhooks/source/gitea/events.")
	}
	if x.runner != nil {
		steps = append(steps, "After the GitHub App sends webhooks to {target_url}, open this server there, check the runner requirements, and enable GitHub runners. "+
			"Enabling them stops runners that another Coolify instance started on this server.")
	}
	steps = append(steps, "This instance keeps a copy of the SSH key of the server. On {target_url}, open the SSH key of the server in Security > Private Keys "+
		"and use Rotate key. It moves the server to a new key and removes the old public key from ~/.ssh/authorized_keys on the server.")

	return steps
}

// projectPayloads exports every project of the server.
func (x *e20bExport) projectPayloads() ([]any, error) {
	out := make([]any, 0, len(x.projects))
	for _, project := range x.projects {
		payload, err := x.exportProject(project)
		if err != nil {
			return nil, err
		}
		out = append(out, payload)
	}

	return out, nil
}

// exportProject is the payload of one project, with only the environments and
// resources of this server.
func (x *e20bExport) exportProject(project models.Project) (map[string]any, error) {
	environmentIDs := map[int64]bool{}
	for _, application := range x.applications {
		environmentIDs[application.EnvironmentID] = true
	}
	for _, database := range x.databases {
		environmentIDs[database.EnvironmentID] = true
	}
	for _, service := range x.services {
		environmentIDs[service.EnvironmentID] = true
	}
	ids := make([]int64, 0, len(environmentIDs))
	for id := range environmentIDs {
		ids = append(ids, id)
	}

	environments, err := e20bList(x.ctx, model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereIn("id", ids).
		OrderBy("name"))
	if err != nil {
		return nil, fmt.Errorf("load the environments of project %d: %w", project.ID, err)
	}

	projectVariables, err := e20bList(x.ctx, model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", "project").
		WhereEq("project_id", project.ID).
		OrderBy("id"))
	if err != nil {
		return nil, err
	}

	environmentPayloads := make([]any, 0, len(environments))
	for _, environment := range environments {
		payload, err := x.exportEnvironment(project, environment)
		if err != nil {
			return nil, err
		}
		environmentPayloads = append(environmentPayloads, payload)
	}

	return map[string]any{
		"uuid":                         project.UUID,
		"name":                         project.Name,
		"description":                  project.Description,
		"icon":                         x.exportProjectIcon(project),
		"shared_environment_variables": x.exportSharedEnvVars(projectVariables),
		"environments":                 environmentPayloads,
	}, nil
}

// exportEnvironment is the payload of one environment of the server.
func (x *e20bExport) exportEnvironment(project models.Project, environment models.Environment) (map[string]any, error) {
	applications := []models.Application{}
	applicationUUIDs := []string{}
	for _, application := range x.applications {
		if application.EnvironmentID == environment.ID {
			applications = append(applications, application)
			applicationUUIDs = append(applicationUUIDs, application.UUID)
		}
	}
	databases := []e20bDatabase{}
	databaseUUIDs := []string{}
	for _, database := range x.databases {
		if database.EnvironmentID == environment.ID {
			databases = append(databases, database)
			databaseUUIDs = append(databaseUUIDs, database.UUID)
		}
	}
	services := []models.Service{}
	serviceUUIDs := []string{}
	for _, service := range x.services {
		if service.EnvironmentID == environment.ID {
			services = append(services, service)
			serviceUUIDs = append(serviceUUIDs, service.UUID)
		}
	}

	positions := any([]any{})
	if environment.CanvasPositions != nil {
		all, _ := environment.CanvasPositions.V.(map[string]any)
		only := map[string]any{}
		for _, uuid := range append(append(applicationUUIDs, databaseUUIDs...), serviceUUIDs...) {
			if value, present := all[uuid]; present {
				only[uuid] = value
			}
		}
		if len(only) > 0 {
			positions = only
		}
	}

	environmentVariables, err := e20bList(x.ctx, model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", "environment").
		WhereEq("environment_id", environment.ID).
		OrderBy("id"))
	if err != nil {
		return nil, err
	}

	applicationPayloads := make([]any, 0, len(applications))
	for _, application := range applications {
		payload, err := x.exportApplication(application)
		if err != nil {
			return nil, err
		}
		applicationPayloads = append(applicationPayloads, payload)
	}

	databasePayloads := make([]any, 0, len(databases))
	for _, database := range databases {
		payload, err := x.exportDatabase(database)
		if err != nil {
			return nil, err
		}
		databasePayloads = append(databasePayloads, payload)
	}

	servicePayloads := make([]any, 0, len(services))
	for _, service := range services {
		payload, err := x.exportService(service)
		if err != nil {
			return nil, err
		}
		servicePayloads = append(servicePayloads, payload)
	}

	links, err := x.exportResourceLinks(environment, applications, databases, services)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"uuid":                         environment.UUID,
		"name":                         environment.Name,
		"description":                  environment.Description,
		"canvas_positions":             positions,
		"shared_environment_variables": x.exportSharedEnvVars(environmentVariables),
		"applications":                 applicationPayloads,
		"databases":                    databasePayloads,
		"services":                     servicePayloads,
		"resource_links":               links,
	}, nil
}

// exportResourceLinks keeps the canvas links whose two resources both move.
func (x *e20bExport) exportResourceLinks(environment models.Environment, applications []models.Application, databases []e20bDatabase, services []models.Service) ([]any, error) {
	ends := map[string]*e20bResourceRef{}
	for _, application := range applications {
		ends[application.MorphName()+":"+itoa64(application.ID)] = &e20bResourceRef{kind: "application", uuid: application.UUID}
	}
	for _, database := range databases {
		ends[database.Morph+":"+itoa64(database.Model.ResourceKey())] = &e20bResourceRef{kind: "database", uuid: database.UUID}
	}
	for _, service := range services {
		ends[service.MorphName()+":"+itoa64(service.ID)] = &e20bResourceRef{kind: "service", uuid: service.UUID}
	}

	links, err := e20bList(x.ctx, model.Query[models.ResourceLink]().
		WhereEq("environment_id", environment.ID).
		OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load the canvas links of environment %d: %w", environment.ID, err)
	}

	out := []any{}
	for _, link := range links {
		source := ends[link.SourceType+":"+itoa64(link.SourceID)]
		target := ends[link.TargetType+":"+itoa64(link.TargetID)]
		if source == nil || target == nil {
			x.leftOut++

			continue
		}
		out = append(out, map[string]any{
			"uuid":   link.UUID,
			"label":  link.Label,
			"source": map[string]any{"kind": source.kind, "uuid": source.uuid},
			"target": map[string]any{"kind": target.kind, "uuid": target.uuid},
		})
	}

	return out, nil
}

// exportApplication is the payload of one application of the environment.
func (x *e20bExport) exportApplication(application models.Application) (map[string]any, error) {
	attributes := e20bAttributes(reflect.ValueOf(application), func(column string) bool {
		if stringIn(column, e20bSkipApplicationAttributes) {
			return false
		}

		return stringIn(column, e20bFillableApplication) || stringIn(column, e20bHiddenApplicationAttributes)
	})
	// The PHP status accessor always writes the "status:health" form.
	attributes["status"] = application.NormalizedStatus()
	if raw, present := attributes["custom_nginx_configuration"].(string); present {
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
			attributes["custom_nginx_configuration"] = string(decoded)
		}
	}

	settings := map[string]any{}
	if application.Settings != nil {
		settings = e20bAttributes(reflect.ValueOf(*application.Settings), func(column string) bool {
			return column != "application_id" && column != "id" && stringIn(column, e20bFillableApplicationSetting)
		})
	}

	variables, err := e20bEnvironmentVariablesOf(x.ctx, application.MorphName(), application.ID, false)
	if err != nil {
		return nil, err
	}
	previewVariables, err := e20bEnvironmentVariablesOf(x.ctx, application.MorphName(), application.ID, true)
	if err != nil {
		return nil, err
	}
	volumes, err := e20bPersistentStoragesOf(x.ctx, application.MorphName(), application.ID)
	if err != nil {
		return nil, err
	}
	files, err := e20bFileStoragesOf(x.ctx, application.MorphName(), application.ID)
	if err != nil {
		return nil, err
	}
	tasks, err := e20bScheduledTasksOf(x.ctx, "application_id", application.ID)
	if err != nil {
		return nil, err
	}
	tags, err := e20bTagsOf(x.ctx, application.MorphName(), application.ID)
	if err != nil {
		return nil, err
	}
	previews, err := e20bList(x.ctx, model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		OrderByDesc("pull_request_id"))
	if err != nil {
		return nil, err
	}

	source, err := x.applicationSource(application)
	if err != nil {
		return nil, err
	}

	var privateKeyUUID any
	if application.PrivateKeyID != nil {
		key, err := e20bFirst(x.ctx, model.Query[models.PrivateKey]().WhereEq("id", *application.PrivateKeyID))
		if err == nil && key != nil {
			privateKeyUUID = key.UUID
		}
	}

	link, err := x.exportSecretManagerLink(application.MorphName(), application.ID)
	if err != nil {
		return nil, err
	}

	destinationKey := ""
	if application.DestinationType != nil && application.DestinationID != nil {
		destinationKey = *application.DestinationType + ":" + itoa64(*application.DestinationID)
	}
	var destinationUUID any
	if uuid, present := x.destinationUUIDs[destinationKey]; present {
		destinationUUID = uuid
	}

	return map[string]any{
		"type":                              "application",
		"uuid":                              application.UUID,
		"destination_uuid":                  destinationUUID,
		"attributes":                        attributes,
		"settings":                          settings,
		"environment_variables":             e20bEnvVarList(variables),
		"environment_variables_preview":     e20bEnvVarList(previewVariables),
		"persistent_storages":               x.persistentStorageList(volumes),
		"file_storages":                     e20bFileStorageList(files),
		"scheduled_tasks":                   e20bScheduledTaskList(tasks),
		"tags":                              e20bTagList(tags),
		"previews":                          x.exportPreviews(previews),
		"secret_manager_link":               link,
		"source":                            source,
		"private_key_uuid":                  privateKeyUUID,
		"had_git_source":                    application.SourceID != nil,
		"had_private_key":                   application.PrivateKeyID != nil,
		"checks_health_check_response_text": true,
	}, nil
}

// applicationSource is the git source of an application, when it uses a
// private app.
func (x *e20bExport) applicationSource(application models.Application) (any, error) {
	if application.SourceType == nil || application.SourceID == nil {
		return nil, nil
	}
	switch *application.SourceType {
	case models.GithubAppMorphName:
		app, err := e20bFirst(x.ctx, model.Query[models.GithubApp]().WhereEq("id", *application.SourceID))
		if err != nil || app == nil {
			return nil, err
		}

		return map[string]any{"type": "github_app", "uuid": app.UUID, "system_wide": app.IsSystemWide}, nil
	case models.GitlabAppMorphName:
		app, err := e20bFirst(x.ctx, model.Query[models.GitlabApp]().WhereEq("id", *application.SourceID))
		if err != nil || app == nil {
			return nil, err
		}

		return map[string]any{"type": "gitlab_app", "uuid": app.UUID, "system_wide": app.IsSystemWide}, nil
	case models.GiteaAppMorphName:
		app, err := e20bFirst(x.ctx, model.Query[models.GiteaApp]().WhereEq("id", *application.SourceID))
		if err != nil || app == nil {
			return nil, err
		}

		return map[string]any{"type": "gitea_app", "uuid": app.UUID, "system_wide": app.IsSystemWide}, nil
	}

	return nil, nil
}

// exportDatabase is the payload of one standalone database.
func (x *e20bExport) exportDatabase(database e20bDatabase) (map[string]any, error) {
	fillable := e20bFillableDatabase[database.Class]
	attributes := e20bAttributes(reflect.ValueOf(database.Model).Elem(), func(column string) bool {
		if stringIn(column, e20bDatabaseSkipAttributes) {
			return false
		}
		if column == "include_coolify_default_variables" || column == "redact_all_env_values_in_logs" {
			return true
		}
		if strings.Contains(column, "password") {
			return true
		}

		return stringIn(column, fillable)
	})
	if _, present := attributes["include_coolify_default_variables"]; !present {
		// Read the flag from the row: it is not in the fillable list.
		if field := reflect.ValueOf(database.Model).Elem().FieldByName("IncludeCoolifyDefaultVariables"); field.IsValid() {
			attributes["include_coolify_default_variables"] = e20bValue(field)
		}
	}

	variables, err := e20bEnvironmentVariablesOf(x.ctx, database.Morph, database.Model.ResourceKey(), false)
	if err != nil {
		return nil, err
	}
	volumes, err := e20bPersistentStoragesOf(x.ctx, database.Morph, database.Model.ResourceKey())
	if err != nil {
		return nil, err
	}
	files, err := e20bFileStoragesOf(x.ctx, database.Morph, database.Model.ResourceKey())
	if err != nil {
		return nil, err
	}
	tags, err := e20bTagsOf(x.ctx, database.Morph, database.Model.ResourceKey())
	if err != nil {
		return nil, err
	}
	backups, err := e20bScheduledBackupsOf(x.ctx, database.Morph, database.Model.ResourceKey())
	if err != nil {
		return nil, err
	}
	link, err := x.exportSecretManagerLink(database.Morph, database.Model.ResourceKey())
	if err != nil {
		return nil, err
	}

	destinationKey := database.DestinationType + ":" + itoa64(database.DestinationID)
	var destinationUUID any
	if uuid, present := x.destinationUUIDs[destinationKey]; present {
		destinationUUID = uuid
	}

	return map[string]any{
		"type":                  database.Class,
		"model":                 `App\Models\` + database.Class,
		"uuid":                  database.UUID,
		"destination_uuid":      destinationUUID,
		"attributes":            attributes,
		"environment_variables": e20bEnvVarList(variables),
		"persistent_storages":   x.persistentStorageList(volumes),
		"file_storages":         e20bFileStorageList(files),
		"tags":                  e20bTagList(tags),
		"scheduled_backups":     e20bScheduledBackupList(backups),
		"secret_manager_link":   link,
	}, nil
}

// exportService is the payload of one service of the environment.
func (x *e20bExport) exportService(service models.Service) (map[string]any, error) {
	hidden := []string{"docker_compose", "docker_compose_raw", "is_maintenance_enabled", "maintenance_page", "include_coolify_default_variables"}
	attributes := e20bAttributes(reflect.ValueOf(service), func(column string) bool {
		if stringIn(column, []string{"id", "created_at", "updated_at", "deleted_at", "environment_id", "destination_id", "destination_type", "server_id"}) {
			return false
		}

		return stringIn(column, e20bFillableService) || stringIn(column, hidden)
	})

	variables, err := e20bEnvironmentVariablesOf(x.ctx, service.MorphName(), service.ID, false)
	if err != nil {
		return nil, err
	}
	tasks, err := e20bScheduledTasksOf(x.ctx, "service_id", service.ID)
	if err != nil {
		return nil, err
	}
	tags, err := e20bTagsOf(x.ctx, service.MorphName(), service.ID)
	if err != nil {
		return nil, err
	}
	link, err := x.exportSecretManagerLink(service.MorphName(), service.ID)
	if err != nil {
		return nil, err
	}

	destinationKey := ""
	if service.DestinationType != nil && service.DestinationID != nil {
		destinationKey = *service.DestinationType + ":" + itoa64(*service.DestinationID)
	}
	var destinationUUID any
	if uuid, present := x.destinationUUIDs[destinationKey]; present {
		destinationUUID = uuid
	}

	applications := make([]any, 0, len(service.Applications))
	for _, application := range service.Applications {
		payload, err := x.exportServiceApplication(application)
		if err != nil {
			return nil, err
		}
		applications = append(applications, payload)
	}
	databases := make([]any, 0, len(service.Databases))
	for _, database := range service.Databases {
		payload, err := x.exportServiceDatabase(database)
		if err != nil {
			return nil, err
		}
		databases = append(databases, payload)
	}

	return map[string]any{
		"type":                  "service",
		"uuid":                  service.UUID,
		"destination_uuid":      destinationUUID,
		"attributes":            attributes,
		"environment_variables": e20bEnvVarList(variables),
		"scheduled_tasks":       e20bScheduledTaskList(tasks),
		"tags":                  e20bTagList(tags),
		"secret_manager_link":   link,
		"applications":          applications,
		"databases":             databases,
	}, nil
}

// exportServiceApplication is the payload of one application of a service.
func (x *e20bExport) exportServiceApplication(application models.ServiceApplication) (map[string]any, error) {
	attributes := e20bAttributes(reflect.ValueOf(application), func(column string) bool {
		return !stringIn(column, []string{"id", "created_at", "updated_at", "deleted_at", "service_id"}) &&
			stringIn(column, e20bFillableServiceApplication)
	})

	variables, err := e20bEnvironmentVariablesOf(x.ctx, models.ServiceApplicationMorphName, application.ID, false)
	if err != nil {
		return nil, err
	}
	volumes, err := e20bPersistentStoragesOf(x.ctx, models.ServiceApplicationMorphName, application.ID)
	if err != nil {
		return nil, err
	}
	files, err := e20bFileStoragesOf(x.ctx, models.ServiceApplicationMorphName, application.ID)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"uuid":                         application.UUID,
		"attributes":                   attributes,
		"name":                         application.Name,
		"fqdn":                         application.FQDN,
		"image":                        application.Image,
		"ports":                        application.Ports,
		"exposes":                      application.Exposes,
		"exclude_from_status":          application.ExcludeFromStatus,
		"required_fqdn":                application.RequiredFQDN,
		"human_name":                   application.HumanName,
		"description":                  application.Description,
		"is_log_drain_enabled":         application.IsLogDrainEnabled,
		"is_include_timestamps":        application.IsIncludeTimestamps,
		"is_gzip_enabled":              application.IsGzipEnabled,
		"is_stripprefix_enabled":       application.IsStripprefixEnabled,
		"traefik_certificate_resolver": application.TraefikCertificateResolver,
		"environment_variables":        e20bEnvVarList(variables),
		"persistent_storages":          x.persistentStorageList(volumes),
		"file_storages":                e20bFileStorageList(files),
	}, nil
}

// exportServiceDatabase is the payload of one database of a service.
func (x *e20bExport) exportServiceDatabase(database models.ServiceDatabase) (map[string]any, error) {
	attributes := e20bAttributes(reflect.ValueOf(database), func(column string) bool {
		return !stringIn(column, []string{"id", "created_at", "updated_at", "deleted_at", "service_id"}) &&
			stringIn(column, e20bFillableServiceDatabase)
	})

	volumes, err := e20bPersistentStoragesOf(x.ctx, models.ServiceDatabaseMorphName, database.ID)
	if err != nil {
		return nil, err
	}
	files, err := e20bFileStoragesOf(x.ctx, models.ServiceDatabaseMorphName, database.ID)
	if err != nil {
		return nil, err
	}
	backups, err := e20bScheduledBackupsOf(x.ctx, models.ServiceDatabaseMorphName, database.ID)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"uuid":                   database.UUID,
		"attributes":             attributes,
		"name":                   database.Name,
		"human_name":             database.HumanName,
		"description":            database.Description,
		"image":                  database.Image,
		"ports":                  database.Ports,
		"exposes":                database.Exposes,
		"exclude_from_status":    database.ExcludeFromStatus,
		"is_log_drain_enabled":   database.IsLogDrainEnabled,
		"is_include_timestamps":  database.IsIncludeTimestamps,
		"is_gzip_enabled":        database.IsGzipEnabled,
		"is_stripprefix_enabled": database.IsStripprefixEnabled,
		"public_port":            database.PublicPort,
		"public_port_timeout":    database.PublicPortTimeout,
		"is_public":              database.IsPublic,
		"custom_type":            database.CustomType,
		"persistent_storages":    x.persistentStorageList(volumes),
		"file_storages":          e20bFileStorageList(files),
		"scheduled_backups":      e20bScheduledBackupList(backups),
	}, nil
}

// exportPreviews is the payload of the preview deployments of an application.
func (x *e20bExport) exportPreviews(previews []models.ApplicationPreview) []any {
	out := make([]any, 0, len(previews))
	for _, preview := range previews {
		volumes, err := e20bPersistentStoragesOf(x.ctx, models.ApplicationPreviewMorphName, preview.ID)
		if err != nil {
			continue
		}
		out = append(out, map[string]any{
			"uuid":                          preview.UUID,
			"pull_request_id":               preview.PullRequestID,
			"pull_request_html_url":         preview.PullRequestHtmlURL,
			"pull_request_issue_comment_id": preview.PullRequestIssueCommentID,
			"fqdn":                          preview.FQDN,
			"status":                        preview.Status,
			"git_type":                      preview.GitType,
			"docker_compose_domains":        preview.DockerComposeDomains,
			"docker_registry_image_tag":     preview.DockerRegistryImageTag,
			"domain_port_overrides":         e20bValue(reflect.ValueOf(preview.DomainPortOverrides)),
			"max_restart_count":             preview.MaxRestartCount,
			"keeps_production_values":       preview.KeepsProductionValues,
			"is_same_repository":            preview.IsSameRepository,
			"persistent_storages":           x.persistentStorageList(volumes),
		})
	}

	return out
}

// exportSecretManagerLink is the payload of the secret manager link of a
// resource, or nil.
func (x *e20bExport) exportSecretManagerLink(morph string, id int64) (any, error) {
	link, err := e20bFirst(x.ctx, model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", id).
		With("integration_token"))
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, nil
	}
	var tokenUUID any
	if link.IntegrationToken != nil {
		tokenUUID = link.IntegrationToken.UUID
	}

	return map[string]any{
		"uuid":                   link.UUID,
		"integration_token_uuid": tokenUUID,
		"settings":               e20bValue(reflect.ValueOf(link.Settings)),
	}, nil
}

// exportVolumeBackups is the payload of every volume backup of the server,
// each schedule once.
func (x *e20bExport) exportVolumeBackups() ([]any, error) {
	out := []any{}
	seen := map[int64]bool{}

	collectFrom := func(morph string, id int64) error {
		type storage struct {
			morph string
			id    int64
			uuid  string
		}
		storages := []storage{}
		volumes, err := e20bPersistentStoragesOf(x.ctx, morph, id)
		if err != nil {
			return err
		}
		for _, volume := range volumes {
			storages = append(storages, storage{morph: models.LocalPersistentVolumeMorphName, id: volume.ID, uuid: volume.UUID})
		}
		files, err := e20bFileStoragesOf(x.ctx, morph, id)
		if err != nil {
			return err
		}
		for _, file := range files {
			storages = append(storages, storage{morph: models.LocalFileVolumeMorphName, id: file.ID, uuid: file.UUID})
		}
		for _, item := range storages {
			backups, err := e20bVolumeBackupsOfStorage(x.ctx, item.morph, item.id)
			if err != nil {
				return err
			}
			for _, backup := range backups {
				if seen[backup.ID] {
					continue
				}
				seen[backup.ID] = true
				kind := "persistent_volume"
				if item.morph == models.LocalFileVolumeMorphName {
					kind = "file_volume"
				}
				var s3UUID any
				if backup.S3 != nil {
					s3UUID = backup.S3.UUID
				}
				out = append(out, map[string]any{
					"uuid":                             backup.UUID,
					"backupable_kind":                  kind,
					"backupable_uuid":                  item.uuid,
					"frequency":                        backup.Frequency,
					"enabled":                          backup.Enabled,
					"save_s3":                          backup.SaveS3,
					"disable_local_backup":             backup.DisableLocalBackup,
					"stop_during_backup":               backup.StopDuringBackup,
					"retention_amount_locally":         backup.RetentionAmountLocally,
					"retention_days_locally":           backup.RetentionDaysLocally,
					"retention_max_storage_locally":    backup.RetentionMaxStorageLocally.Float64(),
					"retention_amount_s3":              backup.RetentionAmountS3,
					"retention_days_s3":                backup.RetentionDaysS3,
					"retention_max_storage_s3":         backup.RetentionMaxStorageS3.Float64(),
					"timeout":                          backup.Timeout,
					"missing_backup_notification_days": backup.MissingBackupNotificationDays,
					"s3_storage_uuid":                  s3UUID,
					"s3_storage_uuids":                 e20bSelectedVolumeS3(backup),
					"had_s3_storage":                   backup.S3StorageID != nil,
				})
			}
		}

		return nil
	}

	for _, application := range x.applications {
		if err := collectFrom(application.MorphName(), application.ID); err != nil {
			return nil, err
		}
		previews, err := e20bList(x.ctx, model.Query[models.ApplicationPreview]().
			WhereEq("application_id", application.ID).
			OrderByDesc("pull_request_id"))
		if err != nil {
			return nil, err
		}
		for _, preview := range previews {
			if err := collectFrom(models.ApplicationPreviewMorphName, preview.ID); err != nil {
				return nil, err
			}
		}
	}
	for _, database := range x.databases {
		if err := collectFrom(database.Morph, database.Model.ResourceKey()); err != nil {
			return nil, err
		}
	}
	for _, service := range x.services {
		for _, application := range service.Applications {
			if err := collectFrom(models.ServiceApplicationMorphName, application.ID); err != nil {
				return nil, err
			}
		}
		for _, database := range service.Databases {
			if err := collectFrom(models.ServiceDatabaseMorphName, database.ID); err != nil {
				return nil, err
			}
		}
	}

	return out, nil
}

// exportSSLCertificates is the payload of the certificates of the server.
func (x *e20bExport) exportSSLCertificates() ([]any, error) {
	out := make([]any, 0, len(x.server.SSLCertificates))
	for _, certificate := range x.server.SSLCertificates {
		var resourceKind, resourceUUID any
		if certificate.ResourceType != nil && certificate.ResourceID != nil {
			kind, uuid, err := x.resourceKind(*certificate.ResourceType, *certificate.ResourceID)
			if err != nil {
				return nil, err
			}
			if kind != "" {
				resourceKind = kind
				resourceUUID = uuid
			}
		}
		var certificatePEM, keyPEM any
		if certificate.SSLCertificate != nil {
			certificatePEM = certificate.SSLCertificate.Value
		}
		if certificate.SSLPrivateKey != nil {
			keyPEM = certificate.SSLPrivateKey.Value
		}
		var alternativeNames any = []any{}
		if certificate.SubjectAlternativeNames != nil {
			alternativeNames = e20bStringList(certificate.SubjectAlternativeNames.V)
		}
		var validUntil any
		if !certificate.ValidUntil.IsZero() {
			validUntil = certificate.ValidUntil.UTC().Format(e20bISOLayout)
		}

		out = append(out, map[string]any{
			"ssl_certificate":           certificatePEM,
			"ssl_private_key":           keyPEM,
			"configuration_dir":         certificate.ConfigurationDir,
			"mount_path":                certificate.MountPath,
			"common_name":               certificate.CommonName,
			"subject_alternative_names": alternativeNames,
			"valid_until":               validUntil,
			"is_ca_certificate":         certificate.IsCaCertificate,
			"resource_kind":             resourceKind,
			"resource_uuid":             resourceUUID,
		})
	}

	return out, nil
}

// resourceKind resolves the kind and uuid of a polymorphic resource.
func (x *e20bExport) resourceKind(morph string, id int64) (string, string, error) {
	switch morph {
	case models.ApplicationMorphName:
		application, err := e20bFirst(x.ctx, model.Query[models.Application]().WhereEq("id", id))
		if err != nil || application == nil {
			return "", "", err
		}

		return "application", application.UUID, nil
	case models.ServiceMorphName:
		service, err := e20bFirst(x.ctx, model.Query[models.Service]().WhereEq("id", id))
		if err != nil || service == nil {
			return "", "", err
		}

		return "service", service.UUID, nil
	default:
		uuid, err := db.Table(e20bTableOfMorph(morph)).Where("id", "=", id).Value[string](x.ctx, "uuid")

		return e20bClassBasename(morph), uuid, err
	}
}

// exportImageScanPolicies is the payload of the scan rules of the server and its
// applications. A rule that the server inherits from its team is exported as a
// rule of the server, so the gate is not weaker on the target.
func (x *e20bExport) exportImageScanPolicies() ([]any, error) {
	fromTeam, err := x.teamImageScanPolicy()
	if err != nil {
		return nil, err
	}

	applicationIDs := make([]int64, 0, len(x.applications))
	for _, application := range x.applications {
		applicationIDs = append(applicationIDs, application.ID)
	}
	query := model.Query[models.ImageScanPolicy]().
		WhereGroup(func(q *model.Builder[models.ImageScanPolicy]) *model.Builder[models.ImageScanPolicy] {
			return q.WhereGroup(func(q *model.Builder[models.ImageScanPolicy]) *model.Builder[models.ImageScanPolicy] {
				return q.WhereEq("scope_type", models.ServerMorphName).WhereEq("scope_id", x.server.ID)
			}).OrWhereGroup(func(q *model.Builder[models.ImageScanPolicy]) *model.Builder[models.ImageScanPolicy] {
				return q.WhereEq("scope_type", models.ApplicationMorphName).WhereIn("scope_id", applicationIDs)
			})
		}).
		OrderBy("id")
	policies, err := e20bList(x.ctx, query)
	if err != nil {
		return nil, fmt.Errorf("load the image scan rules of the server: %w", err)
	}

	out := []any{}
	serverExported := false
	for _, policy := range policies {
		isServer := policy.ScopeType != nil && *policy.ScopeType == models.ServerMorphName
		scopeUUID := x.server.UUID
		if !isServer {
			found := false
			for _, application := range x.applications {
				if policy.ScopeID != nil && application.ID == *policy.ScopeID {
					scopeUUID = application.UUID
					found = true

					break
				}
			}
			if !found {
				continue
			}
		}

		gateMode := policy.GateMode
		onScanError := policy.OnScanError
		countMedium := policy.CountMedium
		if isServer {
			if gateMode == nil {
				gateMode = fromTeam.GateMode
			}
			if onScanError == nil {
				onScanError = fromTeam.OnScanError
			}
			if countMedium == nil {
				countMedium = fromTeam.CountMedium
			}
		}
		out = append(out, map[string]any{
			"scope_kind":    e20bScopeKind(isServer),
			"scope_uuid":    scopeUUID,
			"gate_mode":     e20bEnumValue(gateMode),
			"on_scan_error": e20bEnumValue(onScanError),
			"count_medium":  e20bPointerBool(countMedium),
		})
		serverExported = serverExported || isServer
	}

	if !serverExported && (fromTeam.GateMode != nil || fromTeam.OnScanError != nil || fromTeam.CountMedium != nil) {
		entry := map[string]any{
			"scope_kind":    "server",
			"scope_uuid":    x.server.UUID,
			"gate_mode":     e20bEnumValue(fromTeam.GateMode),
			"on_scan_error": e20bEnumValue(fromTeam.OnScanError),
			"count_medium":  e20bPointerBool(fromTeam.CountMedium),
		}
		out = append([]any{entry}, out...)
	}

	return out, nil
}

// e20bTeamPolicy holds the rules that the team row sets.
type e20bTeamPolicy struct {
	GateMode    *models.ImageScanGateMode
	OnScanError *models.ImageScanOnError
	CountMedium *bool
}

// teamImageScanPolicy returns the fields that the server inherits from its
// team, which is the team row when it sets a field.
func (x *e20bExport) teamImageScanPolicy() (e20bTeamPolicy, error) {
	row, err := e20bFirst(x.ctx, model.Query[models.ImageScanPolicy]().
		WhereEq("scope_type", models.TeamMorphName).
		WhereEq("scope_id", x.server.TeamID))
	if err != nil {
		return e20bTeamPolicy{}, err
	}
	if row == nil {
		return e20bTeamPolicy{}, nil
	}

	return e20bTeamPolicy{GateMode: row.GateMode, OnScanError: row.OnScanError, CountMedium: row.CountMedium}, nil
}

// exportImageScanIgnores is the payload of the vulnerability ignores of the
// resources on the server. Team-wide ignores stay on the source.
func (x *e20bExport) exportImageScanIgnores() ([]any, error) {
	resources := map[string]*e20bResourceRef{}
	for _, application := range x.applications {
		resources[application.MorphName()+":"+itoa64(application.ID)] = &e20bResourceRef{kind: "application", uuid: application.UUID}
	}
	for _, database := range x.databases {
		resources[database.Morph+":"+itoa64(database.Model.ResourceKey())] = &e20bResourceRef{kind: "database", uuid: database.UUID}
	}
	for _, service := range x.services {
		for _, application := range service.Applications {
			resources[models.ServiceApplicationMorphName+":"+itoa64(application.ID)] = &e20bResourceRef{kind: "service_application", uuid: application.UUID}
		}
		for _, database := range service.Databases {
			resources[models.ServiceDatabaseMorphName+":"+itoa64(database.ID)] = &e20bResourceRef{kind: "service_database", uuid: database.UUID}
		}
	}

	ignores, err := e20bList(x.ctx, model.Query[models.ImageScanIgnore]().
		WhereEq("team_id", x.server.TeamID).
		WhereNotNull("resource_type").
		OrderBy("id"))
	if err != nil {
		return nil, fmt.Errorf("load the image scan ignores of the server: %w", err)
	}

	out := []any{}
	for _, ignore := range ignores {
		if ignore.ResourceType == nil || ignore.ResourceID == nil {
			continue
		}
		ref := resources[*ignore.ResourceType+":"+itoa64(*ignore.ResourceID)]
		if ref == nil {
			continue
		}
		var expiresAt any
		if ignore.ExpiresAt != nil {
			expiresAt = ignore.ExpiresAt.UTC().Format(e20bISOLayout)
		}
		out = append(out, map[string]any{
			"resource_kind":    ref.kind,
			"resource_uuid":    ref.uuid,
			"vulnerability_id": ignore.VulnerabilityID,
			"package":          ignore.Package,
			"reason":           ignore.Reason,
			"expires_at":       expiresAt,
		})
	}

	return out, nil
}

// e20bScopeKind is the kind name of a policy scope.
func e20bScopeKind(isServer bool) string {
	if isServer {
		return "server"
	}

	return "application"
}

// e20bEnumValue returns the value of an enum column, or nil when unset.
func e20bEnumValue[T ~string](value *T) any {
	if value == nil {
		return nil
	}

	return string(*value)
}

// e20bPointerBool returns the value of a boolean column, or nil when unset.
func e20bPointerBool(value *bool) any {
	if value == nil {
		return nil
	}

	return *value
}

// e20bEnvVarList renders environment variables.
func e20bEnvVarList(variables []models.EnvironmentVariable) []any {
	out := make([]any, 0, len(variables))
	for i := range variables {
		variable := variables[i]
		plain := variable.PlainValue()
		out = append(out, map[string]any{
			"uuid":                  variable.UUID,
			"key":                   variable.Key,
			"value":                 plain,
			"is_literal":            variable.IsLiteral,
			"is_multiline":          variable.IsMultiline,
			"is_preview":            variable.IsPreview,
			"is_runtime":            variable.IsRuntime,
			"is_buildtime":          variable.IsBuildtime,
			"is_shown_once":         variable.IsShownOnce,
			"is_shared":             models.IsSharedVariableReference(&plain),
			"is_required":           variable.IsRequired,
			"uses_legacy_escaping":  variable.UsesLegacyEscaping,
			"preserve_compose_null": variable.PreserveComposeNull,
			"comment":               variable.Comment,
			"order":                 variable.Order,
			"version":               variable.Version,
		})
	}

	return out
}

// persistentStorageList renders persistent volumes.
func (x *e20bExport) persistentStorageList(volumes []models.LocalPersistentVolume) []any {
	out := make([]any, 0, len(volumes))
	for _, volume := range volumes {
		var sqliteUUID any
		if volume.StandaloneSqliteID != nil {
			uuid, err := db.Table("standalone_sqlites").Where("id", "=", *volume.StandaloneSqliteID).Value[string](x.ctx, "uuid")
			if err == nil && uuid != "" {
				sqliteUUID = uuid
			}
		}
		out = append(out, map[string]any{
			"uuid":                           volume.UUID,
			"name":                           volume.Name,
			"mount_path":                     volume.MountPath,
			"host_path":                      volume.HostPath,
			"is_preview_suffix_enabled":      volume.IsPreviewSuffixEnabled,
			"ignores_compose_driver_options": volume.IgnoresComposeDriverOptions,
			"standalone_sqlite_uuid":         sqliteUUID,
		})
	}

	return out
}

// e20bFileStorageList renders file volumes.
func e20bFileStorageList(storages []models.LocalFileVolume) []any {
	out := make([]any, 0, len(storages))
	for _, storage := range storages {
		var content any
		if storage.Content != nil {
			content = storage.Content.Value
		}
		out = append(out, map[string]any{
			"uuid":                      storage.UUID,
			"fs_path":                   storage.FsPath,
			"mount_path":                storage.MountPath,
			"content":                   content,
			"is_directory":              storage.IsDirectory,
			"is_host_file":              storage.IsHostFile,
			"chown":                     storage.Chown,
			"chmod":                     storage.Chmod,
			"is_based_on_git":           storage.IsBasedOnGit,
			"is_preview_suffix_enabled": storage.IsPreviewSuffixEnabled,
		})
	}

	return out
}

// e20bScheduledTaskList renders scheduled tasks.
func e20bScheduledTaskList(tasks []models.ScheduledTask) []any {
	out := make([]any, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, map[string]any{
			"uuid":            task.UUID,
			"name":            task.Name,
			"command":         task.Command,
			"frequency":       task.Frequency,
			"container":       task.Container,
			"timeout":         task.Timeout,
			"use_shell":       task.UseShell,
			"enabled":         task.Enabled,
			"disabled_reason": task.DisabledReason,
		})
	}

	return out
}

// e20bTagList renders tags.
func e20bTagList(tags []models.Tag) []any {
	out := make([]any, 0, len(tags))
	for _, tag := range tags {
		out = append(out, map[string]any{"uuid": tag.UUID, "name": tag.Name})
	}

	return out
}

// e20bScheduledBackupList renders database backup schedules.
func e20bScheduledBackupList(backups []models.ScheduledDatabaseBackup) []any {
	out := make([]any, 0, len(backups))
	for _, backup := range backups {
		var s3UUID any
		if backup.S3 != nil {
			s3UUID = backup.S3.UUID
		}
		out = append(out, map[string]any{
			"uuid":                backup.UUID,
			"description":         backup.Description,
			"enabled":             backup.Enabled,
			"save_s3":             backup.SaveS3,
			"frequency":           backup.Frequency,
			"databases_to_backup": backup.DatabasesToBackup,
			"dump_all":            backup.DumpAll,
			"database_backup_retention_amount_locally":      backup.DatabaseBackupRetentionAmountLocally,
			"database_backup_retention_days_locally":        backup.DatabaseBackupRetentionDaysLocally,
			"database_backup_retention_max_storage_locally": backup.DatabaseBackupRetentionMaxStorageLocally.Float64(),
			"database_backup_retention_amount_s3":           backup.DatabaseBackupRetentionAmountS3,
			"database_backup_retention_days_s3":             backup.DatabaseBackupRetentionDaysS3,
			"database_backup_retention_max_storage_s3":      backup.DatabaseBackupRetentionMaxStorageS3.Float64(),
			"timeout":                          backup.Timeout,
			"disable_local_backup":             backup.DisableLocalBackup,
			"missing_backup_notification_days": backup.MissingBackupNotificationDays,
			"s3_storage_uuid":                  s3UUID,
			"s3_storage_uuids":                 e20bSelectedDatabaseS3(backup),
			"had_s3_storage":                   backup.S3StorageID != nil,
		})
	}

	return out
}

// stringIn reports whether value is in the list.
func stringIn(value string, list []string) bool {
	for _, entry := range list {
		if entry == value {
			return true
		}
	}

	return false
}

// e20bNumberStrings renders ids as the strings that a varchar id column holds.
func e20bNumberStrings(ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, itoa64(id))
	}

	return out
}

// e20bClassBasename is class_basename of a PHP class name.
func e20bClassBasename(class string) string {
	parts := strings.Split(class, `\`)

	return parts[len(parts)-1]
}

// e20bTableOfMorph returns the table of a PHP morph class.
func e20bTableOfMorph(morph string) string {
	if table, present := models.M16MorphTables()[morph]; present {
		return table
	}

	return ""
}
