package serveractions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/dns"
	"app/models"
)

// DefaultTunnelAPIURL is the Cloudflare API root.
const DefaultTunnelAPIURL = "https://api.cloudflare.com/client/v4"

// TunnelPermission is the token permission that the tunnel calls need.
const TunnelPermission = "Account → Cloudflare Tunnel → Edit"

// tunnelDeleteAttempts bounds the retries of a tunnel delete while its
// connector is still stopping.
const tunnelDeleteAttempts = 5

// TunnelName is CloudflareTunnelService::tunnelName().
func TunnelName(server *models.Server) string {
	return "coolify-" + server.UUID
}

// TunnelConflict is an existing DNS record that the user agreed to replace.
type TunnelConflict struct {
	RecordID string
	Current  string
}

// TunnelClient talks to the Cloudflare Tunnel API with one token.
type TunnelClient struct {
	HTTP    *http.Client
	BaseURL string
	Token   string
	// Sleep waits between delete attempts. nil uses a timer.
	Sleep func(ctx context.Context, duration time.Duration) error
}

// NewTunnelClient returns a client for one integration token.
func NewTunnelClient(token string) *TunnelClient {
	return &TunnelClient{
		HTTP:    &http.Client{Timeout: 30 * time.Second},
		BaseURL: DefaultTunnelAPIURL,
		Token:   token,
		Sleep:   sleepContext,
	}
}

// TunnelDNS is the DNS side of the tunnel setup: the zone lookup and the
// managed records that Coolify creates and releases.
type TunnelDNS interface {
	ZoneFor(ctx context.Context, teamID int64, token *models.IntegrationToken, hostname string) (*models.DnsProviderZone, error)
	CreateRecord(ctx context.Context, zone *models.DnsProviderZone, hostname, target string, server *models.Server, proxied bool) error
	ReplaceRecord(ctx context.Context, zone *models.DnsProviderZone, recordID, hostname, target string, server *models.Server, current string, proxied bool) error
	ReleaseRecords(ctx context.Context, server *models.Server, except string) []string
}

// CloudflareDNS is the dns.Provider and dns.Cleanup pair of a tunnel setup.
type CloudflareDNS struct {
	Provider *dns.Provider
	Cleanup  *dns.Cleanup
}

// NewCloudflareDNS returns the DNS side of a tunnel setup.
func NewCloudflareDNS() *CloudflareDNS {
	provider := dns.NewProvider()

	return &CloudflareDNS{
		Provider: provider,
		Cleanup:  &dns.Cleanup{Provider: provider, Locks: provider.Locks, Now: provider.Now},
	}
}

// ZoneFor finds the zone of the token that manages the hostname, synchronizing
// the token's zones first when none is stored.
func (c *CloudflareDNS) ZoneFor(ctx context.Context, teamID int64, token *models.IntegrationToken, hostname string) (*models.DnsProviderZone, error) {
	find := func() (*models.DnsProviderZone, error) {
		zones, err := c.Provider.FindZones(ctx, teamID, hostname)
		if err != nil {
			return nil, err
		}
		for index := range zones {
			if zones[index].IntegrationTokenID == token.ID {
				return &zones[index], nil
			}
		}

		return nil, nil
	}

	zone, err := find()
	if err != nil {
		return nil, err
	}
	if zone != nil {
		return zone, nil
	}
	if _, err := c.Provider.SyncZones(ctx, token); err != nil {
		return nil, err
	}
	zone, err = find()
	if err != nil {
		return nil, err
	}
	if zone == nil {
		return nil, fmt.Errorf("No Cloudflare zone of the token %s manages %s.", token.Name, hostname)
	}

	return zone, nil
}

// CreateRecord writes the proxied record of the tunnel.
func (c *CloudflareDNS) CreateRecord(ctx context.Context, zone *models.DnsProviderZone, hostname, target string, server *models.Server, proxied bool) error {
	proxiedValue := proxied
	ref := tunnelServerRef(server)
	_, err := c.Provider.CreateRecord(ctx, zone, hostname, target, &ref, nil, &proxiedValue, false)

	return err
}

// ReplaceRecord replaces the record that the user confirmed.
func (c *CloudflareDNS) ReplaceRecord(ctx context.Context, zone *models.DnsProviderZone, recordID, hostname, target string, server *models.Server, current string, proxied bool) error {
	ref := tunnelServerRef(server)
	_, err := c.Provider.ReplaceRecord(ctx, zone, recordID, hostname, target, &ref, &current, nil, proxied, false)

	return err
}

// ReleaseRecords releases the managed records of the server, except the given
// hostname. It returns the warnings for the user.
func (c *CloudflareDNS) ReleaseRecords(ctx context.Context, server *models.Server, except string) []string {
	query := model.Query[models.ManagedDnsRecord]().
		WhereEq("team_id", server.TeamID).
		WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
			return q.WhereEq("resource_type", tunnelServerRef(server).Type).
				WhereEq("resource_id", server.ID)
		})
	if except != "" {
		query = query.Where("name", "!=", except)
	}
	records, err := query.Get(ctx)
	if err != nil {
		return nil
	}

	key := tunnelServerRef(server)
	warnings := []string{}
	for index := range records {
		record := &records[index]
		result, err := c.Cleanup.Release(ctx, record, []dns.ResourceRef{key}, true, nil)
		if err != nil || result == nil {
			result = resultPointer(dns.Failed)
		}
		switch *result {
		case dns.ChangedExternally:
			warnings = append(warnings, "The DNS record "+record.Name+" changed outside Coolify and was left untouched.")
		case dns.Failed, dns.Busy:
			warnings = append(warnings, "The DNS record "+record.Name+" could not be deleted. Delete it in Cloudflare.")
		}
	}

	return warnings
}

func tunnelServerRef(server *models.Server) dns.ResourceRef {
	return dns.ResourceRef{
		Type:   "App\\Models\\Server",
		ID:     server.ID,
		UUID:   &server.UUID,
		Name:   &server.Name,
		TeamID: server.TeamID,
		Server: server,
	}
}

func resultPointer(result dns.DeletionResult) *dns.DeletionResult {
	return &result
}

// SetUpTunnel creates (or reuses) the tunnel, routes the hostname to the server
// SSH port, points a proxied CNAME at the tunnel, and starts cloudflared.
func SetUpTunnel(ctx context.Context, dnsAPI TunnelDNS, client *TunnelClient, exec Executor, server *models.Server, token *models.IntegrationToken, hostname string, confirmedConflict *TunnelConflict) error {
	if err := server.AssertNotTransferredAway(); err != nil {
		return err
	}
	zone, err := dnsAPI.ZoneFor(ctx, server.TeamID, token, hostname)
	if err != nil {
		return err
	}
	if zone.AccountID == nil || *zone.AccountID == "" {
		return fmt.Errorf("Cloudflare returned no account for the zone %s.", zone.Name)
	}
	accountID := *zone.AccountID

	tunnelID, tunnelToken, created, err := client.FindOrCreate(ctx, accountID, TunnelName(server))
	if err != nil {
		return err
	}

	cleanUp := func() {
		if created {
			client.Delete(ctx, accountID, tunnelID)
		}
	}
	if err := client.Configure(ctx, accountID, tunnelID, hostname, int32(server.Port)); err != nil {
		cleanUp()

		return err
	}
	target := tunnelID + ".cfargotunnel.com"
	if confirmedConflict != nil {
		err = dnsAPI.ReplaceRecord(ctx, zone, confirmedConflict.RecordID, hostname, target, server, confirmedConflict.Current, true)
	} else {
		err = dnsAPI.CreateRecord(ctx, zone, hostname, target, server, true)
	}
	if err != nil {
		cleanUp()

		return err
	}
	dnsAPI.ReleaseRecords(ctx, server, hostname)

	// Saved before cloudflared starts, so disabling the tunnel can clean up
	// even when cloudflared does not become healthy.
	if server.Settings != nil {
		values := db.Values{
			"cloudflare_tunnel_id":                   tunnelID,
			"cloudflare_tunnel_account_id":           accountID,
			"cloudflare_tunnel_integration_token_id": token.ID,
		}
		if err := models.F14Update(ctx, server.Settings, values); err != nil {
			return err
		}
	}

	return ConfigureCloudflared(ctx, exec, tunnelToken)
}

// TearDownTunnel stops cloudflared and deletes the tunnel and the DNS record
// that SetUpTunnel created. It never fails: the warnings go to the user and
// the tunnel is always forgotten.
func TearDownTunnel(ctx context.Context, dnsAPI TunnelDNS, client *TunnelClient, exec Executor, server *models.Server) []string {
	settings := server.Settings
	if settings == nil || settings.CloudflareTunnelID == nil || *settings.CloudflareTunnelID == "" {
		return nil
	}
	if server.IsTransferredAway() {
		return []string{"This server is managed by another Coolify instance."}
	}

	warnings := []string{}

	// Coolify usually reaches the server through this tunnel. Stopping
	// cloudflared in the SSH session would cut that session and make SSH retry,
	// so the stop runs detached and the session ends first.
	_, _ = exec.Execute(ctx, []string{
		"nohup setsid sh -c 'sleep 2; docker rm -f coolify-cloudflared' > /dev/null 2>&1 < /dev/null &",
	}, ExecOptions{})

	// The DNS record does not depend on the connector, so it goes first while
	// cloudflared stops.
	warnings = append(warnings, dnsAPI.ReleaseRecords(ctx, server, "")...)

	tunnelID := *settings.CloudflareTunnelID
	accountID := ""
	if settings.CloudflareTunnelAccountID != nil {
		accountID = *settings.CloudflareTunnelAccountID
	}
	token := tunnelIntegrationToken(ctx, server, settings)
	name := TunnelName(server)
	if token == nil {
		warnings = append(warnings, "The Cloudflare token of the tunnel no longer exists. Delete the tunnel "+name+" in Cloudflare.")
	} else if warning := client.DeleteStopped(ctx, accountID, tunnelID, name); warning != nil {
		warnings = append(warnings, *warning)
	}

	if err := models.F14Update(ctx, settings, db.Values{
		"cloudflare_tunnel_id":                   nil,
		"cloudflare_tunnel_account_id":           nil,
		"cloudflare_tunnel_integration_token_id": nil,
	}); err != nil {
		warnings = append(warnings, "The tunnel settings could not be cleared. Save the server settings again.")
	}

	return warnings
}

func tunnelIntegrationToken(ctx context.Context, server *models.Server, settings *models.ServerSetting) *models.IntegrationToken {
	if settings.CloudflareTunnelIntegrationTokenID == nil {
		return nil
	}
	token, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", server.TeamID).
		Find(ctx, *settings.CloudflareTunnelIntegrationTokenID)
	if err != nil {
		return nil
	}

	return &token
}

// FindOrCreate returns the tunnel of the name, its token, and whether this call
// created the tunnel.
func (c *TunnelClient) FindOrCreate(ctx context.Context, accountID, name string) (string, string, bool, error) {
	query := url.Values{"name": []string{name}, "is_deleted": []string{"false"}}
	response, err := c.request(ctx, http.MethodGet, "/accounts/"+accountID+"/cfd_tunnel", query, nil)
	if err != nil {
		return "", "", false, err
	}
	var tunnels []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if len(response.Result) > 0 {
		_ = json.Unmarshal(response.Result, &tunnels)
	}
	for _, tunnel := range tunnels {
		if tunnel.Name != name || tunnel.ID == "" {
			continue
		}
		tokenResponse, err := c.request(ctx, http.MethodGet, "/accounts/"+accountID+"/cfd_tunnel/"+tunnel.ID+"/token", nil, nil)
		if err != nil {
			return "", "", false, err
		}
		var tunnelToken string
		if err := json.Unmarshal(tokenResponse.Result, &tunnelToken); err != nil || tunnelToken == "" {
			return "", "", false, errors.New("Cloudflare returned no tunnel token.")
		}

		return tunnel.ID, tunnelToken, false, nil
	}

	created, err := c.request(ctx, http.MethodPost, "/accounts/"+accountID+"/cfd_tunnel", nil, map[string]any{
		"name":       name,
		"config_src": "cloudflare",
	})
	if err != nil {
		return "", "", false, err
	}
	var result struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(created.Result, &result); err != nil || result.ID == "" || result.Token == "" {
		return "", "", false, errors.New("Cloudflare returned no tunnel token.")
	}

	return result.ID, result.Token, true, nil
}

// Configure routes the hostname to the SSH port of the server.
func (c *TunnelClient) Configure(ctx context.Context, accountID, tunnelID, hostname string, port int32) error {
	_, err := c.request(ctx, http.MethodPut, "/accounts/"+accountID+"/cfd_tunnel/"+tunnelID+"/configurations", nil, map[string]any{
		"config": map[string]any{
			"ingress": []map[string]any{
				{"hostname": hostname, "service": fmt.Sprintf("ssh://localhost:%d", port)},
				{"service": "http_status:404"},
			},
		},
	})

	return err
}

// DeleteStopped deletes the tunnel once its connector is gone. It returns the
// warning for the user, or nil when the tunnel is deleted.
func (c *TunnelClient) DeleteStopped(ctx context.Context, accountID, tunnelID, name string) *string {
	path := "/accounts/" + accountID + "/cfd_tunnel/" + tunnelID
	for attempt := 1; attempt <= tunnelDeleteAttempts; attempt++ {
		if _, err := c.request(ctx, http.MethodDelete, path+"/connections", nil, nil); err != nil && isTunnelTransportError(err) {
			message := "Cloudflare did not respond. Delete the tunnel " + name + " in Cloudflare."

			return &message
		}
		response, err := c.requestStatus(ctx, http.MethodDelete, path, nil, nil)
		if err == nil && (response.Status == http.StatusOK || response.Status == http.StatusNotFound || response.Status == 0) {
			return nil
		}
		if err != nil && isTunnelTransportError(err) {
			message := "Cloudflare did not respond. Delete the tunnel " + name + " in Cloudflare."

			return &message
		}
		if err == nil && response.Status == http.StatusForbidden {
			message := missingTunnelPermissionMessage() + " Delete the tunnel " + name + " in Cloudflare."

			return &message
		}
		if attempt < tunnelDeleteAttempts {
			if sleepErr := c.Sleep(ctx, 2*time.Second); sleepErr != nil {
				break
			}
		}
	}
	message := "Cloudflare could not delete the tunnel " + name + ". Delete it in Cloudflare."

	return &message
}

// Delete is a best-effort delete of a tunnel that Coolify does not track yet.
func (c *TunnelClient) Delete(ctx context.Context, accountID, tunnelID string) {
	_, _ = c.requestStatus(ctx, http.MethodDelete, "/accounts/"+accountID+"/cfd_tunnel/"+tunnelID, nil, nil)
}

// tunnelResponse is one Cloudflare envelope.
type tunnelResponse struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

// tunnelStatus is a response that failed with a provider status.
type tunnelStatus struct {
	Status int
}

func (c *TunnelClient) request(ctx context.Context, method, path string, query url.Values, body any) (*tunnelResponse, error) {
	response, err := c.do(ctx, method, path, query, body)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusForbidden {
		return nil, errors.New(missingTunnelPermissionMessage())
	}
	parsed := &tunnelResponse{}
	if err := json.Unmarshal(response.Body, parsed); err != nil {
		return nil, fmt.Errorf("Cloudflare Tunnel request failed: %w", err)
	}
	if response.Status >= 400 || !parsed.Success {
		message := ""
		if len(parsed.Errors) > 0 {
			message = ": " + parsed.Errors[0].Message
		}

		return nil, errors.New("Cloudflare Tunnel request failed" + message + ".")
	}

	return parsed, nil
}

func (c *TunnelClient) requestStatus(ctx context.Context, method, path string, query url.Values, body any) (*tunnelStatus, error) {
	response, err := c.do(ctx, method, path, query, body)
	if err != nil {
		return nil, err
	}

	return &tunnelStatus{Status: response.Status}, nil
}

type tunnelHTTPResponse struct {
	Status int
	Body   []byte
}

func (c *TunnelClient) do(ctx context.Context, method, path string, query url.Values, body any) (*tunnelHTTPResponse, error) {
	endpoint := c.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}

	return &tunnelHTTPResponse{Status: response.StatusCode, Body: content}, nil
}

func missingTunnelPermissionMessage() string {
	return "The Cloudflare token needs the " + TunnelPermission + " permission."
}

func isTunnelTransportError(err error) bool {
	var urlError *url.Error

	return errors.As(err, &urlError)
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
