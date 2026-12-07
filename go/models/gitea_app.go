package models

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// GiteaApp is a Gitea source a team deploys from.
type GiteaApp struct {
	ID            int64                    `json:"id"`
	UUID          string                   `json:"uuid"`
	Name          string                   `json:"name"`
	Organization  *string                  `json:"organization"`
	APIURL        string                   `json:"api_url" db:"api_url"`
	HTMLURL       string                   `json:"html_url" db:"html_url"`
	CustomPort    int32                    `json:"custom_port" db:",default"`
	CustomUser    string                   `json:"custom_user" db:",default"`
	IsSystemWide  bool                     `json:"is_system_wide" db:",default"`
	IsPublic      bool                     `json:"is_public" db:",default"`
	ClientID      *string                  `json:"client_id"`
	ClientSecret  *crypt.Encrypted[string] `json:"-"`
	AccessToken   *crypt.Encrypted[string] `json:"-"`
	RefreshToken  *crypt.Encrypted[string] `json:"-"`
	ExpiresAt     *int32                   `json:"expires_at"`
	RedirectURI   *string                  `json:"redirect_uri"`
	WebhookSecret *crypt.Encrypted[string] `json:"-"`
	PrivateKeyID  *int64                   `json:"private_key_id"`
	TeamID        int64                    `json:"team_id"`
	CreatedAt     *time.Time               `json:"created_at"`
	UpdatedAt     *time.Time               `json:"updated_at"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (a *GiteaApp) Creating(_ context.Context) error {
	if a.UUID == "" {
		a.UUID = newPublicID()
	}

	return nil
}

// FindGiteaAppBySignature returns the source whose webhook secret signed
// payload. Encrypted secrets cannot be matched with SQL, so every source with a
// secret is checked.
func FindGiteaAppBySignature(ctx context.Context, payload, signature string) (*GiteaApp, error) {
	if signature == "" {
		return nil, &db.NotFoundError{Table: "gitea_apps"}
	}

	apps, err := model.Query[GiteaApp]().WhereNotNull("webhook_secret").Get(ctx)
	if err != nil {
		return nil, err
	}
	for i := range apps {
		secret := apps[i].WebhookSecret
		if secret == nil || secret.Value == "" {
			continue
		}
		mac := hmac.New(sha256.New, []byte(secret.Value))
		mac.Write([]byte(payload))
		if hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
			return &apps[i], nil
		}
	}

	return nil, &db.NotFoundError{Table: "gitea_apps"}
}

// GiteaAppsOwnedByTeam keeps a team's Gitea sources and the instance-wide ones.
func GiteaAppsOwnedByTeam(teamID int64) func(*model.Builder[GiteaApp]) *model.Builder[GiteaApp] {
	return func(q *model.Builder[GiteaApp]) *model.Builder[GiteaApp] {
		return q.WhereGroup(func(group *model.Builder[GiteaApp]) *model.Builder[GiteaApp] {
			return group.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
		})
	}
}

// GiteaAppsPrivate keeps the connected private Gitea sources a team can see.
func GiteaAppsPrivate(teamID int64) func(*model.Builder[GiteaApp]) *model.Builder[GiteaApp] {
	return func(q *model.Builder[GiteaApp]) *model.Builder[GiteaApp] {
		return GiteaAppsOwnedByTeam(teamID)(q).
			WhereEq("is_public", false).
			WhereNotNull("access_token")
	}
}

// IsConnected reports whether the source has the OAuth tokens a clone needs.
func (a *GiteaApp) IsConnected() bool {
	return filledEncrypted(a.AccessToken) && filledEncrypted(a.RefreshToken)
}

// AllowsRepositoryOwner reports whether the organization field limits the
// source to the owner's repositories. An empty field allows every owner.
func (a *GiteaApp) AllowsRepositoryOwner(owner *string) bool {
	var organizations []string
	for _, organization := range strings.Split(derefString(a.Organization), ",") {
		if organization = strings.ToLower(strings.TrimSpace(organization)); organization != "" {
			organizations = append(organizations, organization)
		}
	}
	if len(organizations) == 0 {
		return true
	}

	return slices.Contains(organizations, strings.ToLower(derefString(owner)))
}

// APIURLBase returns the Gitea API root for the source's URL.
func (a *GiteaApp) APIURLBase() string {
	apiURL := strings.TrimRight(a.APIURL, "/")
	if !strings.Contains(apiURL, "/api/v1") {
		apiURL += "/api/v1"
	}

	return apiURL
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
