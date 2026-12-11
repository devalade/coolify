package resourceui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/imagescanui"
	"app/internal/imagescan"
	"app/models"
	"app/policies"
)

// This file is the Security page of a resource (spec 15.7): the port of
// App\Livewire\ImageScan\Vulnerabilities. The page reads the current scans of
// the resource, builds the main card and the findings list, and leaves the
// writes to u24_security_actions.go.

// u24Severities are the severities of the findings filter, worst first.
var u24Severities = []string{"critical", "high", "medium", "low", "unknown"}

var u24SeverityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "unknown": 0}

// u24FixStates are the fix states of the findings table.
var u24FixStates = map[string]string{"fixed": "Fix available upstream", "no_fix": "No fix yet"}

// u24Checkpoints are the steps of a running scan. "Start scan" covers the wait
// in the queue and for the scan lock of the server.
var u24Checkpoints = []string{"Start scan", "Update database", "Read image", "Find vulnerabilities"}

var u24StageCheckpoint = map[string]int{
	imagescan.E21cQueuedStage: 0, "database": 1, "pull": 2, "inspect": 2, "sbom": 2, "vulnerabilities": 3,
}

// u24Query is the state of the Security page. It lives in the URL, so a reload
// or a shared link shows the same list.
type u24Query struct {
	FixState    string   `json:"fixState" query:"fixState"`
	Severities  []string `json:"severities" query:"severities"`
	Images      []string `json:"images" query:"images"`
	View        string   `json:"view" query:"view"`
	Search      string   `json:"search" query:"search"`
	ShowIgnored bool     `json:"showIgnored" query:"showIgnored"`
	Page        int      `json:"page" query:"page"`
	PerPage     int      `json:"perPage" query:"perPage"`

	PackagesSearch  string   `json:"packagesSearch" query:"packagesSearch"`
	PackageTypes    []string `json:"packageTypes" query:"packageTypes"`
	PackageImages   []string `json:"packageImages" query:"packageImages"`
	PackagesPage    int      `json:"packagesPage" query:"packagesPage"`
	PackagesPerPage int      `json:"packagesPerPage" query:"packagesPerPage"`
}

// normalize applies the defaults and limits of the PHP properties.
func (q u24Query) normalize() u24Query {
	if _, ok := u24FixStates[q.FixState]; !ok {
		q.FixState = "fixed"
	}
	if q.View != "package" && q.View != "cve" {
		q.View = "package"
	}
	severities := []string{}
	for _, severity := range u24Severities {
		if u24Contains(q.Severities, severity) {
			severities = append(severities, severity)
		}
	}
	q.Severities = severities
	if q.PerPage <= 0 {
		q.PerPage = 10
	}
	if q.PerPage > 100 {
		q.PerPage = 100
	}
	if q.PackagesPerPage <= 0 {
		q.PackagesPerPage = 10
	}
	if q.PackagesPerPage > 100 {
		q.PackagesPerPage = 100
	}
	q.Search = strings.TrimSpace(q.Search)

	return q
}

func u24Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

// u24Model is the model value of the resource, as the E-21 functions take it.
func u24Model(resource *u12Resource) any {
	switch resource.Kind {
	case kindApplication:
		return resource.Application
	case kindService:
		return resource.Service
	}

	return resource.Database
}

// u24Context is what the page and its exports read once per request.
type u24Context struct {
	page    *u12Page
	model   any
	owner   imagescan.E21dOwner
	owners  []imagescan.E21dOwner
	scans   []models.ImageScan
	rules   map[string]imagescan.RelevanceRules
	ignores map[string][]models.ImageScanIgnore
	server  *models.Server
	off     string
	now     time.Time
}

// u24Load reads the owners, the current scans, and the relevance rules of the
// resource. The scans are not read while the page is off.
func u24Load(ctx context.Context, page *u12Page) (*u24Context, error) {
	resourceModel := u24Model(page.Resource)
	owner, err := imagescan.E21cOwnerOf(ctx, resourceModel)
	if err != nil {
		return nil, fmt.Errorf("find the scan owner of %s %s: %w", page.Resource.Kind, page.Resource.UUID, err)
	}
	owners, err := imagescan.E21cOwnersOf(ctx, resourceModel)
	if err != nil {
		return nil, fmt.Errorf("list the scan owners of %s %s: %w", page.Resource.Kind, page.Resource.UUID, err)
	}
	server, err := imagescan.E21cMainServerOf(ctx, resourceModel)
	if err != nil {
		return nil, fmt.Errorf("find the server of %s %s: %w", page.Resource.Kind, page.Resource.UUID, err)
	}
	off, err := imagescan.E21cOffState(ctx, resourceModel, server)
	if err != nil {
		return nil, fmt.Errorf("read the scan state of %s %s: %w", page.Resource.Kind, page.Resource.UUID, err)
	}
	loaded := &u24Context{
		page: page, model: resourceModel, owner: owner, owners: owners, server: server, off: off,
		scans:   []models.ImageScan{},
		rules:   map[string]imagescan.RelevanceRules{},
		ignores: map[string][]models.ImageScanIgnore{},
		now:     time.Now().UTC(),
	}
	if off != "" {
		return loaded, nil
	}

	servers := map[int64]*models.Server{}
	for _, entry := range owners {
		scans, err := imagescan.E21cCurrentFor(ctx, entry)
		if err != nil {
			return nil, fmt.Errorf("load the current scans of %s: %w", entry.UUID, err)
		}
		for index := range scans {
			serverID := scans[index].ServerID
			scanServer, known := servers[serverID]
			if !known {
				row, err := model.Query[models.Server]().With("settings").Find(ctx, serverID)
				if err == nil {
					scanServer = &row
				}
				servers[serverID] = scanServer
			}
			scans[index].Server = scanServer
		}
		loaded.scans = append(loaded.scans, scans...)

		rules, err := imagescan.E21cRulesFor(ctx, entry)
		if err != nil {
			return nil, fmt.Errorf("load the rules of %s: %w", entry.UUID, err)
		}
		ignores, err := u24OwnerIgnores(ctx, page.TeamID, entry)
		if err != nil {
			return nil, err
		}
		// RulesFor skips the ignores of team 0, the root team, so the rules take
		// the ignores read here.
		matcher := make([]imagescan.Ignore, 0, len(ignores))
		for index := range ignores {
			matcher = append(matcher, imagescan.Ignore{
				VulnerabilityID: ignores[index].VulnerabilityID, Package: ignores[index].Package,
				CreatedAt: ignores[index].CreatedAt, ExpiresAt: ignores[index].ExpiresAt,
			})
		}
		rules.Ignores = imagescan.NewIgnoreMatcher(matcher, loaded.now)
		loaded.rules[entry.Key()] = rules
		loaded.ignores[entry.Key()] = ignores
	}

	return loaded, nil
}

// u24OwnerIgnores are the ignores of the team that cover an owner: its own and
// the ones for all resources of the team.
func u24OwnerIgnores(ctx context.Context, teamID int64, owner imagescan.E21dOwner) ([]models.ImageScanIgnore, error) {
	rows, err := model.Query[models.ImageScanIgnore]().
		WhereEq("team_id", teamID).
		WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
			return q.WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
				return q.WhereEq("resource_type", owner.MorphType).WhereEq("resource_id", u24OwnerID(owner))
			}).OrWhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
				return q.WhereNull("resource_type")
			})
		}).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the ignores of %s: %w", owner.UUID, err)
	}

	return rows, nil
}

// u24OwnerID is the numeric id of an owner.
func u24OwnerID(owner imagescan.E21dOwner) int64 {
	switch value := owner.ID.(type) {
	case int64:
		return value
	case int:
		return int64(value)
	case int32:
		return int64(value)
	case string:
		parsed, _ := strconv.ParseInt(value, 10, 64)

		return parsed
	}

	return 0
}

func (c *u24Context) ownerOfScan(scan *models.ImageScan) (imagescan.E21dOwner, bool) {
	for _, owner := range c.owners {
		if scan.ResourceType == owner.MorphType && scan.ResourceID == u24OwnerID(owner) {
			return owner, true
		}
	}

	return imagescan.E21dOwner{}, false
}

func (c *u24Context) scansOfOwner(owner imagescan.E21dOwner) []*models.ImageScan {
	result := []*models.ImageScan{}
	for index := range c.scans {
		if c.scans[index].ResourceType == owner.MorphType && c.scans[index].ResourceID == u24OwnerID(owner) {
			result = append(result, &c.scans[index])
		}
	}

	return result
}

func (c *u24Context) imageOptions() []string {
	options := []string{}
	for index := range c.scans {
		if !u24Contains(options, c.scans[index].ImageRef) {
			options = append(options, c.scans[index].ImageRef)
		}
	}

	return options
}

// u24SecurityStatus is the status of the resource and of each image, with the
// relevance rules of the findings table.
func (c *u24Context) securityStatus() (*imagescan.ResourceSecurity, map[string]imagescan.ResourceSecurity) {
	statuses := map[string]imagescan.ResourceSecurity{}
	for index := range c.scans {
		scan := &c.scans[index]
		owner, found := c.ownerOfScan(scan)
		if !found {
			continue
		}
		statuses[scan.UUID] = imagescan.E21dSecurityStatusForScan(scan, owner, c.rules[owner.Key()], c.now)
	}
	if len(c.scans) == 0 {
		return nil, statuses
	}
	groups := []imagescan.E21dImageGroup{}
	for _, owner := range c.owners {
		if c.page.Resource.Kind == kindService && !imagescan.E21dIsScanTarget(owner) {
			continue
		}
		ownerScans := c.scansOfOwner(owner)
		parts := make([]imagescan.ResourceSecurity, 0, len(ownerScans))
		for _, scan := range ownerScans {
			if status, ok := statuses[scan.UUID]; ok {
				parts = append(parts, status)
			}
		}
		groups = append(groups, imagescan.E21dImageGroup{
			Parts:     parts,
			Unchecked: imagescan.E21dUncheckedComposeImages(owner, ownerScans, nil),
		})
	}
	combined := imagescan.E21dCombineGroups(groups, c.page.Resource.Kind == kindService, c.now)

	return &combined, statuses
}

// u24Progress is the scan progress of the first owner that is being scanned.
func (c *u24Context) progress(ctx context.Context) map[string]any {
	for _, owner := range c.owners {
		value, ok, err := cache.Get[map[string]any](ctx, imagescan.ProgressCacheKey(u24ScanOwner(owner)))
		if err == nil && ok {
			return value
		}
	}

	return nil
}

func u24ScanOwner(owner imagescan.E21dOwner) imagescan.ScanOwner {
	return imagescan.ScanOwner{Type: owner.MorphType, ID: u24OwnerID(owner), UUID: owner.UUID, Name: owner.Name}
}

type u24Checkpoint struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

func u24CheckpointsOf(progress map[string]any) []u24Checkpoint {
	if progress == nil {
		return []u24Checkpoint{}
	}
	stage, _ := progress["stage"].(string)
	current := u24StageCheckpoint[stage]
	result := make([]u24Checkpoint, 0, len(u24Checkpoints))
	for index, title := range u24Checkpoints {
		status := "pending"
		switch {
		case index < current:
			status = "success"
		case index == current:
			status = "running"
		}
		result = append(result, u24Checkpoint{Title: title, Status: status})
	}

	return result
}

type u24ErrorMessage struct {
	Message string  `json:"message"`
	Detail  *string `json:"detail"`
}

// u24ErrorMessages are the last scan errors of the owners as their fixed
// messages, with the error log for users who can update the resource.
func (c *u24Context) errorMessages(ctx context.Context, showDetail bool) []u24ErrorMessage {
	messages := []u24ErrorMessage{}
	seen := map[string]bool{}
	for _, owner := range c.owners {
		value, ok, err := cache.Get[map[string]any](ctx, imagescan.LastErrorCacheKey(u24ScanOwner(owner)))
		if err != nil || !ok {
			continue
		}
		code, _ := value["code"].(string)
		if code == "" {
			continue
		}
		context := map[string]string{}
		if values, ok := value["context"].(map[string]any); ok {
			for key, item := range values {
				switch typed := item.(type) {
				case string:
					context[key] = typed
				case float64:
					context[key] = strconv.FormatFloat(typed, 'f', -1, 64)
				}
			}
		}
		message := models.ImageScanErrorCode(code).Message(context)
		var detail *string
		if showDetail && context["detail"] != "" {
			value := context["detail"]
			detail = &value
		}
		key := message + "\n"
		if detail != nil {
			key += *detail
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		messages = append(messages, u24ErrorMessage{Message: message, Detail: detail})
	}

	return messages
}

// u24SecurityProps are the props of the Security page.
type u24SecurityProps struct {
	OffState         string                    `json:"offState"`
	ServerName       string                    `json:"serverName"`
	ServerURL        *string                   `json:"serverUrl"`
	CanUpdate        bool                      `json:"canUpdate"`
	CanIgnoreForTeam bool                      `json:"canIgnoreForTeam"`
	IsApplication    bool                      `json:"isApplication"`
	IsService        bool                      `json:"isService"`
	Card             map[string]any            `json:"card"`
	Scanning         bool                      `json:"scanning"`
	Checkpoints      []u24Checkpoint           `json:"checkpoints"`
	Errors           []u24ErrorMessage         `json:"errors"`
	CheckedAt        *string                   `json:"checkedAt"`
	Truncated        bool                      `json:"truncated"`
	Findings         *u24FindingsView          `json:"findings"`
	Packages         *u24PackagesView          `json:"packages"`
	Settings         *imagescanui.SettingsView `json:"settings"`
	Query            u24Query                  `json:"query"`
	ExportBase       string                    `json:"exportBase"`
}

// U24SecurityPage answers GET .../vulnerabilities: the Security page of an
// application, a service, or a database.
func U24SecurityPage(r *web.Request) *web.Response {
	return u12ShowScoped(r, true, u12AnyKind, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		props, err := u24BuildProps(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}

		return "Project/Shared/Resource/Security", inertia.Props{"security": props}, nil
	})
}

func u24BuildProps(r *web.Request, page *u12Page) (*u24SecurityProps, error) {
	ctx := r.Context()
	query, err := r.Query[u24Query]()
	if err != nil {
		return nil, fmt.Errorf("read the query of the Security page: %w", err)
	}
	query = query.normalize()
	loaded, err := u24Load(ctx, page)
	if err != nil {
		return nil, err
	}
	canUpdate, err := auth.Allows(ctx, page.User, page.Resource.canUpdate)
	if err != nil {
		return nil, fmt.Errorf("check the update ability: %w", err)
	}
	canDeploy, err := auth.Allows(ctx, page.User, page.Resource.canDeploy)
	if err != nil {
		return nil, fmt.Errorf("check the deploy ability: %w", err)
	}
	canTeamWide := false
	if canUpdate {
		canTeamWide, err = policies.NewResolver(ctx).AllowsTeamWide(ctx, page.User, policies.LevelWrite, page.TeamID)
		if err != nil {
			return nil, fmt.Errorf("check the team wide ability: %w", err)
		}
	}

	props := &u24SecurityProps{
		OffState:         loaded.off,
		ServerName:       "this server",
		CanUpdate:        canUpdate,
		CanIgnoreForTeam: canTeamWide,
		IsApplication:    page.Resource.Kind == kindApplication,
		IsService:        page.Resource.Kind == kindService,
		Checkpoints:      []u24Checkpoint{},
		Errors:           []u24ErrorMessage{},
		Query:            query,
		ExportBase:       u12Base(page) + "/vulnerabilities/export",
	}
	if loaded.server != nil {
		props.ServerName = loaded.server.Name
		allowed, err := auth.Allows(ctx, page.User, policies.UpdateServer(loaded.server))
		if err != nil {
			return nil, fmt.Errorf("check the server ability: %w", err)
		}
		if allowed {
			link := "/server/" + loaded.server.UUID + "/security/vulnerabilities"
			props.ServerURL = &link
		}
	}

	scope, failure := imagescanui.LoadScope(r, page.Resource.Kind, page.Resource.UUID)
	if failure != nil {
		return nil, fmt.Errorf("load the scan settings of %s %s", page.Resource.Kind, page.Resource.UUID)
	}
	settings, err := imagescanui.SettingsFor(r, scope)
	if err != nil {
		return nil, err
	}
	props.Settings = &settings

	if loaded.off != "" {
		return props, nil
	}

	progress := loaded.progress(ctx)
	props.Scanning = progress != nil
	props.Checkpoints = u24CheckpointsOf(progress)
	props.Errors = loaded.errorMessages(ctx, canUpdate)

	security, statuses := loaded.securityStatus()
	if security != nil {
		props.Card = u24Card(ctx, loaded, security, statuses, canUpdate, canDeploy)
		if security.CheckedAt != nil {
			checked := security.CheckedAt.UTC().Format(time.RFC3339)
			props.CheckedAt = &checked
		}
	}
	if props.CheckedAt == nil {
		for index := range loaded.scans {
			if scanned := loaded.scans[index].ScannedAt; scanned != nil {
				value := scanned.UTC().Format(time.RFC3339)
				if props.CheckedAt == nil || value > *props.CheckedAt {
					props.CheckedAt = &value
				}
			}
		}
	}
	for index := range loaded.scans {
		if u24Truncated(&loaded.scans[index]) {
			props.Truncated = true
		}
	}

	findings, err := u24BuildFindings(loaded, query)
	if err != nil {
		return nil, err
	}
	props.Findings = findings
	packages, err := u24BuildPackages(ctx, loaded, query, u12Base(page)+"/vulnerabilities/sbom")
	if err != nil {
		return nil, err
	}
	props.Packages = packages

	return props, nil
}

func u24Truncated(scan *models.ImageScan) bool {
	if scan.Summary == nil {
		return false
	}
	value, _ := scan.Summary.V["truncated"].(bool)

	return value
}

// u24Card is the main card of the page. The buttons of the rows come with the
// action the page runs on a click.
func u24Card(ctx context.Context, loaded *u24Context, security *imagescan.ResourceSecurity, statuses map[string]imagescan.ResourceSecurity, canUpdate, canDeploy bool) map[string]any {
	cardScans := make([]imagescan.E21dCardScan, 0, len(loaded.scans))
	for index := range loaded.scans {
		scan := &loaded.scans[index]
		owner, found := loaded.ownerOfScan(scan)
		if !found {
			continue
		}
		cardScans = append(cardScans, imagescan.E21dCardScan{Scan: scan, Owner: owner})
	}
	options := imagescan.E21dCardOptions{
		ImageStatuses: statuses,
		RulesFor:      func(owner imagescan.E21dOwner) imagescan.RelevanceRules { return loaded.rules[owner.Key()] },
		IsQueued:      func(scan *models.ImageScan) bool { return imagescan.CandidatesQueued(ctx, scan) },
		CanUpdate:     func(imagescan.E21dOwner) bool { return canUpdate },
		CanDeploy:     func(imagescan.E21dOwner) bool { return canDeploy },
		RunningDeployment: func(owner imagescan.E21dOwner) *imagescan.E21dDeploymentView {
			deployment, err := u24RunningDeployment(ctx, u24OwnerID(owner))
			if err != nil || deployment == nil {
				return nil
			}

			return &imagescan.E21dDeploymentView{Commit: deployment.Commit}
		},
		SubResourcesUsing: func(_ imagescan.E21dOwner, image string) []imagescan.E21dOwner {
			return u24OwnersUsing(loaded.owners, image)
		},
		ServerRegistriesURL: func(uuid string) *string {
			link := "/server/" + uuid + "/registries"

			return &link
		},
		CanUpdateServer: func(uuid string) bool {
			server, err := model.Query[models.Server]().WhereEq("uuid", uuid).WhereEq("team_id", loaded.page.TeamID).First(ctx)
			if err != nil {
				return false
			}
			allowed, err := auth.Allows(ctx, loaded.page.User, policies.UpdateServer(&server))

			return err == nil && allowed
		},
	}
	card := imagescan.E21dCard(loaded.owner, *security, loaded.owners, cardScans, options, loaded.now)
	if rows, ok := card["rows"].([]any); ok {
		for _, entry := range rows {
			row, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			u24ParseActions(row)
		}
	}

	return card
}

// u24RunningDeployment is the latest finished deployment of an application
// that is not a preview.
func u24RunningDeployment(ctx context.Context, applicationID int64) (*models.ApplicationDeploymentQueue, error) {
	row, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		OrderByDesc("id").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the running deployment of application %d: %w", applicationID, err)
	}

	return &row, nil
}

// u24OwnersUsing are the owners of a service that run the image, as
// UpdateResourceImage::subResourcesUsing lists them.
func u24OwnersUsing(owners []imagescan.E21dOwner, image string) []imagescan.E21dOwner {
	scanned, err := imagescan.ParseImageRef(strings.TrimSpace(image))
	if err != nil {
		return nil
	}
	result := []imagescan.E21dOwner{}
	for _, owner := range owners {
		if !owner.IsServiceMember() {
			continue
		}
		current, err := imagescan.ParseImageRef(strings.TrimSpace(imagescan.E21dConfiguredImage(owner)))
		if err != nil {
			continue
		}
		if current.Digest == nil && scanned.Digest == nil && current.QualifiedName() == scanned.QualifiedName() &&
			u24TagOf(current) == u24TagOf(scanned) {
			result = append(result, owner)
		}
	}

	return result
}

func u24TagOf(image imagescan.ImageRef) string {
	if image.Tag == nil || *image.Tag == "" {
		return "latest"
	}

	return *image.Tag
}

// u24ParseActions turns the Livewire call of each button into the values the
// page posts: kind (updateImage, updateImages, rebuild), ref, owner, and key.
func u24ParseActions(row map[string]any) {
	visit := func(action any) {
		entry, ok := action.(map[string]any)
		if !ok {
			return
		}
		button, ok := entry["button"].(map[string]any)
		if !ok || button == nil {
			return
		}
		submit, _ := button["submit"].(string)
		call := u24ParseCall(submit)
		button["call"] = call
	}
	visit(row["primary"])
	if others, ok := row["others"].([]any); ok {
		for _, other := range others {
			visit(other)
		}
	}
}

// u24ParseCall reads name('a', 'b') with single quoted, backslash escaped
// arguments, as e21dQuote writes them.
func u24ParseCall(submit string) map[string]any {
	open := strings.Index(submit, "(")
	if open < 0 {
		return map[string]any{"name": submit, "args": []string{}}
	}
	name := submit[:open]
	body := strings.TrimSuffix(submit[open+1:], ")")
	args := []string{}
	var current strings.Builder
	inQuote := false
	escaped := false
	for _, char := range body {
		switch {
		case escaped:
			current.WriteRune(char)
			escaped = false
		case char == '\\' && inQuote:
			escaped = true
		case char == '\'':
			if inQuote {
				args = append(args, current.String())
				current.Reset()
			}
			inQuote = !inQuote
		case inQuote:
			current.WriteRune(char)
		}
	}

	return map[string]any{"name": name, "args": args}
}
