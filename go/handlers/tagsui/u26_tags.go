// Package tagsui serves the tag pages of a team: the list, one tag with its
// resources, active deployments and bulk redeploy, and the tags canvas shell.
// App\Livewire\Tags\Show and App\Livewire\Tags\Canvas do the same in the PHP
// application. Every page is limited to the session team and sits behind the
// team-wide gate that the routes add.
package tagsui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/cookie"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/handlers/deploy"
	"app/internal/audit"
	"app/internal/canvas"
	"app/internal/teamscope"
	"app/jobs"
	"app/models"
	"app/policies"
)

var u26HTMLTag = regexp.MustCompile(`<[^>]*>?`)

// u26RememberedPage is the page key of the remembered list view.
const u26RememberedPage = "tags"

func u26Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u26TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.RedirectRoute("team.select")
	}

	return teamID, nil
}

// u26CanWriteTeam is TagPolicy::allowsTeamWideWrite().
func u26CanWriteTeam(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return policies.NewResolver(r.Context()).AllowsTeamWide(r.Context(), user, policies.LevelWrite, teamID)
}

func u26ViewCookieName(user *models.User) string {
	return fmt.Sprintf("coolify_%d_%s_view", user.ID, u26RememberedPage)
}

// U26TagRow is one tag of the list.
type U26TagRow struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	Href              string `json:"href"`
	ApplicationsCount int    `json:"applicationsCount"`
	ServicesCount     int    `json:"servicesCount"`
	ResourceCount     int    `json:"resourceCount"`
}

type u26CountRow struct {
	TagID int64 `db:"tag_id"`
	Total int   `db:"total"`
}

func u26TagHref(name string) string {
	return "/tags/" + url.PathEscape(name)
}

// u26TeamTags is the tag list of a team: unique by name, ordered by name, with
// the number of live applications and services of each.
func u26TeamTags(ctx context.Context, teamID int64) ([]U26TagRow, error) {
	tags, err := models.TagsOfTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the tags of team %d: %w", teamID, err)
	}

	counts := func(morph, table string) (map[int64]int, error) {
		rows, err := db.Select[u26CountRow](ctx,
			"select taggables.tag_id as tag_id, count(*) as total from taggables "+
				"join tags on tags.id = taggables.tag_id "+
				"join "+table+" on "+table+".id = taggables.taggable_id and "+table+".deleted_at is null "+
				"join environments on environments.id = "+table+".environment_id "+
				"join projects on projects.id = environments.project_id and projects.team_id = tags.team_id "+
				"where taggables.taggable_type = ? and tags.team_id = ? group by taggables.tag_id", morph, teamID)
		if err != nil {
			return nil, fmt.Errorf("count the %s of the tags of team %d: %w", table, teamID, err)
		}
		result := make(map[int64]int, len(rows))
		for _, row := range rows {
			result[row.TagID] = row.Total
		}

		return result, nil
	}
	applications, err := counts(models.ApplicationMorphName, "applications")
	if err != nil {
		return nil, err
	}
	services, err := counts(models.ServiceMorphName, "services")
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	rows := make([]U26TagRow, 0, len(tags))
	for index := range tags {
		tag := &tags[index]
		if seen[tag.Name] {
			continue
		}
		seen[tag.Name] = true
		rows = append(rows, U26TagRow{
			ID: tag.ID, Name: tag.Name, Href: u26TagHref(tag.Name),
			ApplicationsCount: applications[tag.ID], ServicesCount: services[tag.ID],
			ResourceCount: applications[tag.ID] + services[tag.ID],
		})
	}

	return rows, nil
}

// U26Index answers GET /tags. A remembered canvas view sends the user to the
// canvas; ?view=table|grid|list picks a list view and remembers it.
func U26Index(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}

	view := ""
	switch requested := r.URL.Query().Get("view"); requested {
	case "table", "grid", "list":
		view = requested
	}
	remember := ""
	if view != "" {
		remember = view
	} else if saved, err := r.Cookie(u26ViewCookieName(user)); err == nil {
		switch saved.Value {
		case "canvas":
			return web.Redirect("/canvas/tags")
		case "table", "grid":
			view = saved.Value
		}
	}
	if view != "table" {
		view = "grid"
	}

	tags, err := u26TeamTags(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	canCreate, err := u26CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	response := inertia.Render("Tags/Index", inertia.Props{
		"tags": tags, "view": view, "canCreate": canCreate,
	})
	if remember != "" {
		response = response.WithCookie(cookie.Forever(u26ViewCookieName(user), remember))
	}

	return response
}

// U26Store answers POST /tags: CreatesTags::createTag().
func U26Store(r *web.Request) *web.Response {
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	allowed, err := u26CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}

	var form struct {
		Name string `json:"name"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	switch length := utf8.RuneCountInString(form.Name); {
	case strings.TrimSpace(form.Name) == "":
		return web.Invalid("name", "The tag name field is required.")
	case length < 2:
		return web.Invalid("name", "The tag name field must be at least 2 characters.")
	case length > 255:
		return web.Invalid("name", "The tag name field must not be greater than 255 characters.")
	case strings.IndexFunc(form.Name, func(c rune) bool { return c == ' ' || (c >= '\t' && c <= '\r') || c == 0x85 || c == 0xA0 }) >= 0:
		return web.Invalid("name", "A tag name cannot contain spaces.")
	}
	name := strings.ToLower(strings.TrimSpace(u26HTMLTag.ReplaceAllString(form.Name, "")))
	if utf8.RuneCountInString(name) < 2 {
		return web.Invalid("name", "The tag name must be at least 2 characters after sanitization.")
	}
	exists, err := model.Query[models.Tag]().WhereEq("team_id", teamID).WhereEq("name", name).Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check the tags of team %d: %w", teamID, err))
	}
	if exists {
		return web.Invalid("name", "A tag with this name already exists.")
	}
	tag := models.Tag{Name: name, TeamID: &teamID}
	if err := model.Create(r.Context(), &tag); err != nil {
		return web.Fail(fmt.Errorf("create tag %q: %w", name, err))
	}

	return web.Redirect(u26TagHref(name))
}

// U26DeployableResource is one application or service of a tag.
type U26DeployableResource struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Context     string `json:"context"`
	Href        string `json:"href"`
}

// U26Deployment is one queued or running deployment of the tag's applications.
type U26Deployment struct {
	ID              int64  `json:"id"`
	ApplicationName string `json:"applicationName"`
	ServerName      string `json:"serverName"`
	Status          string `json:"status"`
	URL             string `json:"url"`
}

// U26ConnectGroup is one project and environment of the connect dialog.
type U26ConnectGroup struct {
	Context   string               `json:"context"`
	Resources []U26ConnectResource `json:"resources"`
}

// U26ConnectResource is one resource of the connect dialog.
type U26ConnectResource struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	Tagged    bool   `json:"tagged"`
	CanUpdate bool   `json:"canUpdate"`
}

// u26LoadTag finds a tag of the session team by name, or nil.
func u26LoadTag(r *web.Request, teamID int64) (*models.Tag, error) {
	name := r.PathValue("tagName")
	tag, err := model.Query[models.Tag]().WhereEq("team_id", teamID).WhereEq("name", name).OrderBy("id").First(r.Context())
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load tag %q of team %d: %w", name, teamID, err)
	}

	return &tag, nil
}

func u26TaggedIDs(ctx context.Context, tagID int64, morph string) ([]int64, error) {
	ids, err := db.Table("taggables").WhereEq("tag_id", tagID).WhereEq("taggable_type", morph).Pluck[int64](ctx, "taggable_id")
	if err != nil {
		return nil, fmt.Errorf("list the %s of tag %d: %w", morph, tagID, err)
	}

	return ids, nil
}

func u26TaggedApplications(ctx context.Context, teamID, tagID int64) ([]models.Application, error) {
	ids, err := u26TaggedIDs(ctx, tagID, models.ApplicationMorphName)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	applications, err := models.ApplicationsOwnedByTeam(teamID).
		WhereIn("id", ids).With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of tag %d: %w", tagID, err)
	}

	return applications, nil
}

func u26TaggedServices(ctx context.Context, teamID, tagID int64) ([]models.Service, error) {
	ids, err := u26TaggedIDs(ctx, tagID, models.ServiceMorphName)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	services, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(teamID)).
		WhereIn("id", ids).With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of tag %d: %w", tagID, err)
	}

	return services, nil
}

func u26Place(environment *models.Environment) (context string, prefix string) {
	if environment == nil || environment.Project == nil {
		return "", ""
	}

	return environment.Project.Name + "/" + environment.Name,
		"/project/" + environment.Project.UUID + "/environment/" + environment.UUID
}

func u26Describe(value *string, fallback string) string {
	if value == nil || *value == "" {
		return fallback
	}

	return *value
}

// U26Show answers GET /tags/{tagName}. An unknown tag goes back to the list.
func U26Show(r *web.Request) *web.Response {
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	tag, err := u26LoadTag(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if tag == nil {
		return web.Redirect("/tags")
	}

	tags, err := u26TeamTags(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	applications, err := u26TaggedApplications(r.Context(), teamID, tag.ID)
	if err != nil {
		return web.Fail(err)
	}
	services, err := u26TaggedServices(r.Context(), teamID, tag.ID)
	if err != nil {
		return web.Fail(err)
	}

	resources := make([]U26DeployableResource, 0, len(applications)+len(services))
	applicationIDs := make([]string, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		applicationIDs = append(applicationIDs, fmt.Sprint(application.ID))
		place, prefix := u26Place(application.Environment)
		resources = append(resources, U26DeployableResource{
			UUID: application.UUID, Name: application.Name, Kind: "application", Context: place,
			Description: u26Describe(application.Description, "Application"), Href: prefix + "/application/" + application.UUID,
		})
	}
	for index := range services {
		service := &services[index]
		place, prefix := u26Place(service.Environment)
		resources = append(resources, U26DeployableResource{
			UUID: service.UUID, Name: service.Name, Kind: "service", Context: place,
			Description: u26Describe(service.Description, "Service"), Href: prefix + "/service/" + service.UUID,
		})
	}

	deployments, err := u26ActiveDeployments(r.Context(), applicationIDs)
	if err != nil {
		return web.Fail(err)
	}
	canWrite, err := u26CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Tags/Show", inertia.Props{
		"tag":         map[string]any{"id": tag.ID, "uuid": tag.UUID, "name": tag.Name},
		"tags":        tags,
		"webhook":     u26BaseURL(r) + "/api/v1/deploy?tag=" + tag.Name,
		"resources":   resources,
		"deployments": deployments,
		"canDelete":   canWrite,
		"connectable": inertia.Optional(func(ctx context.Context) ([]U26ConnectGroup, error) {
			return u26Connectable(ctx, teamID, tag.ID)
		}),
	})
}

func u26ActiveDeployments(ctx context.Context, applicationIDs []string) ([]U26Deployment, error) {
	deployments := []U26Deployment{}
	if len(applicationIDs) == 0 {
		return deployments, nil
	}
	rows, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("status", []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)}).
		WhereIn("application_id", applicationIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the active deployments of the tagged applications: %w", err)
	}
	for index := range rows {
		row := &rows[index]
		deployments = append(deployments, U26Deployment{
			ID: row.ID, ApplicationName: u26Describe(row.ApplicationName, ""), ServerName: u26Describe(row.ServerName, ""),
			Status: string(row.Status), URL: u26Describe(row.DeploymentURL, ""),
		})
	}

	return deployments, nil
}

// u26Connectable lists the resources of the team for the connect dialog, by
// "Project / Environment", with whether the user may change each one.
func u26Connectable(ctx context.Context, teamID, tagID int64) ([]U26ConnectGroup, error) {
	services := canvas.A20New(ctx)
	resources, err := services.A20ConnectResources("team", teamID, teamID)
	if err != nil {
		return nil, err
	}
	if err := services.A20LoadTags(resources); err != nil {
		return nil, err
	}

	groups := map[string][]U26ConnectResource{}
	order := []string{}
	for index := range resources {
		resource := &resources[index]
		allowed, err := auth.Can(ctx, u26UpdateResource(ctx, resource))
		if err != nil {
			return nil, err
		}
		tagged := false
		for _, id := range resource.TagIDs {
			tagged = tagged || id == tagID
		}
		key := resource.ProjectName + " / " + resource.EnvironmentName
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], U26ConnectResource{UUID: resource.UUID, Name: resource.Name, Tagged: tagged, CanUpdate: allowed})
	}
	sortStrings(order)

	result := make([]U26ConnectGroup, 0, len(order))
	for _, key := range order {
		result = append(result, U26ConnectGroup{Context: key, Resources: groups[key]})
	}

	return result, nil
}

func u26BaseURL(r *web.Request) string {
	settings, err := models.InstanceSettingsFor(r.Context())
	if err == nil {
		if settings.FQDN != nil && *settings.FQDN != "" {
			return strings.TrimRight(*settings.FQDN, "/")
		}
		port := os.Getenv("APP_PORT")
		if port == "" {
			port = "8000"
		}
		if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
			return "http://" + *settings.PublicIpv4 + ":" + port
		}
		if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
			return "http://[" + *settings.PublicIpv6 + "]:" + port
		}
	}

	return strings.TrimRight(os.Getenv("APP_URL"), "/")
}

// U26Toggle answers POST /tags/{tagName}/resources/{uuid}/toggle: add the tag
// to a resource of the team, or remove it when the resource has it.
func U26Toggle(r *web.Request) *web.Response {
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	tag, err := u26LoadTag(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if tag == nil {
		return web.Abort(404)
	}

	services := canvas.A20New(r.Context())
	resources, err := services.A20ConnectResources("team", teamID, teamID)
	if err != nil {
		return web.Fail(err)
	}
	uuid := r.PathValue("uuid")
	var found *canvas.Resource
	for index := range resources {
		if resources[index].UUID == uuid {
			found = &resources[index]
		}
	}
	if found == nil {
		u26Toast(r, "error", "Resource not found.")

		return web.Back()
	}
	if err := auth.Authorize(r.Context(), u26UpdateResource(r.Context(), found)); err != nil {
		return web.Fail(err)
	}

	morph := canvas.A20MorphTypeOf(*found)
	query := db.Table("taggables").WhereEq("tag_id", tag.ID).WhereEq("taggable_type", morph).WhereEq("taggable_id", found.ID)
	tagged, err := query.Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check tag %d of %q: %w", tag.ID, uuid, err))
	}
	if tagged {
		if _, err := query.Delete(r.Context()); err != nil {
			return web.Fail(fmt.Errorf("remove tag %d from %q: %w", tag.ID, uuid, err))
		}
	} else if err := db.Table("taggables").Insert(r.Context(), db.Values{"tag_id": tag.ID, "taggable_type": morph, "taggable_id": found.ID}); err != nil {
		return web.Fail(fmt.Errorf("add tag %d to %q: %w", tag.ID, uuid, err))
	}

	return web.Back()
}

// u26UpdateResource is authorize('update', $resource) on the real row: the
// application, service or database policy decides, so the instance database
// stays with the root team admins. A row that is gone is denied.
func u26UpdateResource(ctx context.Context, resource *canvas.Resource) auth.Ability[models.User] {
	row, err := policies.U26FindResource(ctx, canvas.A20MorphTypeOf(*resource), resource.ID)
	if err != nil {
		return func(context.Context, *models.User) error { return err }
	}

	switch typed := row.(type) {
	case nil:
		return func(context.Context, *models.User) error { return auth.Deny("This resource no longer exists.") }
	case *models.Application:
		return policies.UpdateApplication(typed)
	case *models.Service:
		return policies.UpdateService(typed)
	default:
		return policies.UpdateDatabase(typed)
	}
}

// U26Destroy answers DELETE /tags/{tagName}.
func U26Destroy(r *web.Request) *web.Response {
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	tag, err := u26LoadTag(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if tag == nil {
		return web.Abort(404)
	}
	allowed, err := u26CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}

	if err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := db.Table("taggables").WhereEq("tag_id", tag.ID).Delete(ctx); err != nil {
			return fmt.Errorf("detach tag %d: %w", tag.ID, err)
		}
		if _, err := db.Table("tags").WhereEq("id", tag.ID).WhereEq("team_id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("delete tag %d: %w", tag.ID, err)
		}

		return nil
	}); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/tags")
}

// U26Redeploy answers POST /tags/{tagName}/redeploy: every application and
// service of the tag, after the deploy level is checked on all of them.
func U26Redeploy(r *web.Request) *web.Response {
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	tag, err := u26LoadTag(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if tag == nil {
		return web.Abort(404)
	}
	applications, err := u26TaggedApplications(r.Context(), teamID, tag.ID)
	if err != nil {
		return web.Fail(err)
	}
	services, err := u26TaggedServices(r.Context(), teamID, tag.ID)
	if err != nil {
		return web.Fail(err)
	}

	for index := range applications {
		if err := auth.Authorize(r.Context(), policies.DeployApplication(&applications[index])); err != nil {
			return web.Fail(err)
		}
	}
	for index := range services {
		if err := auth.Authorize(r.Context(), policies.DeployService(&services[index])); err != nil {
			return web.Fail(err)
		}
	}

	for index := range applications {
		application := &applications[index]
		deploymentUUID := deploy.A09PublicID()
		result, err := deploy.A09QueueApplication(r.Context(), application, deploy.A09QueueOptions{
			DeploymentUUID: deploymentUUID, IsAPI: true, CancelPrevious: "none",
		})
		if err != nil {
			return web.Fail(fmt.Errorf("queue the deployment of application %s: %w", application.UUID, err))
		}
		if result.Status != "queued" {
			continue
		}
		audit.LogRequest(r, "api.deployment.triggered", map[string]any{
			"team_id": teamID, "resource_type": "application", "application_uuid": application.UUID,
			"application_name": application.Name, "deployment_uuid": deploymentUUID,
			"force_rebuild": false, "pull_request_id": 0,
		}, "")
	}
	for index := range services {
		service := &services[index]
		if _, err := queue.Dispatch(r.Context(), jobs.A12bServiceLifecycle{ServiceID: service.ID, Action: "start", PullLatest: true}); err != nil {
			return web.Fail(fmt.Errorf("queue the start of service %s: %w", service.UUID, err))
		}
		audit.LogRequest(r, "api.service.deployed", map[string]any{
			"team_id": teamID, "service_uuid": service.UUID, "service_name": service.Name,
		}, "")
	}
	u26Toast(r, "success", "Mass deployment started.")

	return web.Back()
}

// U26Canvas answers GET /canvas/tags: the shell of the tags canvas. The
// canvas API fills it, and the page is remembered as the user's tags view.
func U26Canvas(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	teamID, failure := u26TeamID(r)
	if failure != nil {
		return failure
	}
	canCreate, err := u26CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Tags/Canvas", inertia.Props{
		"teamId": teamID, "canCreate": canCreate, "select": r.URL.Query().Get("select"),
	}).WithCookie(cookie.Forever(u26ViewCookieName(user), "canvas"))
}
