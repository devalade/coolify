package servers

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/docker"
	"app/models"
)

// U15's Docker registry screens: the registries of one server
// (App\Livewire\Server\Registries and DockerRegistries\ServerRegistries) and
// the overview of every server of the team (App\Livewire\Server\DockerRegistries).

// U15RegistryProvider is one choice of the login form.
type U15RegistryProvider struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Registry    string `json:"registry"`
	Username    string `json:"username"`
	Placeholder string `json:"placeholder"`
	Hint        string `json:"hint"`
}

// u15RegistryProviders is App\Livewire\Server\DockerRegistries\Login::PROVIDERS.
var u15RegistryProviders = []U15RegistryProvider{
	{Value: "dockerhub", Label: "Docker Hub", Registry: "docker.io", Placeholder: "docker.io", Hint: "Use your Docker Hub username and a personal access token."},
	{Value: "ghcr", Label: "GitHub Container Registry", Registry: "ghcr.io", Placeholder: "ghcr.io", Hint: "Use your GitHub username and a personal access token (classic) with the read:packages scope."},
	{Value: "gitlab", Label: "GitLab Container Registry", Registry: "registry.gitlab.com", Placeholder: "registry.gitlab.com", Hint: "Use a deploy token or a personal access token with the read_registry scope."},
	{Value: "google", Label: "Google Artifact Registry", Registry: "", Username: "_json_key", Placeholder: "europe-west1-docker.pkg.dev", Hint: "Paste the JSON key of a service account with the Artifact Registry Reader role."},
	{Value: "azure", Label: "Azure Container Registry", Registry: "", Placeholder: "myregistry.azurecr.io", Hint: "Use a service principal ID and secret, or a repository-scoped token."},
	{Value: "aws", Label: "AWS ECR", Registry: "", Username: "AWS", Placeholder: "123456789012.dkr.ecr.eu-west-1.amazonaws.com", Hint: "Paste the output of aws ecr get-login-password. This token expires after 12 hours."},
	{Value: "custom", Label: "Other", Registry: "", Placeholder: "registry.example.com", Hint: ""},
}

// u15ProviderHosts are the host patterns of the providers with a per-region
// host, as Login::PROVIDERS keeps them.
var u15ProviderHosts = map[string]*regexp.Regexp{
	"google": regexp.MustCompile(`(^|\.)gcr\.io$|-docker\.pkg\.dev$`),
	"azure":  regexp.MustCompile(`\.azurecr\.(io|cn|us)$`),
	"aws":    regexp.MustCompile(`^[0-9]{12}\.dkr\.ecr(-fips)?\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$`),
}

// u15Provider returns the preset of a provider value.
func u15Provider(value string) (U15RegistryProvider, bool) {
	for _, provider := range u15RegistryProviders {
		if provider.Value == value {
			return provider, true
		}
	}

	return U15RegistryProvider{}, false
}

// U15RegistriesProps is the registry page of one server.
type U15RegistriesProps struct {
	Server     U13ServerSummary      `json:"server"`
	Rows       []a04RegistryRow      `json:"registries"`
	Error      string                `json:"error"`
	Providers  []U15RegistryProvider `json:"providers"`
	CanManage  bool                  `json:"canManage"`
	Functional bool                  `json:"functional"`
}

// U15RegistriesPage answers GET /server/{server_uuid}/registries.
func U15RegistriesPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	rows, message, err := u15RegistryRowsOf(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Registries", inertia.Props{
		"server":     u13Summary(server),
		"registries": rows,
		"error":      message,
		"providers":  u15RegistryProviders,
		"canManage":  true,
		"functional": server.IsFunctional(),
	})
}

// u15RegistryRowsOf reads the logins of a server over SSH.
func u15RegistryRowsOf(r *web.Request, server *models.Server) ([]a04RegistryRow, string, error) {
	loggedIn := map[string]docker.RegistryLogin{}
	message := ""
	if !server.IsFunctional() {
		message = "The server is not reachable. Validate the server to read its registry logins."
	} else {
		logins, err := a04RegistryLogins(r.Context(), server)
		if err != nil {
			message = "Could not read the Docker configuration on this server."
		} else {
			loggedIn = logins
		}
	}
	rows, err := a04RegistryRows(r.Context(), server, loggedIn)
	if err != nil {
		return nil, "", err
	}

	return rows, message, nil
}

// U15RegistryLoginRequest is the login form of one server.
type U15RegistryLoginRequest struct {
	Provider string `json:"provider"`
	Registry string `json:"registry"`
	Username string `json:"username"`
	Password string `json:"password"`
	Edit     bool   `json:"edit"`
}

func (f *U15RegistryLoginRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Provider, rule.Required, rule.In("dockerhub", "ghcr", "gitlab", "google", "azure", "aws", "custom")),
		rule.Field(&f.Username, rule.Required),
		rule.Field(&f.Password, rule.Required),
	)
}

// U15RegistryLogin answers POST /server/{server_uuid}/registries/login.
func U15RegistryLogin(r *web.Request) *web.Response {
	form, err := r.Validate[U15RegistryLoginRequest]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}

	registry, invalid := u15RegistryFromForm(form, false)
	if invalid != nil {
		return invalid
	}
	if invalid := u15ValidRegistryCredentials(registry, form.Username, form.Password, form.Provider, form.Edit); invalid != nil {
		return invalid
	}
	if !server.IsFunctional() {
		return web.Invalid("registry", "The server is not reachable. Validate the server first.")
	}

	action := "login"
	if form.Edit {
		action = "login_updated"
	}
	if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryLoginCommand(registry, form.Username, form.Password)); err != nil {
		u15AuditRegistry(r, server, action, registry, false)
		return web.Invalid("registry", "Login failed: "+a04RedactRegistryError(err.Error(), form.Password))
	}
	u15AuditRegistry(r, server, action, registry, true)
	if form.Edit {
		u13FlashToast(r, "success", "Updated the login for "+registry+".")
	} else {
		u13FlashToast(r, "success", "Logged in to "+registry+".")
	}

	return web.Back()
}

// u15RegistryFromForm normalizes the registry of the form and applies the host
// rule of a provider with a per-region host.
func u15RegistryFromForm(form U15RegistryLoginRequest, keepRegistry bool) (string, *web.Response) {
	registry := strings.TrimSpace(form.Registry)
	if preset, ok := u15Provider(form.Provider); ok && !keepRegistry && preset.Registry != "" {
		registry = preset.Registry
	}
	registry = docker.NormalizeRegistry(registry)
	if registry == "" {
		return "", web.Invalid("registry", "Enter a registry host, for example ghcr.io or registry.example.com:5000.")
	}
	if len(registry) > 255 || !regexp.MustCompile(docker.RegistryPattern).MatchString(registry) {
		return "", web.Invalid("registry", "Enter a registry host, for example ghcr.io or registry.example.com:5000.")
	}
	if pattern, ok := u15ProviderHosts[form.Provider]; ok && !keepRegistry && !pattern.MatchString(registry) {
		preset, _ := u15Provider(form.Provider)
		return "", web.Invalid("registry", fmt.Sprintf("Enter a valid %s host, for example %s. Choose Other for a different registry.", preset.Label, preset.Placeholder))
	}

	return registry, nil
}

// u15ValidRegistryCredentials applies the remaining rules of the login form.
func u15ValidRegistryCredentials(registry, username, password, provider string, edit bool) *web.Response {
	if username == "" {
		return web.Invalid("username", "This field is required.")
	}
	if len(username) > 255 {
		return web.Invalid("username", "The username must not be longer than 255 characters.")
	}
	if strings.ContainsAny(username, " \t\r\n\v\f") {
		return web.Invalid("username", "The username must not contain spaces.")
	}
	if password == "" {
		return web.Invalid("password", "This field is required.")
	}
	if len(password) > 20000 {
		return web.Invalid("password", "The password must not be longer than 20000 characters.")
	}
	_ = registry
	_ = provider
	_ = edit

	return nil
}

// U15RegistryActionRequest names one registry of the server.
type U15RegistryActionRequest struct {
	Registry string `json:"registry"`
}

// U15RegistryTest answers POST /server/{server_uuid}/registries/test.
func U15RegistryTest(r *web.Request) *web.Response {
	form, err := r.Validate[U15RegistryActionRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, registry, failure := u15RegistryTarget(r, form.Registry)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	if !server.IsFunctional() {
		return web.Invalid("registry", "The server is not reachable. Validate the server first.")
	}
	if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryCheckLoginCommand(registry)); err != nil {
		return web.Invalid("registry", "The login for "+registry+" does not work: "+err.Error())
	}
	u13FlashToast(r, "success", "The login for "+registry+" works.")

	return web.Back()
}

// U15RegistryLogout answers POST /server/{server_uuid}/registries/logout.
func U15RegistryLogout(r *web.Request) *web.Response {
	form, err := r.Validate[U15RegistryActionRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, registry, failure := u15RegistryTarget(r, form.Registry)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryLogoutCommand(registry)); err != nil {
		return web.Invalid("registry", "Logout failed: "+err.Error())
	}
	u15AuditRegistry(r, server, "logout", registry, true)
	u13FlashToast(r, "success", "Deleted the login for "+registry+".")

	return web.Back()
}

// u15RegistryTarget loads the server of a registry action and normalizes the
// registry.
func u15RegistryTarget(r *web.Request, raw string) (*models.Server, string, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, "", web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return nil, "", failure
	}
	registry := docker.NormalizeRegistry(raw)
	if len(registry) > 255 || !regexp.MustCompile(docker.RegistryPattern).MatchString(registry) {
		return nil, "", web.Invalid("registry", "The registry name is not valid.")
	}

	return server, registry, nil
}

// u15AuditRegistry records a registry login, check, or logout of the UI.
func u15AuditRegistry(r *web.Request, server *models.Server, action, registry string, succeeded bool) {
	level := "info"
	outcome := "success"
	if !succeeded {
		level = "warning"
		outcome = "failed"
	}
	if index := strings.Index(registry, "@"); index >= 0 {
		registry = registry[index+1:]
	}
	u15Audit(r, server, "ui.server.registry_"+action, map[string]any{
		"registry": registry,
		"outcome":  outcome,
	}, level)
}

// U15RegistryOverviewServer is one card of the overview page.
type U15RegistryOverviewServer struct {
	UUID       string           `json:"uuid"`
	Name       string           `json:"name"`
	Registries []a04RegistryRow `json:"registries"`
	Error      string           `json:"error"`
}

// U15RegistriesOverviewProps is the Docker registries page of the team.
type U15RegistriesOverviewProps struct {
	Servers   []U15RegistryOverviewServer `json:"servers"`
	Providers []U15RegistryProvider       `json:"providers"`
}

// U15RegistriesOverview answers GET /registries, which needs an instance admin
// as the PHP component does.
func U15RegistriesOverview(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	user := models.CurrentUser(r.Context())
	admin := false
	if user != nil {
		value, err := user.IsInstanceAdmin(r)
		if err != nil {
			return web.Fail(err)
		}
		admin = value
	}
	if !admin {
		return web.Abort(http.StatusForbidden)
	}

	servers, err := u13Servers(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	cards := make([]U15RegistryOverviewServer, 0, len(servers))
	for index := range servers {
		server := &servers[index]
		canManage, err := u15CanManage(r, server)
		if err != nil {
			return web.Fail(err)
		}
		if !canManage {
			continue
		}
		rows, message, err := u15RegistryRowsOf(r, server)
		if err != nil {
			return web.Fail(err)
		}
		cards = append(cards, U15RegistryOverviewServer{
			UUID: server.UUID, Name: server.Name, Registries: rows, Error: message,
		})
	}

	return inertia.Render("Server/RegistryOverview", inertia.Props{
		"servers":   cards,
		"providers": u15RegistryProviders,
	})
}

// U15MultiRegistryLoginRequest is the login form of the overview page.
type U15MultiRegistryLoginRequest struct {
	Servers  []string `json:"servers"`
	Provider string   `json:"provider"`
	Registry string   `json:"registry"`
	Username string   `json:"username"`
	Password string   `json:"password"`
}

func (f *U15MultiRegistryLoginRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Servers, rule.Required),
		rule.Field(&f.Provider, rule.Required, rule.In("dockerhub", "ghcr", "gitlab", "google", "azure", "aws", "custom")),
		rule.Field(&f.Username, rule.Required),
		rule.Field(&f.Password, rule.Required),
	)
}

// U15MultiRegistryLogin answers POST /registries/login and logs in to every
// chosen server.
func U15MultiRegistryLogin(r *web.Request) *web.Response {
	form, err := r.Validate[U15MultiRegistryLoginRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if len(form.Servers) == 0 {
		return web.Invalid("servers", "Choose at least one server.")
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	registry, invalid := u15RegistryFromForm(U15RegistryLoginRequest{
		Provider: form.Provider, Registry: form.Registry, Username: form.Username, Password: form.Password,
	}, false)
	if invalid != nil {
		return invalid
	}
	if invalid := u15ValidRegistryCredentials(registry, form.Username, form.Password, form.Provider, false); invalid != nil {
		return invalid
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereIn("uuid", form.Servers).
		WhereNull("deleted_at").
		With("settings", "private_key").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the chosen servers: %w", err))
	}
	if len(servers) != len(u15UniqueStrings(form.Servers)) {
		return web.Abort(http.StatusForbidden)
	}

	failures := map[string]string{}
	for index := range servers {
		server := &servers[index]
		if failure := u15RequireUpdate(r, server); failure != nil {
			return failure
		}
		if err := a04RunRegistryCommand(r.Context(), server, docker.RegistryLoginCommand(registry, form.Username, form.Password)); err != nil {
			u15AuditRegistry(r, server, "login", registry, false)
			failures[server.Name] = a04RedactRegistryError(err.Error(), form.Password)
			continue
		}
		u15AuditRegistry(r, server, "login", registry, true)
	}

	if len(failures) > 0 {
		parts := make([]string, 0, len(failures))
		for name, message := range failures {
			if len(servers) > 1 {
				parts = append(parts, name+": "+message)
			} else {
				parts = append(parts, message)
			}
		}
		message := "Login failed."
		if len(failures) < len(servers) {
			message = "Login failed on some servers."
		}
		return web.Invalid("registry", message+" "+strings.Join(parts, " "))
	}
	u13FlashToast(r, "success", "Logged in to "+registry+".")

	return web.RedirectRoute("registries.index")
}
