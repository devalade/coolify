package servers

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/serverops"
	"app/jobs"
	"app/models"
)

// U13ServerSummary is the header and the settings sidebar of a server page.
type U13ServerSummary struct {
	UUID          string `json:"uuid"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	IP            string `json:"ip"`
	Port          int32  `json:"port"`
	User          string `json:"user"`
	PrivateKey    string `json:"privateKey"`
	Status        string `json:"status"`
	StatusType    string `json:"statusType"`
	ProxyType     string `json:"proxyType"`
	IsLocalhost   bool   `json:"isLocalhost"`
	IsTransferred bool   `json:"isTransferred"`
	CanValidate   bool   `json:"canValidate"`
	IsFunctional  bool   `json:"isFunctional"`
}

// U13PrivateKeyOption is one key of the picker of the two screens.
type U13PrivateKeyOption struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	PublicKey   string `json:"publicKey"`
	IsActive    bool   `json:"isActive"`
	IsWeak      bool   `json:"isWeak"`
}

// u13Summary builds the props of a server page.
func u13Summary(server *models.Server) U13ServerSummary {
	key := ""
	if server.PrivateKey != nil {
		key = server.PrivateKey.Name
	}
	status, statusType := u13ServerStatus(server)

	return U13ServerSummary{
		UUID:          server.UUID,
		Name:          server.Name,
		Description:   u13String(server.Description),
		IP:            server.IP,
		Port:          server.Port,
		User:          server.User,
		PrivateKey:    key,
		Status:        status,
		StatusType:    statusType,
		ProxyType:     string(server.ProxyType()),
		IsLocalhost:   server.IsLocalhost(),
		IsTransferred: server.IsTransferredAway(),
		CanValidate:   server.CanBeValidated(),
		IsFunctional:  server.IsFunctional(),
	}
}

// U13Index answers GET /servers, the list of App\Livewire\Server\Index.
func U13Index(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}

	servers, err := u13Servers(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	counts, err := u13ResourceCounts(r.Context(), servers)
	if err != nil {
		return web.Fail(err)
	}
	canCreate, err := u13CanCreate(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	rows := make([]U13ServerRow, 0, len(servers))
	for index := range servers {
		server := &servers[index]
		status, statusType := u13ServerStatus(server)
		rows = append(rows, U13ServerRow{
			UUID:          server.UUID,
			Name:          server.Name,
			Description:   u13String(server.Description),
			Href:          "/server/" + server.UUID,
			Status:        status,
			StatusType:    statusType,
			ResourceCount: counts[server.ID],
		})
	}

	return inertia.Render("Server/Index", inertia.Props{
		"servers":   rows,
		"canCreate": canCreate,
	})
}

// U13CreatePageProps are the props of the new server page.
type U13CreatePageProps struct {
	Type          string                `json:"type"`
	DefaultName   string                `json:"defaultName"`
	DefaultUser   string                `json:"defaultUser"`
	DefaultPort   int32                 `json:"defaultPort"`
	PrivateKeys   []U13PrivateKeyOption `json:"privateKeys"`
	SelectedKeyID int64                 `json:"selectedKeyId"`
	CanCreateKey  bool                  `json:"canCreateKey"`
	ServerRoles   []U13RoleOption       `json:"serverRoles"`
	SelectedRole  string                `json:"selectedRole"`
	ScanImages    bool                  `json:"scanImages"`
	LimitReached  bool                  `json:"limitReached"`
}

// U13RoleOption is one choice of the server role listbox.
type U13RoleOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// U13CreatePage answers GET /servers/new and GET /servers/new/{type}, the
// pages of App\Livewire\Server\CreatePage.
func U13CreatePage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	if response := u13RequireCreate(r, teamID); response != nil {
		return response
	}
	team, err := u13Team(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	selectedType := r.PathValue("type")
	if provider, ok := u13bProviderByType(selectedType); ok {
		return u13bCloudPage(r, teamID, provider)
	}
	switch selectedType {
	case "", "manual":
	default:
		// An unknown method opens the chooser instead of a dead end.
		selectedType = ""
	}
	if r.PathValue("token_uuid") != "" {
		return web.Abort(http.StatusNotFound)
	}

	cards, err := u13bChooserCards(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	keys, err := u13PrivateKeyOptions(r, teamID, 0)
	if err != nil {
		return web.Fail(err)
	}
	canCreateKey, err := u13IsTeamAdmin(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	props := U13CreatePageProps{
		Type:         selectedType,
		DefaultName:  "server-" + strings.ToLower(str.Random(6)),
		DefaultUser:  "root",
		DefaultPort:  22,
		PrivateKeys:  keys,
		CanCreateKey: canCreateKey,
		SelectedRole: string(models.ServerRoleBoth),
		ScanImages:   team.ScanImagesOnNewServers,
		ServerRoles: []U13RoleOption{
			{Value: string(models.ServerRoleDeployment), Label: "Deployments only", Description: "Runs your resources. Images are built on a build server."},
			{Value: string(models.ServerRoleBuild), Label: "Builds only", Description: "The only role that builds images for other servers. Can also run GitHub Actions runners."},
			{Value: string(models.ServerRoleBoth), Label: "Deployments and builds", Description: "Builds and runs only the resources on this server. Not used as a build server for other servers. Can also run GitHub Actions runners."},
		},
	}
	if len(keys) > 0 {
		props.SelectedKeyID = keys[0].ID
	}
	if selectedKeyID, ok := r.Session().Pull[int64](u13SelectedKeySessionKey); ok && selectedKeyID > 0 {
		for _, key := range keys {
			if key.ID == selectedKeyID {
				props.SelectedKeyID = selectedKeyID

				break
			}
		}
	}
	if !a03SelfHosted() {
		props.LimitReached = u13ServerLimitReached(r, teamID)
	}

	return inertia.Render("Server/Create", inertia.Props{
		"type":          props.Type,
		"defaultName":   props.DefaultName,
		"defaultUser":   props.DefaultUser,
		"defaultPort":   props.DefaultPort,
		"privateKeys":   props.PrivateKeys,
		"selectedKeyId": props.SelectedKeyID,
		"canCreateKey":  props.CanCreateKey,
		"serverRoles":   props.ServerRoles,
		"selectedRole":  props.SelectedRole,
		"scanImages":    props.ScanImages,
		"limitReached":  props.LimitReached,
		"providers":     cards,
	})
}

// u13PrivateKeyOptions lists the SSH keys of the team, with the key of the
// server first, as the PHP screens order them.
func u13PrivateKeyOptions(r *web.Request, teamID, activeID int64) ([]U13PrivateKeyOption, error) {
	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("is_git_related", false).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}

	options := make([]U13PrivateKeyOption, 0, len(keys))
	for index := range keys {
		key := &keys[index]
		options = append(options, U13PrivateKeyOption{
			ID:          key.ID,
			UUID:        key.UUID,
			Name:        key.Name,
			Description: u13String(key.Description),
			PublicKey:   key.PublicKey(),
			IsActive:    key.ID == activeID,
			IsWeak:      key.IsWeak(),
		})
	}
	sort.SliceStable(options, func(i, j int) bool {
		if options[i].IsActive != options[j].IsActive {
			return options[i].IsActive
		}

		return options[i].ID < options[j].ID
	})

	return options, nil
}

// U13Show answers GET /server/{server_uuid}, the configuration page that hosts
// the private key and CA certificate screens.
func U13Show(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	validation, err := u14cValidation(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Show", inertia.Props{
		"server":     u13Summary(server),
		"canManage":  canManage,
		"validation": validation,
	})
}

// U13Validate answers POST /server/{server_uuid}/validate: the "Validate
// connection" action of the server page. It queues the validation and install
// job of task E-15.
func U13Validate(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u13RequireManage(r, server); response != nil {
		return response
	}
	if !server.CanBeValidated() {
		u13FlashToast(r, "error", "This server was transferred to another Coolify instance and cannot be revalidated here.")

		return web.Back()
	}
	if server.IsValidating {
		u13FlashToast(r, "info", "Validation is already running.")

		return web.Back()
	}
	if err := models.F14Update(r.Context(), server, db.Values{"validation_logs": nil}); err != nil {
		return web.Fail(fmt.Errorf("clear the validation log of server %d: %w", server.ID, err))
	}
	if _, err := (serverops.ProgressStore{ServerID: server.ID}).Start(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("start the validation list of server %d: %w", server.ID, err))
	}
	if _, err := queue.Dispatch(r, jobs.ValidateAndInstallServer{Server: *server}); err != nil {
		return web.Fail(fmt.Errorf("queue the validation of server %d: %w", server.ID, err))
	}
	u13FlashToast(r, "success", "Validation started.")

	return web.Back()
}

// u13ServerLimitReached reports the plan server limit of Coolify Cloud.
func u13ServerLimitReached(r *web.Request, teamID int64) bool {
	return a03EnsureServerCapacity(r.Context(), teamID) != nil
}

// u13CertificateStatus is the badge of the CA certificate page.
func u13CertificateStatus(validUntil time.Time, now time.Time) (string, string) {
	switch {
	case now.After(validUntil):
		return "Expired", "error"
	case now.AddDate(0, 0, 30).After(validUntil):
		return "Expiring soon", "error"
	default:
		return "Valid", "success"
	}
}

// u13String dereferences an optional column.
func u13String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
