package git

import (
	"context"
	"encoding/json"
	"testing"

	"app/models"
)

type p13GitlabFixture struct {
	Now          string              `json:"now"`
	Scenarios    []p13GitlabScenario `json:"scenarios"`
	ProviderUser p13GitlabUserRecord `json:"provider_user"`
}

type p13GitlabUserRecord struct {
	Host      string          `json:"host"`
	Token     string          `json:"token"`
	Exchanges []p13Exchange   `json:"exchanges"`
	Want      json.RawMessage `json:"want"`
}

type p13GitlabAppInput struct {
	Name         string  `json:"name"`
	HTMLURL      string  `json:"html_url"`
	APIURL       string  `json:"api_url"`
	ClientID     *string `json:"client_id"`
	ClientSecret string  `json:"client_secret"`
	RedirectURI  *string `json:"redirect_uri"`
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	ExpiresAt    *int32  `json:"expires_at"`
	GroupName    *string `json:"group_name"`
	TeamID       int64   `json:"team_id"`
}

func (input p13GitlabAppInput) model() *models.GitlabApp {
	teamID := input.TeamID
	if teamID == 0 {
		teamID = 1
	}

	return &models.GitlabApp{
		Name:         input.Name,
		HTMLURL:      input.HTMLURL,
		APIURL:       input.APIURL,
		ClientID:     input.ClientID,
		ClientSecret: p13Encrypted(input.ClientSecret),
		RedirectURI:  input.RedirectURI,
		AccessToken:  p13Encrypted(input.AccessToken),
		RefreshToken: p13Encrypted(input.RefreshToken),
		ExpiresAt:    input.ExpiresAt,
		GroupName:    input.GroupName,
		TeamID:       teamID,
	}
}

type p13GitlabScenario struct {
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Exchanges []p13Exchange     `json:"exchanges"`
	Want      json.RawMessage   `json:"want"`
	Error     string            `json:"error"`
	App       p13GitlabAppInput `json:"app"`
	Endpoint  string            `json:"endpoint"`
	Method    string            `json:"method"`
	Data      map[string]any    `json:"data"`
	Page      int               `json:"page"`
	ProjectID int               `json:"project_id"`
}

type p13TokenWant struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresAt    int64  `json:"expires_at"`
	ExpiresIn    int64  `json:"expires_in"`
}

func TestGitlabHTTPScenariosMatchPHP(t *testing.T) {
	var fixture p13GitlabFixture
	p13ReadFixture(t, "gitlab_http.json", &fixture)

	now := p13FixtureNow(t, fixture.Now)

	for _, scenario := range fixture.Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			client, replay := p13Client(t, scenario.Exchanges, now)
			ctx := context.Background()
			app := scenario.App.model()

			switch scenario.Kind {
			case "refresh":
				tokens, err := RefreshGitlabToken(ctx, client, app, now)
				p13AssertError(t, scenario.Error, err)
				if err != nil {
					break
				}

				var want p13TokenWant
				if err := json.Unmarshal(scenario.Want, &want); err != nil {
					t.Fatalf("decode the fixture token set: %v", err)
				}

				if tokens == nil {
					if app.AccessToken.Value != want.AccessToken || app.RefreshToken.Value != want.RefreshToken {
						t.Fatalf("the token was refreshed, PHP kept it: %+v", want)
					}
					if app.ExpiresAt == nil || int64(*app.ExpiresAt) != want.ExpiresAt {
						t.Fatalf("the expiry moved, PHP kept %d", want.ExpiresAt)
					}

					break
				}

				if tokens.AccessToken != want.AccessToken || tokens.RefreshToken != want.RefreshToken {
					t.Fatalf("refreshed tokens = %+v, want %+v", tokens, want)
				}
				if tokens.ExpiresAt != now.Unix()+want.ExpiresIn {
					t.Fatalf("refreshed expiry = %d, want now + %d", tokens.ExpiresAt, want.ExpiresIn)
				}

			case "api":
				result, err := GitlabAPI(ctx, client, app, scenario.Endpoint, scenario.Method, scenario.Data, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, result, scenario.Want)
				}

			case "repositories":
				repositories, err := LoadGitlabRepositories(ctx, client, app, scenario.Page, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, repositories, scenario.Want)
				}

			case "branches":
				branches, err := LoadGitlabBranches(ctx, client, app, scenario.ProjectID, scenario.Page, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, branches, scenario.Want)
				}

			default:
				t.Fatalf("unknown scenario kind %q", scenario.Kind)
			}

			replay.assertDone()
		})
	}

	t.Run("provider_user", func(t *testing.T) {
		client, replay := p13Client(t, fixture.ProviderUser.Exchanges, now)
		user, err := GitlabUser(context.Background(), client, fixture.ProviderUser.Host, fixture.ProviderUser.Token)
		p13AssertError(t, "", err)
		p13AssertJSON(t, user, fixture.ProviderUser.Want)
		replay.assertDone()
	})
}
