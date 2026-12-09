package cloudproviders

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/cloud"
	"app/models"
)

const (
	a18VultrNotFoundMessage = "Vultr cloud provider token not found."
)

// a18VultrCreateFields are the fields a Vultr create payload may carry.
var a18VultrCreateFields = []string{
	"cloud_provider_token_uuid",
	"cloud_provider_token_id",
	"region",
	"plan",
	"os_id",
	"name",
	"private_key_uuid",
	"enable_ipv6",
	"disable_public_ipv4",
	"vultr_ssh_key_ids",
	"cloud_init_script",
	"instant_validate",
}

// VultrRegions answers GET /api/v1/vultr/regions.
func VultrRegions(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "vultr", a18VultrNotFoundMessage)
	if failure != nil {
		return failure
	}

	regions, err := a18Vultr(token.Token.Value).GetRegions(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch Vultr regions.")
	}

	return web.JSON(regions)
}

// VultrPlans answers GET /api/v1/vultr/plans.
func VultrPlans(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "vultr", a18VultrNotFoundMessage)
	if failure != nil {
		return failure
	}

	plans, err := a18Vultr(token.Token.Value).GetPlans(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch Vultr plans.")
	}

	return web.JSON(plans)
}

// VultrOperatingSystems answers GET /api/v1/vultr/os.
func VultrOperatingSystems(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "vultr", a18VultrNotFoundMessage)
	if failure != nil {
		return failure
	}

	systems, err := a18Vultr(token.Token.Value).GetOperatingSystems(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch Vultr operating systems.")
	}

	return web.JSON(systems)
}

// VultrSSHKeys answers GET /api/v1/vultr/ssh-keys.
func VultrSSHKeys(r *web.Request) *web.Response {
	token, failure := a18CatalogToken(r, "vultr", a18VultrNotFoundMessage)
	if failure != nil {
		return failure
	}

	keys, err := a18Vultr(token.Token.Value).GetSSHKeys(r.Context())
	if err != nil {
		return a18ProviderFailure("Failed to fetch Vultr SSH keys.")
	}

	return web.JSON(keys)
}

// VultrCreateServer answers POST /api/v1/servers/vultr. The PHP controller
// checks no create policy here, only the view policy of the token, and this
// keeps that behavior.
func VultrCreateServer(r *web.Request) *web.Response {
	teamID, ok := a18TeamID(r)
	if !ok {
		return a18InvalidToken()
	}

	input, bad := a18Body(r)
	if bad != nil {
		return bad
	}
	if errors := a18VultrCreateErrors(input); !errors.empty() {
		return errors.response()
	}

	if a18Filled(input, "cloud_init_script") || a18Filled(input, "vultr_ssh_key_ids") {
		if !a18HasDeployAbility(r) {
			return a18DeployForbidden("A cloud-init script or extra SSH keys run as root on the new server, so it needs a token with the deploy permission.")
		}
	}

	if failure := a18EnsureServerCapacity(r.Context(), teamID); failure != nil {
		return failure
	}

	name := a18ServerName(input)
	enableIPv6 := a18BooleanDefault(input, "enable_ipv6", true)
	disablePublicIPv4 := a18BooleanDefault(input, "disable_public_ipv4", false)
	instantValidate := a18InstantValidate(r, input)
	if instantValidate && !a18HasDeployAbility(r) {
		return a18DeployForbidden("Instant validation installs Docker and starts the proxy on the new server, so it needs a token with the deploy permission.")
	}

	if disablePublicIPv4 && !enableIPv6 {
		return web.JSON(map[string]any{
			"message": a18ValidationMessage,
			"errors": a18Errors{
				"enable_ipv6": {"Enable IPv6 when disabling public IPv4."},
			},
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	token, found, err := a18TokenByUUID(r.Context(), teamID, "vultr", a18TokenUUID(input))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a18NotFound(a18VultrNotFoundMessage)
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

	vultr := a18Vultr(token.Token.Value)
	publicKey := privateKey.PublicKey()
	sshKeyID, err := a18VultrSSHKeyID(r, vultr, privateKey.Name, publicKey)
	if err != nil {
		return a18VultrCreateFailure(err)
	}
	sshKeys := a18UniqueStrings(append([]string{sshKeyID}, a18StringList(input, "vultr_ssh_key_ids")...))

	osID := intValue(input, "os_id")
	params := map[string]any{
		"region":              a18Text(input, "region"),
		"plan":                a18Text(input, "plan"),
		"os_id":               osID,
		"label":               name,
		"hostname":            name,
		"sshkey_id":           sshKeys,
		"enable_ipv6":         enableIPv6,
		"disable_public_ipv4": disablePublicIPv4,
	}
	if script := a18Text(input, "cloud_init_script"); script != "" {
		params["user_data"] = script
	}

	instance, err := vultr.CreateInstance(r.Context(), params)
	if err != nil {
		return a18VultrCreateFailure(err)
	}
	instanceID := strconvFor(instance["id"])

	ipAddress := models.PlaceholderIP
	if address := vultr.GetPublicIP(instance, disablePublicIPv4, enableIPv6); address != nil {
		ipAddress = *address
	}

	server := models.Server{
		Name:                 name,
		IP:                   ipAddress,
		User:                 "root",
		Port:                 22,
		TeamID:               teamID,
		PrivateKeyID:         privateKey.ID,
		CloudProviderTokenID: &token.ID,
		VultrInstanceID:      &instanceID,
		VultrInstanceStatus:  a18OptionalString(instance["status"]),
	}
	if err := a18CreateServer(r.Context(), &server); err != nil {
		_ = vultr.DeleteInstance(r.Context(), instanceID)

		return web.Fail(err)
	}

	if ready, waitErr := vultr.WaitForPublicIP(r.Context(), instance, disablePublicIPv4, enableIPv6, 6, time.Second); waitErr == nil {
		if address := vultr.GetPublicIP(ready, disablePublicIPv4, enableIPv6); address != nil && *address != server.IP {
			status := a18OptionalString(ready["status"])
			if status == nil {
				status = server.VultrInstanceStatus
			}
			server.IP = *address
			server.VultrInstanceStatus = status
			if err := a18UpdateServerAddress(r, &server, "vultr_instance_status", server.VultrInstanceStatus); err != nil {
				return web.Fail(err)
			}
		}
	}

	if instantValidate {
		// ValidateNewCloudServerJob dispatches the SSH checks of task E-15.
	}

	audit.LogRequest(r, "api.vultr_server.created", map[string]any{
		"team_id":           teamID,
		"server_uuid":       server.UUID,
		"server_name":       server.Name,
		"vultr_instance_id": instanceID,
		"ip":                server.IP,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":              server.UUID,
		"vultr_instance_id": instanceID,
		"ip":                server.IP,
	}).WithStatus(http.StatusCreated)
}

// a18VultrSSHKeyID finds the account key whose public key matches, or uploads
// it. Vultr has no fingerprint, so the key type and data are compared.
func a18VultrSSHKeyID(r *web.Request, vultr *cloud.Vultr, name, publicKey string) (string, error) {
	keys, err := vultr.GetSSHKeys(r.Context())
	if err != nil {
		return "", err
	}
	normalized := a18NormalizePublicKey(publicKey)
	for _, raw := range keys {
		key := a18MapValue(raw)
		if stored, _ := key["ssh_key"].(string); a18NormalizePublicKey(stored) == normalized {
			return strconvFor(key["id"]), nil
		}
	}

	uploaded, err := vultr.UploadSSHKey(r.Context(), name, publicKey)
	if err != nil {
		return "", err
	}

	return strconvFor(uploaded["id"]), nil
}

// a18NormalizePublicKey is the key type and data, without the comment.
func a18NormalizePublicKey(publicKey string) string {
	fields := strings.Fields(strings.TrimSpace(publicKey))
	if len(fields) > 2 {
		fields = fields[:2]
	}

	return strings.Join(fields, " ")
}

func a18VultrCreateFailure(err error) *web.Response {
	var rateLimit *cloud.RateLimitError
	if errors.As(err, &rateLimit) {
		return a18RateLimit(err)
	}
	var apiError *cloud.APIError
	if errors.As(err, &apiError) {
		return web.JSON(map[string]any{
			"message":             "Failed to create Vultr server. " + apiError.SafeMessage(),
			"provider_status":     apiError.Status,
			"provider_error_code": apiError.ErrorCode,
		}).WithStatus(http.StatusBadGateway)
	}

	return a18ProviderFailure("Failed to create Vultr server.")
}

func a18VultrCreateErrors(input map[string]any) a18Errors {
	errors := a18Errors{}
	a18TokenReferenceErrors(errors, input)

	for _, field := range []string{"region", "plan", "private_key_uuid"} {
		if !a18Filled(input, field) {
			a18Required(errors, field)
		} else if _, isText := a18StringValue(input, field); !isText {
			a18MustBeString(errors, field)
		}
	}

	if !a18Filled(input, "os_id") {
		a18Required(errors, "os_id")
	} else if _, isInteger := a18IntegerValue(input, "os_id"); !isInteger {
		a18MustBeInteger(errors, "os_id")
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

	for _, field := range []string{"enable_ipv6", "disable_public_ipv4", "instant_validate"} {
		if raw, present := input[field]; present && raw != nil && !a18IsBooleanInput(raw) {
			a18MustBeBoolean(errors, field)
		}
	}

	if raw, present := input["vultr_ssh_key_ids"]; present && raw != nil {
		if list, isList := raw.([]any); !isList {
			a18MustBeArray(errors, "vultr_ssh_key_ids")
		} else {
			for index, value := range list {
				if _, isText := value.(string); !isText {
					a18MustBeString(errors, "vultr_ssh_key_ids."+strconv.Itoa(index))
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

	a18ExtraFields(errors, input, a18VultrCreateFields)

	return errors
}

// strconvFor renders a provider id that may arrive as a number or a string.
func strconvFor(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if number, ok := a18Number(value); ok {
		return strconv.FormatInt(number, 10)
	}

	return ""
}
