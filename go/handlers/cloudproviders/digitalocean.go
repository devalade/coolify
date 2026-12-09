package cloudproviders

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
)

const (
	a18DigitalOceanNotFoundMessage = "DigitalOcean cloud provider token not found."
)

// a18DigitalOceanCreateFields are the fields a DigitalOcean create payload may
// carry.
var a18DigitalOceanCreateFields = []string{
	"cloud_provider_token_uuid",
	"cloud_provider_token_id",
	"region",
	"size",
	"image",
	"name",
	"private_key_uuid",
	"enable_ipv6",
	"monitoring",
	"digitalocean_ssh_key_ids",
	"cloud_init_script",
	"instant_validate",
}

// DigitalOceanRegions answers GET /api/v1/digitalocean/regions.
func DigitalOceanRegions(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "digitalocean", a18DigitalOceanNotFoundMessage)
	if failure != nil {
		return failure
	}

	regions, err := a18DigitalOcean(token.Token.Value).GetRegions(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch DigitalOcean regions.")
	}

	return web.JSON(regions)
}

// DigitalOceanSizes answers GET /api/v1/digitalocean/sizes.
func DigitalOceanSizes(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "digitalocean", a18DigitalOceanNotFoundMessage)
	if failure != nil {
		return failure
	}

	sizes, err := a18DigitalOcean(token.Token.Value).GetSizes(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch DigitalOcean sizes.")
	}

	return web.JSON(sizes)
}

// DigitalOceanImages answers GET /api/v1/digitalocean/images.
func DigitalOceanImages(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "digitalocean", a18DigitalOceanNotFoundMessage)
	if failure != nil {
		return failure
	}

	images, err := a18DigitalOcean(token.Token.Value).GetImages(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch DigitalOcean images.")
	}

	return web.JSON(images)
}

// DigitalOceanSSHKeys answers GET /api/v1/digitalocean/ssh-keys.
func DigitalOceanSSHKeys(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "digitalocean", a18DigitalOceanNotFoundMessage)
	if failure != nil {
		return failure
	}

	keys, err := a18DigitalOcean(token.Token.Value).GetSSHKeys(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch DigitalOcean SSH keys.")
	}

	return web.JSON(keys)
}

// DigitalOceanCreateServer answers POST /api/v1/servers/digitalocean.
func DigitalOceanCreateServer(r *web.Request) *web.Response {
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
	if errors := a18DigitalOceanCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	if a18Filled(input, "cloud_init_script") || a18Filled(input, "digitalocean_ssh_key_ids") {
		if !a18HasDeployAbility(r) {
			return a18DeployForbidden("A cloud-init script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.")
		}
	}

	if failure := a18EnsureServerCapacity(r.Context(), teamID); failure != nil {
		return failure
	}

	name := a18ServerName(input)
	enableIPv6 := a18BooleanOr(input, "enable_ipv6", true)
	monitoring := a18BooleanOr(input, "monitoring", true)
	instantValidate := a18InstantValidate(r, input)
	if instantValidate && !a18HasDeployAbility(r) {
		return a18DeployForbidden("Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission.")
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "digitalocean", a18TokenUUID(input))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18DigitalOceanNotFoundMessage)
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

	digitalOcean := a18DigitalOcean(token.Token.Value)
	sshKeyID, err := a18DigitalOceanSSHKeyID(r, digitalOcean, privateKey)
	if err != nil {
		return a18DigitalOceanCreateFailure(err)
	}
	sshKeys := a18UniqueInts(append([]int64{sshKeyID}, a18IntList(input, "digitalocean_ssh_key_ids")...))

	params := map[string]any{
		"name":       name,
		"region":     a18Text(input, "region"),
		"size":       a18Text(input, "size"),
		"image":      input["image"],
		"ssh_keys":   sshKeys,
		"ipv6":       enableIPv6,
		"monitoring": monitoring,
	}
	if script := a18Text(input, "cloud_init_script"); script != "" {
		params["user_data"] = script
	}

	droplet, err := digitalOcean.CreateDroplet(r.Context(), params)
	if err != nil {
		return a18DigitalOceanCreateFailure(err)
	}
	dropletID, _ := a18Number(droplet["id"])

	server := models.Server{
		Name:                      name,
		IP:                        models.PlaceholderIP,
		User:                      "root",
		Port:                      22,
		TeamID:                    teamID,
		PrivateKeyID:              privateKey.ID,
		CloudProviderTokenID:      &token.ID,
		DigitaloceanDropletID:     &dropletID,
		DigitaloceanDropletStatus: a18OptionalString(droplet["status"]),
	}
	if err := a18CreateServer(r.Context(), &server); err != nil {
		// A droplet without a server row is dropped, as deleteUntrackedDroplet does.
		_ = digitalOcean.DeleteDroplet(r.Context(), dropletID)

		return web.Fail(err)
	}

	// A droplet that never reports an address keeps the placeholder, so a
	// failure here does not undo the server.
	if ready, waitErr := digitalOcean.WaitForPublicIP(r.Context(), droplet, true, enableIPv6, 30, time.Second); waitErr == nil {
		if address := digitalOcean.GetPublicIPAddress(ready, true, enableIPv6); address != nil {
			status := a18OptionalString(ready["status"])
			if status == nil {
				status = server.DigitaloceanDropletStatus
			}
			server.IP = *address
			server.DigitaloceanDropletStatus = status
			if err := a18UpdateServerAddress(r, &server, "digitalocean_droplet_status", server.DigitaloceanDropletStatus); err != nil {
				return web.Fail(err)
			}
		}
	}

	if instantValidate {
		// ValidateNewCloudServerJob dispatches the SSH checks of task E-15.
	}

	audit.LogRequest(r, "api.digitalocean_droplet.created", map[string]any{
		"team_id":                 teamID,
		"server_uuid":             server.UUID,
		"server_name":             server.Name,
		"digitalocean_droplet_id": dropletID,
		"ip":                      server.IP,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":                    server.UUID,
		"digitalocean_droplet_id": dropletID,
		"ip":                      server.IP,
	}).WithStatus(http.StatusCreated)
}

// a18DigitalOceanSSHKeyID finds the account key that matches the private key,
// or uploads it.
func a18DigitalOceanSSHKeyID(r *web.Request, digitalOcean *cloud.DigitalOcean, privateKey models.PrivateKey) (int64, error) {
	md5Fingerprint := ""
	if privateKey.PrivateKey != nil {
		if fingerprint, err := models.GenerateMD5Fingerprint(privateKey.PrivateKey.Value); err == nil {
			md5Fingerprint = fingerprint
		}
	}

	keys, err := digitalOcean.GetSSHKeys(r.Context())
	if err != nil {
		return 0, err
	}
	for _, raw := range keys {
		key := a18MapValue(raw)
		if fingerprint, _ := key["fingerprint"].(string); fingerprint != "" && fingerprint == md5Fingerprint {
			id, _ := a18Number(key["id"])

			return id, nil
		}
	}

	uploaded, err := digitalOcean.UploadSSHKey(r.Context(), privateKey.Name, privateKey.PublicKey())
	if err != nil {
		return 0, err
	}
	id, _ := a18Number(uploaded["id"])

	return id, nil
}

// a18DigitalOceanCreateFailure maps a provider error of the create to its
// response.
func a18DigitalOceanCreateFailure(err error) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) {
		return a18RateLimit(err)
	}
	var apiError *cloud.APIError
	if errors.As(err, &apiError) {
		return web.JSON(map[string]any{
			"message":             "Failed to create DigitalOcean server. " + apiError.SafeMessage(),
			"provider_status":     apiError.Status,
			"provider_error_code": apiError.ErrorCode,
		}).WithStatus(http.StatusBadGateway)
	}

	return a18ProviderFailure("Failed to create DigitalOcean server.")
}

func a18DigitalOceanCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)

	for _, field := range []string{"region", "size", "private_key_uuid"} {
		if !a18Filled(input, field) {
			a18Required(errors, field)
		} else if _, isText := a18StringValue(input, field); !isText {
			a18MustBeString(errors, field)
		}
	}

	if !a18Filled(input, "image") {
		a18Required(errors, "image")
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

	for _, field := range []string{"enable_ipv6", "monitoring", "instant_validate"} {
		if raw, present := input[field]; present && raw != nil && !a18IsBooleanInput(raw) {
			a18MustBeBoolean(errors, field)
		}
	}

	if raw, present := input["digitalocean_ssh_key_ids"]; present && raw != nil {
		if list, isList := raw.([]any); !isList {
			a18MustBeArray(errors, "digitalocean_ssh_key_ids")
		} else {
			for index, value := range list {
				if _, isInteger := a18Number(value); !isInteger {
					a18MustBeInteger(errors, "digitalocean_ssh_key_ids."+strconv.Itoa(index))
				}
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

	a18ExtraFields(errors, input, a18DigitalOceanCreateFields)

	return errors
}
