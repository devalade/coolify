package git

import (
	"context"
	"encoding/json"
	"testing"

	"app/models"
)

type p13GiteaFixture struct {
	Now       string             `json:"now"`
	Scenarios []p13GiteaScenario `json:"scenarios"`
}

type p13GiteaAppInput struct {
	Name         string  `json:"name"`
	HTMLURL      string  `json:"html_url"`
	APIURL       string  `json:"api_url"`
	ClientID     *string `json:"client_id"`
	ClientSecret string  `json:"client_secret"`
	RedirectURI  *string `json:"redirect_uri"`
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	ExpiresAt    *int32  `json:"expires_at"`
	Organization *string `json:"organization"`
	TeamID       int64   `json:"team_id"`
}

func (input p13GiteaAppInput) model() *models.GiteaApp {
	teamID := input.TeamID
	if teamID == 0 {
		teamID = 1
	}

	return &models.GiteaApp{
		Name:         input.Name,
		HTMLURL:      input.HTMLURL,
		APIURL:       input.APIURL,
		ClientID:     input.ClientID,
		ClientSecret: p13Encrypted(input.ClientSecret),
		RedirectURI:  input.RedirectURI,
		AccessToken:  p13Encrypted(input.AccessToken),
		RefreshToken: p13Encrypted(input.RefreshToken),
		ExpiresAt:    input.ExpiresAt,
		Organization: input.Organization,
		TeamID:       teamID,
	}
}

type p13GiteaScenario struct {
	Kind      string           `json:"kind"`
	Name      string           `json:"name"`
	Exchanges []p13Exchange    `json:"exchanges"`
	Want      json.RawMessage  `json:"want"`
	Error     string           `json:"error"`
	App       p13GiteaAppInput `json:"app"`
	Endpoint  string           `json:"endpoint"`
	Method    string           `json:"method"`
	Data      map[string]any   `json:"data"`
	Page      int              `json:"page"`
	FullName  string           `json:"full_name"`
}

func TestGiteaHTTPScenariosMatchPHP(t *testing.T) {
	var fixture p13GiteaFixture
	p13ReadFixture(t, "gitea_http.json", &fixture)

	now := p13FixtureNow(t, fixture.Now)

	for _, scenario := range fixture.Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			client, replay := p13Client(t, scenario.Exchanges, now)
			ctx := context.Background()
			app := scenario.App.model()

			switch scenario.Kind {
			case "refresh":
				tokens, err := RefreshGiteaToken(ctx, client, app, now)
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
				result, err := GiteaAPI(ctx, client, app, scenario.Endpoint, scenario.Method, scenario.Data, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, result, scenario.Want)
				}

			case "repositories":
				repositories, err := LoadGiteaRepositories(ctx, client, app, scenario.Page, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, repositories, scenario.Want)
				}

			case "branches":
				branches, err := LoadGiteaBranches(ctx, client, app, scenario.FullName, scenario.Page, now)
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
}
