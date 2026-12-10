package servers

import (
	"context"
	"net/url"
	"os"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/servertransfer"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U15b's transfer pages: App\Livewire\Server\Transfer and TransferFinish.

// U15bFinishDetail is one copyable value of a finish step.
type U15bFinishDetail struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// U15bFinishItem is one step of the "Finish the transfer" list.
type U15bFinishItem struct {
	Key      string             `json:"key"`
	Label    string             `json:"label"`
	Message  string             `json:"message"`
	Hint     string             `json:"hint"`
	Status   string             `json:"status"`
	Error    string             `json:"error"`
	Details  []U15bFinishDetail `json:"details"`
	Manual   bool               `json:"manual"`
	FixLabel string             `json:"fixLabel"`
	Link     string             `json:"link"`
	LinkText string             `json:"linkLabel"`
}

// U15bFinishGroup is one heading of the open steps.
type U15bFinishGroup struct {
	Label string           `json:"label"`
	Items []U15bFinishItem `json:"items"`
}

// U15Transfer answers GET /server/{server_uuid}/transfer.
func U15Transfer(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	checklist := servertransfer.E20eChecklistFactory(r.Context())
	finish := map[string]any(nil)
	groups := []U15bFinishGroup{}
	done := []U15bFinishItem{}
	openCount, totalCount := 0, 0
	if checklist.IsOpen(server) {
		finish = checklist.Of(server)
		open, all := u15bFinishItems(r.Context(), checklist, finish)
		done, groups = u15bGroupFinishItems(r.Context(), checklist, open, all)
		openCount, totalCount = len(open), len(all)
	}
	if finish != nil {
		_ = checklist.CheckWhenStale(r.Context(), server)
	}

	migration := u15bMetadataMap(server, "migration")
	exportID := u15bMetadataString(server, "transfer", "export_id")
	managerURL := ""
	targetURL := u15bMetadataString(server, "transfer", "target_instance_url")
	if targetURL != "" && u15bMetadataString(server, "transfer", "claimed_by_marker") == "" && servertransfer.IsValidInstanceURL(r.Context(), targetURL) {
		managerURL = targetURL
	}

	return inertia.Render("Server/Transfer", inertia.Props{
		"server":                u13Summary(server),
		"isLocalhost":           server.ID == 0,
		"transferredAway":       server.IsTransferredAway(),
		"exportId":              exportID,
		"migration":             migration,
		"managerUrl":            managerURL,
		"thisInstanceUrl":       u15bInstanceURL(r.Context()),
		"ownerMarkerConflict":   u15bMetadataMap(server, "transfer", "owner_marker_conflict"),
		"postTransferChecklist": u15bPostTransferChecklist(migration),
		"targetServerUrl":       u15bTargetServerURL(migration),
		"finish":                finish,
		"finishGroups":          groups,
		"finishDone":            done,
		"finishOpenCount":       openCount,
		"finishTotalCount":      totalCount,
	})
}

// u15bInstanceURL is instanceSettings()->fqdn ?: config('app.url').
func u15bInstanceURL(ctx context.Context) string {
	settings, err := models.InstanceSettingsFor(ctx)
	if err == nil && settings.FQDN != nil && *settings.FQDN != "" {
		return *settings.FQDN
	}

	return os.Getenv("APP_URL")
}

// u15bPostTransferChecklist is the manual list of a succeeded transfer.
func u15bPostTransferChecklist(migration map[string]any) []string {
	if status, _ := migration["status"].(string); status != "succeeded" {
		return nil
	}

	return u15bStringSlice(migration["checklist"])
}

// u15bTargetServerURL shows only an https link to the target.
func u15bTargetServerURL(migration map[string]any) string {
	value, _ := migration["target_server_url"].(string)
	if value == "" || !servertransfer.IsLinkableURL(value) {
		return ""
	}

	return value
}

// u15bFinishItems turns the saved list into its open and done items.
func u15bFinishItems(ctx context.Context, checklist *servertransfer.Checklist, finish map[string]any) ([]map[string]any, []U15bFinishItem) {
	raw, _ := finish["items"].([]any)
	open := make([]map[string]any, 0, len(raw))
	all := make([]U15bFinishItem, 0, len(raw))
	for _, entry := range raw {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		all = append(all, u15bFinishItem(ctx, checklist, item))
		if u15bFinishOpen(u15bMapText(item, "status")) {
			open = append(open, item)
		}
	}

	return open, all
}

// u15bGroupFinishItems splits the list into the groups of open steps and the
// steps that are done.
func u15bGroupFinishItems(ctx context.Context, checklist *servertransfer.Checklist, open []map[string]any, all []U15bFinishItem) ([]U15bFinishItem, []U15bFinishGroup) {
	groups := []U15bFinishGroup{}
	done := []U15bFinishItem{}
	for _, item := range all {
		if !u15bFinishOpen(item.Status) {
			done = append(done, item)
		}
	}
	labels := map[string]string{
		"github":    "GitHub",
		"dns":       "DNS",
		"resources": "Resources",
		"server":    "Server",
		"storage":   "Storage",
	}
	for _, item := range open {
		group := checklist.GroupOf(item)
		label, ok := labels[group]
		if !ok {
			label = "Other"
		}
		placed := false
		for index := range groups {
			if groups[index].Label == label {
				groups[index].Items = append(groups[index].Items, u15bFinishItem(ctx, checklist, item))
				placed = true
			}
		}
		if !placed {
			groups = append(groups, U15bFinishGroup{Label: label, Items: []U15bFinishItem{u15bFinishItem(ctx, checklist, item)}})
		}
	}

	return done, groups
}

// u15bFinishOpen is TransferFinishChecklist::OPEN_STATUSES.
func u15bFinishOpen(status string) bool {
	return status == "action" || status == "unchecked" || status == "pending"
}

// u15bFinishItem is one step with the labels of its row.
func u15bFinishItem(ctx context.Context, checklist *servertransfer.Checklist, item map[string]any) U15bFinishItem {
	view := U15bFinishItem{
		Key:      u15bMapText(item, "key"),
		Label:    u15bMapText(item, "label"),
		Message:  u15bMapText(item, "message"),
		Hint:     u15bMapText(item, "hint"),
		Status:   u15bMapText(item, "status"),
		Error:    u15bMapText(item, "error"),
		Manual:   !checklist.CanCheck(item),
		FixLabel: checklist.FixLabel(item),
	}
	if link, label, ok := checklist.LinkOf(ctx, item); ok {
		view.Link = link
		view.LinkText = label
	}
	if details, ok := item["details"].([]any); ok {
		for _, entry := range details {
			detail, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			view.Details = append(view.Details, U15bFinishDetail{
				Label: u15bMapText(detail, "label"),
				Value: u15bMapText(detail, "value"),
			})
		}
	}

	return view
}

// u15bMapText reads a string field of a saved object.
func u15bMapText(object map[string]any, key string) string {
	value, _ := object[key].(string)

	return value
}

// U15bTransferRequest is the transfer form.
type U15bTransferRequest struct {
	TargetURL   string `json:"targetUrl"`
	TargetToken string `json:"targetToken"`
}

// U15TransferMigrate answers POST /server/{server_uuid}/transfer/migrate:
// migrateServer().
func U15TransferMigrate(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.TransferServer(server)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[U15bTransferRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if server.ID == 0 {
		u13FlashToast(r, "error", "The Coolify host (localhost) cannot be transferred.")

		return web.Back()
	}
	if err := jobs.StartMigrateServerToInstance(r.Context(), server, form.TargetURL, form.TargetToken, nil); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	u15bAudit(r, server, "ui.server.migrate", map[string]any{"target_url": u15bAuditURL(form.TargetURL)})
	u13FlashToast(r, "success", "All checks passed. The transfer started.")

	return web.Back()
}

// U15bTransferBackRequest is the transfer back form.
type U15bTransferBackRequest struct {
	ManagerURL      string `json:"managerUrl"`
	ManagerToken    string `json:"managerToken"`
	ThisInstanceURL string `json:"thisInstanceUrl"`
}

// U15TransferBack answers POST /server/{server_uuid}/transfer/back:
// transferBack().
func U15TransferBack(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bTransferBackRequest]()
	if err != nil {
		return web.Fail(err)
	}
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Abort(401)
	}
	migrator := servertransfer.NewMigrator(servertransfer.MigratorOptions{})
	if err := migrator.RequestTransferBack(r.Context(), server, user, form.ManagerURL, form.ManagerToken, form.ThisInstanceURL); err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	u15bAudit(r, server, "ui.server.transfer_back", map[string]any{"from": u15bAuditURL(form.ManagerURL)})
	u13FlashToast(r, "success", "The other instance started the transfer back.")

	return web.Back()
}

// U15bFinishKeyRequest is the key of one finish step.
type U15bFinishKeyRequest struct {
	Key string `json:"key"`
}

// U15TransferFinishCheck answers POST
// /server/{server_uuid}/transfer/finish/check: checkStep().
func U15TransferFinishCheck(r *web.Request) *web.Response {
	server, checklist, failure := u15bFinishRequest(r)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U15bFinishKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if _, err := checklist.Check(r.Context(), server, form.Key); err != nil {
		u13FlashToast(r, "error", err.Error())
	}

	return web.Back()
}

// U15TransferFinishFix answers POST
// /server/{server_uuid}/transfer/finish/fix: fixStep().
func U15TransferFinishFix(r *web.Request) *web.Response {
	server, checklist, failure := u15bFinishRequest(r)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U15bFinishKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	item, err := checklist.Fix(r.Context(), server, form.Key)
	if err != nil {
		u13FlashToast(r, "error", err.Error())

		return web.Back()
	}
	kind := "error"
	switch u15bMapText(item, "status") {
	case "ok":
		kind = "success"
	case "pending":
		kind = "info"
	}
	message := u15bMapText(item, "message")
	if message == "" {
		message = "Done."
	}
	u13FlashToast(r, kind, message)

	return web.Back()
}

// U15TransferFinishDone answers POST
// /server/{server_uuid}/transfer/finish/done: markStepDone().
func U15TransferFinishDone(r *web.Request) *web.Response {
	server, checklist, failure := u15bFinishRequest(r)
	if failure != nil {
		return failure
	}
	form, err := r.Validate[U15bFinishKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if _, err := checklist.MarkDone(r.Context(), server, form.Key); err != nil {
		return web.Fail(err)
	}

	return web.Back()
}

// U15TransferFinishComplete answers POST
// /server/{server_uuid}/transfer/finish/complete: finishTransfer().
func U15TransferFinishComplete(r *web.Request) *web.Response {
	server, checklist, failure := u15bFinishRequest(r)
	if failure != nil {
		return failure
	}
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Abort(401)
	}
	skipped := len(checklist.OpenItems(server))
	if err := checklist.Finish(r.Context(), server, user.ID); err != nil {
		return web.Fail(err)
	}
	u15bAudit(r, server, "ui.server.transfer_finished", map[string]any{"skipped_steps": skipped})
	u13FlashToast(r, "success", "The transfer is finished.")

	return web.Back()
}

// U15TransferFinishRefresh answers POST
// /server/{server_uuid}/transfer/finish/refresh: refreshSteps() queues the
// background checks when the last run is stale.
func U15TransferFinishRefresh(r *web.Request) *web.Response {
	server, checklist, failure := u15bFinishRequest(r)
	if failure != nil {
		return failure
	}
	if _, err := queue.Dispatch(r, jobs.CheckTransferFinishSteps{Server: *server}); err != nil {
		return web.Fail(err)
	}
	_ = checklist

	return web.Back()
}

// u15bFinishRequest loads the server and the checklist of a finish action.
func u15bFinishRequest(r *web.Request) (*models.Server, *servertransfer.Checklist, *web.Response) {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return nil, nil, failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return nil, nil, failure
	}

	return server, servertransfer.E20eChecklistFactory(r.Context()), nil
}

// u15bAuditURL keeps the host of a URL for the audit log.
func u15bAuditURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}

	return parsed.Scheme + "://" + parsed.Host
}
