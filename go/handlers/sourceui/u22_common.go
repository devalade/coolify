// Package sourceui serves the Git source pages of the current team: the source
// list, and the GitHub App, GitLab, and Gitea / Forgejo pages with the
// manifest, install, and OAuth callbacks they depend on. App\Livewire\Source
// and App\Http\Controllers\Webhook\{Github,Gitlab,Gitea}::redirect do the same
// in the PHP application (task U-22).
package sourceui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/dns"
	"app/internal/git"
	"app/internal/teamscope"
	"app/models"
)

const (
	u22ToastSuccess = "success"
	u22ToastError   = "error"
	u22ToastInfo    = "info"

	// u22SetupStateTTL is how long a manifest, install, or OAuth state stays
	// valid, as the PHP cache entries do.
	u22SetupStateTTL = 60 * time.Minute
)

var u22NewClient = git.NewClient

// U22UseGitClient swaps the client every provider call of these pages uses, so
// a test can fake the provider. The returned function restores the client.
func U22UseGitClient(factory func() *git.Client) func() {
	previous := u22NewClient
	u22NewClient = factory

	return func() { u22NewClient = previous }
}

// u22Page is what every source page needs about the request: the user and the
// session team.
type u22Page struct {
	user   *models.User
	teamID int64
}

// u22Load admits a signed-in user with an active team.
func u22Load(r *web.Request) (*u22Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.RedirectRoute("team.select")
	}

	return &u22Page{user: user, teamID: teamID}, nil
}

func u22Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u22Authorize answers 403 when the policy refuses.
func u22Authorize(r *web.Request, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r, ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u22Can(r *web.Request, ability auth.Ability[models.User]) (bool, error) {
	return auth.Can(r, ability)
}

// u22Cloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u22Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

func u22Dev(r *web.Request) bool {
	return config.From(r).App.Env == "local"
}

// u22Text reads a nullable text column.
func u22Text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u22Nullable stores an empty text as NULL.
func u22Nullable(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func u22Trim(value *string) string {
	if value == nil {
		return ""
	}

	return strings.TrimSpace(*value)
}

// U22Option is one entry of a select the page renders.
type U22Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// U22PrivateKey is a private key of the team a source may use.
type U22PrivateKey struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// u22PrivateKeys lists the SSH keys of the session team, as
// PrivateKey::ownedByCurrentTeamCached() does.
func u22PrivateKeys(r *web.Request, teamID int64) ([]U22PrivateKey, error) {
	keys, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).OrderBy("name").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}

	rows := make([]U22PrivateKey, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, U22PrivateKey{ID: key.ID, Name: key.Name})
	}

	return rows, nil
}

// u22PrivateKeyBelongs reports whether a private key exists in a team, which
// is Rule::exists('private_keys', 'id')->where('team_id', ...).
func u22PrivateKeyBelongs(r *web.Request, keyID, teamID int64) (bool, error) {
	exists, err := db.Table("private_keys").WhereEq("id", keyID).WhereEq("team_id", teamID).Exists(r)
	if err != nil {
		return false, fmt.Errorf("check private key %d of team %d: %w", keyID, teamID, err)
	}

	return exists, nil
}

// U22Resource is one application that uses a source.
type U22Resource struct {
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Name        string `json:"name"`
	Repository  string `json:"repository"`
	Type        string `json:"type"`
	Href        string `json:"href"`
}

// u22Resources lists the applications of the session team that deploy from a
// source, sorted by name like the Blade tables.
func u22Resources(r *web.Request, morph string, sourceID, teamID int64) ([]U22Resource, error) {
	type row struct {
		UUID            string  `db:"uuid"`
		Name            string  `db:"name"`
		GitRepository   *string `db:"git_repository"`
		GitBranch       *string `db:"git_branch"`
		ProjectUUID     string  `db:"project_uuid"`
		ProjectName     string  `db:"project_name"`
		EnvironmentUUID string  `db:"environment_uuid"`
		EnvironmentName string  `db:"environment_name"`
	}
	rows, err := db.Select[row](r, `
		select applications.uuid, applications.name, applications.git_repository, applications.git_branch,
		       projects.uuid as project_uuid, projects.name as project_name,
		       environments.uuid as environment_uuid, environments.name as environment_name
		from applications
		join environments on environments.id = applications.environment_id
		join projects on projects.id = environments.project_id
		where applications.source_type = ? and applications.source_id = ?
		  and projects.team_id = ? and applications.deleted_at is null
		order by lower(applications.name)`, morph, sourceID, teamID)
	if err != nil {
		return nil, fmt.Errorf("list the applications of source %d: %w", sourceID, err)
	}

	resources := make([]U22Resource, 0, len(rows))
	for _, item := range rows {
		repository := u22Text(item.GitRepository) + ":" + u22Text(item.GitBranch)
		resources = append(resources, U22Resource{
			Project:     item.ProjectName,
			Environment: item.EnvironmentName,
			Name:        item.Name,
			Repository:  repository,
			Type:        "Application",
			Href:        "/project/" + item.ProjectUUID + "/environment/" + item.EnvironmentUUID + "/application/" + item.UUID,
		})
	}

	return resources, nil
}

// u22UsedByApplications counts the applications of every team that use a
// source, which is what keeps a source from being deleted.
func u22UsedByApplications(r *web.Request, morph string, sourceID int64) (int, error) {
	count, err := db.Table("applications").
		WhereEq("source_type", morph).
		WhereEq("source_id", sourceID).
		WhereNull("deleted_at").
		Count(r)
	if err != nil {
		return 0, fmt.Errorf("count the applications of source %d: %w", sourceID, err)
	}

	return count, nil
}

// u22Endpoints are the addresses of this instance a provider can call back.
type u22Endpoints struct {
	FQDN   string
	IPv4   string
	IPv6   string
	AppURL string
}

func u22AppPort() int {
	port, err := strconv.Atoi(strings.TrimSpace(os.Getenv("APP_PORT")))
	if err != nil || port == 0 {
		return 8000
	}

	return port
}

// u22LoadEndpoints reads the instance addresses. On cloud the Coolify hosts
// have no address worth sending to the browser.
func u22LoadEndpoints(r *web.Request) (u22Endpoints, error) {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return u22Endpoints{}, fmt.Errorf("load the instance settings: %w", err)
	}

	endpoints := u22Endpoints{FQDN: u22Text(settings.FQDN), AppURL: strings.TrimRight(config.From(r).App.URL, "/")}
	if u22Cloud() {
		return endpoints, nil
	}
	port := u22AppPort()
	if address := u22Text(settings.PublicIpv4); address != "" {
		endpoints.IPv4 = "http://" + address + ":" + strconv.Itoa(port)
	}
	if address := u22Text(settings.PublicIpv6); address != "" {
		endpoints.IPv6 = "http://" + u22HostForURL(address) + ":" + strconv.Itoa(port)
	}

	return endpoints, nil
}

// u22HostForURL wraps an IPv6 address in brackets, as formatHostForUrl does.
func u22HostForURL(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}

	return host
}

// all lists the distinct endpoints a user may pick.
func (e u22Endpoints) all() []string {
	var list []string
	for _, endpoint := range []string{e.FQDN, e.IPv4, e.IPv6, e.AppURL} {
		if endpoint != "" && !slices.Contains(list, endpoint) {
			list = append(list, endpoint)
		}
	}

	return list
}

func (e u22Endpoints) options() []U22Option {
	options := []U22Option{}
	for _, endpoint := range e.all() {
		options = append(options, U22Option{Value: endpoint, Label: "Use " + endpoint})
	}

	return options
}

// selected is the endpoint a page starts with. A cloud instance always uses
// its own URL; a self-hosted one prefers its domain, then its addresses.
func (e u22Endpoints) selected(dev bool) string {
	if u22Cloud() && !dev {
		return e.AppURL
	}
	for _, endpoint := range []string{e.FQDN, e.IPv4, e.IPv6, e.AppURL} {
		if endpoint != "" {
			return endpoint
		}
	}

	return ""
}

// canChoose reports whether the page offers the endpoint picker.
func (e u22Endpoints) canChoose(dev bool) bool {
	return !u22Cloud() || dev
}

// hasPublic reports whether GitHub can reach one of the instance endpoints.
// APP_URL stays http://localhost on a default install.
func (e u22Endpoints) hasPublic() bool {
	if e.FQDN != "" || e.IPv4 != "" || e.IPv6 != "" {
		return true
	}

	host := strings.ToLower(strings.Trim(u22URLHost(e.AppURL), "[]"))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if net.ParseIP(host) == nil {
		return true
	}

	return dns.IsPublicAddress(host)
}

func u22URLHost(raw string) string {
	rest := raw
	if index := strings.Index(rest, "://"); index >= 0 {
		rest = rest[index+3:]
	}
	if index := strings.IndexAny(rest, "/?#"); index >= 0 {
		rest = rest[:index]
	}
	if index := strings.LastIndex(rest, "@"); index >= 0 {
		rest = rest[index+1:]
	}
	if strings.HasPrefix(rest, "[") {
		if end := strings.Index(rest, "]"); end >= 0 {
			return rest[:end+1]
		}
	}
	if index := strings.LastIndex(rest, ":"); index >= 0 {
		rest = rest[:index]
	}

	return rest
}

// u22NewState makes the random value that ties a provider callback to the
// request that started it.
func u22NewState() string {
	return str.Random(64)
}

// u22Sha256 is hash('sha256', value), the part of a cache key that keeps the
// state itself out of the cache.
func u22Sha256(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}
