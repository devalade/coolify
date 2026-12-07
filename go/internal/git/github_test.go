package git

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/models"
)

type p13GithubFixture struct {
	Now       string              `json:"now"`
	Scenarios []p13GithubScenario `json:"scenarios"`
}

type p13GithubAppInput struct {
	Name           string  `json:"name"`
	APIURL         string  `json:"api_url"`
	HTMLURL        string  `json:"html_url"`
	Organization   *string `json:"organization"`
	AppID          *int32  `json:"app_id"`
	InstallationID *int32  `json:"installation_id"`
	IsPublic       bool    `json:"is_public"`
	PrivateKeyID   *int64  `json:"private_key_id"`
	TeamID         int64   `json:"team_id"`
}

func (input p13GithubAppInput) model() *models.GithubApp {
	teamID := input.TeamID
	if teamID == 0 {
		teamID = 1
	}

	return &models.GithubApp{
		Name:           input.Name,
		APIURL:         input.APIURL,
		HTMLURL:        input.HTMLURL,
		Organization:   input.Organization,
		AppID:          input.AppID,
		InstallationID: input.InstallationID,
		IsPublic:       input.IsPublic,
		PrivateKeyID:   input.PrivateKeyID,
		TeamID:         teamID,
	}
}

type p13GithubScenario struct {
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	Exchanges   []p13Exchange     `json:"exchanges"`
	Want        json.RawMessage   `json:"want"`
	Error       string            `json:"error"`
	App         p13GithubAppInput `json:"app"`
	KeyTeamID   *int64            `json:"key_team_id"`
	AppID       int64             `json:"app_id"`
	Endpoint    string            `json:"endpoint"`
	Method      string            `json:"method"`
	Data        map[string]any    `json:"data"`
	Token       string            `json:"token"`
	Page        int               `json:"page"`
	Owner       string            `json:"owner"`
	Repo        string            `json:"repo"`
	Before      string            `json:"before"`
	After       string            `json:"after"`
	Sha         string            `json:"sha"`
	PullRequest int               `json:"pull_request"`
}

func p13GithubKeyText(t *testing.T) string {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", "github_app_key.pem"))
	if err != nil {
		t.Fatalf("read the fixture key: %v", err)
	}

	return string(contents)
}

func p13GithubPrivateKey(t *testing.T, scenario p13GithubScenario) *models.PrivateKey {
	t.Helper()

	teamID := int64(1)
	if scenario.KeyTeamID != nil {
		teamID = *scenario.KeyTeamID
	}

	return &models.PrivateKey{TeamID: teamID, PrivateKey: p13Encrypted(p13GithubKeyText(t))}
}

func TestGithubHTTPScenariosMatchPHP(t *testing.T) {
	var fixture p13GithubFixture
	p13ReadFixture(t, "github_http.json", &fixture)

	now := p13FixtureNow(t, fixture.Now)

	for _, scenario := range fixture.Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			client, replay := p13Client(t, scenario.Exchanges, now)
			ctx := context.Background()
			app := scenario.App.model()
			key := p13GithubPrivateKey(t, scenario)

			switch scenario.Kind {
			case "app_jwt":
				token, err := GithubJWT(p13GithubKeyText(t), scenario.AppID, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					want := p13WantString(t, scenario.Want)
					if token != want {
						t.Fatalf("JWT = %q, want the PHP token %q", token, want)
					}
					p13AssertGithubJWTClaims(t, p13GithubKeyText(t), token)
				}

			case "installation_token":
				token, err := GithubToken(ctx, client, app, key, TokenInstallation, now, 0)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					if want := p13WantString(t, scenario.Want); token != want {
						t.Fatalf("token = %q, want %q", token, want)
					}
				}

			case "api":
				result, err := GithubAPI(ctx, client, app, key, scenario.Endpoint, scenario.Method, scenario.Data, true, now, 0)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, result, scenario.Want)
				}

			case "rate_limit_message":
				response := p13ResponseOf(scenario.Exchanges[0])
				got := GithubRateLimitMessage(response, now)
				if want := p13WantString(t, scenario.Want); got != want {
					t.Fatalf("rate limit message = %q, want %q", got, want)
				}

			case "clock_in_sync":
				response := p13ResponseOf(scenario.Exchanges[0])
				p13AssertError(t, scenario.Error, GithubAssertClockInSync(response, now))

			case "repositories_page":
				repositories, err := LoadGithubRepositoriesPage(ctx, client, app, scenario.Token, scenario.Page)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					p13AssertJSON(t, repositories, scenario.Want)
				}

			case "commit_range_files":
				files, known := GithubCommitRangeFiles(ctx, client, app, key, scenario.Owner, scenario.Repo, scenario.Before, scenario.After, now)
				if !known {
					if len(scenario.Want) > 0 && string(scenario.Want) != "null" {
						t.Fatalf("files are unknown, PHP knew them: %s", scenario.Want)
					}
				} else {
					p13AssertJSON(t, files, scenario.Want)
				}

			case "commit_message":
				message, known := GithubCommitMessage(ctx, client, app, key, scenario.Owner, scenario.Repo, scenario.Sha, now)
				if !known {
					if len(scenario.Want) > 0 && string(scenario.Want) != "null" {
						t.Fatalf("message is unknown, PHP knew it: %s", scenario.Want)
					}
				} else if want := p13WantString(t, scenario.Want); message != want {
					t.Fatalf("message = %q, want %q", message, want)
				}

			case "pull_request_files":
				files, known := GithubPullRequestFiles(ctx, client, app, key, scenario.Owner, scenario.Repo, scenario.PullRequest, now)
				if !known {
					if len(scenario.Want) > 0 && string(scenario.Want) != "null" {
						t.Fatalf("files are unknown, PHP knew them: %s", scenario.Want)
					}
				} else {
					p13AssertJSON(t, files, scenario.Want)
				}

			case "app_slug":
				slug, err := GithubAppSlug(ctx, client, app, key, now)
				p13AssertError(t, scenario.Error, err)
				if err == nil {
					if want := p13WantString(t, scenario.Want); slug != want {
						t.Fatalf("slug = %q, want %q", slug, want)
					}
				}

			default:
				t.Fatalf("unknown scenario kind %q", scenario.Kind)
			}

			if scenario.Kind != "rate_limit_message" && scenario.Kind != "clock_in_sync" {
				replay.assertDone()
			}
		})
	}
}

func p13ResponseOf(exchange p13Exchange) *Response {
	headers := http.Header{}
	for name, value := range exchange.ResponseHeaders {
		headers.Set(name, value)
	}

	return &Response{
		StatusCode: exchange.Status,
		Header:     headers,
		Body:       []byte(exchange.ResponseBody),
	}
}

// p13AssertGithubJWTClaims verifies the PHP token with the fixture key and
// checks the claims the PHP helper signs.
func p13AssertGithubJWTClaims(t *testing.T, keyText, token string) {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts, want 3", len(parts))
	}

	block, _ := pem.Decode([]byte(keyText))
	if block == nil {
		t.Fatal("the fixture key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse the fixture key: %v", err)
	}
	signingKey, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		t.Fatal("the fixture key is not RSA")
	}

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode the JWT signature: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&signingKey.PublicKey, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatalf("the PHP JWT signature does not verify: %v", err)
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode the JWT claims: %v", err)
	}
	var claims struct {
		Issuer    string `json:"iss"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("decode the JWT claims: %v", err)
	}
	if claims.Issuer == "" || claims.ExpiresAt-claims.IssuedAt != 9*60 {
		t.Fatalf("unexpected JWT claims: %+v", claims)
	}
}
