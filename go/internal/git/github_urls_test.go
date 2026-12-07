package git

import (
	"testing"

	"app/models"
)

type p13GithubURLs struct {
	URLHost []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"url_host"`

	URLOrigin []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
		Error string `json:"error"`
	} `json:"url_origin"`

	DotComHost []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"dot_com_host"`

	GheDotComHost []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"ghe_dot_com_host"`

	CloudFamilyHost []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"cloud_family_host"`

	EnterpriseServerHost []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"enterprise_server_host"`

	APIURL []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"api_url"`

	NormalizeOrganization []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"normalize_organization"`

	EncodeSegment []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"encode_segment"`

	Kebab []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"kebab"`

	InstallationPath []struct {
		Name         string  `json:"name"`
		HTMLURL      string  `json:"html_url"`
		Organization *string `json:"organization"`
		State        string  `json:"state"`
		Want         string  `json:"want"`
	} `json:"installation_path"`

	PermissionsPath []struct {
		Name         string  `json:"name"`
		HTMLURL      string  `json:"html_url"`
		Organization *string `json:"organization"`
		Want         string  `json:"want"`
	} `json:"permissions_path"`

	PrivateKeyBelongs []struct {
		KeyTeamID int64 `json:"key_team_id"`
		AppTeamID int64 `json:"app_team_id"`
		NoKey     bool  `json:"no_key"`
		Want      bool  `json:"want"`
	} `json:"private_key_belongs"`
}

func TestGithubURLHelpersMatchPHP(t *testing.T) {
	var fixture p13GithubURLs
	p13ReadFixture(t, "github_urls.json", &fixture)

	for _, c := range fixture.URLHost {
		if got := GithubURLHost(c.Input); got != c.Want {
			t.Errorf("GithubURLHost(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.URLOrigin {
		got, err := GithubURLOrigin(c.Input)
		if c.Error != "" {
			if err == nil || err.Error() != c.Error {
				t.Errorf("GithubURLOrigin(%q) error = %v, want %q", c.Input, err, c.Error)
			}

			continue
		}
		if err != nil {
			t.Errorf("GithubURLOrigin(%q): %v", c.Input, err)

			continue
		}
		if got != c.Want {
			t.Errorf("GithubURLOrigin(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.DotComHost {
		if got := IsGithubDotComHost(c.Input); got != c.Want {
			t.Errorf("IsGithubDotComHost(%q) = %v, want %v", c.Input, got, c.Want)
		}
	}
	for _, c := range fixture.GheDotComHost {
		if got := IsGheDotComHost(c.Input); got != c.Want {
			t.Errorf("IsGheDotComHost(%q) = %v, want %v", c.Input, got, c.Want)
		}
	}
	for _, c := range fixture.CloudFamilyHost {
		if got := IsGithubCloudFamilyHost(c.Input); got != c.Want {
			t.Errorf("IsGithubCloudFamilyHost(%q) = %v, want %v", c.Input, got, c.Want)
		}
	}
	for _, c := range fixture.EnterpriseServerHost {
		if got := IsGithubEnterpriseServerHost(c.Input); got != c.Want {
			t.Errorf("IsGithubEnterpriseServerHost(%q) = %v, want %v", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.APIURL {
		got, err := GithubAPIURLFromHTMLURL(c.Input)
		if err != nil {
			t.Errorf("GithubAPIURLFromHTMLURL(%q): %v", c.Input, err)

			continue
		}
		if got != c.Want {
			t.Errorf("GithubAPIURLFromHTMLURL(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.NormalizeOrganization {
		if got := NormalizeGithubOrganization(c.Input); got != c.Want {
			t.Errorf("NormalizeGithubOrganization(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.EncodeSegment {
		if got := EncodeGithubPathSegment(c.Input); got != c.Want {
			t.Errorf("EncodeGithubPathSegment(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.Kebab {
		if got := kebab(c.Input); got != c.Want {
			t.Errorf("kebab(%q) = %q, want %q", c.Input, got, c.Want)
		}
	}

	for _, c := range fixture.InstallationPath {
		app := &models.GithubApp{Name: c.Name, HTMLURL: c.HTMLURL, Organization: c.Organization}
		got, err := GithubInstallationPath(app, c.State)
		if err != nil {
			t.Errorf("GithubInstallationPath(%q): %v", c.HTMLURL, err)

			continue
		}
		if got != c.Want {
			t.Errorf("GithubInstallationPath(%q, %q, %q) = %q, want %q", c.HTMLURL, c.Name, c.State, got, c.Want)
		}
	}

	for _, c := range fixture.PermissionsPath {
		app := &models.GithubApp{Name: c.Name, HTMLURL: c.HTMLURL, Organization: c.Organization}
		if got := GithubPermissionsPath(app); got != c.Want {
			t.Errorf("GithubPermissionsPath(%q, %q) = %q, want %q", c.HTMLURL, c.Name, got, c.Want)
		}
	}
}

func TestPrivateKeyBelongsToSourceTeam(t *testing.T) {
	var fixture p13GithubURLs
	p13ReadFixture(t, "github_urls.json", &fixture)

	for _, c := range fixture.PrivateKeyBelongs {
		key := &models.PrivateKey{TeamID: c.KeyTeamID, PrivateKey: p13Encrypted("pem")}
		if c.NoKey {
			key = nil
		}

		github := &models.GithubApp{TeamID: c.AppTeamID}
		if got := GithubPrivateKey(github, key) != nil; got != c.Want {
			t.Errorf("GithubPrivateKey(key team %d, app team %d, no key %v) = %v, want %v", c.KeyTeamID, c.AppTeamID, c.NoKey, got, c.Want)
		}

		gitlab := &models.GitlabApp{TeamID: c.AppTeamID}
		if got := GitlabPrivateKey(gitlab, key) != nil; got != c.Want {
			t.Errorf("GitlabPrivateKey(key team %d, app team %d, no key %v) = %v, want %v", c.KeyTeamID, c.AppTeamID, c.NoKey, got, c.Want)
		}

		gitea := &models.GiteaApp{TeamID: c.AppTeamID}
		if got := GiteaPrivateKey(gitea, key) != nil; got != c.Want {
			t.Errorf("GiteaPrivateKey(key team %d, app team %d, no key %v) = %v, want %v", c.KeyTeamID, c.AppTeamID, c.NoKey, got, c.Want)
		}
	}
}
