package cloudproviders

import (
	"errors"
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
)

const (
	a18HetznerNotFoundMessage = "Hetzner cloud provider token not found."
)

// a18HetznerCreateFields are the fields a Hetzner create payload may carry.
var a18HetznerCreateFields = []string{
	"cloud_provider_token_uuid",
	"cloud_provider_token_id",
	"location",
	"server_type",
	"image",
	"name",
	"private_key_uuid",
	"enable_ipv4",
	"enable_ipv6",
	"enable_backups",
	"hetzner_ssh_key_ids",
	"hetzner_firewall_ids",
	"hetzner_network_ids",
	"cloud_init_script",
	"instant_validate",
}

// HetznerLocations answers GET /api/v1/hetzner/locations.
func HetznerLocations(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "hetzner", a18HetznerNotFoundMessage)
	if failure != nil {
		return failure
	}

	locations, err := a18Hetzner(token.Token.Value).GetLocations(r.Context())
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner locations.")
	}

	return web.JSON(locations)
}

// HetznerServerTypes answers GET /api/v1/hetzner/server-types.
func HetznerServerTypes(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	input := a18QueryInput(r)
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)
	var location *string
	if value, present := input["location"]; present && value != nil {
		text, isText := value.(string)
		if !isText {
			a18MustBeString(errors, "location")
		} else {
			location = &text
		}
	}
	if !errors.empty() {
		return errors.response()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "hetzner", a18TokenUUID(input))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18HetznerNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	serverTypes, err := a18Hetzner(token.Token.Value).GetServerTypes(r.Context(), location, false)
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner server types.")
	}

	return web.JSON(serverTypes)
}

// HetznerImages answers GET /api/v1/hetzner/images.
func HetznerImages(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "hetzner", a18HetznerNotFoundMessage)
	if failure != nil {
		return failure
	}

	images, err := a18Hetzner(token.Token.Value).GetImages(r.Context())
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner images.")
	}

	kept := make([]any, 0, len(images))
	for _, image := range images {
		entry := a18MapValue(image)
		if imageType, present := entry["type"]; present && imageType != "system" {
			continue
		}
		if deprecated, _ := entry["deprecated"].(bool); deprecated {
			continue
		}
		kept = append(kept, image)
	}

	return web.JSON(kept)
}

// HetznerSSHKeys answers GET /api/v1/hetzner/ssh-keys.
func HetznerSSHKeys(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "hetzner", a18HetznerNotFoundMessage)
	if failure != nil {
		return failure
	}

	keys, err := a18Hetzner(token.Token.Value).GetSSHKeys(r.Context())
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner SSH keys.")
	}

	return web.JSON(keys)
}

// HetznerFirewalls answers GET /api/v1/hetzner/firewalls.
func HetznerFirewalls(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "hetzner", a18HetznerNotFoundMessage)
	if failure != nil {
		return failure
	}

	firewalls, err := a18Hetzner(token.Token.Value).GetFirewalls(r.Context())
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner firewalls.")
	}

	return web.JSON(firewalls)
}

// HetznerNetworks answers GET /api/v1/hetzner/networks.
func HetznerNetworks(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "hetzner", a18HetznerNotFoundMessage)
	if failure != nil {
		return failure
	}

	networks, err := a18Hetzner(token.Token.Value).GetNetworks(r.Context())
	if err != nil {
		return a18HetznerFailure(err, "Failed to fetch Hetzner networks.")
	}

	return web.JSON(networks)
}

// HetznerCreateServer answers POST /api/v1/servers/hetzner.
func HetznerCreateServer(r *web.Request) *web.Response {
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
	if errors := a18HetznerCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	if a18Filled(input, "cloud_init_script") || a18Filled(input, "hetzner_ssh_key_ids") {
		if !a18HasDeployAbility(r) {
			return a18DeployForbidden("A cloud-init script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.")
		}
	}

	if failure := a18EnsureServerCapacity(r.Context(), teamID); failure != nil {
		return failure
	}

	name := a18ServerName(input)
	enableIPv4 := a18BooleanDefault(input, "enable_ipv4", true)
	enableIPv6 := a18BooleanDefault(input, "enable_ipv6", true)
	enableBackups := a18BooleanDefault(input, "enable_backups", false)
	instantValidate := a18InstantValidate(r, input)
	if instantValidate && !a18HasDeployAbility(r) {
		return a18DeployForbidden("Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission.")
	}

	if !enableIPv4 && !enableIPv6 {
		return web.JSON(map[string]any{
			"message": a18ValidationMessage,
			"errors": a18Errors{
				"enable_ipv4": {"Enable at least one public IP protocol."},
				"enable_ipv6": {"Enable at least one public IP protocol."},
			},
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "hetzner", a18TokenUUID(input))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18HetznerNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return failure
	}

	keyUUID, _ := a18StringValue(input, "private_key_uuid")
	privateKey, found, err := a18PrivateKeyByUUID(r.Context(), teamID, keyUUID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound("Private key not found.")
	}

	hetzner := a18Hetzner(token.Token.Value)
	publicKey := privateKey.PublicKey()
	md5Fingerprint := ""
	if privateKey.PrivateKey != nil {
		if fingerprint, fingerprintErr := models.GenerateMD5Fingerprint(privateKey.PrivateKey.Value); fingerprintErr == nil {
			md5Fingerprint = fingerprint
		}
	}

	existingKeys, err := hetzner.GetSSHKeys(r.Context())
	if err != nil {
		return a18HetznerCreateFailure(err)
	}
	var sshKeyID int64
	for _, raw := range existingKeys {
		key := a18MapValue(raw)
		if fingerprint, _ := key["fingerprint"].(string); fingerprint == md5Fingerprint && md5Fingerprint != "" {
			sshKeyID, _ = a18Number(key["id"])

			break
		}
	}
	if sshKeyID == 0 {
		uploaded, err := hetzner.UploadSSHKey(r.Context(), privateKey.Name, publicKey)
		if err != nil {
			return a18HetznerCreateFailure(err)
		}
		sshKeyID, _ = a18Number(uploaded["id"])
	}

	sshKeys := a18UniqueInts(append([]int64{sshKeyID}, a18IntList(input, "hetzner_ssh_key_ids")...))
	params := map[string]any{
		"name":               name,
		"server_type":        a18Text(input, "server_type"),
		"image":              intValue(input, "image"),
		"location":           a18Text(input, "location"),
		"start_after_create": true,
		"ssh_keys":           sshKeys,
		"public_net": map[string]any{
			"enable_ipv4": enableIPv4,
			"enable_ipv6": enableIPv6,
		},
	}
	if firewallIDs := a18UniqueInts(a18IntList(input, "hetzner_firewall_ids")); len(firewallIDs) > 0 {
		firewalls := make([]any, 0, len(firewallIDs))
		for _, id := range firewallIDs {
			firewalls = append(firewalls, map[string]any{"firewall": id})
		}
		params["firewalls"] = firewalls
	}
	if networkIDs := a18UniqueInts(a18IntList(input, "hetzner_network_ids")); len(networkIDs) > 0 {
		params["networks"] = networkIDs
	}
	if script := a18Text(input, "cloud_init_script"); script != "" {
		params["user_data"] = script
	}

	created, err := hetzner.CreateServer(r.Context(), params)
	if err != nil {
		return a18HetznerCreateFailure(err)
	}

	hetznerID, _ := a18Number(created["id"])
	publicNet := a18MapValue(created["public_net"])
	ipAddress := ""
	if enableIPv4 {
		ipAddress, _ = a18MapValue(publicNet["ipv4"])["ip"].(string)
	}
	if ipAddress == "" && enableIPv6 {
		if network, ok := a18MapValue(publicNet["ipv6"])["ip"].(string); ok {
			if address := cloud.HetznerIPv6Address(&network); address != nil {
				ipAddress = *address
			}
		}
	}
	if ipAddress == "" {
		// No address means the server cannot be reached, so the order is
		// dropped as a failure, as the controller does.
		if hetznerID != 0 {
			_ = hetzner.DeleteServer(r.Context(), hetznerID)
		}

		return web.JSON(map[string]string{"message": "Failed to create Hetzner server."}).WithStatus(http.StatusInternalServerError)
	}

	server := models.Server{
		Name:                 name,
		IP:                   ipAddress,
		User:                 "root",
		Port:                 22,
		TeamID:               teamID,
		PrivateKeyID:         privateKey.ID,
		CloudProviderTokenID: &token.ID,
		HetznerServerID:      &hetznerID,
		HetznerServerStatus:  a18OptionalString(created["status"]),
	}
	if err := a18CreateServer(r.Context(), &server); err != nil {
		_ = hetzner.DeleteServer(r.Context(), hetznerID)

		return web.Fail(err)
	}

	if enableBackups {
		// A backup that could not be enabled leaves the server as created.
		_, _ = hetzner.EnableServerBackup(r.Context(), hetznerID)
	}
	if instantValidate {
		// ValidateNewCloudServerJob dispatches the SSH checks of task E-15 on
		// the queue.
	}

	audit.LogRequest(r, "api.hetzner_server.created", map[string]any{
		"team_id":           teamID,
		"server_uuid":       server.UUID,
		"server_name":       server.Name,
		"hetzner_server_id": hetznerID,
		"ip":                ipAddress,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":              server.UUID,
		"hetzner_server_id": hetznerID,
		"ip":                ipAddress,
	}).WithStatus(http.StatusCreated)
}

// a18HetznerCreateFailure maps a Hetzner error of the create flow: a rate limit
// is a 429, a rejected request a 502, and anything else the failure message.
func a18HetznerCreateFailure(err error) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) {
		return a18RateLimit(err)
	}

	return a18HetznerFailure(err, "Failed to create Hetzner server.")
}

func a18HetznerCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)

	for _, field := range []string{"location", "server_type", "private_key_uuid"} {
		if !a18Filled(input, field) {
			a18Required(errors, field)
		} else if _, isText := a18StringValue(input, field); !isText {
			a18MustBeString(errors, field)
		}
	}

	if !a18Filled(input, "image") {
		a18Required(errors, "image")
	} else if _, isInteger := a18IntegerValue(input, "image"); !isInteger {
		a18MustBeInteger(errors, "image")
	}

	if raw, present := input["name"]; present && raw != nil {
		if name, isText := raw.(string); !isText {
			a18MustBeString(errors, "name")
		} else if len([]rune(name)) > 253 {
			a18MustNotExceedCharacters(errors, "name", 253)
		} else {
			a18CheckHostname(errors, "name", name)
		}
	}

	for _, field := range []string{"enable_ipv4", "enable_ipv6", "enable_backups", "instant_validate"} {
		if raw, present := input[field]; present && raw != nil && !a18IsBooleanInput(raw) {
			a18MustBeBoolean(errors, field)
		}
	}

	for _, field := range []string{"hetzner_ssh_key_ids", "hetzner_firewall_ids", "hetzner_network_ids"} {
		raw, present := input[field]
		if !present || raw == nil {
			continue
		}
		list, isList := raw.([]any)
		if !isList {
			a18MustBeArray(errors, field)

			continue
		}
		for index, value := range list {
			if _, isInteger := a18Number(value); !isInteger {
				a18MustBeInteger(errors, field+"."+strconv.Itoa(index))
			}
		}
	}

	if raw, present := input["cloud_init_script"]; present && raw != nil {
		if text, isText := raw.(string); !isText {
			a18MustBeString(errors, "cloud_init_script")
		} else {
			a18CheckCloudInit(errors, "cloud_init_script", text)
		}
	}

	a18ExtraFields(errors, input, a18HetznerCreateFields)

	return errors
}

// intValue reads an integer input that validation already accepted.
func intValue(input map[string]any, key string) int64 {
	value, _ := a18IntegerValue(input, key)

	return value
}
