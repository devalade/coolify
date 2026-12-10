package sourceui

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/web"
)

// u22OAuthProvider names what differs between the GitLab and Gitea sources,
// which share one OAuth flow.
type u22OAuthProvider struct {
	key          string // gitlab or gitea
	label        string // the name the pages show
	redirectPath string
	eventsPath   string
	idField      string // the key of the source id in the cached OAuth state
}

var (
	u22Gitlab = u22OAuthProvider{
		key: "gitlab", label: "GitLab",
		redirectPath: "/webhooks/source/gitlab/redirect", eventsPath: "/webhooks/source/gitlab/events",
		idField: "gitlab_app_id",
	}
	u22Gitea = u22OAuthProvider{
		key: "gitea", label: "Gitea / Forgejo",
		redirectPath: "/webhooks/source/gitea/redirect", eventsPath: "/webhooks/source/gitea/events",
		idField: "gitea_app_id",
	}
)

// U22OAuthState is what the cache keeps for one OAuth authorization, in the
// shape of the PHP array.
type U22OAuthState struct {
	GitlabAppID int64 `json:"gitlab_app_id,omitempty"`
	GiteaAppID  int64 `json:"gitea_app_id,omitempty"`
	TeamID      int64 `json:"team_id"`
}

func (p u22OAuthProvider) stateKey(state string) string {
	return p.key + "-app-oauth-state:" + u22Sha256(state)
}

func (p u22OAuthProvider) newState(appID, teamID int64) U22OAuthState {
	if p.key == "gitlab" {
		return U22OAuthState{GitlabAppID: appID, TeamID: teamID}
	}

	return U22OAuthState{GiteaAppID: appID, TeamID: teamID}
}

func (s U22OAuthState) appID(p u22OAuthProvider) int64 {
	if p.key == "gitlab" {
		return s.GitlabAppID
	}

	return s.GiteaAppID
}

// u22EndpointChoice is the endpoint the editor starts on.
type u22EndpointChoice struct {
	Selected  string
	UseCustom bool
	Custom    string
}

// choice restores the endpoint a source was last saved with: a saved base that
// is one of the instance endpoints selects it, and any other base on a
// self-hosted instance is a custom endpoint.
func (p u22OAuthProvider) choice(endpoints u22Endpoints, dev bool, savedRedirect string) u22EndpointChoice {
	choice := u22EndpointChoice{Selected: endpoints.selected(dev)}
	if savedRedirect == "" {
		return choice
	}

	saved := strings.TrimRight(strings.SplitN(savedRedirect, p.redirectPath, 2)[0], "/")
	for _, known := range endpoints.all() {
		if strings.TrimRight(known, "/") == saved {
			choice.Selected = saved

			return choice
		}
	}
	if endpoints.canChoose(dev) && saved != "" {
		choice.UseCustom = true
		choice.Custom = saved
	}

	return choice
}

// publicBase resolves the address the provider calls back, from what the
// editor chose. The instance decides when it does not offer the choice.
func (p u22OAuthProvider) publicBase(endpoints u22Endpoints, dev bool, selected string, useCustom bool, custom string) string {
	if !endpoints.canChoose(dev) {
		return strings.TrimRight(endpoints.selected(dev), "/")
	}
	if useCustom && strings.TrimSpace(custom) != "" {
		return strings.TrimRight(strings.TrimSpace(custom), "/")
	}
	if strings.TrimSpace(selected) != "" {
		return strings.TrimRight(strings.TrimSpace(selected), "/")
	}

	return strings.TrimRight(endpoints.AppURL, "/")
}

func (p u22OAuthProvider) redirectURI(base string) string {
	if base == "" {
		return ""
	}

	return base + p.redirectPath
}

// authorizeURL is the address that sends the user to the provider to approve
// the OAuth application. Each provider asks for the scopes Coolify clones with.
func (p u22OAuthProvider) authorizeURL(htmlURL, clientID, redirectURI, state string) string {
	base := strings.TrimRight(htmlURL, "/")
	if p.key == "gitlab" {
		query := "client_id=" + url.QueryEscape(clientID) +
			"&redirect_uri=" + url.QueryEscape(redirectURI) +
			"&response_type=code" +
			"&scope=" + url.QueryEscape("api read_user read_repository") +
			"&state=" + url.QueryEscape(state)

		return base + "/oauth/authorize?" + query
	}

	query := "client_id=" + url.QueryEscape(clientID) +
		"&redirect_uri=" + url.QueryEscape(redirectURI) +
		"&response_type=code" +
		"&scope=" + url.QueryEscape("read:user read:repository read:organization") +
		"&state=" + url.QueryEscape(state)

	return base + "/login/oauth/authorize?" + query
}

// storeState starts one OAuth authorization and returns its state.
func (p u22OAuthProvider) storeState(r *web.Request, appID, teamID int64) (string, error) {
	state := u22NewState()
	if err := cache.Put(r, p.stateKey(state), p.newState(appID, teamID), u22SetupStateTTL); err != nil {
		return "", fmt.Errorf("store the %s OAuth state of source %d: %w", p.key, appID, err)
	}

	return state, nil
}

// u22ExpiresAt is time() + expires_in for a saved token.
func u22ExpiresAt(now time.Time, expiresIn int64) int32 {
	return int32(now.Unix() + expiresIn)
}
