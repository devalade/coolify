package models

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// GitlabApp is a GitLab source a team deploys from.
type GitlabApp struct {
	ID              int64                    `json:"id"`
	UUID            string                   `json:"uuid"`
	Name            string                   `json:"name"`
	Organization    *string                  `json:"organization"`
	APIURL          string                   `json:"api_url" db:"api_url"`
	HTMLURL         string                   `json:"html_url" db:"html_url"`
	CustomPort      int32                    `json:"custom_port" db:",default"`
	CustomUser      string                   `json:"custom_user" db:",default"`
	IsSystemWide    bool                     `json:"is_system_wide" db:",default"`
	IsPublic        bool                     `json:"is_public" db:",default"`
	AppID           *int32                   `json:"app_id"`
	AppSecret       *crypt.Encrypted[string] `json:"-"`
	OauthID         *int32                   `json:"oauth_id"`
	GroupName       *string                  `json:"group_name"`
	PublicKey       *string                  `json:"public_key"`
	WebhookTokenRaw *string                  `json:"-" db:"webhook_token"`
	DeployKeyID     *int32                   `json:"deploy_key_id"`
	PrivateKeyID    *int64                   `json:"private_key_id"`
	TeamID          int64                    `json:"team_id"`
	CreatedAt       *time.Time               `json:"created_at"`
	UpdatedAt       *time.Time               `json:"updated_at"`
	ClientID        *string                  `json:"client_id"`
	ClientSecret    *crypt.Encrypted[string] `json:"-"`
	AccessToken     *crypt.Encrypted[string] `json:"-"`
	RefreshToken    *crypt.Encrypted[string] `json:"-"`
	ExpiresAt       *int32                   `json:"expires_at"`
	RedirectURI     *string                  `json:"redirect_uri"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert and
// encrypts a webhook token that was set as plaintext.
func (a *GitlabApp) Creating(ctx context.Context) error {
	if a.UUID == "" {
		a.UUID = newPublicID()
	}

	return encryptWebhookToken(ctx, a.WebhookTokenRaw)
}

// Updating encrypts a webhook token the caller wrote as plaintext.
func (a *GitlabApp) Updating(ctx context.Context, values db.Values) error {
	if token, ok := values["webhook_token"].(string); ok && token != "" {
		encrypted, err := encryptedWebhookToken(ctx, token)
		if err != nil {
			return err
		}
		values["webhook_token"] = encrypted
	}

	return nil
}

// WebhookToken returns the token a webhook URL carries. Rows written before
// the column was encrypted still hold the token as plaintext, so a value that
// does not decrypt is returned as it is stored.
func (a *GitlabApp) WebhookToken(ctx context.Context) (string, error) {
	if a.WebhookTokenRaw == nil || *a.WebhookTokenRaw == "" {
		return "", nil
	}

	plain, err := crypt.DecryptString(ctx, *a.WebhookTokenRaw)
	if err != nil {
		return *a.WebhookTokenRaw, nil
	}

	return plain, nil
}

// SetWebhookToken encrypts token into the column. Save the model afterward.
func (a *GitlabApp) SetWebhookToken(ctx context.Context, token string) error {
	if token == "" {
		a.WebhookTokenRaw = nil

		return nil
	}

	encrypted, err := encryptedWebhookToken(ctx, token)
	if err != nil {
		return err
	}
	a.WebhookTokenRaw = &encrypted

	return nil
}

func encryptWebhookToken(ctx context.Context, value *string) error {
	if value == nil || *value == "" {
		return nil
	}

	encrypted, err := encryptedWebhookToken(ctx, *value)
	if err != nil {
		return err
	}
	*value = encrypted

	return nil
}

// encryptedWebhookToken encrypts value unless it is already an encrypted
// payload, so a save never encrypts a token twice.
func encryptedWebhookToken(ctx context.Context, value string) (string, error) {
	if _, err := crypt.DecryptString(ctx, value); err == nil {
		return value, nil
	}

	encrypted, err := crypt.EncryptString(ctx, value)
	if err != nil {
		return "", fmt.Errorf("encrypt gitlab webhook token: %w", err)
	}

	return encrypted, nil
}

// FindGitlabAppByWebhookToken returns the source whose webhook token is token.
// Encrypted values cannot be matched with SQL, so every source is checked.
func FindGitlabAppByWebhookToken(ctx context.Context, token string) (*GitlabApp, error) {
	if token == "" {
		return nil, &db.NotFoundError{Table: "gitlab_apps"}
	}

	apps, err := model.Query[GitlabApp]().Get(ctx)
	if err != nil {
		return nil, err
	}
	for i := range apps {
		plain, err := apps[i].WebhookToken(ctx)
		if err != nil {
			return nil, err
		}
		if plain != "" && subtle.ConstantTimeCompare([]byte(plain), []byte(token)) == 1 {
			return &apps[i], nil
		}
	}

	return nil, &db.NotFoundError{Table: "gitlab_apps"}
}

// GitlabAppsOwnedByTeam keeps a team's GitLab sources and the instance-wide ones.
func GitlabAppsOwnedByTeam(teamID int64) func(*model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
	return func(q *model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
		return q.WhereGroup(func(group *model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
			return group.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
		})
	}
}

// GitlabAppsPublic keeps the public GitLab sources a team can see.
func GitlabAppsPublic(teamID int64) func(*model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
	return func(q *model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
		return GitlabAppsOwnedByTeam(teamID)(q).WhereEq("is_public", true)
	}
}

// GitlabAppsPrivate keeps the connected private GitLab sources a team can see.
func GitlabAppsPrivate(teamID int64) func(*model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
	return func(q *model.Builder[GitlabApp]) *model.Builder[GitlabApp] {
		return GitlabAppsOwnedByTeam(teamID)(q).
			WhereEq("is_public", false).
			WhereNotNull("access_token")
	}
}

// IsConnected reports whether the source has the OAuth tokens a clone needs.
func (a *GitlabApp) IsConnected() bool {
	return filledEncrypted(a.AccessToken) && filledEncrypted(a.RefreshToken)
}

// APIURLBase returns the GitLab API root for the source's URL.
func (a *GitlabApp) APIURLBase() string {
	apiURL := strings.TrimRight(a.APIURL, "/")
	if !strings.Contains(apiURL, "/api/v4") {
		apiURL += "/api/v4"
	}

	return apiURL
}

func filledEncrypted(value *crypt.Encrypted[string]) bool {
	return value != nil && value.Value != ""
}
