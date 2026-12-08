package cloud

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Vultr is the Vultr API client.
type Vultr struct {
	Token  string
	Client *Client
}

// NewVultr returns a Vultr client for an API token.
func NewVultr(token string) *Vultr {
	return &Vultr{Token: token, Client: NewClient()}
}

func (v *Vultr) request(ctx context.Context, method, endpoint string, query url.Values, body any) (*Response, error) {
	target := VultrBaseURL + endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	headers := http.Header{"Authorization": {"Bearer " + v.Token}}
	var payload []byte
	if method != http.MethodGet && method != http.MethodDelete {
		encoded, err := encodeJSON(body)
		if err != nil {
			return nil, fmt.Errorf("encode vultr request %s: %w", endpoint, err)
		}
		payload = encoded
		headers.Set("Content-Type", "application/json")
	}

	response, err := v.Client.doRequest(ctx, method, target, headers, payload)
	if err != nil {
		return nil, fmt.Errorf("vultr %s %s: %w", method, endpoint, err)
	}
	if response.Successful() {
		return response, nil
	}

	if response.StatusCode == http.StatusTooManyRequests {
		return nil, rateLimitError(response, v.Client.now())
	}

	bodyJSON := response.JSON()
	message, present := jsonString(jsonField(bodyJSON, "error"))
	if !present {
		message = "Unknown error"
	}

	return nil, newAPIError("Vultr", message, response.StatusCode, nil, nil)
}

func (v *Vultr) requestPaginated(ctx context.Context, endpoint, resourceKey string) ([]any, error) {
	results := []any{}
	cursor := ""

	for {
		query := url.Values{"per_page": {"100"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}

		response, err := v.request(ctx, http.MethodGet, endpoint, query, nil)
		if err != nil {
			return nil, err
		}

		body := response.JSON()
		results = append(results, jsonList(jsonField(body, resourceKey))...)

		next, _ := jsonString(jsonField(body, "meta", "links", "next"))
		cursor = cursorFromNextLink(next)
		if cursor == "" {
			return results, nil
		}
	}
}

func cursorFromNextLink(next string) string {
	if strings.TrimSpace(next) == "" {
		return ""
	}

	parsed, err := url.Parse(next)
	if err != nil {
		return ""
	}

	return parsed.Query().Get("cursor")
}

// GetRegions lists the regions.
func (v *Vultr) GetRegions(ctx context.Context) ([]any, error) {
	return v.requestPaginated(ctx, "/regions", "regions")
}

// GetPlans lists the plans.
func (v *Vultr) GetPlans(ctx context.Context) ([]any, error) {
	return v.requestPaginated(ctx, "/plans", "plans")
}

// GetOperatingSystems lists the operating systems.
func (v *Vultr) GetOperatingSystems(ctx context.Context) ([]any, error) {
	return v.requestPaginated(ctx, "/os", "os")
}

// GetSSHKeys lists the SSH keys of the account.
func (v *Vultr) GetSSHKeys(ctx context.Context) ([]any, error) {
	return v.requestPaginated(ctx, "/ssh-keys", "ssh_keys")
}

// UploadSSHKey adds an SSH key and returns it.
func (v *Vultr) UploadSSHKey(ctx context.Context, name, publicKey string) (map[string]any, error) {
	response, err := v.request(ctx, http.MethodPost, "/ssh-keys", nil, map[string]any{
		"name":    name,
		"ssh_key": publicKey,
	})
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "ssh_key")), nil
}

// CreateInstance creates an instance. Vultr takes user_data base64 encoded.
func (v *Vultr) CreateInstance(ctx context.Context, params map[string]any) (map[string]any, error) {
	if userData, ok := params["user_data"].(string); ok && userData != "" {
		params["user_data"] = base64.StdEncoding.EncodeToString([]byte(userData))
	}

	response, err := v.request(ctx, http.MethodPost, "/instances", nil, params)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "instance")), nil
}

// WaitForPublicIP polls an instance until it has a usable public address.
func (v *Vultr) WaitForPublicIP(ctx context.Context, instance map[string]any, disablePublicIPv4, enableIPv6 bool, attempts int, wait time.Duration) (map[string]any, error) {
	if v.GetPublicIP(instance, disablePublicIPv4, enableIPv6) != nil || instance["id"] == nil {
		return instance, nil
	}

	id, ok := jsonString(instance["id"])
	if !ok {
		return instance, nil
	}

	for attempt := 0; attempt < attempts; attempt++ {
		if err := v.Client.sleep(ctx, wait); err != nil {
			return nil, err
		}

		refreshed, err := v.GetInstance(ctx, id)
		if err != nil {
			return nil, err
		}
		instance = refreshed

		if v.GetPublicIP(instance, disablePublicIPv4, enableIPv6) != nil {
			return instance, nil
		}
	}

	return instance, nil
}

// GetPublicIP returns the usable address of an instance, IPv4 before IPv6.
func (v *Vultr) GetPublicIP(instance map[string]any, disablePublicIPv4, enableIPv6 bool) *string {
	if address, ok := jsonString(instance["main_ip"]); ok {
		if !disablePublicIPv4 && usableIP(&address) {
			return &address
		}
	}

	if address, ok := jsonString(instance["v6_main_ip"]); ok {
		if enableIPv6 && usableIP(&address) {
			return &address
		}
	}

	return nil
}

// GetInstance reads one instance.
func (v *Vultr) GetInstance(ctx context.Context, instanceID string) (map[string]any, error) {
	response, err := v.request(ctx, http.MethodGet, "/instances/"+url.PathEscape(instanceID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "instance")), nil
}

// StartInstance starts an instance.
func (v *Vultr) StartInstance(ctx context.Context, instanceID string) (map[string]any, error) {
	response, err := v.request(ctx, http.MethodPost, "/instances/"+url.PathEscape(instanceID)+"/start", nil, nil)
	if err != nil {
		return nil, err
	}

	if len(response.Body) == 0 {
		return map[string]any{}, nil
	}
	body := jsonMap(response.JSON())
	if body == nil {
		body = map[string]any{}
	}

	return body, nil
}

// DeleteInstance deletes an instance.
func (v *Vultr) DeleteInstance(ctx context.Context, instanceID string) error {
	_, err := v.request(ctx, http.MethodDelete, "/instances/"+url.PathEscape(instanceID), nil, nil)

	return err
}

// GetInstances lists the instances of the account.
func (v *Vultr) GetInstances(ctx context.Context) ([]any, error) {
	return v.requestPaginated(ctx, "/instances", "instances")
}

// FindInstanceByIP finds the instance that owns an address.
func (v *Vultr) FindInstanceByIP(ctx context.Context, ip string) (map[string]any, error) {
	instances, err := v.GetInstances(ctx)
	if err != nil {
		return nil, err
	}

	for _, raw := range instances {
		instance := jsonMap(raw)
		mainIP, _ := jsonString(instance["main_ip"])
		v6IP, _ := jsonString(instance["v6_main_ip"])
		if mainIP == ip || v6IP == ip {
			return instance, nil
		}
	}

	return nil, nil
}
