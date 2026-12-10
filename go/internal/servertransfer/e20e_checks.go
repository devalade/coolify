package servertransfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/git"
	"app/models"
)

// runCheck runs the check of one step, as the PHP match on the item type does.
func (c *Checklist) runCheck(ctx context.Context, server *models.Server, item map[string]any) (string, string, any) {
	startedAt := c.now(ctx)
	if raw := e20eString(e20Get(c.Of(server), "started_at")); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			startedAt = parsed
		}
	}

	switch e20eString(item["type"]) {
	case "server_connection":
		validate := c.opts.ValidateConnection
		if validate == nil {
			validate = e20eDefaultValidateConnection
		}
		if err := validate(ctx, server); err != nil {
			return E20eOpenStatusAction, "This instance cannot connect to the server over SSH.", err
		}

		return E20eFinishStatusOK, "This instance connects to the server over SSH.", nil
	case "sentinel":
		if !server.SentinelUpdatedAt.IsZero() && server.SentinelUpdatedAt.After(startedAt) {
			return E20eFinishStatusOK, "Sentinel sent data at " + server.SentinelUpdatedAt.Format("15:04") + ".", nil
		}

		return E20eOpenStatusAction, "No data from Sentinel since the transfer.", nil
	case "github_app_webhook":
		return c.checkGithubAppWebhook(ctx, e20eString(item["subject"]), startedAt)
	case "gitlab_webhook":
		return c.checkWebhookReceipt(ctx, "gitlab_app", e20eString(item["subject"]), startedAt)
	case "manual_webhook":
		return c.checkWebhookReceipt(ctx, "application", e20eString(item["subject"]), startedAt)
	case "dns_record":
		return c.checkDNSRecord(ctx, e20eString(item["subject"]))
	case "domain":
		return c.checkDomain(ctx, server, e20eString(item["subject"]))
	case "s3_storage":
		return c.checkS3Storage(ctx, e20eString(item["subject"]))
	case "git_source":
		return c.checkGitSource(ctx, e20eString(item["subject"]))
	case "github_runners":
		config, err := model.Query[models.GithubRunnerConfig]().WhereEq("server_id", server.ID).First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return e20eAction("Coolify could not do this step.", err)
		}
		if err == nil && config.IsEnabled != nil && *config.IsEnabled {
			return E20eFinishStatusOK, "GitHub runners are enabled.", nil
		}

		return E20eOpenStatusAction, "Disabled after the transfer. Enable them when the GitHub App sends its webhooks here.", nil
	}

	return E20eOpenStatusAction, "Coolify could not do this step.", errors.New("Coolify cannot check this step. Do it by hand, then mark it as done.")
}

// runFix runs the one-click fix of one step.
func (c *Checklist) runFix(ctx context.Context, server *models.Server, item map[string]any) error {
	switch e20eString(item["type"]) {
	case "github_app_webhook":
		app, err := model.Query[models.GithubApp]().WhereEq("uuid", e20eString(item["subject"])).First(ctx)
		if err != nil {
			return fmt.Errorf("load the GitHub App: %w", err)
		}

		_, err = c.githubAppRequest(ctx, &app, http.MethodPatch, "/app/hook/config", map[string]any{"url": c.githubWebhookURL(ctx)})

		return err
	case "sentinel":
		if c.opts.RestartSentinel == nil {
			return errors.New("Coolify cannot restart Sentinel from this process.")
		}

		return c.opts.RestartSentinel(ctx, server)
	case "dns_record":
		record, err := model.Query[models.ManagedDnsRecord]().WhereEq("uuid", e20eString(item["subject"])).First(ctx)
		if err != nil {
			return fmt.Errorf("load the managed DNS record: %w", err)
		}
		if !c.provider().ReclaimRecord(ctx, &record) {
			return errors.New("Coolify could not take ownership: the record changed at Cloudflare, or Cloudflare cannot be reached.")
		}
		if err := model.Update(ctx, &record, db.Values{"owned": true}); err != nil {
			return fmt.Errorf("own managed DNS record %d: %w", record.ID, err)
		}

		return nil
	}

	return errors.New("Coolify cannot fix this step. Do it by hand, then mark it as done.")
}

func (c *Checklist) checkGithubAppWebhook(ctx context.Context, uuid string, startedAt time.Time) (string, string, any) {
	app, err := model.Query[models.GithubApp]().WhereEq("uuid", uuid).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return E20eOpenStatusUnchecked, "The GitHub App does not exist on this instance anymore.", nil
		}

		return e20eAction("Coolify could not do this step.", err)
	}

	config, requestErr := c.githubAppRequest(ctx, &app, http.MethodGet, "/app/hook/config", nil)
	if requestErr != nil {
		// Without the API, a webhook that arrives here still proves the URL.
		status, message, cause := c.checkWebhookReceipt(ctx, "github_app", uuid, startedAt)
		if status != E20eFinishStatusOK {
			message = "GitHub cannot be asked with the App key. " + message
		}

		return status, message, e20eFirstCause(requestErr, cause)
	}

	url := strings.TrimRight(e20eString(config["url"]), "/")
	if url == c.githubWebhookURL(ctx) {
		return E20eFinishStatusOK, "GitHub sends webhooks to this instance.", nil
	}

	current := url
	if current == "" {
		current = "none"
	}

	return E20eOpenStatusAction, "GitHub sends webhooks to another URL.", errors.New("Current URL: " + current)
}

func (c *Checklist) checkWebhookReceipt(ctx context.Context, kind, uuid string, startedAt time.Time) (string, string, any) {
	key := "transfer-finish:webhook:" + kind + ":" + uuid
	receivedAt, ok, _ := cache.Get[string](ctx, key)
	if ok && receivedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, receivedAt); err == nil && parsed.After(startedAt) {
			return E20eFinishStatusOK, "A webhook arrived at " + parsed.Format("15:04") + ".", nil
		}
	}

	return E20eOpenStatusAction, "No webhook arrived since the transfer.", nil
}

func (c *Checklist) checkDNSRecord(ctx context.Context, uuid string) (string, string, any) {
	record, err := model.Query[models.ManagedDnsRecord]().WhereEq("uuid", uuid).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return E20eOpenStatusUnchecked, "This instance does not track this record anymore.", nil
		}

		return e20eAction("Coolify could not do this step.", err)
	}
	if record.Owned && c.provider().ReclaimRecord(ctx, &record) {
		return E20eFinishStatusOK, "This instance manages the record at Cloudflare.", nil
	}
	if record.Owned {
		return E20eOpenStatusAction, "Cloudflare does not confirm the record.", errors.New("The record changed at Cloudflare, or Cloudflare cannot be reached with the token.")
	}

	return E20eOpenStatusAction, "This instance does not own the record yet.", errors.New("Until it owns the record, this instance does not change or delete it.")
}

func (c *Checklist) checkDomain(ctx context.Context, server *models.Server, host string) (string, string, any) {
	serverIP := e20eNormalizeIP(server.IP)
	serverIPs := make([]string, 0)
	if e20eIsIP(serverIP) {
		serverIPs = append(serverIPs, serverIP)
	} else {
		for _, address := range e20eResolveHosts(ctx, serverIP, c.opts.ResolveHost) {
			serverIPs = append(serverIPs, e20eNormalizeIP(address))
		}
	}

	ips := make([]string, 0)
	for _, address := range e20eResolveHosts(ctx, host, c.opts.ResolveHost) {
		ips = append(ips, e20eNormalizeIP(address))
	}
	if len(ips) == 0 {
		return E20eOpenStatusAction, "The domain does not resolve.", nil
	}
	if e20eIntersects(ips, serverIPs) {
		return E20eFinishStatusOK, "The domain points to the server.", nil
	}

	if len(serverIPs) == 0 {
		serverIPs = []string{server.IP}
	}

	return E20eOpenStatusAction, "The domain points to another address.",
		errors.New("Resolves to " + strings.Join(ips, ", ") + "; the server is " + strings.Join(serverIPs, ", ") + ". If a proxy or load balancer is in front, mark it as done.")
}

func (c *Checklist) checkS3Storage(ctx context.Context, uuid string) (string, string, any) {
	storage, err := model.Query[models.S3Storage]().WhereEq("uuid", uuid).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return E20eOpenStatusUnchecked, "The S3 storage does not exist on this instance anymore.", nil
		}

		return e20eAction("Coolify could not do this step.", err)
	}
	if c.opts.S3Test == nil {
		return E20eOpenStatusAction, "This instance cannot test the S3 storage.", nil
	}
	usable, testErr := c.opts.S3Test(ctx, &storage)
	if testErr != nil {
		return E20eOpenStatusAction, "This instance cannot use the S3 storage.", testErr
	}
	if usable {
		return E20eFinishStatusOK, "This instance can use the S3 storage.", nil
	}

	return E20eOpenStatusAction, "This instance cannot use the S3 storage.", nil
}

func (c *Checklist) checkGitSource(ctx context.Context, applicationUUID string) (string, string, any) {
	application, err := model.Query[models.Application]().WhereEq("uuid", applicationUUID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return E20eOpenStatusUnchecked, "The application does not exist on this instance anymore.", nil
		}

		return e20eAction("Coolify could not do this step.", err)
	}
	source, err := e20eApplicationSource(ctx, &application)
	if err != nil {
		return e20eAction("Coolify could not do this step.", err)
	}

	switch typed := source.(type) {
	case *models.GithubApp:
		if !typed.IsPublic {
			if err := c.githubCanRead(ctx, typed); err != nil {
				return E20eOpenStatusAction, "GitHub App " + typed.Name + " cannot read the repository.", err
			}
		}

		// Push webhooks of a system-wide App go to the instance where the App
		// is registered.
		message := "Uses " + typed.Name + "."
		if typed.IsSystemWide {
			return E20eFinishStatusOK, message, errors.New("For push-to-deploy, use a manual webhook if the system-wide App is registered on another instance.")
		}

		return E20eFinishStatusOK, message, nil
	case *models.GitlabApp:
		message := "Uses " + typed.Name + "."
		if typed.IsSystemWide {
			return E20eFinishStatusOK, message, errors.New("For push-to-deploy, use a manual webhook if the system-wide App is registered on another instance.")
		}

		return E20eFinishStatusOK, message, nil
	}

	return E20eOpenStatusAction, "No git source on this instance, so deployments from git fail.", nil
}

func (c *Checklist) githubCanRead(ctx context.Context, app *models.GithubApp) error {
	if app.PrivateKeyID == nil {
		return errors.New("Private key not found for this GitHub App.")
	}
	key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
	if err != nil {
		return fmt.Errorf("load the private key of the GitHub App: %w", err)
	}

	client := git.NewClient()
	if c.opts.GitHubHTTP != nil {
		client.HTTP = c.opts.GitHubHTTP
	}
	_, err = git.GithubInstallationToken(ctx, client, app, &key, c.now(ctx), 30*time.Second)

	return err
}

// githubAppRequest calls the GitHub App API with the App JWT, as the PHP
// helper does: it never uses an installation token.
func (c *Checklist) githubAppRequest(ctx context.Context, app *models.GithubApp, method, path string, data map[string]any) (map[string]any, error) {
	if app.PrivateKeyID == nil {
		return nil, errors.New("Private key not found for this GitHub App.")
	}
	if app.AppID == nil {
		return nil, errors.New("GitHub App has no app id")
	}
	key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
	if err != nil {
		return nil, fmt.Errorf("load the private key of the GitHub App: %w", err)
	}
	if key.PrivateKey == nil {
		return nil, errors.New("Private key not found for this GitHub App.")
	}
	jwt, err := git.GithubJWT(key.PrivateKey.Value, int64(*app.AppID), c.now(ctx))
	if err != nil {
		return nil, err
	}

	var body io.Reader
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			return nil, fmt.Errorf("encode the GitHub request body: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(app.APIURL, "/")+path, body)
	if err != nil {
		return nil, fmt.Errorf("build the GitHub request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+jwt)
	request.Header.Set("Accept", "application/vnd.github+json")
	if data != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	client := c.opts.GitHubHTTP
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("call the GitHub API: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read the GitHub answer: %w", err)
	}
	var decoded map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := e20eString(decoded["message"])
		if message == "" {
			message = "no details"
		}

		return nil, fmt.Errorf("GitHub answered with HTTP %d: %s", response.StatusCode, message)
	}
	if decoded == nil {
		decoded = map[string]any{}
	}

	return decoded, nil
}

func e20eFirstCause(primary error, fallback any) any {
	if primary != nil {
		return primary
	}

	return fallback
}

// e20eNormalizeIP is PHP's normalizeIpAddress: a trimmed IPv6 address in its
// canonical form, anything else as it was.
func e20eNormalizeIP(value string) string {
	trimmed := strings.TrimSpace(value)
	withoutBrackets := strings.Trim(trimmed, "[]")
	if address, err := netip.ParseAddr(withoutBrackets); err == nil && address.Is6() {
		return address.String()
	}

	return trimmed
}

func e20eIsIP(value string) bool {
	_, err := netip.ParseAddr(value)

	return err == nil
}

func e20eIntersects(left, right []string) bool {
	for _, one := range left {
		for _, two := range right {
			if one == two {
				return true
			}
		}
	}

	return false
}
