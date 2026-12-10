package boarding

import (
	"context"
	"fmt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u02CurrentTeam is the team of the session, for a user who may run the
// wizard. A member of that team is sent to the dashboard, as mount() does.
func u02CurrentTeam(r *web.Request) (int64, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return 0, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.Redirect("/")
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return 0, web.Fail(fmt.Errorf("read the role of user %d in team %d: %w", user.ID, teamID, err))
	}
	if role.IsMember() {
		return 0, web.Redirect("/")
	}

	return teamID, nil
}

// U02Explanation answers the Continue button of the welcome and overview
// steps: a cloud instance connects a remote server, a self-hosted one picks a
// server type.
func U02Explanation(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	if u02IsCloud() {
		return u02SelectRemote(r, teamID)
	}

	return u02Redirect(u02State{Step: u02SelectServerType})
}

type u02ServerTypeRequest struct {
	Type string `json:"type"`
}

func (f *u02ServerTypeRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Type, rule.Required, rule.In("localhost", "remote")),
	)
}

// U02ServerType answers the server type cards.
func U02ServerType(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ServerTypeRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if form.Type == "remote" {
		return u02SelectRemote(r, teamID)
	}

	server, err := u02LocalhostServer(r)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		u02FlashError(r, "Localhost server is not found. Something went wrong during installation. Please try to reinstall or contact support.")

		return u02Redirect(u02State{Step: u02SelectServerType})
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return u02Refusal(err)
	}

	return u02Validate(r, server)
}

// u02SelectRemote moves to the SSH key step and selects the first key, as
// setServerType('remote') does.
func u02SelectRemote(r *web.Request, teamID int64) *web.Response {
	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("is_git_related", false).
		Where("id", "!=", 0).
		OrderBy("name").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the private keys of team %d: %w", teamID, err))
	}

	state := u02State{Step: u02PrivateKey, ServerType: "remote"}
	if len(keys) > 0 {
		state.Key = keys[0].ID
	}

	return u02Redirect(state)
}

// U02Skip turns the wizard off for the team and opens the dashboard.
func U02Skip(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}

	if err := u02FinishBoarding(r, teamID); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}

// U02Restart returns to the first step, as restartBoarding() does.
func U02Restart(r *web.Request) *web.Response {
	return web.Redirect("/onboarding")
}

// u02FinishBoarding clears show_boarding and refreshes the session team, as
// skipBoarding() and refreshSession() do.
func u02FinishBoarding(r *web.Request, teamID int64) error {
	team, err := teamscope.U006Team(r.Context(), teamID)
	if err != nil {
		return err
	}
	if team.ShowBoarding {
		if err := models.F14Update(r, team, db.Values{"show_boarding": false}); err != nil {
			return fmt.Errorf("stop the onboarding of team %d: %w", teamID, err)
		}
	}

	return teamscope.U006Remember(r, models.CurrentUser(r.Context()), team)
}

type u02PrivateKeyTypeRequest struct {
	PrivateKeyType string `json:"privateKeyType"`
}

func (f *u02PrivateKeyTypeRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.PrivateKeyType, rule.Required, rule.In("own", "create")),
	)
}

// U02PrivateKeyType answers the two SSH key cards. "create" generates the pair
// when the page renders, as setPrivateKey('create') does.
func U02PrivateKeyType(r *web.Request) *web.Response {
	_, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02PrivateKeyTypeRequest]()
	if err != nil {
		return web.Fail(err)
	}

	return u02Redirect(u02State{Step: u02CreatePrivateKey, ServerType: "remote", PrivateKeyType: form.PrivateKeyType})
}

type u02PrivateKeyRequest struct {
	PrivateKeyName        string  `json:"privateKeyName"`
	PrivateKeyDescription *string `json:"privateKeyDescription"`
	PrivateKey            string  `json:"privateKey"`
}

func (f *u02PrivateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.PrivateKeyName, rule.Required, rule.Max(255)),
		rule.Field(&f.PrivateKeyDescription, rule.Max(255)),
		rule.Field(&f.PrivateKey, rule.Required),
	)
}

// U02PrivateKeyStore saves the key of the SSH key form and moves to the
// server configuration.
func U02PrivateKeyStore(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02PrivateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if err := u02AuthorizeCreate(r, policies.CreatePrivateKey(teamID)); err != nil {
		return u02Refusal(err)
	}

	key := models.PrivateKey{
		TeamID:      teamID,
		Name:        form.PrivateKeyName,
		Description: form.PrivateKeyDescription,
		PrivateKey:  &crypt.Encrypted[string]{Value: form.PrivateKey},
	}
	if err := model.Create(r, &key); err != nil {
		return web.Invalid("privateKey", "Failed to save private key: "+err.Error())
	}

	return u02Redirect(u02State{Step: u02CreateServer, ServerType: "remote", Key: key.ID})
}

type u02PrivateKeySelectRequest struct {
	SelectedExistingPrivateKey int64 `json:"selectedExistingPrivateKey"`
}

func (f *u02PrivateKeySelectRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SelectedExistingPrivateKey, rule.Required, rule.Min(0)),
	)
}

// U02PrivateKeySelect uses an existing key.
func U02PrivateKeySelect(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02PrivateKeySelectRequest]()
	if err != nil {
		return web.Fail(err)
	}

	key, err := u02TeamPrivateKey(r, teamID, form.SelectedExistingPrivateKey)
	if err != nil {
		return web.Fail(err)
	}
	if key == nil {
		u02FlashError(r, "Please select a private key.")

		return u02Redirect(u02State{Step: u02PrivateKey, ServerType: "remote"})
	}
	if err := u02AuthorizePrivateKey(r, key); err != nil {
		return u02Refusal(err)
	}

	return u02Redirect(u02State{Step: u02CreateServer, ServerType: "remote", Key: key.ID})
}

type u02ProjectSelectRequest struct {
	SelectedProject int64 `json:"selectedProject"`
	Server          int64 `json:"server"`
}

func (f *u02ProjectSelectRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SelectedProject, rule.Required, rule.Min(0)),
	)
}

type u02ProjectStepRequest struct {
	Server int64 `json:"server"`
}

func (f *u02ProjectStepRequest) Rules() validation.Rules {
	return validation.For(f)
}

// U02ProjectCreate creates "My first project" with its environment and moves
// to the last step.
func U02ProjectCreate(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ProjectStepRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if err := u02AuthorizeCreate(r, policies.CreateProject(teamID)); err != nil {
		return u02Refusal(err)
	}

	var project models.Project
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		project = models.Project{TeamID: teamID, Name: "My first project"}
		if err := model.Create(ctx, &project); err != nil {
			return err
		}
		if err := model.Create(ctx, &models.ProjectSetting{ProjectID: project.ID}); err != nil {
			return err
		}

		return model.Create(ctx, &models.Environment{ProjectID: project.ID, Name: "production"})
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create the first project of team %d: %w", teamID, err))
	}

	return u02Redirect(u02State{Step: u02CreateResource, Project: project.ID, Server: form.Server})
}

// U02ProjectSelect uses a project that already exists.
func U02ProjectSelect(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ProjectSelectRequest]()
	if err != nil {
		return web.Fail(err)
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("id", form.SelectedProject).
		First(r)
	if db.IsNotFound(err) {
		u02FlashError(r, "Project not found.")

		return u02Redirect(u02State{Step: u02CreateProject})
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load project %d of team %d: %w", form.SelectedProject, teamID, err))
	}

	return u02Redirect(u02State{Step: u02CreateResource, Project: project.ID, Server: form.Server})
}

type u02ResourceRequest struct {
	Server  int64 `json:"server"`
	Project int64 `json:"project"`
}

func (f *u02ResourceRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Project, rule.Required, rule.Min(1)),
	)
}

// U02Resource finishes the wizard and opens the new resource page of the
// project, as showNewResource() does.
func U02Resource(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ResourceRequest]()
	if err != nil {
		return web.Fail(err)
	}

	server, err := u02TeamServer(r, teamID, form.Server)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.Redirect("/onboarding")
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return u02Refusal(err)
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("id", form.Project).
		With("environments").
		First(r)
	if db.IsNotFound(err) {
		return web.Redirect("/onboarding")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load project %d of team %d: %w", form.Project, teamID, err))
	}
	allowed, err := policies.NewResolver(r.Context()).CanOpenProject(r.Context(), models.CurrentUser(r.Context()), &project)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}
	if len(project.Environments) == 0 {
		return web.Redirect("/onboarding")
	}
	if err := u02FinishBoarding(r, teamID); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/project/" + project.UUID + "/environment/" + project.Environments[0].UUID +
		"/new?server=" + fmt.Sprintf("%d", server.ID))
}
