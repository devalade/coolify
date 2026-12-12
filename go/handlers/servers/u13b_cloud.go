package servers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.yaml.in/yaml/v3"

	"app/internal/audit"
	"app/internal/cloud"
	"app/internal/teamscope"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U13b's screens are the cloud provisioning pages of App\Livewire\Server\New:
// ByHetzner and ByDigitalOcean, and U-13c adds ByVultr and ByHostinger. They share the token picker, the SSH key, the
// cloud-init script and the image scanning choice, and each provider adds its
// own catalog and create call.

// u13bProvider is one provider the new server page can provision from.
type u13bProvider struct {
	// Type is the {type} of /servers/new/{type}.
	Type string
	// Provider is the value of cloud_provider_tokens.provider.
	Provider string
	Label    string
	// Description is the line of the provider card on the chooser.
	Description string
	AccountURL  string
	AccountText string
}

var u13bProviders = []u13bProvider{
	{
		Type:        "hetzner",
		Provider:    "hetzner",
		Label:       "Hetzner",
		Description: "Provision from Hetzner Cloud.",
		AccountURL:  "https://coolify.io/hetzner",
		AccountText: "affiliate link",
	},
	{
		Type:        "vultr",
		Provider:    "vultr",
		Label:       "Vultr",
		Description: "Provision from Vultr Cloud.",
		AccountURL:  "https://coolify.io/vultr",
		AccountText: "affiliate link",
	},
	{
		Type:        "digital-ocean",
		Provider:    "digitalocean",
		Label:       "DigitalOcean",
		Description: "Provision a new Droplet.",
		AccountURL:  "https://coolify.io/digitalocean",
		AccountText: "referral link",
	},
	{
		Type:        "hostinger",
		Provider:    "hostinger",
		Label:       "Hostinger",
		Description: "Purchase and provision a new VPS.",
		AccountURL:  "https://www.hostinger.com/vps/coolify-hosting?ref=coolify.io",
		AccountText: "affiliate link",
	},
}

func u13bProviderByType(kind string) (u13bProvider, bool) {
	for _, provider := range u13bProviders {
		if provider.Type == kind {
			return provider, true
		}
	}

	return u13bProvider{}, false
}

// U13bProviderCard is a provider of the chooser.
type U13bProviderCard struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// U13bProviderInfo is the provider of a provisioning page.
type U13bProviderInfo struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	AccountURL  string `json:"accountUrl"`
	AccountText string `json:"accountText"`
}

// U13bToken is a token of the picker. The secret never leaves the server.
type U13bToken struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// U13bScript is a saved cloud-init script of the team.
type U13bScript struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Script string `json:"script"`
}

// U13bOption is a choice with a label, such as a location or an SSH key of the
// provider account.
type U13bOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// u13bProviderClient is the HTTP client of the provider calls. A test replaces
// it so the provider answers from fixtures; production leaves it nil so each
// service builds its own.
var u13bProviderClient *cloud.Client

// U13bUseProviderClient makes the provisioning pages call the provider through
// client. Passing nil restores the production clients.
func U13bUseProviderClient(client *cloud.Client) {
	u13bProviderClient = client
}

func u13bHetzner(token string) *cloud.Hetzner {
	hetzner := cloud.NewHetzner(token)
	if u13bProviderClient != nil {
		hetzner.Client = u13bProviderClient
	}

	return hetzner
}

func u13bDigitalOcean(token string) *cloud.DigitalOcean {
	digitalOcean := cloud.NewDigitalOcean(token)
	if u13bProviderClient != nil {
		digitalOcean.Client = u13bProviderClient
	}

	return digitalOcean
}

func u13bVultr(token string) *cloud.Vultr {
	vultr := cloud.NewVultr(token)
	if u13bProviderClient != nil {
		vultr.Client = u13bProviderClient
	}

	return vultr
}

func u13bHostinger(token string) *cloud.Hostinger {
	hostinger := cloud.NewHostinger(token)
	if u13bProviderClient != nil {
		hostinger.Client = u13bProviderClient
	}

	return hostinger
}

// u13bChooserCards lists the providers of the "Provision a server" section of
// the chooser, which the PHP page shows to a user who may list cloud tokens.
func u13bChooserCards(r *web.Request, teamID int64) ([]U13bProviderCard, error) {
	allowed, err := auth.Can(r.Context(), policies.ViewAnyCloudProviderToken(teamID))
	if err != nil {
		return nil, err
	}
	cards := make([]U13bProviderCard, 0, len(u13bProviders))
	if !allowed {
		return cards, nil
	}
	for _, provider := range u13bProviders {
		cards = append(cards, U13bProviderCard{Type: provider.Type, Label: provider.Label, Description: provider.Description})
	}

	return cards, nil
}

// u13bTokens lists the tokens of the team for one provider.
func u13bTokens(r *web.Request, teamID int64, provider u13bProvider) ([]models.CloudProviderToken, error) {
	tokens, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		WhereEq("provider", provider.Provider).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the %s tokens of team %d: %w", provider.Provider, teamID, err)
	}

	return tokens, nil
}

func u13bTokenViews(tokens []models.CloudProviderToken, provider u13bProvider) []U13bToken {
	views := make([]U13bToken, 0, len(tokens))
	for index := range tokens {
		token := &tokens[index]
		name := u13String(token.Name)
		if name == "" {
			name = provider.Label + " token"
		}
		description := u13String(token.Description)
		if description == "" {
			description = "Use this token to provision the server."
		}
		views = append(views, U13bToken{UUID: token.UUID, Name: name, Description: description})
	}

	return views
}

// u13bSavedScripts lists the cloud-init scripts of the team.
func u13bSavedScripts(r *web.Request, teamID int64) ([]U13bScript, error) {
	scripts, err := model.Query[models.CloudInitScript]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the cloud-init scripts of team %d: %w", teamID, err)
	}
	views := make([]U13bScript, 0, len(scripts))
	for index := range scripts {
		views = append(views, U13bScript{ID: scripts[index].ID, Name: scripts[index].Name, Script: scripts[index].Script.Value})
	}

	return views, nil
}

// u13bKeyOptions lists the SSH keys that a provisioned server can use. The
// instance key (id 0) never goes to a provider.
func u13bKeyOptions(r *web.Request, teamID int64) ([]U13bPrivateKeyOption, error) {
	options, err := u13PrivateKeyOptions(r, teamID, 0)
	if err != nil {
		return nil, err
	}
	kept := make([]U13bPrivateKeyOption, 0, len(options))
	for _, option := range options {
		if option.ID != 0 {
			kept = append(kept, option)
		}
	}

	return kept, nil
}

// U13bPrivateKeyOption is the key option of the pickers.
type U13bPrivateKeyOption = U13PrivateKeyOption

// u13bCloudPage answers GET /servers/new/{type} and
// GET /servers/new/{type}/{token_uuid} for a cloud provider: the token picker,
// or, with a token, the order form whose catalog loads after the page renders.
func u13bCloudPage(r *web.Request, teamID int64, provider u13bProvider) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ViewAnyCloudProviderToken(teamID)); err != nil {
		return web.Fail(err)
	}
	team, err := u13Team(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	tokens, err := u13bTokens(r, teamID, provider)
	if err != nil {
		return web.Fail(err)
	}

	var selected *models.CloudProviderToken
	if uuid := r.PathValue("token_uuid"); uuid != "" {
		for index := range tokens {
			if tokens[index].UUID == uuid {
				selected = &tokens[index]
			}
		}
	}

	keys, err := u13bKeyOptions(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	canCreateKey, err := u13IsTeamAdmin(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	scripts, err := u13bSavedScripts(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	selectedKeyID := int64(0)
	if len(keys) > 0 {
		selectedKeyID = keys[0].ID
	}
	if pulled, ok := r.Session().Pull[int64](u13SelectedKeySessionKey); ok && pulled > 0 {
		for _, key := range keys {
			if key.ID == pulled {
				selectedKeyID = pulled
			}
		}
	}

	props := inertia.Props{
		"provider": U13bProviderInfo{
			Type:        provider.Type,
			Label:       provider.Label,
			AccountURL:  provider.AccountURL,
			AccountText: provider.AccountText,
		},
		"tokens":         u13bTokenViews(tokens, provider),
		"token":          nil,
		"limitReached":   !a03SelfHosted() && u13ServerLimitReached(r, teamID),
		"privateKeys":    keys,
		"selectedKeyId":  selectedKeyID,
		"canCreateKey":   canCreateKey,
		"scripts":        scripts,
		"defaultName":    "server-" + strings.ToLower(str.Random(6)),
		"scanImages":     team.ScanImagesOnNewServers,
		"fromOnboarding": fromOnboarding(r),
	}

	if selected != nil {
		token := selected
		props["token"] = u13bTokenViews([]models.CloudProviderToken{*token}, provider)[0]
		switch provider.Type {
		case "hetzner":
			secret := token.Token.Value
			props["catalog"] = inertia.Defer(func(ctx context.Context) (U13bHetznerCatalog, error) {
				return u13bLoadHetznerCatalog(ctx, secret), nil
			})
		case "digital-ocean":
			secret := token.Token.Value
			props["catalog"] = inertia.Defer(func(ctx context.Context) (U13bDigitalOceanCatalog, error) {
				return u13bLoadDigitalOceanCatalog(ctx, secret), nil
			})
		case "vultr":
			secret := token.Token.Value
			props["catalog"] = inertia.Defer(func(ctx context.Context) (U13cVultrCatalog, error) {
				return u13cLoadVultrCatalog(ctx, secret), nil
			})
		case "hostinger":
			secret := token.Token.Value
			props["catalog"] = inertia.Defer(func(ctx context.Context) (U13cHostingerCatalog, error) {
				return u13cLoadHostingerCatalog(ctx, secret), nil
			})
		}
	}

	return inertia.Render("Server/CreateCloud", props)
}

// u13bProviderMessage is the text of a provider failure, as the PHP page shows
// it: the provider exception message, or "<Provider> API error: ..." for any
// other failure.
func u13bProviderMessage(provider string, err error) string {
	var apiError *cloud.APIError
	var rateLimit *cloud.RateLimitError
	var hostingerError *cloud.HostingerError
	var pending *cloud.HostingerOrderPendingError
	switch {
	case errors.As(err, &apiError):
		return apiError.Error()
	case errors.As(err, &rateLimit):
		return rateLimit.Error()
	case errors.As(err, &hostingerError):
		return hostingerError.Error()
	case errors.As(err, &pending):
		return pending.Error()
	default:
		return provider + " API error: " + err.Error()
	}
}

// u13bStoreContext is what the two submit handlers share once the form is
// valid: the team, the token, the chosen key, and the response helpers.
type u13bStoreContext struct {
	r          *web.Request
	teamID     int64
	provider   u13bProvider
	token      models.CloudProviderToken
	privateKey models.PrivateKey
	scanImages bool
}

// u13bStoreSetup answers the checks that both providers run before they call
// the provider: the token of the URL, the authorization, the server limit and
// the saved script. A non-nil response ends the request.
func u13bStoreSetup(r *web.Request, provider u13bProvider) (*u13bStoreContext, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, web.RedirectRoute("dashboard")
	}
	if response := u13RequireCreate(r, teamID); response != nil {
		return nil, response
	}
	if err := auth.Authorize(r.Context(), policies.ViewAnyCloudProviderToken(teamID)); err != nil {
		return nil, web.Fail(err)
	}

	token, err := model.Query[models.CloudProviderToken]().
		WhereEq("team_id", teamID).
		WhereEq("provider", provider.Provider).
		WhereEq("uuid", r.PathValue("token_uuid")).
		First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, web.Invalid("selected_token_id", "Selected token not found.")
		}

		return nil, web.Fail(fmt.Errorf("load the %s token of team %d: %w", provider.Provider, teamID, err))
	}

	return &u13bStoreContext{r: r, teamID: teamID, provider: provider, token: token}, nil
}

// u13bCheckKey loads the key of the form from the team.
func (c *u13bStoreContext) checkKey(id *int64) *web.Response {
	if id == nil {
		return web.Invalid("private_key_id", "The private key id field is required.")
	}
	key, err := u13FindPrivateKey(c.r.Context(), c.teamID, *id)
	if err != nil {
		return web.Fail(err)
	}
	if key == nil || key.ID == 0 {
		return web.Invalid("private_key_id", "The selected private key id is invalid.")
	}
	c.privateKey = *key

	return nil
}

// checkScript finds the saved script of the form in the team, as the PHP rule
// Rule::exists('cloud_init_scripts', 'id') does.
func (c *u13bStoreContext) checkScript(id *int64) *web.Response {
	if id == nil {
		return nil
	}
	count, err := db.Table("cloud_init_scripts").WhereEq("team_id", c.teamID).WhereEq("id", *id).Count(c.r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("find cloud-init script %d of team %d: %w", *id, c.teamID, err))
	}
	if count == 0 {
		return web.Invalid("cloud_init_script_id", "The selected cloud init script id is invalid.")
	}

	return nil
}

// limit answers the subscription limit of Coolify Cloud as the PHP page does:
// an error toast on the form.
func (c *u13bStoreContext) limit() *web.Response {
	if a03EnsureServerCapacity(c.r.Context(), c.teamID) != nil {
		u13FlashToast(c.r, "error", "You have reached the server limit for your subscription.")

		return web.Back()
	}

	return nil
}

// saveScript keeps the script of the form for later when the user asked for it.
func (c *u13bStoreContext) saveScript(save bool, script, name *string) *web.Response {
	if !save || u13String(script) == "" || u13String(name) == "" {
		return nil
	}
	if err := auth.Authorize(c.r.Context(), policies.CreateCloudInitScript(c.teamID)); err != nil {
		return web.Fail(err)
	}
	saved := models.CloudInitScript{TeamID: c.teamID, Name: u13String(name)}
	saved.Script.Value = u13String(script)
	if err := model.Create(c.r.Context(), &saved); err != nil {
		return web.Fail(fmt.Errorf("save the cloud-init script of team %d: %w", c.teamID, err))
	}
	audit.LogRequest(c.r, "ui.cloud_init_script.created", map[string]any{
		"team_id":                c.teamID,
		"cloud_init_script_id":   saved.ID,
		"cloud_init_script_name": saved.Name,
	}, "")

	return nil
}

// providerFailure shows a failed provider call as the error toast of the PHP
// component and returns to the form.
func (c *u13bStoreContext) providerFailure(err error) *web.Response {
	u13FlashToast(c.r, "error", u13bProviderMessage(c.provider.Label, err))

	return web.Back()
}

// createServer writes the server row, its settings, destination and variables,
// as Team::createServerWithinLimit does, and queues the validation job.
func (c *u13bStoreContext) createServer(server *models.Server) error {
	server.User = "root"
	server.Port = 22
	server.TeamID = c.teamID
	server.PrivateKeyID = c.privateKey.ID
	server.CloudProviderTokenID = &c.token.ID

	return u13CreateServerRows(c.r.Context(), server, models.ServerRoleBoth, c.scanImages)
}

// fromOnboarding reports whether the order started on the onboarding page,
// which links here with from_onboarding=1 and keeps the flag on the form.
func fromOnboarding(r *web.Request) bool {
	return r.URL.Query().Get("from_onboarding") == "1"
}

// finishBoarding ends the onboarding of the team after a cloud server was
// ordered from it. The PHP components turn show_boarding off and open the
// server page, so the wizard does not come back for a server that is
// provisioning.
func (c *u13bStoreContext) finishBoarding() error {
	team, err := teamscope.U006Team(c.r.Context(), c.teamID)
	if err != nil {
		return err
	}
	if team.ShowBoarding {
		if err := models.F14Update(c.r, team, db.Values{"show_boarding": false}); err != nil {
			return fmt.Errorf("stop the onboarding of team %d: %w", c.teamID, err)
		}
	}

	return teamscope.U006Remember(c.r, models.CurrentUser(c.r.Context()), team)
}

// finish queues the validation of the new server and opens its page.
func (c *u13bStoreContext) finish(server *models.Server) *web.Response {
	if fromOnboarding(c.r) {
		if err := c.finishBoarding(); err != nil {
			slog.ErrorContext(c.r.Context(), "the onboarding of the team was not turned off", "team_id", c.teamID, "error", err)
		}
	}
	if _, err := queue.Dispatch(c.r, jobs.ValidateNewCloudServer{Server: *server}); err != nil {
		u13FlashToast(c.r, "error", "The server was created, but its validation could not be queued. Validate it from the server page.")

		return web.Redirect("/server/" + server.UUID)
	}

	return web.Redirect("/server/" + server.UUID)
}

// u13CreateServerRows writes a server with its settings, destination, server
// variables and proxy defaults, in one transaction.
func u13CreateServerRows(ctx context.Context, server *models.Server, role models.ServerRole, scanImages bool) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		server.Proxy = &db.JSON[map[string]any]{V: map[string]any{
			"type":             string(models.ProxyTraefik),
			"status":           "exited",
			"redirect_enabled": true,
		}}
		if err := model.Create(ctx, server); err != nil {
			return err
		}
		if err := a03CreateServerSettings(ctx, server, role); err != nil {
			return err
		}
		if err := a03CreateServerDefaults(ctx, server); err != nil {
			return err
		}
		if scanImages {
			settings, err := a03SettingsOf(ctx, server.ID)
			if err != nil {
				return err
			}

			return models.F14Update(ctx, settings, db.Values{"is_image_scan_enabled": true})
		}

		return nil
	})
}

// u13bServerNameRule is ValidHostname for the server name of the order form.
func u13bServerNameRule(name string) string {
	hostname := strings.TrimSpace(name)
	if hostname == "" {
		return ""
	}
	invalid := "The server name contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
	if len(hostname) > 253 {
		return "The server name must not exceed 253 characters."
	}
	for _, char := range hostname {
		if char < 0x20 || char == 0x7f {
			return invalid
		}
	}
	if strings.ContainsAny(hostname, ";|&$`(){}<>\n\r\x00\"'\\!*?[]~^:#@%=+, ") {
		return invalid
	}
	hostname = strings.ToLower(hostname)
	if strings.HasPrefix(hostname, ".") || strings.HasSuffix(hostname, ".") {
		return "The server name cannot start or end with a dot."
	}
	if strings.Contains(hostname, "..") {
		return "The server name cannot contain consecutive dots."
	}
	for _, label := range strings.Split(hostname, ".") {
		if label == "" || len(label) > 63 {
			return "The server name contains an invalid label. Each segment must be 1-63 characters."
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "The server name contains an invalid label. Labels cannot start or end with a hyphen."
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return invalid
			}
		}
	}

	return ""
}

// u13bCloudInitRule is ValidCloudInitYaml: a script that starts with "#!" is a
// bash script, and every other script must parse as YAML.
func u13bCloudInitRule(value string) string {
	script := strings.TrimSpace(value)
	if script == "" || strings.HasPrefix(script, "#!") {
		return ""
	}
	document := script
	cloudConfig := strings.HasPrefix(script, "#cloud-config")
	if cloudConfig {
		document = strings.TrimPrefix(script, "#cloud-config")
	}
	var parsed any
	if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
		if cloudConfig {
			return "The cloud init script must be valid YAML format. Error: " + err.Error()
		}

		return "The cloud init script must be either a valid bash script (starting with #!) or valid cloud-config YAML. YAML parse error: " + err.Error()
	}

	return ""
}

// jsonValue helpers: the provider answers are decoded JSON.

func u13bMap(value any) map[string]any {
	object, _ := value.(map[string]any)

	return object
}

func u13bList(value any) []any {
	list, _ := value.([]any)

	return list
}

func u13bText(value any) string {
	text, _ := value.(string)

	return text
}

// u13bNumber reads a JSON number that PHP would read as an int or a float, and
// the numeric strings that Hetzner uses for prices.
func u13bNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)

		return parsed, err == nil
	default:
		return 0, false
	}
}

// u13bID reads the id of a provider object.
func u13bID(value any) (int64, bool) {
	number, ok := value.(float64)
	if !ok {
		return 0, false
	}

	return int64(number), true
}

// u13bPlain renders a number the way PHP concatenates it: 4 and not 4.0.
func u13bPlain(value any) string {
	number, ok := u13bNumber(value)
	if !ok {
		return "?"
	}

	return strconv.FormatFloat(number, 'f', -1, 64)
}

// u13bMoney is number_format($price, 2) with a currency sign.
func u13bMoney(sign string, price float64) string {
	return sign + strconv.FormatFloat(price, 'f', 2, 64)
}

// u13bOptions turns provider objects into labelled choices.
func u13bAccountItems(items []any, label func(map[string]any) string) []U13bOption {
	options := make([]U13bOption, 0, len(items))
	for _, raw := range items {
		item := u13bMap(raw)
		id, ok := u13bID(item["id"])
		if !ok {
			continue
		}
		options = append(options, U13bOption{Value: strconv.FormatInt(id, 10), Label: label(item)})
	}

	return options
}

// u13bHostnameRule checks the server name of the order form.
func u13bHostnameRule() validation.Rule {
	return rule.Func(func(_ context.Context, field validation.Field) error {
		if message := u13bServerNameRule(field.String()); message != "" {
			return field.Fail(message)
		}

		return nil
	})
}

// u13bCloudInitScriptRule checks the cloud-init script of the order form.
func u13bCloudInitScriptRule() validation.Rule {
	return rule.Func(func(_ context.Context, field validation.Field) error {
		if message := u13bCloudInitRule(field.String()); message != "" {
			return field.Fail(message)
		}

		return nil
	})
}
