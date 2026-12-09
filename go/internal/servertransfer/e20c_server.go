package servertransfer

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// importSharedDependencies imports the rows that the server and its resources
// point at: keys, git sources, storages, tokens, the server, its destinations,
// and the shared variables of the server and the team.
func (im *e20cImporter) importSharedDependencies(ctx context.Context, created map[string]int) (*models.Server, *models.PrivateKey, error) {
	if err := im.importPrivateKeys(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importGithubApps(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importGitlabApps(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importGiteaApps(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importS3Storages(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importCloudProviderTokens(ctx, created); err != nil {
		return nil, nil, err
	}
	if err := im.importIntegrationTokens(ctx, created); err != nil {
		return nil, nil, err
	}

	serverKeyUUID := e20cString(e20Get(im.bundle, "private_key.uuid"))
	privateKeyID, known := im.privateKeyMap[serverKeyUUID]
	var privateKey *models.PrivateKey
	if known {
		key, err := e20cFirst[models.PrivateKey](ctx, model.Query[models.PrivateKey]().WhereEq("id", privateKeyID))
		if err != nil {
			return nil, nil, err
		}
		privateKey = key
	} else {
		key, err := im.importPrivateKey(ctx, e20cMap(e20Get(im.bundle, "private_key")))
		if err != nil {
			return nil, nil, err
		}
		privateKey = key
	}
	if privateKey == nil {
		return nil, nil, errors.New("private key material is required")
	}

	server, err := im.importServer(ctx, privateKey)
	if err != nil {
		return nil, nil, err
	}
	destinations, err := im.importDestinations(ctx, server)
	if err != nil {
		return nil, nil, err
	}
	created["destinations"] = len(destinations)
	im.destinations = destinations
	if err := im.importGithubRunnerConfig(ctx, server); err != nil {
		return nil, nil, err
	}
	if err := im.importServerSharedEnvVars(ctx, server); err != nil {
		return nil, nil, err
	}
	if err := im.importTeamSharedEnvVars(ctx); err != nil {
		return nil, nil, err
	}

	return server, privateKey, nil
}

// importPrivateKeys imports the keys of the bundle, and the server key when the
// list omits it.
func (im *e20cImporter) importPrivateKeys(ctx context.Context, created map[string]int) error {
	payloads := e20cMaps(e20Get(im.bundle, "private_keys"))
	if len(payloads) == 0 {
		if key := e20cMap(e20Get(im.bundle, "private_key")); key != nil {
			payloads = append(payloads, key)
		}
	}
	for _, payload := range payloads {
		key, err := im.importPrivateKey(ctx, payload)
		if err != nil {
			return err
		}
		if key == nil {
			continue
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = key.UUID
		}
		im.privateKeyMap[originalUUID] = key.ID
		im.privateKeyMap[key.UUID] = key.ID
		created["private_keys"]++
	}

	return nil
}

// importPrivateKey imports one key, reusing the key of the team that has the
// same fingerprint.
func (im *e20cImporter) importPrivateKey(ctx context.Context, payload map[string]any) (*models.PrivateKey, error) {
	material := e20cString(payload["private_key"])
	if material == "" {
		return nil, errors.New("private key material is required")
	}
	fingerprint := ""
	if computed, err := models.GenerateFingerprint(material); err == nil {
		fingerprint = computed
	} else {
		fingerprint = e20cString(payload["fingerprint"])
	}

	if fingerprint != "" {
		existing, err := e20cFirst[models.PrivateKey](ctx, model.Query[models.PrivateKey]().
			WhereEq("team_id", im.opts.TeamID).
			WhereEq("fingerprint", fingerprint))
		if err != nil {
			return nil, err
		}
		if existing != nil {
			return existing, nil
		}
	}

	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	exists, err := e20cExists(ctx, "private_keys", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	attributes := e20cMapCopy(payload)
	attributes["uuid"] = uuid
	attributes["team_id"] = im.opts.TeamID
	if attributes["name"] == nil || attributes["name"] == "" {
		attributes["name"] = "Imported transfer key"
	}
	if fingerprint != "" {
		attributes["fingerprint"] = fingerprint
	}
	values, err := e20cRow(models.PrivateKey{}, attributes)
	if err != nil {
		return nil, fmt.Errorf("private key %s: %w", uuid, err)
	}
	if err := e20cAdd(models.PrivateKey{}, values, "private_key", material); err != nil {
		return nil, err
	}
	id, err := db.Table("private_keys").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert private key %s: %w", uuid, err)
	}

	return &models.PrivateKey{ID: id, UUID: uuid}, nil
}

func (im *e20cImporter) importGithubApps(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "github_apps")) {
		if e20cBool(payload["is_system_wide"]) {
			continue
		}
		app, err := im.importGithubApp(ctx, payload)
		if err != nil {
			return err
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = app.UUID
		}
		im.githubAppMap[originalUUID] = app.ID
		im.githubAppMap[app.UUID] = app.ID
		created["github_apps"]++
	}

	return nil
}

func (im *e20cImporter) importGithubApp(ctx context.Context, payload map[string]any) (*models.GithubApp, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	existing, err := e20cFirst[models.GithubApp](ctx, model.Query[models.GithubApp]().
		WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	exists, err := e20cExists(ctx, "github_apps", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	attributes := e20cMapCopy(payload)
	attributes["uuid"] = uuid
	attributes["team_id"] = im.opts.TeamID
	attributes["is_system_wide"] = false
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "Imported GitHub App"
	}
	if text := e20cString(attributes["api_url"]); text == "" {
		attributes["api_url"] = "https://api.github.com"
	}
	if text := e20cString(attributes["html_url"]); text == "" {
		attributes["html_url"] = "https://github.com"
	}
	delete(attributes, "webhook_url_hint")
	values, err := e20cRow(models.GithubApp{}, attributes)
	if err != nil {
		return nil, fmt.Errorf("github app %s: %w", uuid, err)
	}
	if keyID, ok := im.privateKeyMap[e20cString(payload["private_key_uuid"])]; ok {
		values["private_key_id"] = keyID
	}
	id, err := db.Table("github_apps").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert github app %s: %w", uuid, err)
	}

	return &models.GithubApp{ID: id, UUID: uuid}, nil
}

func (im *e20cImporter) importGitlabApps(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "gitlab_apps")) {
		if e20cBool(payload["is_system_wide"]) {
			continue
		}
		app, err := im.importGitlabApp(ctx, payload)
		if err != nil {
			return err
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = app.UUID
		}
		im.gitlabAppMap[originalUUID] = app.ID
		im.gitlabAppMap[app.UUID] = app.ID
		created["gitlab_apps"]++
	}

	return nil
}

func (im *e20cImporter) importGitlabApp(ctx context.Context, payload map[string]any) (*models.GitlabApp, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	existing, err := e20cFirst[models.GitlabApp](ctx, model.Query[models.GitlabApp]().
		WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	exists, err := e20cExists(ctx, "gitlab_apps", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	attributes := e20cMapCopy(payload)
	attributes["uuid"] = uuid
	attributes["team_id"] = im.opts.TeamID
	attributes["is_system_wide"] = false
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "Imported GitLab App"
	}
	delete(attributes, "webhook_url_hint")
	values, err := e20cRow(models.GitlabApp{}, attributes)
	if err != nil {
		return nil, fmt.Errorf("gitlab app %s: %w", uuid, err)
	}
	if token := e20cString(payload["webhook_token"]); token != "" {
		values["webhook_token"] = crypt.Encrypted[string]{Value: token}
	}
	if keyID, ok := im.privateKeyMap[e20cString(payload["private_key_uuid"])]; ok {
		values["private_key_id"] = keyID
	}
	id, err := db.Table("gitlab_apps").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert gitlab app %s: %w", uuid, err)
	}

	return &models.GitlabApp{ID: id, UUID: uuid}, nil
}

func (im *e20cImporter) importGiteaApps(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "gitea_apps")) {
		if e20cBool(payload["is_system_wide"]) {
			continue
		}
		app, err := im.importGiteaApp(ctx, payload)
		if err != nil {
			return err
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = app.UUID
		}
		im.giteaAppMap[originalUUID] = app.ID
		im.giteaAppMap[app.UUID] = app.ID
		created["gitea_apps"]++
	}

	return nil
}

func (im *e20cImporter) importGiteaApp(ctx context.Context, payload map[string]any) (*models.GiteaApp, error) {
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	existing, err := e20cFirst[models.GiteaApp](ctx, model.Query[models.GiteaApp]().
		WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	exists, err := e20cExists(ctx, "gitea_apps", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	attributes := e20cMapCopy(payload)
	attributes["uuid"] = uuid
	attributes["team_id"] = im.opts.TeamID
	attributes["is_system_wide"] = false
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "Imported Gitea App"
	}
	if attributes["custom_port"] == nil {
		attributes["custom_port"] = 22
	}
	if text := e20cString(attributes["custom_user"]); text == "" {
		attributes["custom_user"] = "git"
	}
	delete(attributes, "webhook_url_hint")
	values, err := e20cRow(models.GiteaApp{}, attributes)
	if err != nil {
		return nil, fmt.Errorf("gitea app %s: %w", uuid, err)
	}
	if keyID, ok := im.privateKeyMap[e20cString(payload["private_key_uuid"])]; ok {
		values["private_key_id"] = keyID
	}
	id, err := db.Table("gitea_apps").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert gitea app %s: %w", uuid, err)
	}

	return &models.GiteaApp{ID: id, UUID: uuid}, nil
}

func (im *e20cImporter) importS3Storages(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "s3_storages")) {
		storage, err := im.importS3Storage(ctx, payload)
		if err != nil {
			return err
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = storage.UUID
		}
		im.s3StorageMap[originalUUID] = storage.ID
		im.s3StorageMap[storage.UUID] = storage.ID
		created["s3_storages"]++
	}

	return nil
}

func (im *e20cImporter) importS3Storage(ctx context.Context, payload map[string]any) (*models.S3Storage, error) {
	privateKeyUUID := e20cString(payload["private_key_uuid"])
	if privateKeyUUID != "" {
		if _, ok := im.privateKeyMap[privateKeyUUID]; !ok {
			return nil, errors.New("backup storage private key is missing")
		}
	}
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	existing, err := e20cFirst[models.S3Storage](ctx, model.Query[models.S3Storage]().
		WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	storageType := e20cString(payload["type"])
	if storageType == "" {
		storageType = string(models.BackupStorageS3)
	}
	// An S3 storage of the team with the same endpoint, bucket, and key is the
	// same storage. Other types match by uuid only.
	if storageType == string(models.BackupStorageS3) {
		candidates, err := e20bList(ctx, model.Query[models.S3Storage]().
			WhereEq("team_id", im.opts.TeamID).
			WhereEq("type", storageType).
			WhereEq("endpoint", e20cString(payload["endpoint"])).
			WhereEq("bucket", e20cString(payload["bucket"])))
		if err != nil {
			return nil, err
		}
		for i := range candidates {
			if candidates[i].Key.Value == e20cString(payload["key"]) {
				return &candidates[i], nil
			}
		}
	}
	exists, err := e20cExists(ctx, "s3_storages", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	attributes := e20cMapCopy(payload)
	attributes["uuid"] = uuid
	attributes["team_id"] = im.opts.TeamID
	attributes["type"] = storageType
	attributes["is_usable"] = false
	if text := e20cString(attributes["name"]); text == "" {
		attributes["name"] = "Imported S3"
	}
	values, err := e20cRow(models.S3Storage{}, attributes)
	if err != nil {
		return nil, fmt.Errorf("s3 storage %s: %w", uuid, err)
	}
	if keyID, ok := im.privateKeyMap[privateKeyUUID]; ok {
		values["private_key_id"] = keyID
	}
	id, err := db.Table("s3_storages").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert s3 storage %s: %w", uuid, err)
	}

	return &models.S3Storage{ID: id, UUID: uuid}, nil
}

func (im *e20cImporter) importCloudProviderTokens(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "cloud_provider_tokens")) {
		uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
		existing, err := e20cFirst[models.CloudProviderToken](ctx, model.Query[models.CloudProviderToken]().
			WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
		if err != nil {
			return err
		}
		if existing != nil {
			im.cloudTokenMap[uuid] = existing.ID
			im.cloudTokenMap[existing.UUID] = existing.ID
			continue
		}
		exists, err := e20cExists(ctx, "cloud_provider_tokens", db.Values{"uuid": uuid})
		if err != nil {
			return err
		}
		if exists {
			uuid = e20cNewID()
		}
		attributes := e20cMapCopy(payload)
		attributes["uuid"] = uuid
		attributes["team_id"] = im.opts.TeamID
		if text := e20cString(attributes["name"]); text == "" {
			attributes["name"] = "Imported cloud token"
		}
		values, err := e20cRow(models.CloudProviderToken{}, attributes)
		if err != nil {
			return fmt.Errorf("cloud provider token %s: %w", uuid, err)
		}
		id, err := db.Table("cloud_provider_tokens").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert cloud provider token %s: %w", uuid, err)
		}
		im.cloudTokenMap[e20cString(payload["uuid"])] = id
		im.cloudTokenMap[uuid] = id
		created["cloud_provider_tokens"]++
	}

	return nil
}

func (im *e20cImporter) importIntegrationTokens(ctx context.Context, created map[string]int) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "integration_tokens")) {
		uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
		existing, err := e20cFirst[models.IntegrationToken](ctx, model.Query[models.IntegrationToken]().
			WhereEq("uuid", uuid).WhereEq("team_id", im.opts.TeamID))
		if err != nil {
			return err
		}
		if existing != nil {
			im.integrationTokenMap[uuid] = existing.ID
			im.integrationTokenMap[existing.UUID] = existing.ID
			continue
		}
		exists, err := e20cExists(ctx, "integration_tokens", db.Values{"uuid": uuid})
		if err != nil {
			return err
		}
		if exists {
			uuid = e20cNewID()
		}
		attributes := e20cMapCopy(payload)
		attributes["uuid"] = uuid
		attributes["team_id"] = im.opts.TeamID
		if text := e20cString(attributes["name"]); text == "" {
			attributes["name"] = "Imported integration token"
		}
		if attributes["capabilities"] == nil {
			attributes["capabilities"] = []any{}
		}
		values, err := e20cRow(models.IntegrationToken{}, attributes)
		if err != nil {
			return fmt.Errorf("integration token %s: %w", uuid, err)
		}
		id, err := db.Table("integration_tokens").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert integration token %s: %w", uuid, err)
		}
		im.integrationTokenMap[e20cString(payload["uuid"])] = id
		im.integrationTokenMap[uuid] = id
		created["integration_tokens"]++
	}

	return nil
}

// importedIntegrationTokenID resolves the token a payload names, with a warning
// when the bundle does not carry it.
func (im *e20cImporter) importedIntegrationTokenID(tokenUUID, missingWarning string) *int64 {
	if tokenUUID == "" {
		return nil
	}
	id, ok := im.integrationTokenMap[tokenUUID]
	if !ok {
		im.warnings = append(im.warnings, missingWarning)

		return nil
	}

	return &id
}

// importServer writes the server and its settings, then the rows that the PHP
// creating hook of a server makes.
func (im *e20cImporter) importServer(ctx context.Context, privateKey *models.PrivateKey) (*models.Server, error) {
	payload := e20cMap(e20Get(im.bundle, "server"))
	uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
	exists, err := e20cExists(ctx, "servers", db.Values{"uuid": uuid})
	if err != nil {
		return nil, err
	}
	if exists {
		uuid = e20cNewID()
	}

	var cloudTokenID any
	if tokenID, ok := im.cloudTokenMap[e20cString(payload["cloud_provider_token_uuid"])]; ok {
		cloudTokenID = tokenID
	}
	port := int32(e20cInt(payload["port"]))
	if port == 0 {
		port = 22
	}
	user := e20cString(payload["user"])
	if user == "" {
		user = "root"
	}
	values, err := e20cRow(models.Server{}, map[string]any{
		"uuid":                         uuid,
		"name":                         e20cString(payload["name"]),
		"description":                  payload["description"],
		"ip":                           e20cString(payload["ip"]),
		"port":                         port,
		"user":                         user,
		"private_key_id":               privateKey.ID,
		"team_id":                      im.opts.TeamID,
		"cloud_provider_token_id":      cloudTokenID,
		"hetzner_server_id":            payload["hetzner_server_id"],
		"vultr_instance_id":            payload["vultr_instance_id"],
		"digitalocean_droplet_id":      payload["digitalocean_droplet_id"],
		"hostinger_virtual_machine_id": payload["hostinger_virtual_machine_id"],
		"proxy_error_page":             payload["proxy_error_page"],
		"swarm_cluster":                payload["swarm_cluster"],
		"proxy":                        payload["proxy"],
	})
	if err != nil {
		return nil, fmt.Errorf("server %s: %w", uuid, err)
	}
	if text := e20cString(payload["name"]); text == "" {
		values["name"] = "imported-" + uuid
	}
	serverID, err := db.Table("servers").InsertGetID(ctx, values)
	if err != nil {
		return nil, fmt.Errorf("insert server %s: %w", uuid, err)
	}
	server := &models.Server{ID: serverID, UUID: uuid, TeamID: im.opts.TeamID}

	if err := im.importServerSettings(ctx, server, payload); err != nil {
		return nil, err
	}
	if err := im.createServerDefaults(ctx, server); err != nil {
		return nil, err
	}

	return server, nil
}

// importServerSettings writes the settings row of the server and fills it from
// the bundle.
func (im *e20cImporter) importServerSettings(ctx context.Context, server *models.Server, payload map[string]any) error {
	settings := models.ServerSetting{ServerID: server.ID}
	if err := model.Create(ctx, &settings); err != nil {
		return fmt.Errorf("create the settings of server %d: %w", server.ID, err)
	}

	settingsPayload := e20cMap(payload["settings"])
	role := e20cString(settingsPayload["server_role"])
	switch models.ServerRole(role) {
	case models.ServerRoleDeployment, models.ServerRoleBuild, models.ServerRoleBoth:
	default:
		if e20cBool(payload["is_build_server"]) {
			role = string(models.ServerRoleBuild)
		} else {
			role = string(models.ServerRoleBoth)
		}
	}
	if _, err := db.Table("server_settings").Where("server_id", "=", server.ID).Update(ctx, db.Values{
		"server_role":     role,
		"is_build_server": role == string(models.ServerRoleBuild),
	}); err != nil {
		return err
	}

	attributes := map[string]any{}
	for column, value := range settingsPayload {
		if e20cServerSettingsSkip[column] {
			continue
		}
		attributes[column] = value
	}
	values, err := e20cRow(models.ServerSetting{}, attributes)
	if err != nil {
		return fmt.Errorf("server settings of %s: %w", server.UUID, err)
	}
	hostKey := models.NormalizeSSHHostKeys(e20cOptionalString(settingsPayload["ssh_host_key"]))
	values["ssh_host_key"] = hostKey
	if hostKey != nil {
		values["ssh_host_key_source"] = "transfer"
		values["ssh_host_key_trusted_at"] = settingsPayload["ssh_host_key_trusted_at"]
	} else {
		values["ssh_host_key_source"] = nil
		values["ssh_host_key_trusted_at"] = nil
	}
	values["is_ssh_host_key_check_disabled"] = e20cBool(settingsPayload["is_ssh_host_key_check_disabled"])
	values["is_ssh_host_key_check_enforced"] = e20cBool(settingsPayload["is_ssh_host_key_check_enforced"])
	values["cloudflare_tunnel_integration_token_id"] = im.importedIntegrationTokenID(
		e20cString(settingsPayload["cloudflare_tunnel_integration_token_uuid"]),
		"The Cloudflare tunnel of this server: its Cloudflare API token was not found on this instance; select it again in the Cloudflare tunnel settings.",
	)
	values["is_reachable"] = false
	values["is_usable"] = false
	values["force_disabled"] = false
	values["is_sentinel_enabled"] = false

	// The typed trusted_at column needs a time, not the JSON string.
	if hostKey != nil {
		if text := e20cString(settingsPayload["ssh_host_key_trusted_at"]); text != "" {
			parsed, parseErr := e20cTime(text)
			if parseErr != nil {
				return parseErr
			}
			values["ssh_host_key_trusted_at"] = parsed
		}
	}

	if _, err := db.Table("server_settings").Where("server_id", "=", server.ID).Update(ctx, values); err != nil {
		return fmt.Errorf("update the settings of server %d: %w", server.ID, err)
	}

	return nil
}

// e20cServerSettingsSkip are the settings a transfer does not copy: the
// instance-bound credentials and the runtime flags of the old instance.
var e20cServerSettingsSkip = map[string]bool{
	"id": true, "server_id": true, "created_at": true, "updated_at": true,
	"is_reachable": true, "is_usable": true, "force_disabled": true,
	"sentinel_token": true, "sentinel_custom_url": true,
	"cloudflare_tunnel_integration_token_id":   true,
	"cloudflare_tunnel_integration_token_uuid": true,
	"patch_check_result":                       true,
	"patch_check_error":                        true,
	"patch_checked_at":                         true,
	"image_candidate_scans_today":              true,
	"image_candidate_scans_date":               true,
	"ssh_host_key_pending":                     true,
}

// createServerDefaults writes the destination and the server variables that the
// PHP creating hook of a server writes.
func (im *e20cImporter) createServerDefaults(ctx context.Context, server *models.Server) error {
	docker := models.StandaloneDocker{Name: "coolify", Network: "coolify", ServerID: server.ID}
	if err := model.Create(ctx, &docker); err != nil {
		return fmt.Errorf("create the destination of server %d: %w", server.ID, err)
	}
	for _, variable := range []struct{ key, value string }{
		{"COOLIFY_SERVER_UUID", server.UUID},
		{"COOLIFY_SERVER_NAME", e20cString(e20Get(im.bundle, "server.name"))},
	} {
		serverID := server.ID
		values, err := e20cRow(models.SharedEnvironmentVariable{}, map[string]any{
			"key":        variable.key,
			"value":      variable.value,
			"type":       "server",
			"server_id":  serverID,
			"team_id":    im.opts.TeamID,
			"is_literal": true,
		})
		if err != nil {
			return err
		}
		if _, err := db.Table("shared_environment_variables").InsertGetID(ctx, values); err != nil {
			return fmt.Errorf("create variable %s of server %d: %w", variable.key, server.ID, err)
		}
	}

	return nil
}

// importDestinations writes the destinations of the bundle, reusing the default
// destination of the server and removing the ones the bundle does not name.
func (im *e20cImporter) importDestinations(ctx context.Context, server *models.Server) (map[string]e20cDestination, error) {
	destinations := map[string]e20cDestination{}
	existingStandalone, err := e20bList(ctx, model.Query[models.StandaloneDocker]().
		WhereEq("server_id", server.ID).OrderBy("id"))
	if err != nil {
		return nil, err
	}
	existingSwarm, err := e20bList(ctx, model.Query[models.SwarmDocker]().
		WhereEq("server_id", server.ID).OrderBy("id"))
	if err != nil {
		return nil, err
	}
	payloads := e20cMaps(e20Get(im.bundle, "destinations"))
	standaloneIndex, swarmIndex := 0, 0

	if len(payloads) == 0 {
		if len(existingStandalone) > 0 {
			destinations[existingStandalone[0].UUID] = e20cDestination{ID: existingStandalone[0].ID, UUID: existingStandalone[0].UUID, Type: (&models.StandaloneDocker{}).MorphName(), Table: "standalone_dockers"}
		} else if len(existingSwarm) > 0 {
			destinations[existingSwarm[0].UUID] = e20cDestination{ID: existingSwarm[0].ID, UUID: existingSwarm[0].UUID, Type: (&models.SwarmDocker{}).MorphName(), Table: "swarm_dockers"}
		}

		return destinations, nil
	}

	for _, payload := range payloads {
		kind := e20cString(payload["type"])
		if kind == "" {
			kind = "standalone"
		}
		originalUUID := e20cString(payload["uuid"])
		wanted := e20cNewID()
		if im.opts.PreserveUUIDs && originalUUID != "" {
			wanted = originalUUID
		}
		destination := e20cDestination{Type: (&models.StandaloneDocker{}).MorphName(), Table: "standalone_dockers"}
		if kind == "swarm" {
			destination = e20cDestination{Type: (&models.SwarmDocker{}).MorphName(), Table: "swarm_dockers"}
		}

		var existingID int64
		var existingUUID string
		if kind == "swarm" {
			if swarmIndex < len(existingSwarm) {
				existingID, existingUUID = existingSwarm[swarmIndex].ID, existingSwarm[swarmIndex].UUID
			}
			swarmIndex++
		} else {
			if standaloneIndex < len(existingStandalone) {
				existingID, existingUUID = existingStandalone[standaloneIndex].ID, existingStandalone[standaloneIndex].UUID
			}
			standaloneIndex++
		}

		name := e20cString(payload["name"])
		network := e20cString(payload["network"])
		if existingID != 0 {
			targetUUID := existingUUID
			other, err := e20cExists(ctx, destination.Table, db.Values{"uuid": wanted})
			if err != nil {
				return nil, err
			}
			if !other || wanted == existingUUID {
				targetUUID = wanted
			}
			if name == "" {
				name = existingUUID
			}
			if network == "" {
				network = "coolify"
			}
			if _, err := db.Table(destination.Table).Where("id", "=", existingID).Update(ctx, db.Values{
				"uuid": targetUUID, "name": name, "network": network,
			}); err != nil {
				return nil, err
			}
			destination.ID, destination.UUID = existingID, targetUUID
		} else {
			other, err := e20cExists(ctx, destination.Table, db.Values{"uuid": wanted})
			if err != nil {
				return nil, err
			}
			if other {
				wanted = e20cNewID()
			}
			if name == "" {
				if kind == "swarm" {
					name = "coolify-overlay"
				} else {
					name = "coolify"
				}
			}
			if network == "" {
				if kind == "swarm" {
					network = "coolify-overlay"
				} else {
					network = "coolify"
				}
			}
			values, err := e20cRow(models.StandaloneDocker{}, map[string]any{
				"uuid": wanted, "name": name, "network": network, "server_id": server.ID,
			})
			if err != nil {
				return nil, err
			}
			if kind == "swarm" {
				values, err = e20cRow(models.SwarmDocker{}, map[string]any{
					"uuid": wanted, "name": name, "network": network, "server_id": server.ID,
				})
				if err != nil {
					return nil, err
				}
			}
			id, err := db.Table(destination.Table).InsertGetID(ctx, values)
			if err != nil {
				return nil, err
			}
			destination.ID, destination.UUID = id, wanted
		}

		key := originalUUID
		if key == "" {
			key = destination.UUID
		}
		destinations[key] = destination
	}

	if standaloneIndex < len(existingStandalone) {
		for _, extra := range existingStandalone[standaloneIndex:] {
			if _, err := db.Table("standalone_dockers").Where("id", "=", extra.ID).Delete(ctx); err != nil {
				return nil, err
			}
		}
	}
	if swarmIndex < len(existingSwarm) {
		for _, extra := range existingSwarm[swarmIndex:] {
			if _, err := db.Table("swarm_dockers").Where("id", "=", extra.ID).Delete(ctx); err != nil {
				return nil, err
			}
		}
	}

	return destinations, nil
}

// resolveDestination is the destination of a resource payload, falling back to
// the first destination of the server.
func (im *e20cImporter) resolveDestination(node any) (e20cDestination, error) {
	uuid := e20cString(node)
	if destination, ok := im.destinations[uuid]; ok {
		return destination, nil
	}
	for _, destination := range im.destinations {
		return destination, nil
	}

	return e20cDestination{}, errors.New("no destination available for imported resource")
}

// importGithubRunnerConfig imports the runner settings of the server, disabled
// so this instance does not remove the runner containers that the source
// started.
func (im *e20cImporter) importGithubRunnerConfig(ctx context.Context, server *models.Server) error {
	payload := e20cMap(e20Get(im.bundle, "github_runner_config"))
	if payload == nil {
		return nil
	}
	appUUID := e20cString(payload["github_app_uuid"])
	var githubAppID int64
	if appUUID != "" {
		if id, ok := im.githubAppMap[appUUID]; ok {
			githubAppID = id
		} else {
			systemWide, err := e20cFirst[models.GithubApp](ctx, model.Query[models.GithubApp]().
				WhereEq("uuid", appUUID).WhereEq("is_system_wide", true))
			if err != nil {
				return err
			}
			teamApp, err := e20cFirst[models.GithubApp](ctx, model.Query[models.GithubApp]().
				WhereEq("uuid", appUUID).WhereEq("team_id", im.opts.TeamID))
			if err != nil {
				return err
			}
			switch {
			case systemWide != nil:
				githubAppID = systemWide.ID
			case teamApp != nil:
				githubAppID = teamApp.ID
			}
		}
	}
	if githubAppID == 0 {
		im.warnings = append(im.warnings, "The GitHub runner settings of this server were not imported, because their GitHub App was not found on this instance. Set up GitHub runners on the server again.")

		return nil
	}

	labels := e20cStrings(payload["labels"])
	problem := ""
	switch {
	case len(labels) == 0:
		problem = "the labels field is required."
	case e20cInt(payload["max_runners"]) < 1 || e20cInt(payload["max_runners"]) > 32:
		problem = "the max runners must be between 1 and 32."
	case e20cString(payload["docker_mode"]) == "":
		problem = "the docker mode field is required."
	}
	for _, label := range labels {
		if !e20cRunnerLabelPattern.MatchString(label) {
			problem = "the labels must be lowercase names."
		}
	}
	if problem != "" {
		im.warnings = append(im.warnings, "The GitHub runner settings of this server were not imported, because they are not valid: "+problem+" Set up GitHub runners on the server again.")

		return nil
	}

	uuid := e20cString(payload["uuid"])
	if !im.opts.PreserveUUIDs || uuid == "" {
		uuid = e20cNewID()
	} else {
		exists, err := e20cExists(ctx, "github_runner_configs", db.Values{"uuid": uuid})
		if err != nil {
			return err
		}
		if exists {
			uuid = ""
		}
	}

	attributes := e20cMapCopy(payload)
	delete(attributes, "github_app_uuid")
	attributes["server_id"] = server.ID
	attributes["github_app_id"] = githubAppID
	attributes["labels"] = labels
	attributes["is_enabled"] = false
	if uuid != "" {
		attributes["uuid"] = uuid
	} else {
		delete(attributes, "uuid")
	}
	values, err := e20cRow(models.GithubRunnerConfig{}, attributes)
	if err != nil {
		return fmt.Errorf("github runner config: %w", err)
	}
	if _, err := db.Table("github_runner_configs").InsertGetID(ctx, values); err != nil {
		return fmt.Errorf("insert the github runner config: %w", err)
	}

	return nil
}

var e20cRunnerLabelPattern = e20cRunnerLabel()

// e20cRunnerLabel is the label rule of the runner config validation.
func e20cRunnerLabel() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
}

// importServerSharedEnvVars writes the shared variables of the server.
func (im *e20cImporter) importServerSharedEnvVars(ctx context.Context, server *models.Server) error {
	for _, variable := range e20cMaps(e20Get(im.bundle, "shared_environment_variables.server")) {
		if err := im.createSharedVariable(ctx, variable, map[string]any{"type": "server", "server_id": server.ID}); err != nil {
			return err
		}
	}

	return nil
}

// importTeamSharedEnvVars writes the team variables of the bundle. A variable
// that the team already has keeps the value of this instance.
func (im *e20cImporter) importTeamSharedEnvVars(ctx context.Context) error {
	for _, variable := range e20cMaps(e20Get(im.bundle, "shared_environment_variables.team")) {
		key := e20cString(variable["key"])
		exists, err := e20cExists(ctx, "shared_environment_variables", db.Values{
			"type": "team", "team_id": im.opts.TeamID, "key": key,
		})
		if err != nil {
			return err
		}
		if exists {
			im.warnings = append(im.warnings, "Team shared variable "+key+" already exists on this instance. It keeps its value here, which can differ from the value on the source instance.")
			continue
		}
		if err := im.createSharedVariable(ctx, variable, map[string]any{"type": "team"}); err != nil {
			return err
		}
	}

	return nil
}

// createSharedVariable writes one shared variable with its scope.
func (im *e20cImporter) createSharedVariable(ctx context.Context, variable, scope map[string]any) error {
	attributes := map[string]any{
		"value":         variable["value"],
		"is_multiline":  e20cBool(variable["is_multiline"]),
		"is_literal":    e20cBool(variable["is_literal"]),
		"is_shown_once": e20cBool(variable["is_shown_once"]),
		"comment":       variable["comment"],
		"team_id":       im.opts.TeamID,
	}
	for column, value := range scope {
		attributes[column] = value
	}
	values, err := e20cRow(models.SharedEnvironmentVariable{}, attributes)
	if err != nil {
		return err
	}
	// The key setter of the model refuses the names that older versions
	// accepted, so the importer keeps the key as the source has it.
	values["key"] = e20cString(variable["key"])
	if _, err := db.Table("shared_environment_variables").InsertGetID(ctx, values); err != nil {
		return fmt.Errorf("insert shared variable %s: %w", e20cString(variable["key"]), err)
	}

	return nil
}

// e20cPreservedUUID returns the uuid of a payload when the import keeps ids, or
// a new one.
func e20cPreservedUUID(payload map[string]any, preserve bool) string {
	if preserve {
		if uuid := e20cString(payload["uuid"]); uuid != "" {
			return uuid
		}
	}

	return e20cNewID()
}

// e20cMapCopy returns a shallow copy of a payload object.
func e20cMapCopy(payload map[string]any) map[string]any {
	copied := make(map[string]any, len(payload))
	for key, value := range payload {
		copied[key] = value
	}

	return copied
}

// e20cBase64Decode decodes the standard base64 of an icon.
func e20cBase64Decode(text string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(text)
}
