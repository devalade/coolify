package oauth

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// The OAuth2 providers that U0-05 ports next to the four of U0-04. Each one
// reads its endpoints from get_socialite_provider and from the Socialite
// provider package in vendor/socialiteproviders.
const (
	Authentik  = "authentik"
	Clerk      = "clerk"
	Discord    = "discord"
	Infomaniak = "infomaniak"
	Zitadel    = "zitadel"
)

// u005Supports reports whether NewClient can build one of the U0-05 providers.
func u005Supports(provider string) bool {
	switch provider {
	case Authentik, Clerk, Discord, Infomaniak, Zitadel:
		return true
	}

	return false
}

// u005Endpoints returns the URLs and scopes of one U0-05 login. The self-hosted
// providers read their base URL from the setting, as their Socialite provider
// does; Discord and Infomaniak are single SaaS instances.
func (c *Client) u005Endpoints() (endpoints, error) {
	switch c.setting.Provider {
	case Authentik:
		base, err := c.u005BaseURL()
		if err != nil {
			return endpoints{}, err
		}

		return endpoints{
			authorize: base + "/application/o/authorize/",
			token:     base + "/application/o/token/",
			user:      base + "/application/o/userinfo/",
			// The provider package declares this as one scope string.
			scopes: []string{"openid goauthentik.io/api profile email"},
		}, nil
	case Clerk:
		base, err := c.u005BaseURL()
		if err != nil {
			return endpoints{}, err
		}

		return endpoints{
			authorize: base + "/oauth/authorize",
			token:     base + "/oauth/token",
			user:      base + "/oauth/userinfo",
			scopes:    []string{"email", "profile"},
		}, nil
	case Discord:
		return endpoints{
			authorize: "https://discord.com/api/oauth2/authorize",
			token:     "https://discord.com/api/oauth2/token",
			user:      "https://discord.com/api/users/@me",
			scopes:    []string{"identify", "email"},
			// The provider package only asks for consent on request.
			params: url.Values{"prompt": {"none"}},
		}, nil
	case Infomaniak:
		return endpoints{
			authorize: "https://login.infomaniak.com/authorize",
			token:     "https://login.infomaniak.com/token",
			user:      "https://login.infomaniak.com/oauth2/userinfo",
			scopes:    []string{"openid", "email", "profile"},
		}, nil
	case Zitadel:
		base, err := c.u005BaseURL()
		if err != nil {
			return endpoints{}, err
		}

		return endpoints{
			authorize: base + "/oauth/v2/authorize",
			token:     base + "/oauth/v2/token",
			user:      base + "/oidc/v1/userinfo",
			scopes:    []string{"openid", "profile", "email"},
		}, nil
	}

	return endpoints{}, fmt.Errorf("%w: %s", ErrUnsupportedProvider, c.setting.Provider)
}

// u005Profile reads the userinfo response of one U0-05 provider and maps it the
// way its Socialite provider maps the Socialite user.
func (c *Client) u005Profile(ctx context.Context, token string) (*Profile, error) {
	eps, err := c.endpoints()
	if err != nil {
		return nil, err
	}

	user, err := c.getJSONObject(ctx, eps.user, map[string]string{
		"Authorization": "Bearer " + token,
	})
	if err != nil {
		return nil, err
	}

	var id any
	switch c.setting.Provider {
	case Clerk:
		id = user["user_id"]
	case Discord:
		id = user["id"]
	default:
		id = user["sub"]
	}
	providerUserID, _ := providerID(id)

	return &Profile{
		ID:    providerUserID,
		Name:  text(user["name"]),
		Email: text(user["email"]),
		Raw:   user,
	}, nil
}

// u005BaseURL returns the base URL the setting configures for a self-hosted
// provider, without a trailing slash. Its Socialite provider fails the login
// when the URL is missing.
func (c *Client) u005BaseURL() (string, error) {
	base := ""
	if c.setting.BaseURL != nil {
		base = strings.TrimRight(strings.TrimSpace(*c.setting.BaseURL), "/")
	}
	if base == "" {
		return "", &ProviderError{
			Provider: c.setting.Provider,
			Reason:   fmt.Sprintf("the %s provider has no base URL", c.setting.Provider),
		}
	}

	return base, nil
}
