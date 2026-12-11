package resourceui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/handlers/applications"
	"app/handlers/imagescanui"
	"app/handlers/services"
	"app/internal/audit"
	"app/internal/imagescan"
	"app/jobs"
	"app/models"
	"app/policies"
)

var u24IgnoreID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

func u24Audit(r *web.Request, page *u12Page, event string, values map[string]any) {
	values["team_id"] = page.TeamID
	values["resource_type"] = page.Resource.Morph
	if _, ok := values["resource_uuid"]; !ok {
		values["resource_uuid"] = page.Resource.UUID
	}
	audit.LogRequest(r, "ui.image_scan."+event, values, "info")
}

func u24Back(r *web.Request, kind, message string) *web.Response {
	imagescanui.Toast(r, kind, message)

	return web.Back()
}

// u24Transferred is true when another Coolify instance manages the server.
func u24Transferred(loaded *u24Context) bool {
	return loaded.server != nil && loaded.server.IsTransferredAway()
}

// U24ScanNow answers POST .../vulnerabilities/scan: queue a scan of the images
// of the resource, once a minute.
func U24ScanNow(r *web.Request) *web.Response {
	page, failure := u12WriteScoped(r, true, u12AnyKind)
	if failure != nil {
		return failure
	}
	ctx := r.Context()
	loaded, err := u24Load(ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	if loaded.progress(ctx) != nil {
		return u24Back(r, "error", "A scan is already running.")
	}
	if u24Transferred(loaded) {
		return u24Back(r, "error", "Another Coolify instance manages this server now.")
	}
	if loaded.off != "" {
		return u24Back(r, "error", "Image scanning is off for this resource.")
	}

	imageRefs := []string{}
	if page.Resource.Kind == kindApplication {
		if ref := imagescan.E21dCurrentImageRef(loaded.owner); ref != nil {
			imageRefs = append(imageRefs, *ref)
		} else {
			for index := range loaded.scans {
				if ref := loaded.scans[index].ImageRef; ref != "" && !u24Contains(imageRefs, ref) {
					imageRefs = append(imageRefs, ref)
				}
			}
		}
		if len(imageRefs) == 0 {
			return u24Back(r, "error", "Deploy the app first.")
		}
	}

	key := fmt.Sprintf("image-scan-now:%s:%d", loaded.owner.MorphType, u24OwnerID(loaded.owner))
	if _, err := rate.Attempt(ctx, key, rate.Per(1, time.Minute)); err != nil {
		var tooMany *rate.TooManyAttemptsError
		if errors.As(err, &tooMany) {
			return u24Back(r, "error", "A scan started less than a minute ago. Try again later.")
		}

		return web.Fail(fmt.Errorf("limit the scans of %s: %w", page.Resource.UUID, err))
	}

	// Marked first: a sync queue runs the job inside the dispatch.
	imagescan.E21cMarkQueued(ctx, imagescan.Deps{}, loaded.model, imageRefs)
	if _, err := queue.Dispatch(ctx, jobs.ScanResourceImages{
		ResourceType:    loaded.owner.MorphType,
		ResourceID:      u24OwnerID(loaded.owner),
		ImageRefs:       imageRefs,
		PullWhenMissing: true,
	}); err != nil {
		imagescan.E21cClearQueuedMarks(ctx, loaded.model, imageRefs)

		return web.Fail(fmt.Errorf("queue the scan of %s: %w", page.Resource.UUID, err))
	}
	u24Audit(r, page, "scan_now", map[string]any{})

	return u24Back(r, "success", "Scan started")
}

// U24RemoveOverride answers POST .../vulnerabilities/override/remove: stop
// replacing the image of a compose service, so the next deploy uses the image
// of the compose file again.
func U24RemoveOverride(r *web.Request) *web.Response {
	page, failure := u12WriteScoped(r, true, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	application := page.Resource.Application
	if application.BuildPack != models.BuildPackDockerCompose {
		return web.Abort(http.StatusNotFound)
	}
	var form struct {
		Service string `json:"service"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	server, err := application.DestinationServer(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if server != nil && server.IsTransferredAway() {
		return u24Back(r, "error", "Another Coolify instance manages this server now.")
	}

	overrides := map[string]any{}
	if application.DockerComposeImageOverrides != nil {
		for key, value := range application.DockerComposeImageOverrides.V {
			overrides[key] = value
		}
	}
	if _, ok := overrides[form.Service]; !ok {
		return web.Back()
	}
	delete(overrides, form.Service)
	var stored any
	if len(overrides) > 0 {
		stored = db.NewJSON(overrides)
	}
	if err := models.F14Update(r.Context(), application, db.Values{"docker_compose_image_overrides": stored}); err != nil {
		return web.Fail(fmt.Errorf("remove the image override of application %s: %w", application.UUID, err))
	}
	u24Audit(r, page, "image_override_removed", map[string]any{"service": form.Service, "user_id": page.User.ID})

	return u24Back(r, "success", "The next deploy uses the image of the compose file.")
}

// u24OwnerModel loads the model of a scan owner of the resource.
func u24OwnerModel(ctx context.Context, loaded *u24Context, owner imagescan.E21dOwner) (any, error) {
	switch owner.MorphType {
	case models.ServiceApplicationMorphName:
		row, err := model.Find[models.ServiceApplication](ctx, u24OwnerID(owner))
		if err != nil {
			return nil, fmt.Errorf("load service application %s: %w", owner.UUID, err)
		}

		return &row, nil
	case models.ServiceDatabaseMorphName:
		row, err := model.Find[models.ServiceDatabase](ctx, u24OwnerID(owner))
		if err != nil {
			return nil, fmt.Errorf("load service database %s: %w", owner.UUID, err)
		}

		return &row, nil
	}

	return loaded.model, nil
}

// u24UpdateDeps wires the image update to the real engines: the policies, the
// audit log, the deployment queue, and the lifecycle jobs of databases and
// services.
func u24UpdateDeps(r *web.Request, page *u12Page) imagescan.ImageUpdateDeps {
	return imagescan.ImageUpdateDeps{
		Authorize: func(ctx context.Context, target any, user *models.User) error {
			return u24AuthorizeUpdate(ctx, target, user)
		},
		Audit: func(ctx context.Context, values map[string]any) error {
			values["team_id"] = page.TeamID
			audit.Log(ctx, "ui.image_scan.image_updated", values, "info")

			return nil
		},
		Deploy: func(ctx context.Context, application *models.Application) (string, string, error) {
			status, err := applications.U24QueueDeployment(ctx, application, "", false, nil, nil, nil)
			if err != nil {
				return "", "", err
			}
			switch status {
			case "queue_full":
				return "skipped", "Deployment queue full", nil
			case "skipped":
				return "skipped", "A deployment of this commit is already queued.", nil
			}

			return status, "", nil
		},
		RestartDatabase: func(ctx context.Context, database any, restore *imagescan.ImageRestore) (string, error) {
			resource, ok := database.(models.Resource)
			if !ok {
				return "", fmt.Errorf("%T is not a database", database)
			}
			if _, err := queue.Dispatch(ctx, jobs.DatabaseLifecycle{Kind: resource.Type(), ID: resource.ResourceKey(), Action: "restart", Restore: restore}); err != nil {
				return "", fmt.Errorf("queue the restart of database %s: %w", resource.ResourceUUID(), err)
			}

			return "", nil
		},
		RestartService: func(ctx context.Context, service *models.Service, restore *imagescan.ImageRestore) error {
			if _, err := queue.Dispatch(ctx, jobs.A12bServiceLifecycle{ServiceID: service.ID, Action: "restart", PullLatest: true, Restore: restore}); err != nil {
				return fmt.Errorf("queue the restart of service %s: %w", service.UUID, err)
			}

			return nil
		},
		StartRunning: func(ctx context.Context, serviceUUID string) bool {
			return services.U24ServiceIsStarting(ctx, serviceUUID)
		},
	}
}

// u24AuthorizeUpdate is the update policy of the resource behind a scan owner.
func u24AuthorizeUpdate(ctx context.Context, target any, user *models.User) error {
	var ability auth.Ability[models.User]
	switch value := target.(type) {
	case *models.Application:
		ability = policies.UpdateApplication(value)
	case *models.Service:
		ability = policies.UpdateService(value)
	case *models.ServiceApplication:
		ability = policies.UpdateServiceApplication(value)
	case *models.ServiceDatabase:
		service, err := model.Find[models.Service](ctx, value.ServiceID)
		if err != nil {
			return fmt.Errorf("load the service of %d: %w", value.ID, err)
		}
		ability = policies.UpdateService(&service)
	case models.Resource:
		ability = policies.UpdateDatabase(value)
	default:
		return fmt.Errorf("no update policy for %T", target)
	}

	return auth.Authorize(ctx, ability)
}

// u24ActionOf finds the action of the current status that a call names.
func u24ActionOf(security *imagescan.ResourceSecurity, match func(imagescan.SecurityAction) bool) *imagescan.SecurityAction {
	if security == nil {
		return nil
	}
	for index := range security.Actions {
		if match(security.Actions[index]) {
			return &security.Actions[index]
		}
	}

	return nil
}

func u24Refusal(action *imagescan.SecurityAction) string {
	switch {
	case action == nil:
		return "This update is no longer offered. Reload the page."
	case !action.Button:
		return "Coolify cannot run this update. Follow the steps on this page instead."
	}

	return ""
}

func u24UpdateFailed(r *web.Request, err error) *web.Response {
	// A denied policy and Coolify's own resource are a 403, as the
	// AuthorizationException that the PHP component rethrows.
	if web.StatusOf(err) == http.StatusForbidden {
		return web.Fail(err)
	}
	var refused *imagescan.ImageUpdateRefused
	if errors.As(err, &refused) {
		return u24Back(r, "error", refused.Message)
	}
	slog.ErrorContext(r.Context(), "image update failed", "error", err)

	return u24Back(r, "error", "The update could not start.")
}

// U24UpdateImage answers POST .../vulnerabilities/update: update the image to
// a candidate of an action of the main card.
func U24UpdateImage(r *web.Request) *web.Response {
	page, failure := u12WriteScoped(r, true, u12AnyKind)
	if failure != nil {
		return failure
	}
	var form struct {
		Ref   string `json:"ref"`
		Owner string `json:"owner"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	ctx := r.Context()
	loaded, err := u24Load(ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	if loaded.off != "" {
		return u24Back(r, "error", "Image scanning is off for this resource.")
	}

	target := loaded.model
	if page.Resource.Kind == kindService {
		var found *imagescan.E21dOwner
		for index := range loaded.owners {
			if form.Owner != "" && loaded.owners[index].UUID == form.Owner {
				found = &loaded.owners[index]
			}
		}
		if found == nil {
			return web.Abort(http.StatusNotFound)
		}
		if target, err = u24OwnerModel(ctx, loaded, *found); err != nil {
			return web.Fail(err)
		}
	}
	if u24Transferred(loaded) {
		return u24Back(r, "error", "Another Coolify instance manages this server now.")
	}

	security, _ := loaded.securityStatus()
	action := u24ActionOf(security, func(action imagescan.SecurityAction) bool {
		if action.Ref != nil && *action.Ref == form.Ref {
			return true
		}
		for _, part := range action.Parts {
			if part.Ref != nil && *part.Ref == form.Ref {
				return true
			}
		}

		return false
	})
	if message := u24Refusal(action); message != "" {
		return u24Back(r, "error", message)
	}
	if err := imagescan.UpdateResourceImage(ctx, u24UpdateDeps(r, page), target, form.Ref, page.User); err != nil {
		return u24UpdateFailed(r, err)
	}

	return u24Back(r, "success", "Update started.")
}

// U24UpdateImages answers POST .../vulnerabilities/update-images: a merged
// service update, every image of the action in one change and one restart.
func U24UpdateImages(r *web.Request) *web.Response {
	page, failure := u12WriteScoped(r, true, func(resource *u12Resource) bool { return resource.Kind == kindService })
	if failure != nil {
		return failure
	}
	var form struct {
		Key string `json:"key"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	ctx := r.Context()
	loaded, err := u24Load(ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	if loaded.off != "" {
		return u24Back(r, "error", "Image scanning is off for this resource.")
	}
	if u24Transferred(loaded) {
		return u24Back(r, "error", "Another Coolify instance manages this server now.")
	}
	security, _ := loaded.securityStatus()
	action := u24ActionOf(security, func(action imagescan.SecurityAction) bool {
		return len(action.Parts) > 0 && imagescan.E21dCardKey(action) == form.Key
	})
	if message := u24Refusal(action); message != "" {
		return u24Back(r, "error", message)
	}

	parts := make([]imagescan.ImageUpdatePart, 0, len(action.Parts))
	for _, part := range action.Parts {
		var found *imagescan.E21dOwner
		for index := range loaded.owners {
			if loaded.owners[index].MorphType == part.OwnerType && fmt.Sprint(loaded.owners[index].ID) == fmt.Sprint(part.OwnerID) {
				found = &loaded.owners[index]
			}
		}
		if found == nil || part.Ref == nil {
			return web.Abort(http.StatusNotFound)
		}
		ownerModel, err := u24OwnerModel(ctx, loaded, *found)
		if err != nil {
			return web.Fail(err)
		}
		parts = append(parts, imagescan.ImageUpdatePart{Owner: ownerModel, Ref: *part.Ref})
	}
	if err := imagescan.UpdateResourceImageParts(ctx, u24UpdateDeps(r, page), page.Resource.Service, parts, page.User); err != nil {
		return u24UpdateFailed(r, err)
	}

	return u24Back(r, "success", "Update started.")
}

// U24Rebuild answers POST .../vulnerabilities/rebuild: rebuild the running
// commit of an application without cache and redeploy it.
func U24Rebuild(r *web.Request) *web.Response {
	page, failure := u12LoadScoped(r, true)
	if failure != nil {
		return failure
	}
	if !u12OnlyApplication(page.Resource) {
		return web.Abort(http.StatusNotFound)
	}
	if failure := u12Authorize(r, page, page.Resource.canDeploy); failure != nil {
		return failure
	}
	application := page.Resource.Application
	if application.ID == 0 {
		return web.Abort(http.StatusForbidden)
	}
	ctx := r.Context()
	running, err := u24RunningDeployment(ctx, application.ID)
	if err != nil {
		return web.Fail(err)
	}
	if running == nil {
		return u24Back(r, "error", "Deploy the app first.")
	}
	owner, err := imagescan.E21cOwnerOf(ctx, application)
	if err != nil {
		return web.Fail(err)
	}
	if !imagescan.E21dKnowsRunningCommit(owner, running.Commit) {
		return u24Back(r, "error", "Coolify does not know which commit runs now. Redeploy the app first.")
	}
	server, err := application.DeploymentServer(ctx, running)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return u24Back(r, "error", "The server of the running deployment is no longer one of this app.")
	}
	if server.IsTransferredAway() {
		return u24Back(r, "error", "Another Coolify instance manages this server now.")
	}
	// An additional server comes without its settings, which hold the queue limit.
	withSettings, err := model.Query[models.Server]().With("settings").Find(ctx, server.ID)
	if err != nil {
		return web.Fail(fmt.Errorf("load the settings of server %d: %w", server.ID, err))
	}
	target := &applications.U24DeploymentTarget{Server: &withSettings, OnlyThisServer: running.OnlyThisServer}
	if running.DestinationID != nil {
		destinationID, parseErr := strconv.ParseInt(*running.DestinationID, 10, 64)
		if parseErr == nil {
			destination, err := model.Query[models.StandaloneDocker]().
				WhereEq("id", destinationID).
				WhereEq("server_id", server.ID).
				First(ctx)
			if err != nil && !db.IsNotFound(err) {
				return web.Fail(fmt.Errorf("load destination %d: %w", destinationID, err))
			}
			if err == nil {
				target.Destination = &destination
			}
		}
	}

	status, err := applications.U24QueueDeployment(ctx, application, running.Commit, true, running.GitType, running.DockerRegistryImageTag, target)
	if err != nil {
		slog.ErrorContext(ctx, "rebuild failed", "application", application.UUID, "error", err)

		return u24Back(r, "error", "The rebuild could not start.")
	}
	if status != "queued" {
		return u24Back(r, "error", "The rebuild did not start.")
	}
	u24Audit(r, page, "rebuild", map[string]any{"commit": running.Commit})

	return u24Back(r, "success", "Rebuild started.")
}

// U24Ignore answers POST .../vulnerabilities/ignore: ignore a vulnerability ID
// or all vulnerabilities of a package.
func U24Ignore(r *web.Request) *web.Response {
	page, failure := u12WriteScoped(r, true, u12AnyKind)
	if failure != nil {
		return failure
	}
	var form struct {
		Target  string `json:"target"`
		Kind    string `json:"kind"`
		Scope   string `json:"scope"`
		Expires string `json:"expires"`
		Reason  string `json:"reason"`
		Owner   string `json:"owner"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	ctx := r.Context()
	if form.Scope == "team" {
		allowed, err := policies.NewResolver(ctx).AllowsTeamWide(ctx, page.User, policies.LevelWrite, page.TeamID)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return web.Abort(http.StatusForbidden)
		}
	}

	reason := strings.TrimSpace(form.Reason)
	target := form.Target
	if form.Kind == "package" {
		target = strings.Map(func(char rune) rune {
			if unicode.IsControl(char) {
				return -1
			}

			return char
		}, target)
	}
	switch {
	case form.Kind != "vulnerability" && form.Kind != "package":
		return web.Invalid("kind", "The selected kind is invalid.")
	case form.Scope != "resource" && form.Scope != "team":
		return web.Invalid("scope", "The selected scope is invalid.")
	case form.Expires != "30" && form.Expires != "90" && form.Expires != "never":
		return web.Invalid("expires", "The selected expires is invalid.")
	case form.Kind == "vulnerability" && !u24IgnoreID.MatchString(target):
		return web.Invalid("vulnerability_id", "The vulnerability id field format is invalid.")
	case form.Kind == "package" && (target == "" || len([]rune(target)) > 214):
		return web.Invalid("package", "The package field must be between 1 and 214 characters.")
	case reason == "":
		return web.Invalid("reason", "The reason field is required.")
	case len([]rune(reason)) > 500:
		return web.Invalid("reason", "The reason field must not be greater than 500 characters.")
	}
	field := "vulnerability_id"
	if form.Kind == "package" {
		field = "package"
	}

	loaded, err := u24Load(ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	var owner *imagescan.E21dOwner
	if page.Resource.Kind == kindService {
		for index := range loaded.owners {
			if form.Owner != "" && loaded.owners[index].UUID == form.Owner {
				owner = &loaded.owners[index]
			}
		}
	} else {
		owner = &loaded.owner
	}
	if owner == nil {
		return web.Abort(http.StatusNotFound)
	}

	matching := u24MatchingFindings(loaded, *owner, form.Kind, target)
	if len(matching) == 0 {
		return web.Invalid(field, "This is not in the scan results.")
	}
	if form.Expires == "never" {
		for _, finding := range matching {
			if u24HasExploitSignal(finding) {
				return web.Invalid("expires", "Attackers are using or are likely to use this problem, so its ignore must expire. Choose 30 or 90 days.")
			}
		}
	}

	createdBy := page.User.ID
	row := models.ImageScanIgnore{TeamID: page.TeamID, Reason: reason, CreatedBy: &createdBy}
	if form.Kind == "package" {
		row.Package = &target
	} else {
		row.VulnerabilityID = &target
	}
	if form.Scope == "resource" {
		morph, id := owner.MorphType, u24OwnerID(*owner)
		row.ResourceType, row.ResourceID = &morph, &id
	}
	if form.Expires != "never" {
		days := 30
		if form.Expires == "90" {
			days = 90
		}
		expires := time.Now().UTC().AddDate(0, 0, days)
		row.ExpiresAt = &expires
	}
	if err := model.Create(ctx, &row); err != nil {
		return web.Fail(fmt.Errorf("create the ignore of %s: %w", target, err))
	}

	if err := imagescanui.RefreshResourceSummaries(ctx, loaded.model); err != nil {
		return web.Fail(err)
	}
	if form.Scope == "team" {
		if _, err := queue.Dispatch(ctx, jobs.RefreshImageScanSummaries{TeamID: page.TeamID}); err != nil {
			return web.Fail(fmt.Errorf("queue the status refresh of team %d: %w", page.TeamID, err))
		}
	}
	var resourceUUID any
	if form.Scope == "resource" {
		resourceUUID = owner.UUID
	}
	var expiresAt any
	if row.ExpiresAt != nil {
		expiresAt = row.ExpiresAt.UTC().Format(time.RFC3339)
	}
	audit.LogRequest(r, "ui.image_scan.ignore_added", map[string]any{
		"team_id": page.TeamID, "resource_type": row.ResourceType, "resource_uuid": resourceUUID,
		"vulnerability_id": row.VulnerabilityID, "package": row.Package, "expires_at": expiresAt,
	}, "info")

	return u24Back(r, "success", "Ignored")
}

// u24MatchingFindings are the findings of the current scans of an owner that an
// ignore of the target would match.
func u24MatchingFindings(loaded *u24Context, owner imagescan.E21dOwner, kind, target string) []imagescan.Finding {
	wanted := target
	if kind != "package" {
		wanted = strings.ToLower(target)
	}
	matching := []imagescan.Finding{}
	for _, scan := range loaded.scansOfOwner(owner) {
		for _, finding := range imagescan.E21dFindings(scan) {
			if kind == "package" {
				if finding.Package == wanted {
					matching = append(matching, finding)
				}

				continue
			}
			for _, id := range append([]string{finding.ID}, finding.Aliases...) {
				if strings.ToLower(id) == wanted {
					matching = append(matching, finding)

					break
				}
			}
		}
	}

	return matching
}

// U24SecurityExport answers GET .../vulnerabilities/export/{format}: the shown
// findings as Markdown or IDs for the clipboard, or CSV and JSON as a file.
func U24SecurityExport(r *web.Request) *web.Response {
	format := r.PathValue("format")
	if format != "markdown" && format != "ids" && format != "csv" && format != "json" {
		return web.Abort(http.StatusNotFound)
	}
	page, failure := u12LoadScoped(r, true)
	if failure != nil {
		return failure
	}
	if failure := u12Authorize(r, page, page.Resource.canView); failure != nil {
		return failure
	}
	query, err := r.Query[u24Query]()
	if err != nil {
		return web.Fail(err)
	}
	query = query.normalize()
	loaded, err := u24Load(r.Context(), page)
	if err != nil {
		return web.Fail(err)
	}
	if loaded.off != "" {
		return web.Abort(http.StatusNotFound)
	}
	rows := loaded.shown(query, loaded.allRows())
	exports := make([]imagescan.E21dExportRow, 0, len(rows))
	for _, row := range rows {
		export := imagescan.E21dExportRow{Finding: row.Finding, State: row.State, Image: row.Image}
		if row.Ignore != nil {
			export.Ignore = &imagescan.E21dIgnoreView{Reason: row.Ignore.Reason, ExpiresAt: row.Ignore.ExpiresAt}
		}
		exports = append(exports, export)
	}
	labels := map[string]string{"fixed": u24FixStates["fixed"], "no_fix": u24FixStates["no_fix"], "ignored": "Ignored"}

	switch format {
	case "ids":
		return web.Text(imagescan.FindingsExportIDs(exports))
	case "markdown":
		noun := "findings"
		if len(exports) == 1 {
			noun = "finding"
		}
		scope := "ignored"
		if !query.ShowIgnored {
			scope = u24FixStates[query.FixState]
		}
		title := fmt.Sprintf("Vulnerabilities of %s (%d %s, %s)", page.Resource.Name, len(exports), noun, scope)

		return web.Text(imagescan.FindingsExportMarkdown(title, exports, len(loaded.imageOptions()) > 1, query.ShowIgnored))
	}

	name := imagescanui.SlugOf(page.Resource.Name)
	if name == "" {
		name = "resource"
	}
	name += "-vulnerabilities-" + time.Now().UTC().Format("2006-01-02") + "." + format
	if format == "csv" {
		return imagescanui.Download(name, "text/csv; charset=UTF-8", imagescan.FindingsExportCSV(exports, labels))
	}
	content, err := imagescan.FindingsExportJSON(map[string]any{
		"type": page.Resource.Kind, "name": page.Resource.Name, "uuid": page.Resource.UUID,
	}, exports, labels, time.Now().UTC())
	if err != nil {
		return web.Fail(err)
	}

	return imagescanui.Download(name, "application/json", content)
}
