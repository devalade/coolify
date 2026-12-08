package cloud

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Hetzner is the Hetzner Cloud API client.
type Hetzner struct {
	Token  string
	Client *Client
}

// NewHetzner returns a Hetzner client for an API token.
func NewHetzner(token string) *Hetzner {
	return &Hetzner{Token: token, Client: NewClient()}
}

func (h *Hetzner) request(ctx context.Context, method, endpoint string, query url.Values, body any) (*Response, error) {
	target := HetznerBaseURL + endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	headers := http.Header{"Authorization": {"Bearer " + h.Token}}
	var payload []byte
	if method != http.MethodGet && method != http.MethodDelete {
		encoded, err := encodeJSON(body)
		if err != nil {
			return nil, fmt.Errorf("encode hetzner request %s: %w", endpoint, err)
		}
		payload = encoded
		headers.Set("Content-Type", "application/json")
	}

	response, err := h.Client.doHetzner(ctx, method, target, headers, payload)
	if err != nil {
		return nil, fmt.Errorf("hetzner %s %s: %w", method, endpoint, err)
	}
	if response.Successful() {
		return response, nil
	}

	if response.StatusCode == http.StatusTooManyRequests {
		return nil, rateLimitError(response, h.Client.now())
	}

	return nil, hetznerError(response)
}

func hetznerError(response *Response) *APIError {
	body := response.JSON()
	message, present := jsonString(jsonField(body, "error", "message"))
	if !present {
		message = "Unknown error"
	}

	var fields []any
	for _, field := range jsonList(jsonField(body, "error", "details", "fields")) {
		fields = append(fields, jsonField(field, "name"))
	}

	return newAPIError("Hetzner", message, response.StatusCode, jsonField(body, "error", "code"), fields)
}

func (h *Hetzner) requestPaginated(ctx context.Context, endpoint, resourceKey string, query url.Values) ([]any, error) {
	results := []any{}
	page := 1

	for {
		params := url.Values{}
		for key, values := range query {
			params[key] = append([]string(nil), values...)
		}
		params.Set("page", strconv.Itoa(page))
		params.Set("per_page", "50")

		response, err := h.request(ctx, http.MethodGet, endpoint, params, nil)
		if err != nil {
			return nil, err
		}

		body := response.JSON()
		results = append(results, jsonList(jsonField(body, resourceKey))...)

		next, present := jsonField(body, "meta", "pagination", "next_page").(float64)
		if !present || next <= 0 {
			return results, nil
		}
		page = int(next)
	}
}

// GetLocations lists the Hetzner locations.
func (h *Hetzner) GetLocations(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/locations", "locations", nil)
}

// GetImages lists the system images.
func (h *Hetzner) GetImages(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/images", "images", url.Values{"type": {"system"}})
}

// GetServerTypes lists the orderable server types. A type keeps only the
// locations where it is in stock and not deprecated, and a type without such a
// location is dropped. With includeOutOfStock, out-of-stock locations stay.
func (h *Hetzner) GetServerTypes(ctx context.Context, location *string, includeOutOfStock bool) ([]any, error) {
	types, err := h.requestPaginated(ctx, "/server_types", "server_types", nil)
	if err != nil {
		return nil, err
	}

	results := []any{}
	for _, raw := range types {
		serverType := jsonMap(raw)
		if deprecated, _ := serverType["deprecated"].(bool); deprecated {
			continue
		}

		kept := []any{}
		for _, rawLocation := range jsonList(serverType["locations"]) {
			entry := jsonMap(rawLocation)
			if hasDeprecation(entry["deprecation"]) {
				continue
			}
			if !includeOutOfStock && !trueUnlessMissing(entry["available"]) {
				continue
			}
			kept = append(kept, entry)
		}
		serverType["locations"] = kept

		if location == nil {
			if len(kept) == 0 {
				continue
			}
		} else if !locationListed(kept, *location) {
			continue
		}

		results = append(results, serverType)
	}

	return results, nil
}

func hasDeprecation(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case map[string]any:
		return len(typed) > 0
	default:
		return filled(value)
	}
}

func locationListed(locations []any, name string) bool {
	for _, raw := range locations {
		if listed, _ := jsonMap(raw)["name"].(string); listed == name {
			return true
		}
	}

	return false
}

// GetSSHKeys lists the SSH keys of the account.
func (h *Hetzner) GetSSHKeys(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/ssh_keys", "ssh_keys", nil)
}

// GetFirewalls lists the firewalls of the account.
func (h *Hetzner) GetFirewalls(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/firewalls", "firewalls", nil)
}

// GetNetworks lists the networks of the account.
func (h *Hetzner) GetNetworks(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/networks", "networks", nil)
}

// UploadSSHKey adds an SSH key and returns it.
func (h *Hetzner) UploadSSHKey(ctx context.Context, name, publicKey string) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, "/ssh_keys", nil, map[string]any{
		"name":       name,
		"public_key": publicKey,
	})
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "ssh_key")), nil
}

// CreateServer orders a server and returns it.
func (h *Hetzner) CreateServer(ctx context.Context, params map[string]any) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, "/servers", nil, params)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "server")), nil
}

// EnableServerBackup turns on the automatic backups of a server.
func (h *Hetzner) EnableServerBackup(ctx context.Context, serverID int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, fmt.Sprintf("/servers/%d/actions/enable_backup", serverID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "action")), nil
}

// GetServer reads one server.
func (h *Hetzner) GetServer(ctx context.Context, serverID int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodGet, fmt.Sprintf("/servers/%d", serverID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "server")), nil
}

// PowerOnServer powers a server on.
func (h *Hetzner) PowerOnServer(ctx context.Context, serverID int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, fmt.Sprintf("/servers/%d/actions/poweron", serverID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(jsonField(response.JSON(), "action")), nil
}

// DeleteServer deletes a server.
func (h *Hetzner) DeleteServer(ctx context.Context, serverID int64) error {
	_, err := h.request(ctx, http.MethodDelete, fmt.Sprintf("/servers/%d", serverID), nil, nil)

	return err
}

// GetServers lists the servers of the account.
func (h *Hetzner) GetServers(ctx context.Context) ([]any, error) {
	return h.requestPaginated(ctx, "/servers", "servers", nil)
}

// FindServerByIP finds the server that owns an address. Hetzner reports the
// IPv6 network, so an IPv6 address matches any server whose network contains
// it.
func (h *Hetzner) FindServerByIP(ctx context.Context, ip string) (map[string]any, error) {
	normalized := NormalizeIPAddress(ip)
	isIPv6 := strings.Contains(normalized, ":")

	servers, err := h.GetServers(ctx)
	if err != nil {
		return nil, err
	}

	for _, raw := range servers {
		server := jsonMap(raw)
		if publicIPv4, ok := jsonString(jsonField(server, "public_net", "ipv4", "ip")); ok && publicIPv4 != "" {
			if NormalizeIPAddress(publicIPv4) == normalized {
				return server, nil
			}
		}

		if !isIPv6 {
			continue
		}
		network, ok := jsonString(jsonField(server, "public_net", "ipv6", "ip"))
		if !ok || !strings.Contains(network, "/") {
			continue
		}
		if _, matched := IPMatch(normalized, []string{network}); matched {
			return server, nil
		}
	}

	return nil, nil
}
