// Package boarding serves the onboarding wizard of task U-02: the page at
// /onboarding and the actions of its steps (server type, SSH key, server
// configuration and validation, project, first resource). It ports
// App\Livewire\Boarding\Index.
package boarding

import (
	"crypto/ed25519"
	cryptorand "crypto/rand"
	"encoding/pem"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"
	"golang.org/x/crypto/ssh"

	"app/internal/docker"
	"app/internal/teamscope"
	"app/models"
)

// Steps of the wizard, as the currentState values of the PHP component.
const (
	u02Welcome          = "welcome"
	u02Explanation      = "explanation"
	u02SelectServerType = "select-server-type"
	u02PrivateKey       = "private-key"
	u02CreatePrivateKey = "create-private-key"
	u02CreateServer     = "create-server"
	u02ValidateServer   = "validate-server"
	u02CreateProject    = "create-project"
	u02CreateResource   = "create-resource"
)

// u02Options are the choices of a select field.
type U02Option struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// U02Server is the server an onboarding step works on.
type U02Server struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Port      int32  `json:"port"`
	User      string `json:"user"`
	PublicKey string `json:"publicKey"`
}

// U02RemoteServer is the server form of the create-server step.
type U02RemoteServer struct {
	Name               string `json:"name"`
	Description        string `json:"description"`
	Host               string `json:"host"`
	Port               int32  `json:"port"`
	User               string `json:"user"`
	IsCloudflareTunnel bool   `json:"isCloudflareTunnel"`
}

// U02Props are the props of the Onboarding page.
type U02Props struct {
	Step                  string          `json:"step"`
	MinDockerVersion      string          `json:"minDockerVersion"`
	ServerType            string          `json:"serverType"`
	PrivateKeys           []U02Option     `json:"privateKeys"`
	PrivateKeyType        string          `json:"privateKeyType"`
	SelectedPrivateKey    int64           `json:"selectedPrivateKey"`
	PrivateKey            string          `json:"privateKey"`
	PublicKey             string          `json:"publicKey"`
	PrivateKeyName        string          `json:"privateKeyName"`
	PrivateKeyDescription string          `json:"privateKeyDescription"`
	CreatedPrivateKey     *U02Option      `json:"createdPrivateKey"`
	CreatedServer         *U02Server      `json:"createdServer"`
	RemoteServer          U02RemoteServer `json:"remoteServer"`
	Projects              []U02Option     `json:"projects"`
	SelectedProject       int64           `json:"selectedProject"`
	CreatedProject        *U02Option      `json:"createdProject"`
	ServerReachable       bool            `json:"serverReachable"`
	Validation            U02Validation   `json:"validation"`
	CloudProviders        []U02Provider   `json:"cloudProviders"`
}

// U02Page answers GET /onboarding. A member of the active team is sent to the
// dashboard, as mount() does.
func U02Page(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.Redirect("/")
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(fmt.Errorf("read the role of user %d in team %d: %w", user.ID, teamID, err))
	}
	if role.IsMember() {
		return web.Redirect("/")
	}

	props, err := u02BuildProps(r, teamID)
	if err != nil {
		return u02Refusal(err)
	}
	if props.Step == u02SelectServerType {
		props.CloudProviders, err = u02LoadProviders(r, teamID)
		if err != nil {
			return web.Fail(err)
		}
	}

	return inertia.Render("Onboarding", inertia.Props{
		"step":                  props.Step,
		"minDockerVersion":      props.MinDockerVersion,
		"serverType":            props.ServerType,
		"privateKeys":           props.PrivateKeys,
		"privateKeyType":        props.PrivateKeyType,
		"selectedPrivateKey":    props.SelectedPrivateKey,
		"privateKey":            props.PrivateKey,
		"publicKey":             props.PublicKey,
		"privateKeyName":        props.PrivateKeyName,
		"privateKeyDescription": props.PrivateKeyDescription,
		"createdPrivateKey":     props.CreatedPrivateKey,
		"createdServer":         props.CreatedServer,
		"remoteServer":          props.RemoteServer,
		"projects":              props.Projects,
		"selectedProject":       props.SelectedProject,
		"createdProject":        props.CreatedProject,
		"serverReachable":       props.ServerReachable,
		"validation":            props.Validation,
		"cloudProviders":        props.CloudProviders,
	})
}

// u02State is the address of one step of the wizard. Every field is a query
// parameter the page reads back, so a reload keeps the place of the user the
// way the #[Url] attributes of the PHP component do.
type u02State struct {
	Step           string
	ServerType     string
	Server         int64
	Key            int64
	PrivateKeyType string
	Project        int64
	Activity       int64
	Reachable      bool
	HasReachable   bool
}

func (s u02State) url() string {
	values := url.Values{}
	if s.Step != "" {
		values.Set("step", s.Step)
	}
	if s.ServerType != "" {
		values.Set("selectedServerType", s.ServerType)
	}
	if s.Server != 0 {
		values.Set("selectedExistingServer", strconv.FormatInt(s.Server, 10))
	}
	if s.Key != 0 {
		values.Set("selectedExistingPrivateKey", strconv.FormatInt(s.Key, 10))
	}
	if s.PrivateKeyType != "" {
		values.Set("privateKeyType", s.PrivateKeyType)
	}
	if s.Project != 0 {
		values.Set("selectedProject", strconv.FormatInt(s.Project, 10))
	}
	if s.Activity != 0 {
		values.Set("activity", strconv.FormatInt(s.Activity, 10))
	}
	if s.HasReachable && !s.Reachable {
		values.Set("reachable", "0")
	}

	return "/onboarding?" + values.Encode()
}

// u02BuildProps restores the state the query names, as mount() restores it
// from the URL. A record that no longer exists sends the user back one step.
func u02BuildProps(r *web.Request, teamID int64) (U02Props, error) {
	query := r.URL.Query()
	props := U02Props{
		Step:               u02Step(query.Get("step")),
		MinDockerVersion:   u02MajorVersion(u02MinimumDockerVersion()),
		ServerType:         u02ServerType(query.Get("selectedServerType")),
		PrivateKeyType:     query.Get("privateKeyType"),
		SelectedPrivateKey: u02QueryInt(query, "selectedExistingPrivateKey"),
		SelectedProject:    u02QueryInt(query, "selectedProject"),
		PrivateKeyName:     u02RandomName(),
		ServerReachable:    query.Get("reachable") != "0",
		PrivateKeys:        []U02Option{},
		Projects:           []U02Option{},
		RemoteServer:       U02RemoteServer{Name: u02RandomName(), Port: 22, User: "root"},
		Validation:         U02Validation{Status: u02ValidationIdle},
		CloudProviders:     []U02Provider{},
	}

	if props.ServerType == "localhost" {
		server, err := u02LocalhostServer(r)
		if err != nil {
			return U02Props{}, err
		}
		if server == nil {
			props.Step = u02SelectServerType
			props.ServerReachable = true

			return props, nil
		}
		if err := u02AuthorizeServer(r, server); err != nil {
			return U02Props{}, err
		}
		props.CreatedServer = u02ServerOf(server)
	}

	if props.ServerType == "remote" {
		if err := u02LoadRemoteState(r, teamID, &props); err != nil {
			return U02Props{}, err
		}
	}

	if props.Step == u02CreateProject || props.Step == u02CreateResource {
		if err := u02LoadProjects(r, teamID, &props); err != nil {
			return U02Props{}, err
		}
	}

	switch props.Step {
	case u02CreatePrivateKey:
		if props.PrivateKeyType == "" {
			props.PrivateKeyType = "create"
		}
		if props.PrivateKeyType == "create" && props.PrivateKey == "" {
			private, public, err := u02GenerateSSHKey()
			if err != nil {
				return U02Props{}, err
			}
			props.PrivateKey = private
			props.PublicKey = public
			props.PrivateKeyDescription = "Created by Coolify"
		}
	case u02CreateServer:
		if props.CreatedPrivateKey == nil {
			props.Step = u02PrivateKey
		}
	case u02ValidateServer:
		if props.CreatedServer == nil {
			props.Step = u02SelectServerType
			break
		}
		validation, err := u02LoadValidation(r, teamID, props.CreatedServer.ID, u02QueryInt(query, "activity"))
		if err != nil {
			return U02Props{}, err
		}
		props.Validation = validation
	case u02CreateResource:
		if props.CreatedProject == nil || props.CreatedServer == nil {
			props.Step = u02CreateProject
		}
	}

	return props, nil
}

// u02LoadRemoteState loads the keys, the selected key, and the server or
// project that the remote branch of the URL names.
func u02LoadRemoteState(r *web.Request, teamID int64, props *U02Props) error {
	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("is_git_related", false).
		Where("id", "!=", 0).
		OrderBy("name").
		Get(r)
	if err != nil {
		return fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}
	for _, key := range keys {
		props.PrivateKeys = append(props.PrivateKeys, U02Option{ID: key.ID, Name: key.Name})
	}

	if props.SelectedPrivateKey != 0 {
		key, err := u02TeamPrivateKey(r, teamID, props.SelectedPrivateKey)
		if err != nil {
			return err
		}
		if key != nil {
			if err := u02AuthorizePrivateKey(r, key); err != nil {
				return err
			}
			props.CreatedPrivateKey = &U02Option{ID: key.ID, Name: key.Name}
		}
	}

	serverID := u02QueryInt(r.URL.Query(), "selectedExistingServer")
	if serverID == 0 {
		return nil
	}
	server, err := u02TeamServer(r, teamID, serverID)
	if err != nil {
		return err
	}
	if server == nil {
		return nil
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return err
	}
	props.CreatedServer = u02ServerOf(server)
	props.RemoteServer.Port = server.Port
	props.RemoteServer.User = server.User

	return nil
}

// u02LoadProjects lists the projects of the team and resolves the selected
// and created project.
func u02LoadProjects(r *web.Request, teamID int64, props *U02Props) error {
	projects, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}
	for _, project := range projects {
		props.Projects = append(props.Projects, U02Option{ID: project.ID, Name: project.Name})
	}

	if props.SelectedProject == 0 {
		if len(props.Projects) > 0 {
			props.SelectedProject = props.Projects[0].ID
		}

		return nil
	}
	for _, project := range props.Projects {
		if project.ID == props.SelectedProject {
			created := project
			props.CreatedProject = &created

			return nil
		}
	}
	props.SelectedProject = 0

	return nil
}

// u02Step returns a known step, or the welcome page for an unknown one.
func u02Step(value string) string {
	switch value {
	case u02Welcome, u02Explanation, u02SelectServerType, u02PrivateKey, u02CreatePrivateKey,
		u02CreateServer, u02ValidateServer, u02CreateProject, u02CreateResource:
		return value
	default:
		return u02Welcome
	}
}

func u02ServerType(value string) string {
	if value == "localhost" || value == "remote" {
		return value
	}

	return ""
}

func u02QueryInt(query url.Values, name string) int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(query.Get(name)), 10, 64)
	if err != nil || value < 0 {
		return 0
	}

	return value
}

// u02MinimumDockerVersion is constants.docker.minimum_required_version, the
// version the Docker checks of E-15 use.
func u02MinimumDockerVersion() string {
	return docker.MinimumEngineVersion
}

func u02MajorVersion(version string) string {
	if index := strings.Index(version, "."); index >= 0 {
		return version[:index]
	}

	return version
}

// u02IsCloud mirrors isCloud(): Coolify Cloud when SELF_HOSTED is off.
func u02IsCloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// u02GenerateSSHKey makes the ED25519 pair of "Generate with Coolify", in the
// OpenSSH form generateSSHKey() stores.
func u02GenerateSSHKey() (string, string, error) {
	public, private, err := ed25519.GenerateKey(cryptorand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate the SSH key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return "", "", fmt.Errorf("encode the SSH private key: %w", err)
	}
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		return "", "", fmt.Errorf("encode the SSH public key: %w", err)
	}
	authorized := strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(sshPublic)), "\n")

	return string(pem.EncodeToMemory(block)), authorized + " coolify-generated-ssh-key", nil
}

var u02Adjectives = []string{
	"bright", "calm", "clever", "eager", "gentle", "kind", "lively", "merry",
	"noble", "proud", "quick", "sunny", "tidy", "vivid", "warm", "wise",
}

var u02Nouns = []string{
	"badger", "cedar", "falcon", "harbor", "island", "juniper", "kestrel", "lantern",
	"meadow", "otter", "pebble", "quartz", "river", "summit", "thistle", "willow",
}

// u02RandomName is generate_random_name(): two words and a public id.
func u02RandomName() string {
	adjective := u02Adjectives[rand.IntN(len(u02Adjectives))]
	noun := u02Nouns[rand.IntN(len(u02Nouns))]

	return adjective + "-" + noun + "-" + strings.ToLower(str.Random(24))
}
