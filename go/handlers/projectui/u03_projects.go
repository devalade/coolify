// Package projectui serves the U-03 project screens: the project list, a
// project and its environments, the settings of both, the resources of an
// environment, and the new-resource wizard. It ports App\Livewire\Project\*
// onto Inertia pages, and keeps the checks of the PHP components: the session
// team of the request, the record switch of the middleware, and the policies.
package projectui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/avatar"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u03NamePattern and u03DescriptionPattern are ValidationPatterns::NAME_PATTERN
// and DESCRIPTION_PATTERN without the delimiters.
const (
	u03NamePattern        = `^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`
	u03DescriptionPattern = `^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`
)

// U03Project is a project of the list page.
type U03Project struct {
	UUID             string  `json:"uuid"`
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	IconURL          *string `json:"iconUrl"`
	EnvironmentCount int     `json:"environmentCount"`
	ResourceCount    int     `json:"resourceCount"`
	CreatedAt        string  `json:"createdAt"`
	SettingsHref     *string `json:"settingsHref"`
	AddResourceHref  *string `json:"addResourceHref"`
}

// U03Index answers GET /projects with the projects of the session team, as
// App\Livewire\Project\Index does.
func U03Index(r *web.Request) *web.Response {
	user := u03User(r)
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return u03RedirectWithoutTeam()
	}

	projects, err := models.ProjectsOfTeam(teamID).
		With("environments").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}
	if projects == nil {
		projects = []models.Project{}
	}

	environmentIDs := u03ProjectEnvironmentIDs(projects)
	counts, err := u03ResourceCounts(r, environmentIDs)
	if err != nil {
		return web.Fail(err)
	}

	canCreate, err := auth.Allows(r.Context(), user, policies.CreateProject(teamID))
	if err != nil {
		return web.Fail(err)
	}

	icons := avatar.U27ProjectIconURLs(r, projects)
	cards := make([]U03Project, 0, len(projects))
	for _, project := range projects {
		card := U03Project{
			UUID:             project.UUID,
			Name:             project.Name,
			Description:      u03String(project.Description),
			IconURL:          u27IconURL(icons, &project),
			EnvironmentCount: len(project.Environments),
			CreatedAt:        u03Date(project.CreatedAt),
		}
		for _, environment := range project.Environments {
			card.ResourceCount += counts[environment.ID]
		}
		canUpdate, err := auth.Allows(r.Context(), user, policies.UpdateProject(&project))
		if err != nil {
			return web.Fail(err)
		}
		if canUpdate {
			href := "/project/" + project.UUID + "/edit"
			card.SettingsHref = &href
		}
		allowed, err := u03CanCreateAnyResource(r, project)
		if err != nil {
			return web.Fail(err)
		}
		if allowed && len(project.Environments) > 0 {
			href := u03CreateResourceHref(project.UUID, project.Environments[0].UUID)
			card.AddResourceHref = &href
		}
		cards = append(cards, card)
	}

	return inertia.Render("Project/Index", inertia.Props{
		"canCreate": canCreate,
		"projects":  cards,
	})
}

// U03ProjectRequest is the New project form.
type U03ProjectRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

func (f *U03ProjectRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Min(3), rule.Max(255), rule.Regex(u03NamePattern)),
		rule.Field(&f.Description, rule.Max(255), rule.Regex(u03DescriptionPattern)),
	)
}

// U03Store answers POST /projects: a project with its team and its production
// environment, as App\Livewire\Project\AddEmpty does.
func U03Store(r *web.Request) *web.Response {
	user := u03User(r)
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return u03RedirectWithoutTeam()
	}

	form, err := r.Validate[U03ProjectRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r.Context(), policies.CreateProject(teamID)); err != nil {
		return web.Fail(err)
	}

	var project models.Project
	var environment models.Environment
	err = db.Transaction(r, func(ctx context.Context) error {
		project = models.Project{
			TeamID:      teamID,
			Name:        form.Name,
			Description: form.Description,
		}
		if err := model.Create(ctx, &project); err != nil {
			return err
		}

		settings := models.ProjectSetting{ProjectID: project.ID}
		if err := model.Create(ctx, &settings); err != nil {
			return err
		}

		environment = models.Environment{ProjectID: project.ID, Name: "production"}

		return model.Create(ctx, &environment)
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create project %q: %w", form.Name, err))
	}

	return web.Redirect(u03EnvironmentHref(project.UUID, environment.UUID))
}

// U03ProjectDetail is the project identity of its pages.
type U03ProjectDetail struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
}

// U03Environment is one environment card of the project page.
type U03Environment struct {
	UUID            string  `json:"uuid"`
	Name            string  `json:"name"`
	Description     string  `json:"description"`
	ResourceCount   int     `json:"resourceCount"`
	Href            string  `json:"href"`
	SettingsHref    *string `json:"settingsHref"`
	AddResourceHref *string `json:"addResourceHref"`
}

// U03Show answers GET /project/{project_uuid}: the environments of the
// project, as App\Livewire\Project\Show does.
func U03Show(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}

	environments, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		OrderBy("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the environments of project %d: %w", project.ID, err))
	}

	ids := make([]int64, 0, len(environments))
	for _, environment := range environments {
		ids = append(ids, environment.ID)
	}
	counts, err := u03ResourceCounts(r, ids)
	if err != nil {
		return web.Fail(err)
	}

	user := u03User(r)
	canUpdate, err := auth.Allows(r.Context(), user, policies.UpdateProject(project))
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := auth.Allows(r.Context(), user, policies.DeleteProject(project))
	if err != nil {
		return web.Fail(err)
	}
	canCreate, err := u03CanCreateAnyResource(r, *project)
	if err != nil {
		return web.Fail(err)
	}

	cards := make([]U03Environment, 0, len(environments))
	for _, environment := range environments {
		card := U03Environment{
			UUID:          environment.UUID,
			Name:          environment.Name,
			Description:   u03String(environment.Description),
			ResourceCount: counts[environment.ID],
			Href:          u03EnvironmentHref(project.UUID, environment.UUID),
		}
		if canUpdate {
			href := u03EnvironmentHref(project.UUID, environment.UUID) + "/edit"
			card.SettingsHref = &href
		}
		if canCreate {
			href := u03CreateResourceHref(project.UUID, environment.UUID)
			card.AddResourceHref = &href
		}
		cards = append(cards, card)
	}

	// The model orders by name; the page orders by the Coolify environment
	// rank, which puts production first.
	sortEnvironments(cards)

	return inertia.Render("Project/Show", inertia.Props{
		"project":      u03ProjectDetail(project),
		"canUpdate":    canUpdate,
		"canDelete":    canDelete,
		"environments": cards,
	})
}

// U03Edit answers GET /project/{project_uuid}/edit, the project settings page.
func U03Edit(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeProjectUpdate(r, project); failure != nil {
		return failure
	}

	empty, err := u03ProjectIsEmpty(r, project.ID)
	if err != nil {
		return web.Fail(err)
	}
	iconURL := u27IconURL(avatar.U27ProjectIconURLs(r, []models.Project{*project}), project)
	canDelete, err := auth.Allows(r.Context(), u03User(r), policies.DeleteProject(project))
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Edit", inertia.Props{
		"project":   u03ProjectDetail(project),
		"iconUrl":   iconURL,
		"canDelete": canDelete,
		"isEmpty":   empty,
	})
}

// U03EditStore answers POST /project/{project_uuid}/edit with the new details.
func U03EditStore(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeProjectUpdate(r, project); failure != nil {
		return failure
	}

	form, err := r.Validate[U03ProjectRequest]()
	if err != nil {
		return web.Fail(err)
	}

	err = model.Update(r, project, db.Values{
		"name":        form.Name,
		"description": form.Description,
	})
	if err != nil {
		return web.Fail(fmt.Errorf("update project %q: %w", project.UUID, err))
	}

	u03FlashToast(r, "success", "Project updated.")

	return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
}

// U03Destroy answers POST /project/{project_uuid}/delete when the project
// holds no resource.
func U03Destroy(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteProject(project)); err != nil {
		return web.Fail(err)
	}

	empty, err := u03ProjectIsEmpty(r, project.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !empty {
		u03FlashToast(r, "error", fmt.Sprintf("<strong>Project %s</strong> has resources defined, please delete them first.", u03Escape(project.Name)))

		return web.Redirect(u03ProjectHref(project.UUID) + "/edit")
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if _, err := model.Query[models.Environment]().WhereEq("project_id", project.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := model.Query[models.ProjectSetting]().WhereEq("project_id", project.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := model.Query[models.SharedEnvironmentVariable]().
			WhereEq("project_id", project.ID).
			WhereEq("type", "project").
			Delete(ctx); err != nil {
			return err
		}

		return model.Delete(ctx, project)
	})
	if err != nil {
		return web.Fail(fmt.Errorf("delete project %q: %w", project.UUID, err))
	}

	return web.Redirect("/projects")
}

// U03EnvironmentRequest is the New environment form.
type U03EnvironmentRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

func (f *U03EnvironmentRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Min(3), rule.Max(255), rule.Regex(u03NamePattern)),
		rule.Field(&f.Description, rule.Max(255), rule.Regex(u03DescriptionPattern)),
	)
}

// u03EnvironmentRequestFor binds the environment form and adds the uniqueness
// rule that the PHP CreatesEnvironments concern applies inside the project.
func u03EnvironmentRequestFor(r *web.Request, form *U03EnvironmentRequest, projectID, ignoreID int64) error {
	unique := rule.Unique("environments", "name").
		Where("project_id", projectID).
		Message("Environment with this name already exists.")
	if ignoreID != 0 {
		unique = unique.Ignore(ignoreID)
	}

	return r.ValidateInto(form,
		rule.Field(&form.Name, rule.Required, rule.Min(3), rule.Max(255), rule.Regex(u03NamePattern), unique),
		rule.Field(&form.Description, rule.Max(255), rule.Regex(u03DescriptionPattern)),
	)
}

// U03EnvironmentStore answers POST /project/{project_uuid}/environments: a new
// environment, then its resource page, as the New environment modal does.
func U03EnvironmentStore(r *web.Request) *web.Response {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeProjectUpdate(r, project); failure != nil {
		return failure
	}

	var form U03EnvironmentRequest
	if err := u03EnvironmentRequestFor(r, &form, project.ID, 0); err != nil {
		return web.Fail(err)
	}

	environment := models.Environment{
		ProjectID:   project.ID,
		Name:        form.Name,
		Description: form.Description,
	}
	if err := model.Create(r, &environment); err != nil {
		return web.Fail(fmt.Errorf("create environment %q: %w", form.Name, err))
	}

	return web.Redirect(u03EnvironmentHref(project.UUID, environment.UUID))
}

// U03EnvironmentEdit answers GET /project/{project_uuid}/environment/{uuid}/edit.
func U03EnvironmentEdit(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironment(environment)); err != nil {
		return web.Fail(err)
	}

	empty, err := u03EnvironmentIsEmpty(r, environment.ID)
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := auth.Allows(r.Context(), u03User(r), policies.DeleteEnvironment(environment))
	if err != nil {
		return web.Fail(err)
	}
	canCreate, err := u03CanCreateAnyResource(r, *project)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/EnvironmentEdit", inertia.Props{
		"project":     u03ProjectDetail(project),
		"environment": u03EnvironmentDetail(environment),
		"isEmpty":     empty,
		"canDelete":   canDelete,
		"canCreate":   canCreate,
	})
}

// U03EnvironmentDetail is the environment identity of its pages.
type U03EnvironmentDetail struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// U03EnvironmentUpdate answers POST of the environment settings page.
func U03EnvironmentUpdate(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironment(environment)); err != nil {
		return web.Fail(err)
	}

	var form U03EnvironmentRequest
	if err := u03EnvironmentRequestFor(r, &form, project.ID, environment.ID); err != nil {
		u03FlashToast(r, "error", "The environment could not be updated.")
		return web.Fail(err)
	}

	err := model.Update(r, environment, db.Values{
		"name":        form.Name,
		"description": form.Description,
	})
	if err != nil {
		return web.Fail(fmt.Errorf("update environment %q: %w", environment.UUID, err))
	}

	u03FlashToast(r, "success", "Environment updated.")

	return web.Redirect(u03EnvironmentHref(project.UUID, environment.UUID) + "/edit")
}

// U03EnvironmentDestroy answers POST of the environment delete dialog.
func U03EnvironmentDestroy(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteEnvironment(environment)); err != nil {
		return web.Fail(err)
	}

	empty, err := u03EnvironmentIsEmpty(r, environment.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !empty {
		u03FlashToast(r, "error", fmt.Sprintf("<strong>Environment %s</strong> has defined resources, please delete them first.", u03Escape(environment.Name)))

		return web.Redirect(u03EnvironmentHref(project.UUID, environment.UUID) + "/edit")
	}

	if _, err := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("environment_id", environment.ID).
		WhereEq("type", "environment").
		Delete(r); err != nil {
		return web.Fail(fmt.Errorf("delete the shared variables of environment %q: %w", environment.UUID, err))
	}

	if err := model.Delete(r, environment); err != nil {
		return web.Fail(fmt.Errorf("delete environment %q: %w", environment.UUID, err))
	}

	return web.Redirect(u03ProjectHref(project.UUID))
}

// u03ResourceTables are the tables that hold a resource of an environment.
var u03ResourceTables = []string{
	"applications",
	"services",
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
}

type u03EnvironmentIDRow struct {
	EnvironmentID *int64 `db:"environment_id"`
}

// u03ResourceCounts counts the resources of each environment in one query per
// resource table.
func u03ResourceCounts(ctx context.Context, environmentIDs []int64) (map[int64]int, error) {
	counts := map[int64]int{}
	if len(environmentIDs) == 0 {
		return counts, nil
	}
	for _, table := range u03ResourceTables {
		rows, err := db.Table(table).
			WhereIn("environment_id", environmentIDs).
			WhereNull("deleted_at").
			Select("environment_id").
			Get[u03EnvironmentIDRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("count the %s of the environments: %w", table, err)
		}
		for _, row := range rows {
			if row.EnvironmentID != nil {
				counts[*row.EnvironmentID]++
			}
		}
	}

	return counts, nil
}

func u03ProjectEnvironmentIDs(projects []models.Project) []int64 {
	ids := make([]int64, 0, len(projects))
	for _, project := range projects {
		for _, environment := range project.Environments {
			ids = append(ids, environment.ID)
		}
	}

	return ids
}

func u03ProjectDetail(project *models.Project) U03ProjectDetail {
	return U03ProjectDetail{
		UUID:        project.UUID,
		Name:        project.Name,
		Description: u03String(project.Description),
		CreatedAt:   u03Date(project.CreatedAt),
	}
}

func u03EnvironmentDetail(environment *models.Environment) U03EnvironmentDetail {
	return U03EnvironmentDetail{
		UUID:        environment.UUID,
		Name:        environment.Name,
		Description: u03String(environment.Description),
	}
}

// u03ProjectFromRoute loads the project of the route in the session team. The
// U0-06 middleware already switched the session to the team of the record of a
// GET request.
func u03ProjectFromRoute(r *web.Request) (*models.Project, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, u03RedirectWithoutTeam()
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("project_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}

	return &project, nil
}

// u03EnvironmentFromRoute loads the environment of the route inside the
// project.
func u03EnvironmentFromRoute(r *web.Request) (*models.Project, *models.Environment, *web.Response) {
	project, failure := u03ProjectFromRoute(r)
	if failure != nil {
		return nil, nil, failure
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil, web.Abort(404)
	}
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	return project, &environment, nil
}

func u03AuthorizeProjectUpdate(r *web.Request, project *models.Project) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateProject(project)); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u03CanCreateAnyResource(r *web.Request, project models.Project) (bool, error) {
	environments, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return false, fmt.Errorf("list the environments of project %d: %w", project.ID, err)
	}
	for _, environment := range environments {
		allowed, err := auth.Allows(r.Context(), u03User(r), policies.CreateResourceIn(&environment))
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}

	return false, nil
}

// u03ProjectIsEmpty reports whether the project holds no resource in any of
// its environments, as Project::isEmpty does.
func u03ProjectIsEmpty(ctx context.Context, projectID int64) (bool, error) {
	environments, err := db.Table("environments").WhereEq("project_id", projectID).Pluck[int64](ctx, "id")
	if err != nil {
		return false, fmt.Errorf("list the environments of project %d: %w", projectID, err)
	}

	return u03EnvironmentIDsAreEmpty(ctx, environments)
}

func u03EnvironmentIsEmpty(ctx context.Context, environmentID int64) (bool, error) {
	return u03EnvironmentIDsAreEmpty(ctx, []int64{environmentID})
}

func u03EnvironmentIDsAreEmpty(ctx context.Context, environmentIDs []int64) (bool, error) {
	if len(environmentIDs) == 0 {
		return true, nil
	}
	for _, table := range u03ResourceTables {
		count, err := db.Table(table).WhereIn("environment_id", environmentIDs).WhereNull("deleted_at").Count(ctx)
		if err != nil {
			return false, fmt.Errorf("count the %s of the environments: %w", table, err)
		}
		if count > 0 {
			return false, nil
		}
	}

	return true, nil
}

func u03CreateResourceHref(projectUUID, environmentUUID string) string {
	return u03EnvironmentHref(projectUUID, environmentUUID) + "/new"
}

func u03EnvironmentHref(projectUUID, environmentUUID string) string {
	return u03ProjectHref(projectUUID) + "/environment/" + environmentUUID
}

func u03ProjectHref(projectUUID string) string {
	return "/project/" + projectUUID
}

func u03RedirectWithoutTeam() *web.Response {
	return web.Redirect("/team/select")
}

func u03User(r *web.Request) *models.User {
	return models.CurrentUser(r.Context())
}

func u03String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u03Date(value *time.Time) string {
	if value == nil {
		return "-"
	}

	return value.Format("Jan 2, 2006")
}

func u03Escape(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

	return replacer.Replace(value)
}

func u03FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func sortEnvironments(environments []U03Environment) {
	for i := 1; i < len(environments); i++ {
		for j := i; j > 0 && models.CompareEnvironmentNames(environments[j].Name, environments[j-1].Name) < 0; j-- {
			environments[j], environments[j-1] = environments[j-1], environments[j]
		}
	}
}
