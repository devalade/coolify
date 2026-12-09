package middleware

import (
	"fmt"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

const (
	u007TerminalUnauthenticatedMessage = "Authentication required"
	u007TerminalDeniedMessage          = "Access to terminal functionality is restricted to team administrators"
	u007CreateDeniedMessage            = "You do not have permission to create resources."
	u007UpdateDeniedMessage            = "You do not have permission to update this resource."
	u007ResourceNotFoundMessage        = "Resource not found."
)

// U007PolicySet holds the policy functions the resource gates check. The app
// installs them from bootstrap, because package policies imports this package
// for the API token of a request.
type U007PolicySet struct {
	CreateResourceIn         func(*models.Environment) auth.Ability[models.User]
	CreateResource           func(int64) auth.Ability[models.User]
	UpdateApplication        func(*models.Application) auth.Ability[models.User]
	UpdateDatabase           func(models.Resource) auth.Ability[models.User]
	UpdateService            func(*models.Service) auth.Ability[models.User]
	UpdateServiceApplication func(*models.ServiceApplication) auth.Ability[models.User]
	UpdateServiceDatabase    func(*models.ServiceDatabase) auth.Ability[models.User]
	UpdateServer             func(*models.Server) auth.Ability[models.User]
	UpdateEnvironment        func(*models.Environment) auth.Ability[models.User]
	UpdateProject            func(*models.Project) auth.Ability[models.User]
}

// U007Policies is the policy set of the resource gates. An unset ability
// denies, so a test app without bootstrap fails closed.
var U007Policies U007PolicySet

// U007CanAccessTerminal is CanAccessTerminal: a guest gets 401, and a member
// who is not an admin or owner of the active team gets 403.
type U007CanAccessTerminal struct{}

// Handle checks the role in the team of the request.
func (U007CanAccessTerminal) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: u007TerminalUnauthenticatedMessage})
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: u007TerminalUnauthenticatedMessage})
	}

	teamID, ok, err := u006TeamID(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007TerminalDeniedMessage})
	}

	admin, err := user.IsAdminOfTeam(r, teamID)
	if err != nil {
		return web.Fail(fmt.Errorf("read the role of user %d in team %d: %w", user.ID, teamID, err))
	}
	if !admin {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007TerminalDeniedMessage})
	}

	return next(r)
}

// U007CanCreateResources is CanCreateResources: a resource page needs the
// createAnyResource gate. A route with an environment of another team passes
// through, because the page redirects to the dashboard itself.
type U007CanCreateResources struct{}

// Handle checks write access on the route's environment, or team-wide write
// access when the route names none.
func (U007CanCreateResources) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007CreateDeniedMessage})
	}

	var environment *models.Environment
	if uuid := r.PathValue("environment_uuid"); uuid != "" {
		loaded, err := u007EnvironmentOfRoute(r, user, uuid)
		if err != nil {
			return web.Fail(err)
		}
		if loaded == nil {
			return next(r)
		}
		environment = loaded
	}

	var ability auth.Ability[models.User]
	if environment != nil {
		ability = u007Policy(U007Policies.CreateResourceIn, environment)
	} else {
		teamID, ok, err := u006TeamID(r, user)
		if err != nil {
			return web.Fail(err)
		}
		if !ok {
			return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007CreateDeniedMessage})
		}
		ability = u007Policy(U007Policies.CreateResource, teamID)
	}

	allowed, err := u007Allows(r, ability)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007CreateDeniedMessage})
	}

	return next(r)
}

// U007CanUpdateResource is CanUpdateResource: the route names the resource,
// and a missing one is a 404 while a present one needs the update gate.
type U007CanUpdateResource struct{}

// Handle resolves the first resource parameter the route carries and checks
// its update ability.
func (U007CanUpdateResource) Handle(r *web.Request, next web.Next) *web.Response {
	allowed, found, err := u007UpdateDecision(r)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return web.Fail(&web.Error{Status: http.StatusNotFound, Message: u007ResourceNotFoundMessage})
	}
	if !allowed {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: u007UpdateDeniedMessage})
	}

	return next(r)
}

// u007UpdateDecision follows ROUTE_RESOURCE_MODELS of the PHP middleware.
func u007UpdateDecision(r *web.Request) (bool, bool, error) {
	if uuid := r.PathValue("application_uuid"); uuid != "" {
		application, err := u007FindByUUID[models.Application](r, uuid)
		if application == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateApplication, application))

		return allowed, true, err
	}

	if uuid := r.PathValue("database_uuid"); uuid != "" {
		return u007UpdateDatabase(r, uuid)
	}

	if uuid := r.PathValue("stack_service_uuid"); uuid != "" {
		application, err := u007FindByUUID[models.ServiceApplication](r, uuid)
		if err != nil {
			return false, false, err
		}
		if application != nil {
			allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateServiceApplication, application))

			return allowed, true, err
		}

		database, err := u007FindByUUID[models.ServiceDatabase](r, uuid)
		if database == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateServiceDatabase, database))

		return allowed, true, err
	}

	if uuid := r.PathValue("service_uuid"); uuid != "" {
		service, err := u007FindByUUID[models.Service](r, uuid)
		if service == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateService, service))

		return allowed, true, err
	}

	if uuid := r.PathValue("server_uuid"); uuid != "" {
		server, err := u007FindByUUID[models.Server](r, uuid)
		if server == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateServer, server))

		return allowed, true, err
	}

	if uuid := r.PathValue("environment_uuid"); uuid != "" {
		environment, err := u007FindByUUID[models.Environment](r, uuid)
		if environment == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateEnvironment, environment))

		return allowed, true, err
	}

	if uuid := r.PathValue("project_uuid"); uuid != "" {
		project, err := u007FindByUUID[models.Project](r, uuid)
		if project == nil || err != nil {
			return false, false, err
		}
		allowed, err := u007Allows(r, u007Policy(U007Policies.UpdateProject, project))

		return allowed, true, err
	}

	return false, false, nil
}

// u007UpdateDatabase tries every standalone database table, in the order the
// PHP middleware lists the models.
func u007UpdateDatabase(r *web.Request, uuid string) (bool, bool, error) {
	postgresql, err := u007FindByUUID[models.StandalonePostgresql](r, uuid)
	if err != nil {
		return false, false, err
	}
	if postgresql != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, postgresql))

		return allowed, true, err
	}

	mysql, err := u007FindByUUID[models.StandaloneMysql](r, uuid)
	if err != nil {
		return false, false, err
	}
	if mysql != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, mysql))

		return allowed, true, err
	}

	mariadb, err := u007FindByUUID[models.StandaloneMariadb](r, uuid)
	if err != nil {
		return false, false, err
	}
	if mariadb != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, mariadb))

		return allowed, true, err
	}

	redis, err := u007FindByUUID[models.StandaloneRedis](r, uuid)
	if err != nil {
		return false, false, err
	}
	if redis != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, redis))

		return allowed, true, err
	}

	keydb, err := u007FindByUUID[models.StandaloneKeydb](r, uuid)
	if err != nil {
		return false, false, err
	}
	if keydb != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, keydb))

		return allowed, true, err
	}

	dragonfly, err := u007FindByUUID[models.StandaloneDragonfly](r, uuid)
	if err != nil {
		return false, false, err
	}
	if dragonfly != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, dragonfly))

		return allowed, true, err
	}

	clickhouse, err := u007FindByUUID[models.StandaloneClickhouse](r, uuid)
	if err != nil {
		return false, false, err
	}
	if clickhouse != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, clickhouse))

		return allowed, true, err
	}

	mongodb, err := u007FindByUUID[models.StandaloneMongodb](r, uuid)
	if err != nil {
		return false, false, err
	}
	if mongodb != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, mongodb))

		return allowed, true, err
	}

	sqlite, err := u007FindByUUID[models.StandaloneSqlite](r, uuid)
	if err != nil {
		return false, false, err
	}
	if sqlite != nil {
		allowed, err := u007Allows(r, u007Policy[models.Resource](U007Policies.UpdateDatabase, sqlite))

		return allowed, true, err
	}

	return false, false, nil
}

// u007EnvironmentOfRoute loads the environment the route names only when its
// project is the route's project and belongs to the user's active team.
func u007EnvironmentOfRoute(r *web.Request, user *models.User, uuid string) (*models.Environment, error) {
	environment, err := u007FindByUUID[models.Environment](r, uuid)
	if environment == nil || err != nil {
		return nil, err
	}

	projectUUID := r.PathValue("project_uuid")
	if projectUUID == "" {
		return nil, nil
	}

	teamID, ok, err := u006TeamID(r, user)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}

	project, err := u007FindByUUID[models.Project](r, projectUUID)
	if project == nil || err != nil {
		return nil, err
	}
	if project.TeamID != teamID || project.ID != environment.ProjectID {
		return nil, nil
	}

	return environment, nil
}

// u007FindByUUID loads the row with this uuid, or nil when there is none.
func u007FindByUUID[T any](r *web.Request, uuid string) (*T, error) {
	row, err := model.Query[T]().WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load %T with uuid %q: %w", row, uuid, err)
	}

	return &row, nil
}

// u007Policy builds the ability of an installed policy, or nil when the app
// installed none, so a test app without bootstrap fails closed.
func u007Policy[T any](policy func(T) auth.Ability[models.User], argument T) auth.Ability[models.User] {
	if policy == nil {
		return nil
	}

	return policy(argument)
}

// u007Allows checks an ability, denying when the app installed none.
func u007Allows(r *web.Request, ability auth.Ability[models.User]) (bool, error) {
	if ability == nil {
		return false, nil
	}

	return auth.Can(r, ability)
}
