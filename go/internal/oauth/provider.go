// Package oauth signs users in through the OAuth providers that Coolify keeps
// in its oauth_settings table. It ports the Socialite providers that
// App\Http\Controllers\OauthController drives: GitHub, GitLab, Google, and
// Microsoft Entra ID (stored as azure), and the account resolution of
// App\Services\Auth\OauthLoginService.
//
// Unlike Laravel's own social login, the credentials come from the database
// per provider rather than from the environment, and the provider name in the
// URL is the oauth_settings row to use.
package oauth

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/httpclient"

	"app/models"
)

// The providers this task ports. U0-05 adds the remaining oauth_settings rows.
const (
	GitHub = "github"
	GitLab = "gitlab"
	Google = "google"
	Azure  = "azure"
)

// ErrUnsupportedProvider reports a provider that U0-04 does not port yet.
var ErrUnsupportedProvider = errors.New("oauth: the provider is not ported yet")

// ErrInvalidState reports a callback that does not belong to a pending login
// of the session: an old or replayed callback URL, for instance. The PHP
// application raises Socialite's InvalidStateException for it.
var ErrInvalidState = errors.New("oauth: the login has expired")

// ProviderError reports a provider that failed, rejected the token exchange,
// or returned a response that the profile cannot be read from. It corresponds
// to a Guzzle exception in the PHP application, which its controller reports
// as a generic callback error.
type ProviderError struct {
	Provider string
	Reason   string
}

func (e *ProviderError) Error() string {
	return "oauth: " + e.Reason
}

// Profile is the account the provider returned: the Socialite user that
// OauthLoginService reads.
type Profile struct {
	// ID is the user's stable identifier at the provider.
	ID string
	// Name is the user's display name.
	Name string
	// Email is the address the provider returned, whether or not it is
	// verified.
	Email string
	// Raw is the provider payload that the identity stores as raw_claims.
	Raw map[string]any
}

// Client signs one user in with one oauth_settings row.
type Client struct {
	setting     *models.OauthSetting
	redirectURI string
}

// NewClient returns a client for setting, sending the provider back to
// redirectURI. It fails with ErrUnsupportedProvider for a provider this task
// does not port.
func NewClient(setting *models.OauthSetting, redirectURI string) (*Client, error) {
	switch setting.Provider {
	case GitHub, GitLab, Google, Azure:
	default:
		if !u005Supports(setting.Provider) {
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedProvider, setting.Provider)
		}
	}

	return &Client{setting: setting, redirectURI: redirectURI}, nil
}

// endpoints are the provider URLs and scopes of one login.
type endpoints struct {
	authorize string
	token     string
	user      string
	scopes    []string
	// params are extra authorization parameters, such as Google's hosted
	// domain.
	params url.Values
}

func (c *Client) endpoints() (endpoints, error) {
	switch c.setting.Provider {
	case GitHub:
		return endpoints{
			authorize: "https://github.com/login/oauth/authorize",
			token:     "https://github.com/login/oauth/access_token",
			user:      "https://api.github.com/user",
			scopes:    []string{"user:email"},
		}, nil
	case GitLab:
		host := "https://gitlab.com"
		if c.setting.BaseURL != nil && strings.TrimSpace(*c.setting.BaseURL) != "" {
			host = strings.TrimRight(strings.TrimSpace(*c.setting.BaseURL), "/")
		}

		return endpoints{
			authorize: host + "/oauth/authorize",
			token:     host + "/oauth/token",
			user:      host + "/api/v4/user",
			scopes:    []string{"read_user"},
		}, nil
	case Google:
		params := url.Values{}
		if c.setting.Tenant != nil && strings.TrimSpace(*c.setting.Tenant) != "" {
			params.Set("hd", strings.TrimSpace(*c.setting.Tenant))
		}

		return endpoints{
			authorize: "https://accounts.google.com/o/oauth2/auth",
			token:     "https://oauth2.googleapis.com/token",
			user:      "https://www.googleapis.com/oauth2/v3/userinfo",
			scopes:    []string{"openid", "profile", "email"},
			params:    params,
		}, nil
	case Azure:
		tenant := "common"
		if c.setting.Tenant != nil && strings.TrimSpace(*c.setting.Tenant) != "" {
			tenant = strings.TrimSpace(*c.setting.Tenant)
		}
		base := "https://login.microsoftonline.com/" + tenant

		return endpoints{
			authorize: base + "/oauth2/v2.0/authorize",
			token:     base + "/oauth2/v2.0/token",
			user:      "https://graph.microsoft.com/v1.0/me",
			scopes:    []string{"User.Read"},
		}, nil
	}

	return c.u005Endpoints()
}

// AuthorizeURL returns the provider page that asks the user to approve the
// login, with the state the callback must repeat.
func (c *Client) AuthorizeURL(state string) (string, error) {
	eps, err := c.endpoints()
	if err != nil {
		return "", err
	}

	authorize, err := url.Parse(eps.authorize)
	if err != nil {
		return "", fmt.Errorf("the %s authorization URL is invalid: %w", c.setting.Provider, err)
	}
	query := authorize.Query()
	for name, values := range eps.params {
		query[name] = values
	}
	query.Set("client_id", c.clientID())
	query.Set("redirect_uri", c.redirectURI)
	query.Set("scope", strings.Join(eps.scopes, " "))
	query.Set("response_type", "code")
	query.Set("state", state)
	authorize.RawQuery = query.Encode()

	return authorize.String(), nil
}

// Profile exchanges the callback's code for a token and reads the user's
// profile with it.
func (c *Client) Profile(ctx context.Context, code string) (*Profile, error) {
	eps, err := c.endpoints()
	if err != nil {
		return nil, err
	}

	token, err := c.exchange(ctx, eps, code)
	if err != nil {
		return nil, err
	}

	switch c.setting.Provider {
	case GitHub:
		return c.githubProfile(ctx, token)
	case GitLab:
		return c.gitlabProfile(ctx, eps, token)
	case Google:
		return c.googleProfile(ctx, eps, token)
	case Azure:
		return c.azureProfile(ctx, eps, token)
	}

	if u005Supports(c.setting.Provider) {
		return c.u005Profile(ctx, token)
	}

	return nil, fmt.Errorf("%w: %s", ErrUnsupportedProvider, c.setting.Provider)
}

// exchange posts the callback's code to the provider's token endpoint, as
// Socialite's getAccessTokenResponse does.
func (c *Client) exchange(ctx context.Context, eps endpoints, code string) (string, error) {
	res, err := httpclient.AcceptJSON().Form(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {c.clientID()},
		"client_secret": {c.clientSecret()},
		"code":          {code},
		"redirect_uri":  {c.redirectURI},
	}).Post(ctx, eps.token)
	if err != nil {
		return "", fmt.Errorf("request the %s access token: %w", c.setting.Provider, err)
	}
	if !res.Successful() {
		return "", &ProviderError{
			Provider: c.setting.Provider,
			Reason:   fmt.Sprintf("%s rejected the token exchange with HTTP %d", c.setting.Provider, res.Status),
		}
	}

	body, err := res.JSON[map[string]any]()
	if err != nil {
		return "", &ProviderError{Provider: c.setting.Provider, Reason: fmt.Sprintf("the %s token response is not JSON: %v", c.setting.Provider, err)}
	}
	token, ok := body["access_token"].(string)
	if !ok || token == "" {
		return "", &ProviderError{Provider: c.setting.Provider, Reason: fmt.Sprintf("the %s token response has no access token", c.setting.Provider)}
	}

	return token, nil
}

// githubProfile reads GitHub's /user response, and the primary verified
// address from /user/emails as the vendor provider does.
func (c *Client) githubProfile(ctx context.Context, token string) (*Profile, error) {
	const (
		userURL   = "https://api.github.com/user"
		emailsURL = "https://api.github.com/user/emails"
	)

	user, err := c.getJSONObject(ctx, userURL, map[string]string{
		"Accept":        "application/vnd.github.v3+json",
		"Authorization": "token " + token,
	})
	if err != nil {
		return nil, err
	}

	// GitHub only lists the address with this scope, which every login asks
	// for. A failed request leaves the address empty, as Socialite's catch
	// does.
	emails, err := c.getJSONArray(ctx, emailsURL, map[string]string{
		"Accept":        "application/vnd.github.v3+json",
		"Authorization": "token " + token,
	})
	if err != nil {
		user["email"] = nil
	} else {
		user["email"] = githubPrimaryEmail(emails)
	}

	id, _ := providerID(user["id"])

	return &Profile{
		ID:    id,
		Name:  text(user["name"]),
		Email: text(user["email"]),
		Raw:   user,
	}, nil
}

func (c *Client) gitlabProfile(ctx context.Context, eps endpoints, token string) (*Profile, error) {
	user, err := c.getJSONObject(ctx, eps.user, map[string]string{
		"Authorization": "Bearer " + token,
	})
	if err != nil {
		return nil, err
	}

	id, _ := providerID(user["id"])

	return &Profile{
		ID:    id,
		Name:  text(user["name"]),
		Email: text(user["email"]),
		Raw:   user,
	}, nil
}

func (c *Client) googleProfile(ctx context.Context, eps endpoints, token string) (*Profile, error) {
	claims, err := c.getJSONObject(ctx, eps.user, map[string]string{
		"Authorization": "Bearer " + token,
	})
	if err != nil {
		return nil, err
	}

	id, _ := providerID(claims["sub"])

	return &Profile{
		ID:    id,
		Name:  text(claims["name"]),
		Email: text(claims["email"]),
		Raw:   claims,
	}, nil
}

func (c *Client) azureProfile(ctx context.Context, eps endpoints, token string) (*Profile, error) {
	me, err := c.getJSONObject(ctx, eps.user, map[string]string{
		"Authorization": "Bearer " + token,
	})
	if err != nil {
		return nil, err
	}

	id, _ := providerID(me["id"])

	return &Profile{
		ID:    id,
		Name:  text(me["displayName"]),
		Email: text(me["userPrincipalName"]),
		Raw:   me,
	}, nil
}

// getJSONObject reads a provider API response that is a JSON object, as
// Socialite's getUserByToken decodes it. A non-2xx status or any other body is
// a ProviderError, as Guzzle throws in the PHP application.
func (c *Client) getJSONObject(ctx context.Context, target string, headers map[string]string) (map[string]any, error) {
	res, err := c.send(ctx, target, headers)
	if err != nil {
		return nil, err
	}

	body, err := res.JSON[map[string]any]()
	if err != nil {
		return nil, &ProviderError{Provider: c.setting.Provider, Reason: fmt.Sprintf("the %s profile is not a JSON object: %v", c.setting.Provider, err)}
	}

	return body, nil
}

// getJSONArray reads a provider API response that is a JSON array, such as
// GitHub's list of email addresses.
func (c *Client) getJSONArray(ctx context.Context, target string, headers map[string]string) ([]map[string]any, error) {
	res, err := c.send(ctx, target, headers)
	if err != nil {
		return nil, err
	}

	body, err := res.JSON[[]map[string]any]()
	if err != nil {
		return nil, &ProviderError{Provider: c.setting.Provider, Reason: fmt.Sprintf("the %s response is not a JSON array: %v", c.setting.Provider, err)}
	}

	return body, nil
}

func (c *Client) send(ctx context.Context, target string, headers map[string]string) (*httpclient.Response, error) {
	client := httpclient.AcceptJSON()
	for name, value := range headers {
		client = client.Header(name, value)
	}

	res, err := client.Get(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("read the %s profile: %w", c.setting.Provider, err)
	}
	if !res.Successful() {
		return nil, &ProviderError{
			Provider: c.setting.Provider,
			Reason:   fmt.Sprintf("%s returned HTTP %d for the profile", c.setting.Provider, res.Status),
		}
	}

	return res, nil
}

// githubPrimaryEmail returns the first primary, verified address, as
// Socialite's getEmailByToken picks it.
func githubPrimaryEmail(emails []map[string]any) any {
	for _, email := range emails {
		primary, _ := email["primary"].(bool)
		verified, _ := email["verified"].(bool)
		if primary && verified {
			return email["email"]
		}
	}

	return nil
}

// providerID formats a provider's user ID the way the PHP application does:
// integers and non-blank strings only. A payload without a usable ID leaves
// the profile's ID empty, which the login service refuses, as
// OauthLoginService does after Socialite hands it the user.
func providerID(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		trimmed := strings.TrimSpace(value)

		return trimmed, trimmed != ""
	case float64:
		if value != math.Trunc(value) || math.IsInf(value, 0) || math.IsNaN(value) {
			return "", false
		}

		return strconv.FormatInt(int64(value), 10), true
	case int64:
		return strconv.FormatInt(value, 10), true
	case int:
		return strconv.Itoa(value), true
	}

	return "", false
}

// text reads a string claim, or "" for any other type.
func text(value any) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}

	return text
}

func (c *Client) clientID() string {
	if c.setting.ClientID == nil {
		return ""
	}

	return *c.setting.ClientID
}

func (c *Client) clientSecret() string {
	if c.setting.ClientSecret == nil {
		return ""
	}

	return c.setting.ClientSecret.Value
}
