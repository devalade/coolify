package cloudproviders

import (
	"errors"
	"net/http"
	"time"

	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
)

const (
	a18HostingerNotFoundMessage = "Hostinger cloud provider token not found."
)

// a18HostingerCreateFields are the fields a Hostinger create payload may carry.
var a18HostingerCreateFields = []string{
	"cloud_provider_token_uuid",
	"cloud_provider_token_id",
	"item_id",
	"data_center_id",
	"template_id",
	"name",
	"private_key_uuid",
	"enable_backups",
	"public_key_ids",
	"post_install_script_id",
	"instant_validate",
}

// HostingerDataCenters answers GET /api/v1/hostinger/data-centers.
func HostingerDataCenters(r *web.Request) *web.Response {
	return a18HostingerData(r, "data centers", func(hostinger *cloud.Hostinger) (any, error) {
		return hostinger.GetDataCenters(r.Context())
	})
}

// HostingerCatalog answers GET /api/v1/hostinger/catalog.
func HostingerCatalog(r *web.Request) *web.Response {
	return a18HostingerData(r, "catalog", func(hostinger *cloud.Hostinger) (any, error) {
		return hostinger.GetCatalogItems(r.Context())
	})
}

// HostingerTemplates answers GET /api/v1/hostinger/templates.
func HostingerTemplates(r *web.Request) *web.Response {
	return a18HostingerData(r, "templates", func(hostinger *cloud.Hostinger) (any, error) {
		return hostinger.GetTemplates(r.Context())
	})
}

// HostingerSSHKeys answers GET /api/v1/hostinger/ssh-keys.
func HostingerSSHKeys(r *web.Request) *web.Response {
	return a18HostingerData(r, "SSH keys", func(hostinger *cloud.Hostinger) (any, error) {
		return hostinger.GetPublicKeys(r.Context())
	})
}

// HostingerPostInstallScripts answers GET /api/v1/hostinger/post-install-scripts.
func HostingerPostInstallScripts(r *web.Request) *web.Response {
	return a18HostingerData(r, "post-install scripts", func(hostinger *cloud.Hostinger) (any, error) {
		return hostinger.GetPostInstallScripts(r.Context())
	})
}

// a18HostingerData runs one catalog read of the Hostinger account.
func a18HostingerData(r *web.Request, resource string, read func(*cloud.Hostinger) (any, error)) *web.Response {
	token, failure := a18HostingerToken(r)
	if failure != nil {
		return failure
	}

	payload, err := read(a18Hostinger(token.Token.Value))
	if err != nil {
		return a18HostingerReadFailure(err, resource)
	}

	return web.JSON(payload)
}

// HostingerCreateServer answers POST /api/v1/servers/hostinger.
func HostingerCreateServer(r *web.Request) *web.Response {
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
	if errors := a18HostingerCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	if a18Filled(input, "post_install_script_id") || a18Filled(input, "public_key_ids") {
		if !a18HasDeployAbility(r) {
			return a18DeployForbidden("A post-install script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.")
		}
	}

	instantValidate := a18InstantValidate(r, input)
	if instantValidate && !a18HasDeployAbility(r) {
		return a18DeployForbidden("Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission.")
	}

	if failure := a18EnsureServerCapacity(r.Context(), teamID); failure != nil {
		return failure
	}

	token, failure := a18HostingerToken(r)
	if failure != nil {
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

	name := a18ServerName(input)
	hostinger := a18Hostinger(token.Token.Value)
	setup := map[string]any{
		"data_center_id": intValue(input, "data_center_id"),
		"template_id":    intValue(input, "template_id"),
		"hostname":       name,
		"enable_backups": a18BoolValue(input, "enable_backups"),
		"public_key": map[string]any{
			"name": privateKey.Name,
			"key":  privateKey.PublicKey(),
		},
	}
	if a18Filled(input, "post_install_script_id") {
		setup["post_install_script_id"] = intValue(input, "post_install_script_id")
	}

	virtualMachine, err := hostinger.PurchaseVirtualMachine(r.Context(), map[string]any{
		"item_id": a18Text(input, "item_id"),
		"setup":   setup,
	})
	if err != nil {
		return a18HostingerCreateFailure(err, 0)
	}
	virtualMachineID, _ := a18Number(virtualMachine["id"])

	server := models.Server{
		Name:                          name,
		IP:                            models.PlaceholderIP,
		User:                          "root",
		Port:                          22,
		TeamID:                        teamID,
		PrivateKeyID:                  privateKey.ID,
		CloudProviderTokenID:          &token.ID,
		HostingerVirtualMachineID:     &virtualMachineID,
		HostingerVirtualMachineStatus: a18OptionalString(virtualMachine["state"]),
	}
	if err := a18CreateServer(r.Context(), &server); err != nil {
		return a18HostingerCreateFailure(err, virtualMachineID)
	}

	if publicKeyIDs := a18IntList(input, "public_key_ids"); len(publicKeyIDs) > 0 {
		_, _ = hostinger.AttachPublicKeys(r.Context(), virtualMachineID, publicKeyIDs)
	}
	if ready, waitErr := hostinger.WaitForPublicIP(r.Context(), virtualMachine, 10, time.Second); waitErr == nil {
		if address := hostinger.GetPublicIPAddress(ready); address != nil {
			status := a18OptionalString(ready["state"])
			if status == nil {
				status = server.HostingerVirtualMachineStatus
			}
			server.IP = *address
			server.HostingerVirtualMachineStatus = status
			if err := a18UpdateServerAddress(r, &server, "hostinger_virtual_machine_status", server.HostingerVirtualMachineStatus); err != nil {
				return web.Fail(err)
			}
		}
	}

	if instantValidate {
		// ValidateNewCloudServerJob dispatches the SSH checks of task E-15.
	}

	audit.LogRequest(r, "api.hostinger_virtual_machine.created", map[string]any{
		"team_id":                      teamID,
		"server_uuid":                  server.UUID,
		"server_name":                  server.Name,
		"hostinger_virtual_machine_id": virtualMachineID,
		"ip":                           server.IP,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":                         server.UUID,
		"hostinger_virtual_machine_id": virtualMachineID,
		"ip":                           server.IP,
		"provisioning":                 server.IP == models.PlaceholderIP,
	}).WithStatus(http.StatusCreated)
}

// a18HostingerToken resolves the token of a catalog read or a create.
func a18HostingerToken(r *web.Request) (models.CloudProviderToken, *web.Response) {
	teamID, ok := a18TeamID(r)
	if !ok {
		return models.CloudProviderToken{}, a18InvalidToken()
	}

	input := a18QueryInput(r)
	if body, bad := a18BodyRead(r); bad == nil {
		for key, value := range body {
			input[key] = value
		}
	}
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)
	if !errors.empty() {
		return models.CloudProviderToken{}, errors.response()
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "hostinger", a18TokenUUID(input))
	if err != nil {
		return models.CloudProviderToken{}, web.Fail(err)
	}
	if !found {
		return models.CloudProviderToken{}, a18NotFound(a18HostingerNotFoundMessage)
	}
	if failure := a18RequireAdmin(r, token.TeamID); failure != nil {
		return models.CloudProviderToken{}, failure
	}

	return token, nil
}

// a18HostingerReadFailure maps a catalog read error.
func a18HostingerReadFailure(err error, resource string) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) {
		return a18RateLimit(err)
	}
	var hostingerError *cloud.HostingerError
	if errors.As(err, &hostingerError) {
		if hostingerError.Status == http.StatusUnauthorized || hostingerError.Status == http.StatusForbidden {
			return web.JSON(map[string]string{
				"message": "Hostinger denied access to " + resource + ": " + hostingerError.Message,
			}).WithStatus(http.StatusForbidden)
		}
	}

	return web.JSON(map[string]string{
		"message": "Failed to fetch Hostinger " + resource + ".",
	}).WithStatus(http.StatusInternalServerError)
}

// a18HostingerCreateFailure maps a create error. virtualMachineID is the VPS
// that Hostinger already sold, when there is one.
func a18HostingerCreateFailure(err error, virtualMachineID int64) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) {
		return a18RateLimit(err)
	}

	body := map[string]any{"message": "Failed to create Hostinger server."}
	if virtualMachineID != 0 {
		body["message"] = "The Hostinger VPS was purchased but could not be saved in Coolify. Manage it in hPanel."
		body["hostinger_virtual_machine_id"] = virtualMachineID
	}

	return web.JSON(body).WithStatus(http.StatusInternalServerError)
}

func a18HostingerCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)

	if !a18Filled(input, "item_id") {
		a18Required(errors, "item_id")
	} else if _, isText := a18StringValue(input, "item_id"); !isText {
		a18MustBeString(errors, "item_id")
	}

	for _, field := range []string{"data_center_id", "template_id"} {
		if !a18Filled(input, field) {
			a18Required(errors, field)
		} else if _, isInteger := a18IntegerValue(input, field); !isInteger {
			a18MustBeInteger(errors, field)
		}
	}

	if !a18Filled(input, "private_key_uuid") {
		a18Required(errors, "private_key_uuid")
	} else if _, isText := a18StringValue(input, "private_key_uuid"); !isText {
		a18MustBeString(errors, "private_key_uuid")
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

	for _, field := range []string{"enable_backups", "instant_validate"} {
		if raw, present := input[field]; present && raw != nil && !a18IsBooleanInput(raw) {
			a18MustBeBoolean(errors, field)
		}
	}

	if raw, present := input["public_key_ids"]; present && raw != nil {
		if list, isList := raw.([]any); !isList {
			a18MustBeArray(errors, "public_key_ids")
		} else {
			for index, value := range list {
				if _, isInteger := a18Number(value); !isInteger {
					a18MustBeInteger(errors, "public_key_ids."+a18Index(index))
				}
			}
		}
	}

	if raw, present := input["post_install_script_id"]; present && raw != nil {
		if _, isInteger := a18IntegerValue(input, "post_install_script_id"); !isInteger {
			a18MustBeInteger(errors, "post_install_script_id")
		}
	}

	a18ExtraFields(errors, input, a18HostingerCreateFields)

	return errors
}
