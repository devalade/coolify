package cloud_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/cloud"
)

type x01Exchange struct {
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body"`
	Status          int               `json:"status"`
	ResponseHeaders map[string]string `json:"response_headers"`
	ResponseBody    string            `json:"response_body"`
}

type x01Error struct {
	Class         string   `json:"class"`
	Message       string   `json:"message"`
	Code          int      `json:"code"`
	Provider      *string  `json:"provider"`
	Status        *int     `json:"status"`
	ErrorCode     *string  `json:"error_code"`
	InvalidFields []string `json:"invalid_fields"`
	SafeMessage   *string  `json:"safe_message"`
	RetryAfter    *int     `json:"retry_after"`
}

type x01Scenario struct {
	Name      string        `json:"name"`
	Exchanges []x01Exchange `json:"exchanges"`
	Want      json.RawMessage
	Error     *x01Error `json:"error"`
}

type x01Replay struct {
	t         *testing.T
	exchanges []x01Exchange
	index     int
}

func (r *x01Replay) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Helper()

	if r.index >= len(r.exchanges) {
		r.t.Fatalf("request %d is not recorded: %s %s", r.index+1, request.Method, request.URL)
	}

	exchange := r.exchanges[r.index]
	r.index++

	if request.Method != exchange.Method {
		r.t.Fatalf("request %d method = %s, PHP sent %s", r.index, request.Method, exchange.Method)
	}
	if !x01SameURL(exchange.URL, request.URL.String()) {
		r.t.Fatalf("request %d url = %s, PHP sent %s", r.index, request.URL, exchange.URL)
	}
	x01AssertHeaders(r.t, exchange.Headers, request.Header)

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			r.t.Fatalf("read request %d body: %v", r.index, err)
		}
		body = string(payload)
	}
	x01AssertBody(r.t, exchange.Body, body)

	headers := http.Header{}
	for name, value := range exchange.ResponseHeaders {
		headers.Set(name, value)
	}

	return &http.Response{
		StatusCode: exchange.Status,
		Header:     headers,
		Body:       io.NopCloser(strings.NewReader(exchange.ResponseBody)),
		Request:    request,
	}, nil
}

func (r *x01Replay) assertDone() {
	r.t.Helper()

	if r.index != len(r.exchanges) {
		r.t.Fatalf("port sent %d requests, PHP sent %d", r.index, len(r.exchanges))
	}
}

func x01SameURL(want, got string) bool {
	wantURL, wantErr := url.Parse(want)
	gotURL, gotErr := url.Parse(got)
	if wantErr != nil || gotErr != nil {
		return want == got
	}

	if wantURL.Scheme != gotURL.Scheme || wantURL.Host != gotURL.Host {
		return false
	}
	if strings.TrimSuffix(wantURL.Path, "/") != strings.TrimSuffix(gotURL.Path, "/") {
		return false
	}

	return reflect.DeepEqual(wantURL.Query(), gotURL.Query())
}

func x01AssertHeaders(t *testing.T, want map[string]string, got http.Header) {
	t.Helper()

	gotHeaders := map[string]string{}
	for name, values := range got {
		lower := strings.ToLower(name)
		if x01DroppedHeader(lower) {
			continue
		}
		gotHeaders[lower] = strings.Join(values, ", ")
	}

	if !reflect.DeepEqual(want, gotHeaders) {
		t.Fatalf("request headers = %v, PHP sent %v", gotHeaders, want)
	}
}

func x01DroppedHeader(name string) bool {
	switch name {
	case "user-agent", "host", "content-length", "accept-encoding", "connection":
		return true
	default:
		return false
	}
}

func x01AssertBody(t *testing.T, want, got string) {
	t.Helper()

	if want == got {
		return
	}

	if json.Valid([]byte(want)) && json.Valid([]byte(got)) {
		var wantValue, gotValue any
		if json.Unmarshal([]byte(want), &wantValue) == nil && json.Unmarshal([]byte(got), &gotValue) == nil {
			if reflect.DeepEqual(wantValue, gotValue) {
				return
			}
		}
	}

	t.Fatalf("request body = %q, PHP sent %q", got, want)
}

func x01Load(t *testing.T) []x01Scenario {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", "x01", "scenarios.json"))
	if err != nil {
		t.Fatalf("read the fixtures: %v", err)
	}

	var fixture struct {
		Scenarios []x01Scenario `json:"scenarios"`
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode the fixtures: %v", err)
	}

	return fixture.Scenarios
}

// x01Client returns a provider client that answers from the scenario and
// checks every request against the recorded one.
func x01Client(t *testing.T, scenario x01Scenario) (*cloud.Client, *x01Replay) {
	t.Helper()

	replay := &x01Replay{t: t, exchanges: scenario.Exchanges}

	client := cloud.NewClient()
	client.HTTP = &http.Client{Transport: replay}
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	client.Now = func() time.Time { return time.Unix(1796669940, 0) }

	return client, replay
}

func x01AssertJSON(t *testing.T, got any, want json.RawMessage) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode the result: %v", err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(encoded, &gotValue); err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("decode the fixture value %s: %v", want, err)
	}

	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("result = %s, PHP gave %s", encoded, want)
	}
}

func x01AssertError(t *testing.T, want *x01Error, got error) {
	t.Helper()

	if want == nil {
		if got != nil {
			t.Fatalf("unexpected error: %v", got)
		}

		return
	}
	if got == nil {
		t.Fatalf("error = nil, PHP failed with %q", want.Message)
	}
	if got.Error() != want.Message {
		t.Fatalf("error = %q, PHP failed with %q", got.Error(), want.Message)
	}

	switch typed := got.(type) {
	case *cloud.APIError:
		if want.Provider != nil && typed.Provider != *want.Provider {
			t.Errorf("provider = %q, PHP reported %q", typed.Provider, *want.Provider)
		}
		if want.Status != nil && typed.Status != *want.Status {
			t.Errorf("status = %d, PHP reported %d", typed.Status, *want.Status)
		}
		if !x01SameOptionalString(want.ErrorCode, typed.ErrorCode) {
			t.Errorf("error code = %v, PHP reported %v", typed.ErrorCode, want.ErrorCode)
		}
		if !slices.Equal(want.InvalidFields, typed.InvalidFields) {
			t.Errorf("invalid fields = %v, PHP reported %v", typed.InvalidFields, want.InvalidFields)
		}
		if want.SafeMessage != nil && typed.SafeMessage() != *want.SafeMessage {
			t.Errorf("safe message = %q, PHP gave %q", typed.SafeMessage(), *want.SafeMessage)
		}
	case *cloud.RateLimitError:
		if !x01SameOptional(want.RetryAfter, typed.RetryAfter) {
			t.Errorf("retry after = %v, PHP reported %v", typed.RetryAfter, want.RetryAfter)
		}
	case *cloud.HostingerError:
		if typed.Status != want.Code {
			t.Errorf("status = %d, PHP reported %d", typed.Status, want.Code)
		}
	case *cloud.HostingerOrderPendingError:
		if want.Code != 202 {
			t.Errorf("fixture code = %d, PHP used 202 for a pending order", want.Code)
		}
	default:
		t.Fatalf("unexpected error type %T (%v)", got, got)
	}
}

func x01SameOptional(want, got *int) bool {
	if want == nil || got == nil {
		return want == nil && got == nil
	}

	return *want == *got
}

func x01SameOptionalString(want, got *string) bool {
	if want == nil || got == nil {
		return want == nil && got == nil
	}

	return *want == *got
}

func TestX01ProviderFixtures(t *testing.T) {
	for _, scenario := range x01Load(t) {
		t.Run(scenario.Name, func(t *testing.T) {
			client, replay := x01Client(t, scenario)
			ctx := context.Background()

			want, err := x01Run(t, ctx, client, scenario.Name)
			x01AssertError(t, scenario.Error, err)
			if scenario.Error == nil {
				x01AssertJSON(t, want, scenario.Want)
			}
			replay.assertDone()
		})
	}
}

func x01Run(t *testing.T, ctx context.Context, client *cloud.Client, name string) (any, error) {
	t.Helper()
	hetzner := func() *cloud.Hetzner {
		service := cloud.NewHetzner("hetzner-secret")
		service.Client = client

		return service
	}
	digitalOcean := func() *cloud.DigitalOcean {
		service := cloud.NewDigitalOcean("do-secret")
		service.Client = client

		return service
	}
	vultr := func() *cloud.Vultr {
		service := cloud.NewVultr("vultr-secret")
		service.Client = client

		return service
	}
	hostinger := func() *cloud.Hostinger {
		service := cloud.NewHostinger("hostinger-secret")
		service.Client = client

		return service
	}

	switch name {
	case "hetzner_locations_paginated":
		return hetzner().GetLocations(ctx)
	case "hetzner_server_types_filter":
		return hetzner().GetServerTypes(ctx, nil, false)
	case "hetzner_server_types_location_out_of_stock":
		location := "ash"

		return hetzner().GetServerTypes(ctx, &location, true)
	case "hetzner_create_server":
		return hetzner().CreateServer(ctx, x01HetznerServerParams())
	case "hetzner_upload_ssh_key":
		return hetzner().UploadSSHKey(ctx, "coolify", "ssh-ed25519 AAAAC3Nza coolify")
	case "hetzner_get_server":
		return hetzner().GetServer(ctx, 42)
	case "hetzner_images_system_type":
		return hetzner().GetImages(ctx)
	case "hetzner_delete_server":
		return nil, hetzner().DeleteServer(ctx, 42)
	case "hetzner_rate_limit_retry_after":
		return hetzner().GetServers(ctx)
	case "hetzner_validation_error":
		return hetzner().CreateServer(ctx, x01HetznerServerParams())
	case "hetzner_server_error_get_retries":
		return hetzner().GetLocations(ctx)
	case "hetzner_server_error_post_not_retried":
		return hetzner().CreateServer(ctx, x01HetznerServerParams())
	case "hetzner_find_server_by_ipv6_network":
		return hetzner().FindServerByIP(ctx, "2A01:04F8:C016:BD23::0009")
	case "hetzner_find_server_by_ipv4":
		return hetzner().FindServerByIP(ctx, " 5.6.7.8 ")
	case "hetzner_find_server_by_ip_missing":
		return hetzner().FindServerByIP(ctx, "9.9.9.9")
	case "digitalocean_regions_filtered_paginated":
		return digitalOcean().GetRegions(ctx)
	case "digitalocean_sizes_filtered":
		return digitalOcean().GetSizes(ctx)
	case "digitalocean_images_public_only":
		return digitalOcean().GetImages(ctx)
	case "digitalocean_create_droplet":
		return digitalOcean().CreateDroplet(ctx, x01DropletParams())
	case "digitalocean_get_droplet":
		return digitalOcean().GetDroplet(ctx, 99)
	case "digitalocean_public_ip_preference":
		droplet := x01DropletNetworks()
		service := digitalOcean()

		return map[string]any{
			"ipv4":                    service.GetPublicIPAddress(droplet, true, true),
			"ipv6_when_v4_disabled":   service.GetPublicIPAddress(droplet, false, true),
			"none_when_both_disabled": service.GetPublicIPAddress(droplet, false, false),
		}, nil
	case "digitalocean_find_droplet_by_ip":
		return digitalOcean().FindDropletByIP(ctx, "2001:db8::2")
	case "digitalocean_rate_limit":
		return digitalOcean().GetAccount(ctx)
	case "digitalocean_not_found":
		return digitalOcean().GetDroplet(ctx, 99)
	case "digitalocean_create_droplet_retried_on_rejection":
		return digitalOcean().CreateDroplet(ctx, x01DropletParams())
	case "digitalocean_upload_ssh_key":
		return digitalOcean().UploadSSHKey(ctx, "coolify", "ssh-ed25519 AAAAC3Nza coolify")
	case "digitalocean_wait_for_public_ip":
		return digitalOcean().WaitForPublicIP(ctx, map[string]any{
			"id":       99,
			"networks": map[string]any{"v4": []any{}, "v6": []any{}},
		}, true, true, 2, time.Second)
	case "digitalocean_delete_droplet":
		return nil, digitalOcean().DeleteDroplet(ctx, 99)
	case "vultr_plans_cursor_pagination":
		return vultr().GetPlans(ctx)
	case "vultr_create_instance_base64":
		return vultr().CreateInstance(ctx, x01VultrInstanceParams())
	case "vultr_public_ip_logic":
		service := vultr()

		return map[string]any{
			"ipv6_when_v4_unusable": service.GetPublicIP(x01VultrInstanceIPv6(), false, true),
			"ipv6_disabled":         service.GetPublicIP(x01VultrInstanceIPv6(), false, false),
			"ipv4":                  service.GetPublicIP(map[string]any{"id": "i-2", "main_ip": "5.6.7.9", "v6_main_ip": "::"}, false, true),
		}, nil
	case "vultr_get_instance":
		return vultr().GetInstance(ctx, "i-1")
	case "vultr_upload_ssh_key":
		return vultr().UploadSSHKey(ctx, "coolify", "ssh-ed25519 AAAAC3Nza coolify")
	case "vultr_rate_limit":
		return vultr().GetRegions(ctx)
	case "vultr_api_error":
		return vultr().CreateInstance(ctx, x01VultrInstanceParams())
	case "vultr_find_instance_by_ip":
		return vultr().FindInstanceByIP(ctx, "2001:db8::5")
	case "hostinger_catalog_filter":
		return hostinger().GetCatalogItems(ctx)
	case "hostinger_purchase_strips_short_hostname":
		return hostinger().PurchaseVirtualMachine(ctx, x01HostingerPurchaseParams())
	case "hostinger_purchase_pending_payment":
		return hostinger().PurchaseVirtualMachine(ctx, x01HostingerPurchaseParams())
	case "hostinger_attach_public_keys":
		return hostinger().AttachPublicKeys(ctx, 5, []int64{3, 4})
	case "hostinger_public_ip":
		service := hostinger()

		return map[string]any{
			"ipv4": service.GetPublicIPAddress(map[string]any{
				"id":   5,
				"ipv4": []any{map[string]any{"address": ""}, map[string]any{"address": "5.6.7.9"}},
				"ipv6": []any{map[string]any{"address": "2001:db8::9"}},
			}),
			"ipv6": service.GetPublicIPAddress(map[string]any{"id": 6, "ipv4": []any{}, "ipv6": []any{map[string]any{"address": "2001:db8::9"}}}),
			"none": service.GetPublicIPAddress(map[string]any{"id": 7, "ipv4": []any{}, "ipv6": []any{}}),
		}, nil
	case "hostinger_get_virtual_machine":
		return hostinger().GetVirtualMachine(ctx, 5)
	case "hostinger_api_error":
		return hostinger().StartVirtualMachine(ctx, 5)
	case "hostinger_start_virtual_machine":
		return hostinger().StartVirtualMachine(ctx, 5)
	case "hostinger_disable_auto_renewal":
		return hostinger().DisableAutoRenewal(ctx, "sub-1")
	case "hostinger_find_virtual_machine_by_ip":
		return hostinger().FindVirtualMachineByIP(ctx, "2001:db8::9")
	default:
		t.Fatalf("scenario %q has no ported call", name)

		return nil, nil
	}
}

func x01HetznerServerParams() map[string]any {
	return map[string]any{
		"name":               "coolify-1",
		"server_type":        "cx22",
		"image":              "ubuntu-24.04",
		"location":           "fsn1",
		"start_after_create": true,
	}
}

func x01DropletParams() map[string]any {
	return map[string]any{
		"name":     "coolify-1",
		"region":   "fra1",
		"size":     "s-1vcpu-1gb",
		"image":    "ubuntu-24-04-x64",
		"ssh_keys": []any{123},
	}
}

func x01DropletNetworks() map[string]any {
	return map[string]any{
		"id": 99,
		"networks": map[string]any{
			"v4": []any{map[string]any{"ip_address": "5.6.7.8", "type": "public"}},
			"v6": []any{map[string]any{"ip_address": "2001:db8::2", "type": "public"}},
		},
	}
}

func x01VultrInstanceParams() map[string]any {
	return map[string]any{
		"region":    "fra",
		"plan":      "vc2-1c-1gb",
		"os_id":     1743,
		"label":     "coolify-1",
		"user_data": "#!/bin/bash\necho hi\n",
	}
}

func x01VultrInstanceIPv6() map[string]any {
	return map[string]any{
		"id":           "i-1",
		"power_status": "running",
		"status":       "active",
		"main_ip":      "0.0.0.0",
		"v6_main_ip":   "2001:db8::5",
	}
}

func x01HostingerPurchaseParams() map[string]any {
	return map[string]any{
		"item_id": "hostinger-vps-kvm1",
		"setup": map[string]any{
			"hostname":       "coolify-1",
			"template_id":    1000,
			"public_key_ids": []any{3},
		},
	}
}
