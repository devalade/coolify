package cloud

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Hostinger is the Hostinger API client.
type Hostinger struct {
	Token  string
	Client *Client
}

// NewHostinger returns a Hostinger client for an API token.
func NewHostinger(token string) *Hostinger {
	return &Hostinger{Token: token, Client: NewClient()}
}

var hostingerKVMPlan = regexp.MustCompile(`-vps-kvm\d+$`)

// request sends one Hostinger call. Every request of the PHP service sets
// Accept and Content-Type, and an empty body is written as [].
func (h *Hostinger) request(ctx context.Context, method, endpoint string, query url.Values, body any) (*Response, error) {
	target := HostingerBaseURL + endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	headers := http.Header{
		"Authorization": {"Bearer " + h.Token},
		"Accept":        {"application/json"},
		"Content-Type":  {"application/json"},
	}
	payload := []byte("[]")
	if body != nil {
		encoded, err := encodeJSON(body)
		if err != nil {
			return nil, fmt.Errorf("encode hostinger request %s: %w", endpoint, err)
		}
		payload = encoded
	}
	// Laravel sends a body for a POST but not for a read or a delete, even
	// with asJson().
	if method == http.MethodGet || method == http.MethodDelete {
		payload = nil
	}

	response, err := h.Client.doHostinger(ctx, method, target, headers, payload)
	if err != nil {
		return nil, fmt.Errorf("hostinger %s %s: %w", method, endpoint, err)
	}
	if response.Successful() {
		return response, nil
	}

	if response.StatusCode == http.StatusTooManyRequests {
		return nil, rateLimitError(response, h.Client.now())
	}

	bodyJSON := response.JSON()
	message, present := jsonString(jsonField(bodyJSON, "message"))
	if !present {
		message, present = jsonString(jsonField(bodyJSON, "error"))
	}
	if !present {
		message = "Unknown error"
	}

	return nil, &HostingerError{Status: response.StatusCode, Message: message}
}

// GetDataCenters lists the VPS data centers.
func (h *Hostinger) GetDataCenters(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/vps/v1/data-centers", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonList(response.JSON()), nil
}

// GetTemplates lists the VPS templates.
func (h *Hostinger) GetTemplates(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/vps/v1/templates", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonList(response.JSON()), nil
}

// GetCatalogItems lists the KVM VPS plans. Game Panel plans share the VPS
// category but are not offered for Coolify servers.
func (h *Hostinger) GetCatalogItems(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/billing/v1/catalog", url.Values{"category": {"VPS"}}, nil)
	if err != nil {
		return nil, err
	}

	results := []any{}
	for _, raw := range jsonList(response.JSON()) {
		item := jsonMap(raw)
		if item == nil {
			continue
		}
		id, _ := item["id"].(string)
		if hostingerKVMPlan.MatchString(id) {
			results = append(results, item)
		}
	}

	return results, nil
}

// GetPublicKeys lists the SSH keys of the account.
func (h *Hostinger) GetPublicKeys(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/vps/v1/public-keys", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonList(jsonField(response.JSON(), "data")), nil
}

// GetPostInstallScripts lists the post-install scripts of the account.
func (h *Hostinger) GetPostInstallScripts(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/vps/v1/post-install-scripts", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonList(jsonField(response.JSON(), "data")), nil
}

// AttachPublicKeys adds SSH keys to a virtual machine.
func (h *Hostinger) AttachPublicKeys(ctx context.Context, virtualMachineID int64, publicKeyIDs []int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, fmt.Sprintf("/api/vps/v1/public-keys/attach/%d", virtualMachineID), nil, map[string]any{
		"ids": publicKeyIDs,
	})
	if err != nil {
		return nil, err
	}

	return jsonMap(response.JSON()), nil
}

// PurchaseVirtualMachine orders a VPS and returns it. Hostinger accepts only a
// fully qualified hostname and uses its own default otherwise. When the setup
// fails after Hostinger charged for the VPS, the VPS is kept and its setup is
// retried once.
func (h *Hostinger) PurchaseVirtualMachine(ctx context.Context, params map[string]any) (map[string]any, error) {
	setup := jsonMap(params["setup"])
	if hostname, ok := setup["hostname"].(string); !ok || !strings.Contains(hostname, ".") {
		delete(setup, "hostname")
	}

	existing, err := h.virtualMachineIDs(ctx)
	if err != nil {
		return nil, err
	}

	response, requestErr := h.request(ctx, http.MethodPost, "/api/vps/v1/virtual-machines", nil, params)
	if requestErr != nil {
		virtualMachine := h.findPurchasedVirtualMachine(ctx, existing)
		if virtualMachine == nil {
			return nil, requestErr
		}
		slog.WarnContext(ctx, "Hostinger charged for a VPS but its setup failed",
			"hostinger_virtual_machine_id", virtualMachine["id"],
			"error", requestErr)

		return h.setupPurchasedVirtualMachine(ctx, virtualMachine, setup)
	}

	virtualMachine := jsonMap(jsonField(response.JSON(), "virtual_machine"))
	if id, ok := numberID(virtualMachine["id"]); !ok || id == 0 {
		orderID := "unknown"
		if value := responseJSONValue(response, "id"); value != nil {
			orderID = fmt.Sprint(value)
		}
		slog.WarnContext(ctx, "Hostinger VPS order did not return a virtual machine",
			"order_id", responseJSONValue(response, "id"),
			"subscription_id", responseJSONValue(response, "subscription_id"),
			"status", responseJSONValue(response, "status"),
			"message", responseJSONValue(response, "message"))

		return nil, &HostingerOrderPendingError{OrderID: orderID}
	}

	return virtualMachine, nil
}

func (h *Hostinger) virtualMachineIDs(ctx context.Context) ([]any, error) {
	virtualMachines, err := h.GetVirtualMachines(ctx)
	if err != nil {
		return nil, err
	}

	ids := []any{}
	for _, raw := range virtualMachines {
		ids = append(ids, jsonMap(raw)["id"])
	}

	return ids, nil
}

func (h *Hostinger) findPurchasedVirtualMachine(ctx context.Context, existing []any) map[string]any {
	virtualMachines, err := h.GetVirtualMachines(ctx)
	if err != nil {
		return nil
	}

	inExisting := map[string]bool{}
	for _, id := range existing {
		inExisting[fmt.Sprint(id)] = true
	}

	for _, raw := range virtualMachines {
		virtualMachine := jsonMap(raw)
		if !inExisting[fmt.Sprint(virtualMachine["id"])] {
			return virtualMachine
		}
	}

	return nil
}

func (h *Hostinger) setupPurchasedVirtualMachine(ctx context.Context, virtualMachine map[string]any, setup map[string]any) (map[string]any, error) {
	if state, _ := virtualMachine["state"].(string); state != "initial" {
		return virtualMachine, nil
	}

	id, ok := numberID(virtualMachine["id"])
	if !ok {
		return virtualMachine, nil
	}

	response, err := h.request(ctx, http.MethodPost, fmt.Sprintf("/api/vps/v1/virtual-machines/%d/setup", id), nil, setup)
	if err != nil {
		slog.WarnContext(ctx, "Hostinger VPS setup retry failed",
			"hostinger_virtual_machine_id", virtualMachine["id"],
			"error", err)

		return virtualMachine, nil
	}

	return jsonMap(response.JSON()), nil
}

func responseJSONValue(response *Response, key string) any {
	return jsonField(response.JSON(), key)
}

// GetVirtualMachine reads one virtual machine.
func (h *Hostinger) GetVirtualMachine(ctx context.Context, virtualMachineID int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodGet, fmt.Sprintf("/api/vps/v1/virtual-machines/%d", virtualMachineID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(response.JSON()), nil
}

// GetVirtualMachines lists the virtual machines of the account.
func (h *Hostinger) GetVirtualMachines(ctx context.Context) ([]any, error) {
	response, err := h.request(ctx, http.MethodGet, "/api/vps/v1/virtual-machines", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonList(response.JSON()), nil
}

// WaitForPublicIP briefly waits for a public address. VPS setup usually takes
// longer, so the server status check fills in the address later.
func (h *Hostinger) WaitForPublicIP(ctx context.Context, virtualMachine map[string]any, attempts int, wait time.Duration) (map[string]any, error) {
	if h.GetPublicIPAddress(virtualMachine) != nil || virtualMachine["id"] == nil {
		return virtualMachine, nil
	}

	id, ok := numberID(virtualMachine["id"])
	if !ok {
		return virtualMachine, nil
	}

	for attempt := 0; attempt < attempts; attempt++ {
		if err := h.Client.sleep(ctx, wait); err != nil {
			return nil, err
		}

		refreshed, err := h.GetVirtualMachine(ctx, id)
		if err != nil {
			return nil, err
		}
		virtualMachine = refreshed

		if h.GetPublicIPAddress(virtualMachine) != nil {
			return virtualMachine, nil
		}
	}

	return virtualMachine, nil
}

// GetPublicIPAddress returns the first address of a virtual machine, IPv4
// before IPv6.
func (h *Hostinger) GetPublicIPAddress(virtualMachine map[string]any) *string {
	for _, version := range []string{"ipv4", "ipv6"} {
		for _, raw := range jsonList(virtualMachine[version]) {
			if address, ok := jsonString(jsonMap(raw)["address"]); ok && address != "" {
				return &address
			}
		}
	}

	return nil
}

// DisableAutoRenewal turns off the auto renewal of a subscription.
func (h *Hostinger) DisableAutoRenewal(ctx context.Context, subscriptionID string) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodDelete, "/api/billing/v1/subscriptions/"+url.PathEscape(subscriptionID)+"/auto-renewal/disable", nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(response.JSON()), nil
}

// StartVirtualMachine starts a virtual machine.
func (h *Hostinger) StartVirtualMachine(ctx context.Context, virtualMachineID int64) (map[string]any, error) {
	response, err := h.request(ctx, http.MethodPost, fmt.Sprintf("/api/vps/v1/virtual-machines/%d/start", virtualMachineID), nil, nil)
	if err != nil {
		return nil, err
	}

	return jsonMap(response.JSON()), nil
}

// FindVirtualMachineByIP finds the virtual machine that owns an address.
func (h *Hostinger) FindVirtualMachineByIP(ctx context.Context, ip string) (map[string]any, error) {
	virtualMachines, err := h.GetVirtualMachines(ctx)
	if err != nil {
		return nil, err
	}

	for _, raw := range virtualMachines {
		virtualMachine := jsonMap(raw)
		for _, version := range []string{"ipv4", "ipv6"} {
			for _, entry := range jsonList(virtualMachine[version]) {
				if address, _ := jsonString(jsonMap(entry)["address"]); address == ip {
					return virtualMachine, nil
				}
			}
		}
	}

	return nil, nil
}
