package servertransfer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"

	"app/events"
	"app/internal/containerfiles"
	"app/internal/dns"
	"app/internal/git"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// Constants of the "Finish the transfer" list.
const (
	// E20eRecheckAfterSeconds is how stale the last check may be before open steps
	// are checked again in the background.
	E20eRecheckAfterSeconds = 30
	// E20eOpenStatusPending, E20eOpenStatusAction, and E20eOpenStatusUnchecked are the
	// statuses of a step that is not finished.
	E20eOpenStatusPending   = "pending"
	E20eOpenStatusAction    = "action"
	E20eOpenStatusUnchecked = "unchecked"
	// E20eFinishStatusOK and E20eFinishStatusDone are the statuses of a finished step.
	E20eFinishStatusOK   = "ok"
	E20eFinishStatusDone = "done"
)

// E20eChecklistGroups are the headings of the list, in the order the screen
// shows them.
var E20eChecklistGroups = map[string]string{
	"server": "Server",
	"git":    "Git and webhooks",
	"dns":    "Domains and DNS",
}

var e20eGroupOfType = map[string]string{
	"server_connection": "server", "sentinel": "server", "previous_ssh_key": "server", "s3_storage": "server",
	"github_app_webhook": "git", "github_app_urls": "git", "gitlab_webhook": "git", "manual_webhook": "git",
	"git_source": "git", "github_runners": "git",
	"dns_record": "dns", "domain": "dns",
}

// e20eManualTypes are the steps that the user can only mark as done.
var e20eManualTypes = map[string]bool{"github_app_urls": true, "previous_ssh_key": true}

// e20eFixLabels are the steps that Coolify can fix with one click.
var e20eFixLabels = map[string]string{
	"github_app_webhook": "Set webhook URL",
	"sentinel":           "Restart Sentinel",
	"dns_record":         "Take ownership",
}

// ChecklistOptions are the collaborators of one checklist. A nil option takes
// the production default, except where a step would call a service that this
// port does not have yet.
type ChecklistOptions struct {
	// InstanceURL overrides the instance address used in the links the list
	// shows. Empty reads the instance settings and APP_URL.
	InstanceURL string
	// ValidateConnection reports nil when this instance reaches the server. Nil
	// opens SSH for the server.
	ValidateConnection func(ctx context.Context, server *models.Server) error
	// RestartSentinel restarts the Sentinel container. Nil reports that this
	// process cannot restart it.
	RestartSentinel func(ctx context.Context, server *models.Server) error
	// S3Test reports whether this instance can use an S3 storage. Nil cannot
	// confirm the storage, because the S3 filesystem of the model is not
	// ported yet.
	S3Test func(ctx context.Context, storage *models.S3Storage) (bool, error)
	// ResolveHost returns the IP addresses of a host name. Nil resolves with
	// the system resolver.
	ResolveHost func(ctx context.Context, host string) []string
	// GitHubHTTP is the client of the GitHub App API. Nil uses the default
	// client.
	GitHubHTTP *http.Client
	// QueueCheck schedules CheckTransferFinishStepsJob. Nil only checks when
	// the caller asks.
	QueueCheck func(ctx context.Context, serverID int64) error
	// CurrentUserName is the name in "Marked as done by ...". Nil says "a
	// user".
	CurrentUserName func(ctx context.Context) string
	// Provider is the Cloudflare DNS provider. Nil builds one.
	Provider *dns.Provider
	// Now fixes the clock. Nil reads the application clock from ctx.
	Now func() time.Time
}

// Checklist is the Go port of TransferFinishChecklist: the steps that finish a
// transfer on the instance that manages the server now. The list is saved in
// server_metadata.transfer.finish, so its state survives a reload and is the
// same for every user of the team.
type Checklist struct {
	opts ChecklistOptions
}

// NewChecklist returns a checklist with the given options.
func NewChecklist(options ChecklistOptions) *Checklist {
	return &Checklist{opts: options}
}

// e20eDefaultChecklistOptions builds the options of a worker from the environment.
// A job layer replaces the steps that need its own collaborators.
func e20eDefaultChecklistOptions(ctx context.Context) ChecklistOptions {
	return ChecklistOptions{}
}

func (c *Checklist) now(ctx context.Context) time.Time {
	if c.opts.Now != nil {
		return c.opts.Now()
	}

	return date.Now(ctx)
}

func (c *Checklist) provider() *dns.Provider {
	if c.opts.Provider != nil {
		return c.opts.Provider
	}

	return dns.NewProvider()
}

// Start builds the list for a server that this instance manages now. It
// replaces an earlier list.
func (c *Checklist) Start(ctx context.Context, server *models.Server) ([]map[string]any, error) {
	items, err := c.buildItems(ctx, server)
	if err != nil {
		return nil, err
	}

	finish := map[string]any{
		"started_at":  e20eISO(c.now(ctx)),
		"finished_at": nil,
		"finished_by": nil,
		"skipped":     []any{},
		"items":       e20eItemsValue(items),
	}
	if err := c.save(ctx, server, finish); err != nil {
		return nil, err
	}

	return items, nil
}

// Of returns the saved list, or nil when the server has no transfer.
func (c *Checklist) Of(server *models.Server) map[string]any {
	finish, _ := e20Get(e20eMetadata(server), "transfer.finish").(map[string]any)

	return finish
}

// IsOpen reports whether a transfer is in progress on this instance.
func (c *Checklist) IsOpen(server *models.Server) bool {
	finish := c.Of(server)

	return finish != nil && finish["finished_at"] == nil && !server.IsTransferredAway()
}

// OpenItems are the steps that are not finished.
func (c *Checklist) OpenItems(server *models.Server) []map[string]any {
	finish := c.Of(server)
	items, _ := finish["items"].([]any)
	open := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if e20eIsOpenStatus(e20eString(item["status"])) {
			open = append(open, item)
		}
	}

	return open
}

// GroupOf is the heading of a step.
func (c *Checklist) GroupOf(item map[string]any) string {
	if group, ok := e20eGroupOfType[e20eString(item["type"])]; ok {
		return group
	}

	return "server"
}

// CheckWhenStale queues the checks when the last run is older than
// E20eRecheckAfterSeconds.
func (c *Checklist) CheckWhenStale(ctx context.Context, server *models.Server) error {
	finish := c.Of(server)
	if !c.IsOpen(server) || len(c.OpenItems(server)) == 0 || finish == nil {
		return nil
	}
	lastCheckedAt := e20eString(finish["last_checked_at"])
	if lastCheckedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, lastCheckedAt); err == nil && parsed.After(c.now(ctx).Add(-E20eRecheckAfterSeconds*time.Second)) {
			return nil
		}
	}
	if c.opts.QueueCheck == nil {
		return nil
	}

	return c.opts.QueueCheck(ctx, server.ID)
}

// CanCheck reports whether Coolify can check the step itself.
func (c *Checklist) CanCheck(item map[string]any) bool {
	return !e20eManualTypes[e20eString(item["type"])]
}

// LinkOf is where the user does the step: the GitHub page of an App, or the
// path of this instance saved with the step.
func (c *Checklist) LinkOf(ctx context.Context, item map[string]any) (string, string, bool) {
	itemType := e20eString(item["type"])
	if itemType == "github_app_webhook" || itemType == "github_app_urls" {
		app, err := model.Query[models.GithubApp]().WhereEq("uuid", e20eString(item["subject"])).First(ctx)
		if err == nil {
			if url := e20eGithubSettingsURL(&app); url != "" && e20eIsHTTPURL(url) {
				return url, "Open on GitHub", true
			}
		}

		return "", "", false
	}

	link := e20eString(item["link"])
	// Saved links are paths of this instance.
	if strings.HasPrefix(link, "/") && !strings.HasPrefix(link, "//") && !strings.HasPrefix(link, `/\`) {
		label := e20eString(item["link_label"])
		if label == "" {
			label = "Open"
		}

		return link, label, true
	}

	return "", "", false
}

// FixLabel is the button of a step that Coolify can fix, or "".
func (c *Checklist) FixLabel(item map[string]any) string {
	return e20eFixLabels[e20eString(item["type"])]
}

// Check runs the check of one step.
func (c *Checklist) Check(ctx context.Context, server *models.Server, key string) (map[string]any, error) {
	return c.update(ctx, server, key, func(item map[string]any) (string, string, any) {
		return c.runCheck(ctx, server, item)
	})
}

// CheckAll checks every open step that Coolify can check, then records when
// the list was checked.
func (c *Checklist) CheckAll(ctx context.Context, server *models.Server) error {
	for _, item := range c.OpenItems(server) {
		if !c.CanCheck(item) {
			continue
		}
		if _, err := c.Check(ctx, server, e20eString(item["key"])); err != nil {
			return err
		}
	}

	fresh, err := model.Find[models.Server](ctx, server.ID)
	if err != nil {
		return fmt.Errorf("reload server %d: %w", server.ID, err)
	}
	finish := c.Of(&fresh)
	if finish == nil {
		finish = map[string]any{}
	}
	finish["last_checked_at"] = e20eISO(c.now(ctx))
	*server = fresh

	return c.save(ctx, server, finish)
}

// Fix runs the one-click fix of a step, then checks it again.
func (c *Checklist) Fix(ctx context.Context, server *models.Server, key string) (map[string]any, error) {
	return c.update(ctx, server, key, func(item map[string]any) (string, string, any) {
		if c.FixLabel(item) == "" {
			return E20eOpenStatusAction, "Coolify could not do this step.", errors.New("Coolify cannot fix this step. Do it by hand, then mark it as done.")
		}
		if err := c.runFix(ctx, server, item); err != nil {
			return e20eAction("Coolify could not do this step.", err)
		}

		// Sentinel restarts in the background, so a check now would always fail.
		if e20eString(item["type"]) == "sentinel" {
			return E20eOpenStatusPending, "Sentinel restarts. The step turns OK when Sentinel sends data.", nil
		}

		return c.runCheck(ctx, server, item)
	})
}

// MarkDone records that the user finished a step.
func (c *Checklist) MarkDone(ctx context.Context, server *models.Server, key string) (map[string]any, error) {
	return c.update(ctx, server, key, func(map[string]any) (string, string, any) {
		name := "a user"
		if c.opts.CurrentUserName != nil {
			if current := c.opts.CurrentUserName(ctx); current != "" {
				name = current
			}
		}

		return E20eFinishStatusDone, "Marked as done by " + name + ".", nil
	})
}

// Finish records that the user finished the transfer. Open steps are kept in
// the list as skipped.
func (c *Checklist) Finish(ctx context.Context, server *models.Server, userID int64) error {
	finish := c.Of(server)
	if finish == nil {
		return errors.New("This server has no transfer to finish.")
	}
	skipped := make([]any, 0)
	for _, item := range c.OpenItems(server) {
		skipped = append(skipped, e20eString(item["key"]))
	}
	finish["finished_at"] = e20eISO(c.now(ctx))
	finish["finished_by"] = userID
	finish["skipped"] = skipped

	return c.save(ctx, server, finish)
}

// E20eRecordWebhook remembers a verified webhook, so a check can see that the new
// URL works.
func E20eRecordWebhook(ctx context.Context, kind string, uuid string) error {
	if uuid == "" {
		return nil
	}

	key := "transfer-finish:webhook:" + kind + ":" + uuid

	return cache.Put(ctx, key, e20eISO(date.Now(ctx)), 60*24*time.Hour)
}

/* ------------------------------------------------------------------- state */

func (c *Checklist) update(ctx context.Context, server *models.Server, key string, change func(item map[string]any) (status string, message string, cause any)) (map[string]any, error) {
	finish := c.Of(server)
	if finish == nil {
		return nil, errors.New("This server has no transfer to finish.")
	}
	items, _ := finish["items"].([]any)
	if e20eIndexOfKey(items, key) < 0 {
		return nil, errors.New("This step is not in the list.")
	}
	item, _ := items[e20eIndexOfKey(items, key)].(map[string]any)
	status, message, cause := change(item)
	errorText := any(nil)
	if cause != nil {
		errorText = e20eCauseText(cause)
	}

	var changed map[string]any
	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}
		lockedFinish := c.Of(&locked)
		if lockedFinish == nil {
			return errors.New("This server has no transfer to finish.")
		}
		lockedItems, _ := lockedFinish["items"].([]any)
		index := e20eIndexOfKey(lockedItems, key)
		if index < 0 {
			return errors.New("This step is not in the list.")
		}
		lockedItem, _ := lockedItems[index].(map[string]any)
		updated := e20eCopyMap(lockedItem)
		updated["status"] = status
		updated["message"] = message
		updated["error"] = errorText
		updated["checked_at"] = e20eISO(c.now(tx))
		lockedItems[index] = updated
		lockedFinish["items"] = lockedItems
		changed = updated
		if err := c.saveTx(tx, &locked, lockedFinish); err != nil {
			return err
		}
		*server = locked

		return nil
	})
	if err != nil {
		return nil, err
	}

	if err := c.broadcast(ctx, server); err != nil {
		return nil, err
	}

	return changed, nil
}

func (c *Checklist) save(ctx context.Context, server *models.Server, finish map[string]any) error {
	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}
		if err := c.saveTx(tx, &locked, finish); err != nil {
			return err
		}
		*server = locked

		return nil
	})
	if err != nil {
		return err
	}

	return c.broadcast(ctx, server)
}

// saveTx writes only transfer.finish on the current row: callers can hold an
// older copy of the server, for example from before the claim.
func (c *Checklist) saveTx(ctx context.Context, server *models.Server, finish map[string]any) error {
	metadata := e20eMetadata(server)
	transfer := e20eTransfer(metadata)
	transfer["finish"] = finish
	metadata["transfer"] = transfer
	if err := e20eStoreMetadata(ctx, server, metadata); err != nil {
		return err
	}

	return nil
}

func (c *Checklist) broadcast(ctx context.Context, server *models.Server) error {
	if err := event.Dispatch(ctx, events.TransferFinishChanged{TeamID: &server.TeamID, ServerUUID: server.UUID}); err != nil {
		slog.WarnContext(ctx, "could not broadcast the transfer finish change", "server_id", server.ID, "error", err)
	}

	return nil
}

/* ------------------------------------------------------------------ items */

func (c *Checklist) buildItems(ctx context.Context, server *models.Server) ([]map[string]any, error) {
	applications, err := e20eServerApplications(ctx, server)
	if err != nil {
		return nil, err
	}
	serviceApplications, err := e20eServiceApplications(ctx, server)
	if err != nil {
		return nil, err
	}
	runnerConfig, err := e20eRunnerConfig(ctx, server)
	if err != nil {
		return nil, err
	}
	weakKeyError := ""
	if key, err := model.Find[models.PrivateKey](ctx, server.PrivateKeyID); err == nil && key.PrivateKey != nil {
		weakKeyError = models.PrivateKeyValidationError(key.PrivateKey.Value, true)
	}

	items := []map[string]any{
		e20eItem("server_connection", "server", "Connection to the server", "", nil, "", ""),
		e20eItem("sentinel", "server", "Sentinel sends its data to this instance", "", nil, "", ""),
	}
	// The SSH key moved with the server, so the previous instance still has a
	// copy of it.
	hint := "The previous instance keeps a copy of the SSH key. Open the SSH key of this server in Security > Private Keys and use Rotate key. It moves the server to a new key and removes the old public key from ~/.ssh/authorized_keys on the server."
	if weakKeyError != "" {
		hint += " The key is also weak: " + weakKeyError + " Rotate key replaces it with an Ed25519 key."
	}
	items = append(items, e20eItem("previous_ssh_key", "server", "Remove the SSH key of the previous instance from the server", hint, nil,
		"/server/"+server.UUID+"/private-key", "Open private key"))

	githubApps, err := e20eGithubAppsOf(ctx, applications, runnerConfig)
	if err != nil {
		return nil, err
	}
	for index := range githubApps {
		app := &githubApps[index]
		items = append(items,
			e20eItem("github_app_webhook", app.UUID, "Webhook URL of GitHub App "+app.Name, "GitHub must send webhooks to this instance.",
				[]map[string]any{{"label": "Webhook URL", "value": c.githubWebhookURL(ctx)}}, "", ""),
			e20eItem("github_app_urls", app.UUID, "Setup and Callback URL of GitHub App "+app.Name, "Set both in the GitHub App settings. GitHub has no API for them.",
				[]map[string]any{
					{"label": "Setup URL", "value": c.instanceURL(ctx) + "/webhooks/source/github/install"},
					{"label": "Callback URL", "value": c.instanceURL(ctx) + "/login/github/app"},
				}, "", ""),
		)
	}

	gitlabApps, err := e20eGitlabAppsOf(ctx, applications)
	if err != nil {
		return nil, err
	}
	for index := range gitlabApps {
		app := &gitlabApps[index]
		items = append(items, e20eItem("gitlab_webhook", app.UUID, "GitLab webhooks of GitLab App "+app.Name,
			"Set the webhook URL in each GitLab project that uses it, then push once.",
			[]map[string]any{{"label": "Webhook URL", "value": c.instanceURL(ctx) + "/webhooks/source/gitlab/events"}}, "", ""))
	}

	// These applications get a git source step instead: their source is not
	// on this instance.
	gitSourceApplications := e20eStringList(e20Get(e20eMetadata(server), "transfer.git_source_applications"))
	for index := range applications {
		application := &applications[index]
		if e20eContains(gitSourceApplications, application.UUID) || application.BuildPack == models.BuildPackDockerImage {
			continue
		}
		if strings.TrimSpace(application.GitRepository) == "" {
			continue
		}
		source, err := e20eApplicationSource(ctx, application)
		if err != nil {
			return nil, err
		}
		if source != nil && !e20eSourceIsPublic(source) {
			continue
		}
		details := make([]map[string]any, 0, 4)
		for _, provider := range []struct{ value, label string }{
			{"github", "GitHub"}, {"gitlab", "GitLab"}, {"bitbucket", "Bitbucket"}, {"gitea", "Gitea"},
		} {
			details = append(details, map[string]any{"label": provider.label, "value": c.instanceURL(ctx) + "/webhooks/source/" + provider.value + "/events/manual"})
		}
		items = append(items, e20eItem("manual_webhook", application.UUID, "Manual webhook of "+application.Name,
			"If the repository has a webhook to Coolify, change its URL, then push once.", details, "", ""))
	}

	records, err := e20eDNSRecordsOf(ctx, applications, serviceApplications)
	if err != nil {
		return nil, err
	}
	for index := range records {
		items = append(items, e20eItem("dns_record", records[index].UUID, "DNS record "+records[index].Name, "", nil, "", ""))
	}

	hosts := make([]string, 0)
	for index := range applications {
		for _, fqdn := range applications[index].FQDNs() {
			if host := e20eHostFromURL(fqdn); host != "" {
				hosts = append(hosts, host)
			}
		}
	}
	for index := range serviceApplications {
		for _, fqdn := range serviceApplications[index].FQDNs() {
			if host := e20eHostFromURL(fqdn); host != "" {
				hosts = append(hosts, host)
			}
		}
	}
	for _, host := range e20eUniqueStrings(hosts) {
		items = append(items, e20eItem("domain", host, "Domain "+host+" points to the server", "", nil, "", ""))
	}

	storages, err := e20eServerS3Storages(ctx, server)
	if err != nil {
		return nil, err
	}
	for index := range storages {
		items = append(items, e20eItem("s3_storage", storages[index].UUID, "S3 storage "+storages[index].Name+" works from this instance", "", nil, "", ""))
	}

	if runnerConfig != nil {
		items = append(items, e20eItem("github_runners", runnerConfig.UUID, "GitHub runners on this server",
			"Disabled after the transfer. Enable them when the GitHub App sends its webhooks here.", nil,
			"/server/"+server.UUID+"/github-runners", "Open runners"))
	}

	// Links are relative: the list is built during the import request, whose
	// host can be an internal one. The importer lists applications that used
	// a system-wide git source, or a source that this instance lacks.
	for index := range applications {
		application := &applications[index]
		if !e20eContains(gitSourceApplications, application.UUID) {
			continue
		}
		link := ""
		if application.Environment != nil && application.Environment.Project != nil {
			link = "/project/" + application.Environment.Project.UUID + "/environment/" + application.Environment.UUID + "/application/" + application.UUID + "/source"
		}
		items = append(items, e20eItem("git_source", application.UUID, "Git source of "+application.Name,
			"System-wide git sources are not transferred. Select a source of this instance.", nil, link, "Open source"))
	}

	return items, nil
}

func (c *Checklist) instanceURL(ctx context.Context) string {
	if c.opts.InstanceURL != "" {
		return strings.TrimRight(c.opts.InstanceURL, "/")
	}
	settings, err := models.InstanceSettingsFor(ctx)
	if err == nil && settings != nil && settings.FQDN != nil {
		if fqdn := strings.TrimRight(strings.TrimSpace(*settings.FQDN), "/"); fqdn != "" {
			return fqdn
		}
	}

	return strings.TrimRight(strings.TrimSpace(os.Getenv("APP_URL")), "/")
}

func (c *Checklist) githubWebhookURL(ctx context.Context) string {
	return c.instanceURL(ctx) + "/webhooks/source/github/events"
}

func e20eItem(itemType, subject, label, hint string, details []map[string]any, link, linkLabel string) map[string]any {
	if details == nil {
		details = []map[string]any{}
	}

	item := map[string]any{
		"key":        itemType + ":" + subject,
		"type":       itemType,
		"subject":    subject,
		"label":      label,
		"status":     E20eOpenStatusPending,
		"hint":       nil,
		"message":    nil,
		"details":    e20eDetailsValue(details),
		"error":      nil,
		"link":       nil,
		"link_label": nil,
		"checked_at": nil,
	}
	if hint != "" {
		item["hint"] = hint
	}
	if link != "" {
		item["link"] = link
	}
	if linkLabel != "" {
		item["link_label"] = linkLabel
	}

	return item
}

func e20eDetailsValue(details []map[string]any) []any {
	out := make([]any, 0, len(details))
	for _, detail := range details {
		out = append(out, detail)
	}

	return out
}

func e20eItemsValue(items []map[string]any) []any {
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}

	return out
}

func e20eIndexOfKey(items []any, key string) int {
	for index, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if e20eString(item["key"]) == key {
			return index
		}
	}

	return -1
}

func e20eIsOpenStatus(status string) bool {
	return status == E20eOpenStatusPending || status == E20eOpenStatusAction || status == E20eOpenStatusUnchecked
}

func e20eAction(message string, cause error) (string, string, any) {
	return E20eOpenStatusAction, message, cause
}

func e20eCauseText(cause any) string {
	if cause == nil {
		return ""
	}
	if err, ok := cause.(error); ok {
		return err.Error()
	}

	return fmt.Sprint(cause)
}

/* ---------------------------------------------------------------- sources */

func e20eServiceApplications(ctx context.Context, server *models.Server) ([]models.ServiceApplication, error) {
	services, err := model.Query[models.Service]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of server %d: %w", server.ID, err)
	}
	applications := make([]models.ServiceApplication, 0)
	for index := range services {
		rows, err := model.Query[models.ServiceApplication]().WhereEq("service_id", services[index].ID).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the applications of service %d: %w", services[index].ID, err)
		}
		applications = append(applications, rows...)
	}

	return applications, nil
}

func e20eRunnerConfig(ctx context.Context, server *models.Server) (*models.GithubRunnerConfig, error) {
	config, err := model.Query[models.GithubRunnerConfig]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the runner config of server %d: %w", server.ID, err)
	}
	if config.GithubAppID != 0 {
		app, err := model.Find[models.GithubApp](ctx, config.GithubAppID)
		if err == nil {
			config.GithubApp = &app
		}
	}

	return &config, nil
}

// e20eApplicationSource loads the git source of an application: a GitHub or
// GitLab App.
func e20eApplicationSource(ctx context.Context, application *models.Application) (any, error) {
	if application == nil || application.SourceID == nil || application.SourceType == nil {
		return nil, nil
	}
	switch *application.SourceType {
	case models.GithubAppMorphName:
		app, err := model.Find[models.GithubApp](ctx, *application.SourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the GitHub App of application %d: %w", application.ID, err)
		}

		return &app, nil
	case models.GitlabAppMorphName:
		app, err := model.Find[models.GitlabApp](ctx, *application.SourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the GitLab App of application %d: %w", application.ID, err)
		}

		return &app, nil
	case models.GiteaAppMorphName:
		app, err := model.Find[models.GiteaApp](ctx, *application.SourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the Gitea App of application %d: %w", application.ID, err)
		}

		return &app, nil
	}

	return nil, nil
}

func e20eSourceIsPublic(source any) bool {
	switch typed := source.(type) {
	case *models.GithubApp:
		return typed != nil && typed.IsPublic
	case *models.GitlabApp:
		return typed != nil && typed.IsPublic
	case *models.GiteaApp:
		return typed != nil && typed.IsPublic
	}

	return false
}

func e20eGithubAppsOf(ctx context.Context, applications []models.Application, runnerConfig *models.GithubRunnerConfig) ([]models.GithubApp, error) {
	apps := make([]models.GithubApp, 0)
	seen := map[int64]bool{}
	for index := range applications {
		source, err := e20eApplicationSource(ctx, &applications[index])
		if err != nil {
			return nil, err
		}
		app, ok := source.(*models.GithubApp)
		if !ok || app.IsSystemWide || app.IsPublic {
			continue
		}
		if !seen[app.ID] {
			seen[app.ID] = true
			apps = append(apps, *app)
		}
	}
	if runnerConfig != nil && runnerConfig.GithubApp != nil && !runnerConfig.GithubApp.IsSystemWide && !runnerConfig.GithubApp.IsPublic && !seen[runnerConfig.GithubApp.ID] {
		apps = append(apps, *runnerConfig.GithubApp)
	}

	return apps, nil
}

func e20eGitlabAppsOf(ctx context.Context, applications []models.Application) ([]models.GitlabApp, error) {
	apps := make([]models.GitlabApp, 0)
	seen := map[int64]bool{}
	for index := range applications {
		source, err := e20eApplicationSource(ctx, &applications[index])
		if err != nil {
			return nil, err
		}
		app, ok := source.(*models.GitlabApp)
		if !ok || app.IsSystemWide {
			continue
		}
		if !seen[app.ID] {
			seen[app.ID] = true
			apps = append(apps, *app)
		}
	}

	return apps, nil
}

func e20eDNSRecordsOf(ctx context.Context, applications []models.Application, serviceApplications []models.ServiceApplication) ([]models.ManagedDnsRecord, error) {
	references, err := model.Query[models.ManagedDnsRecordReference]().Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the managed DNS references: %w", err)
	}
	applicationIDs := make(map[int64]bool, len(applications))
	for index := range applications {
		applicationIDs[applications[index].ID] = true
	}
	serviceApplicationIDs := make(map[int64]bool, len(serviceApplications))
	for index := range serviceApplications {
		serviceApplicationIDs[serviceApplications[index].ID] = true
	}

	recordIDs := make([]int64, 0)
	seen := map[int64]bool{}
	for index := range references {
		reference := &references[index]
		matches := (reference.ResourceType == dns.ApplicationType && applicationIDs[reference.ResourceID]) ||
			(reference.ResourceType == dns.ServiceApplicationType && serviceApplicationIDs[reference.ResourceID])
		if matches && !seen[reference.ManagedDNSRecordID] {
			seen[reference.ManagedDNSRecordID] = true
			recordIDs = append(recordIDs, reference.ManagedDNSRecordID)
		}
	}
	if len(recordIDs) == 0 {
		return []models.ManagedDnsRecord{}, nil
	}

	records, err := model.Query[models.ManagedDnsRecord]().WhereIn("id", recordIDs).OrderBy("name").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the managed DNS records: %w", err)
	}

	return records, nil
}

func e20eServerS3Storages(ctx context.Context, server *models.Server) ([]models.S3Storage, error) {
	databases, err := e20eServerDatabases(ctx, server.ID)
	if err != nil {
		return nil, err
	}
	storageIDs := make([]int64, 0)
	seen := map[int64]bool{}
	for _, database := range databases {
		morph := e20eDatabaseMorph(database.kind)
		if morph == "" {
			continue
		}
		backups, err := model.Query[models.ScheduledDatabaseBackup]().
			WhereEq("database_type", morph).
			WhereEq("database_id", database.id).
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the backup schedules of %s %d: %w", database.kind, database.id, err)
		}
		for index := range backups {
			backup := &backups[index]
			if backup.S3StorageID != nil && !seen[*backup.S3StorageID] {
				seen[*backup.S3StorageID] = true
				storageIDs = append(storageIDs, *backup.S3StorageID)
			}
			linked, err := model.Related[models.ScheduledDatabaseBackupS3Storage](backup, "s3_storages").Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("load the S3 storages of backup %d: %w", backup.ID, err)
			}
			for linkedIndex := range linked {
				if !seen[linked[linkedIndex].ID] {
					seen[linked[linkedIndex].ID] = true
					storageIDs = append(storageIDs, linked[linkedIndex].ID)
				}
			}
		}
	}
	if len(storageIDs) == 0 {
		return []models.S3Storage{}, nil
	}

	storages, err := model.Query[models.S3Storage]().WhereIn("id", storageIDs).WhereEq("team_id", server.TeamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the S3 storages of server %d: %w", server.ID, err)
	}

	return storages, nil
}

func e20eDatabaseMorph(kind string) string {
	switch kind {
	case "standalone-postgresql":
		return models.StandalonePostgresqlMorphName
	case "standalone-mysql":
		return models.StandaloneMysqlMorphName
	case "standalone-mariadb":
		return models.StandaloneMariadbMorphName
	case "standalone-mongodb":
		return models.StandaloneMongodbMorphName
	case "standalone-redis":
		return models.StandaloneRedisMorphName
	case "standalone-keydb":
		return models.StandaloneKeydbMorphName
	case "standalone-dragonfly":
		return models.StandaloneDragonflyMorphName
	case "standalone-clickhouse":
		return models.StandaloneClickhouseMorphName
	case "standalone-sqlite":
		return models.StandaloneSqliteMorphName
	}

	return ""
}

/* ---------------------------------------------------------------- helpers */

func e20eStringList(value any) []string {
	switch typed := value.(type) {
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}

		return out
	case []string:
		return typed
	}

	return nil
}

func e20eContains(list []string, value string) bool {
	for _, candidate := range list {
		if candidate == value {
			return true
		}
	}

	return false
}

func e20eUniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}

	return out
}

// e20eHostFromURL is the PHP parse_url(..., PHP_URL_HOST) of a domain value,
// lowercased. A value without a scheme is a host only when it carries a port,
// as parse_url reads it.
func e20eHostFromURL(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	candidate := value
	if strings.Contains(value, "://") {
		candidate = value
	} else if strings.HasPrefix(value, "//") {
		candidate = "http:" + value
	} else if strings.Contains(value, ":") {
		candidate = "http://" + value
	} else {
		return ""
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return ""
	}

	return strings.ToLower(parsed.Hostname())
}

func e20eGithubSettingsURL(app *models.GithubApp) string {
	name := git.EncodeGithubPathSegment(app.Name)
	organization := git.NormalizeGithubOrganization(e20eStringPointer(app.Organization))
	base := strings.TrimRight(app.HTMLURL, "/")
	if organization != "" {
		return base + "/organizations/" + git.EncodeGithubPathSegment(organization) + "/settings/apps/" + name
	}

	return base + "/settings/apps/" + name
}

func e20eStringPointer(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func e20eResolveHosts(ctx context.Context, host string, resolve func(context.Context, string) []string) []string {
	if resolve != nil {
		return resolve(ctx, host)
	}
	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil
	}

	return addresses
}

func e20eDefaultValidateConnection(ctx context.Context, server *models.Server) error {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return err
	}

	return serverops.ValidateConnection(ctx, e20eSSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: target})
}

type e20eSSHExecutor struct {
	runner *ssh.Runner
	target ssh.Target
}

func (e e20eSSHExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}
