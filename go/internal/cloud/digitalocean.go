package cloud

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DigitalOcean is the DigitalOcean API client.
type DigitalOcean struct {
	Token  string
	Client *Client
}

// NewDigitalOcean returns a DigitalOcean client for an API token.
func NewDigitalOcean(token string) *DigitalOcean {
	return &DigitalOcean{Token: token, Client: NewClient()}
}

func (d *DigitalOcean) request(ctx context.Context, method, endpoint string, query url.Values, body any) (*Response, error) {
	target := DigitalOceanBaseURL + endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	headers := http.Header{
		"Authorization": {"Bearer " + d.Token},
		"Accept":        {"application/json"},
	}
	var payload []byte
	if method != http.MethodGet && method != http.MethodDelete {
		encoded, err := encodeJSON(body)
		if err != nil {
			return nil, fmt.Errorf("encode digitalocean request %s: %w", endpoint, err)
		}
		payload = encoded
		headers.Set("Content-Type", "application/json")
	}

	response, err := d.Client.doRequest(ctx, method, target, headers, payload)
	if err != nil {
		return nil, fmt.Errorf("digitalocean %s %s: %w", method, endpoint, err)
	}
	if response.Successful() {
		return response, nil
	}

	if response.StatusCode == http.StatusTooManyRequests {
		return nil, rateLimitError(response, d.Client.now())
	}

	bodyJSON := response.JSON()
	message, present := jsonString(jsonField(bodyJSON, "message"))
	if !present {
		message = "Unknown error"
	}

	return nil, newAPIError("DigitalOcean", message, response.StatusCode, jsonField(bodyJSON, "id"), nil)
}

func (d *DigitalOcean) requestPaginated(ctx context.Context, endpoint, resourceKey string, query url.Values) ([]any, error) {
	results := []any{}
	page := 1

	for {
		params := url.Values{}
		for key, values := range query {
			params[key] = append([]string(nil), values...)
		}
		params.Set("page", strconv.Itoa(page))
		params.Set("per_page", "50")

		response, err := d.request(ctx, http.MethodGet, endpoint, params, nil)
		if err != nil {
			return nil, err
		}

		body := response.JSON()
		results = append(results, jsonList(jsonField(body, resourceKey))...)

		if !filled(jsonField(body, "links", "pages", "next")) {
			return results, nil
		}
		page++
	}
}

// GetAccount reads the account the token belongs to.
func (d *DigitalOcean) GetAccount(ctx context.Context) (map[string]any, error) {
	response, err := d.request(ctx, http.MethodGet, "/account", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "account")), nil
}

// GetRegions lists the regions that accept new resources.
func (d *DigitalOcean) GetRegions(ctx context.Context) ([]any, error) {
	regions, err := d.requestPaginated(ctx, "/regions", "regions", nil)
	if err != nil {
		return nil, err
	}

	return availableOnly(regions), nil
}

// GetSizes lists the droplet sizes that are available.
func (d *DigitalOcean) GetSizes(ctx context.Context) ([]any, error) {
	sizes, err := d.requestPaginated(ctx, "/sizes", "sizes", nil)
	if err != nil {
		return nil, err
	}

	return availableOnly(sizes), nil
}

// GetImages lists the public distribution images.
func (d *DigitalOcean) GetImages(ctx context.Context) ([]any, error) {
	images, err := d.requestPaginated(ctx, "/images", "images", url.Values{"type": {"distribution"}})
	if err != nil {
		return nil, err
	}

	results := []any{}
	for _, raw := range images {
		image := jsonMap(raw)
		if !trueUnlessMissing(image["public"]) {
			continue
		}
		results = append(results, image)
	}

	return results, nil
}

func availableOnly(entries []any) []any {
	results := []any{}
	for _, raw := range entries {
		entry := jsonMap(raw)
		if !trueUnlessMissing(entry["available"]) {
			continue
		}
		results = append(results, entry)
	}

	return results
}

// GetSSHKeys lists the SSH keys of the account.
func (d *DigitalOcean) GetSSHKeys(ctx context.Context) ([]any, error) {
	return d.requestPaginated(ctx, "/account/keys", "ssh_keys", nil)
}

// UploadSSHKey adds an SSH key and returns it.
func (d *DigitalOcean) UploadSSHKey(ctx context.Context, name, publicKey string) (map[string]any, error) {
	response, err := d.request(ctx, http.MethodPost, "/account/keys", nil, map[string]any{
		"name":       name,
		"public_key": publicKey,
	})
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "ssh_key")), nil
}

// CreateDroplet creates a droplet and returns it.
func (d *DigitalOcean) CreateDroplet(ctx context.Context, params map[string]any) (map[string]any, error) {
	response, err := d.request(ctx, http.MethodPost, "/droplets", nil, params)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "droplet")), nil
}

// GetDroplet reads one droplet.
func (d *DigitalOcean) GetDroplet(ctx context.Context, dropletID int64) (map[string]any, error) {
	response, err := d.request(ctx, http.MethodGet, "/droplets/"+strconv.FormatInt(dropletID, 10), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "droplet")), nil
}

// WaitForPublicIP polls a droplet until the provider reports a public address.
func (d *DigitalOcean) WaitForPublicIP(ctx context.Context, droplet map[string]any, enableIPv4, enableIPv6 bool, attempts int, wait time.Duration) (map[string]any, error) {
	if d.GetPublicIPAddress(droplet, enableIPv4, enableIPv6) != nil || droplet["id"] == nil {
		return droplet, nil
	}

	id, ok := numberID(droplet["id"])
	if !ok {
		return droplet, nil
	}

	for attempt := 0; attempt < attempts; attempt++ {
		if err := d.Client.sleep(ctx, wait); err != nil {
			return nil, err
		}

		refreshed, err := d.GetDroplet(ctx, id)
		if err != nil {
			return nil, err
		}
		droplet = refreshed

		if d.GetPublicIPAddress(droplet, enableIPv4, enableIPv6) != nil {
			return droplet, nil
		}
	}

	return droplet, nil
}

// PowerOnDroplet powers a droplet on.
func (d *DigitalOcean) PowerOnDroplet(ctx context.Context, dropletID int64) (map[string]any, error) {
	response, err := d.request(ctx, http.MethodPost, "/droplets/"+strconv.FormatInt(dropletID, 10)+"/actions", nil, map[string]any{
		"type": "power_on",
	})
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "action")), nil
}

// DeleteDroplet deletes a droplet.
func (d *DigitalOcean) DeleteDroplet(ctx context.Context, dropletID int64) error {
	_, err := d.request(ctx, http.MethodDelete, "/droplets/"+strconv.FormatInt(dropletID, 10), nil, nil)

	return err
}

// GetDroplets lists the droplets of the account.
func (d *DigitalOcean) GetDroplets(ctx context.Context) ([]any, error) {
	return d.requestPaginated(ctx, "/droplets", "droplets", nil)
}

// FindDropletByIP finds the droplet that owns an address.
func (d *DigitalOcean) FindDropletByIP(ctx context.Context, ip string) (map[string]any, error) {
	droplets, err := d.GetDroplets(ctx)
	if err != nil {
		return nil, err
	}

	for _, raw := range droplets {
		droplet := jsonMap(raw)
		if dropletHasIP(droplet, ip) {
			return droplet, nil
		}
	}

	return nil, nil
}

// GetPublicIPAddress returns the first public address of a droplet, IPv4
// before IPv6 unless one of them is disabled.
func (d *DigitalOcean) GetPublicIPAddress(droplet map[string]any, enableIPv4, enableIPv6 bool) *string {
	for _, version := range []string{"v4", "v6"} {
		if version == "v4" && !enableIPv4 {
			continue
		}
		if version == "v6" && !enableIPv6 {
			continue
		}

		for _, raw := range jsonList(jsonField(droplet, "networks", version)) {
			network := jsonMap(raw)
			if networkType, _ := network["type"].(string); networkType != "public" {
				continue
			}
			if address, ok := jsonString(network["ip_address"]); ok && address != "" {
				return &address
			}
		}
	}

	return nil
}

func dropletHasIP(droplet map[string]any, ip string) bool {
	for _, version := range []string{"v4", "v6"} {
		for _, raw := range jsonList(jsonField(droplet, "networks", version)) {
			if address, _ := jsonString(jsonMap(raw)["ip_address"]); address == ip {
				return true
			}
		}
	}

	return false
}

// numberID reads an id that JSON decoded as a number.
func numberID(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		return int64(typed), true
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	default:
		return 0, false
	}
}
