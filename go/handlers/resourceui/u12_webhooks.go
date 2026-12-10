package resourceui

// U-12: the webhooks screen, ported from
// App\Livewire\Project\Shared\Webhooks.

import (
	"crypto/subtle"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
)

// u12WebhookMinLength is ManualWebhookSecret::MIN_LENGTH.
const u12WebhookMinLength = 16

type u12WebhookProvider struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Secret      string `json:"secret"`
}

type u12WebhooksProps struct {
	DeployURL     string               `json:"deployUrl"`
	APIEnabled    bool                 `json:"apiEnabled"`
	IsApplication bool                 `json:"isApplication"`
	Mode          string               `json:"mode"`
	Providers     []u12WebhookProvider `json:"providers"`
	GitlabApp     string               `json:"gitlabAppUrl"`
	CanUpdate     bool                 `json:"canUpdate"`
}

type u12SecretField struct {
	Key         string
	Name        string
	Column      string
	Description string
}

var u12SecretFields = []u12SecretField{
	{"github", "GitHub", "manual_webhook_secret_github", "Accepts JSON or form-urlencoded webhook payloads."},
	{"gitlab", "GitLab", "manual_webhook_secret_gitlab", "Use the same secret when configuring the webhook in GitLab."},
	{"bitbucket", "Bitbucket", "manual_webhook_secret_bitbucket", "Use the same secret when configuring the webhook in Bitbucket."},
	{"gitea", "Gitea", "manual_webhook_secret_gitea", "Use the same secret when configuring the webhook in Gitea."},
}

func u12StoredSecret(app *models.Application, key string) string {
	var secret *crypt.Encrypted[string]
	switch key {
	case "github":
		secret = app.ManualWebhookSecretGithub
	case "gitlab":
		secret = app.ManualWebhookSecretGitlab
	case "bitbucket":
		secret = app.ManualWebhookSecretBitbucket
	case "gitea":
		secret = app.ManualWebhookSecretGitea
	}
	if secret == nil {
		return ""
	}

	return secret.Value
}

// u12BaseURL is base_url(): the instance domain, else the public address with
// the app port, else the app URL.
func u12BaseURL(r *web.Request) string {
	settings, err := models.InstanceSettingsFor(r.Context())
	if err == nil {
		if settings.FQDN != nil && *settings.FQDN != "" {
			return strings.TrimRight(*settings.FQDN, "/")
		}
		port := os.Getenv("APP_PORT")
		if port == "" {
			port = "8000"
		}
		if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
			return "http://" + *settings.PublicIpv4 + ":" + port
		}
		if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
			return "http://[" + *settings.PublicIpv6 + "]:" + port
		}
	}

	return strings.TrimRight(os.Getenv("APP_URL"), "/")
}

// U12Webhooks answers GET of the webhooks screen.
func U12Webhooks(r *web.Request) *web.Response {
	return u12Show(r, u12AnyKind, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		canUpdate, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		base := u12BaseURL(r)
		props := u12WebhooksProps{
			DeployURL:     fmt.Sprintf("%s/api/v1/deploy?uuid=%s&force=false", base, page.Resource.UUID),
			IsApplication: page.Resource.Kind == kindApplication,
			Mode:          "none",
			Providers:     []u12WebhookProvider{},
			CanUpdate:     canUpdate,
		}
		if settings, err := models.InstanceSettingsFor(r.Context()); err == nil {
			props.APIEnabled = settings.IsAPIEnabled
		}

		if app := page.Resource.Application; app != nil {
			manual := app.SourceID == nil || *app.SourceID == 0
			switch {
			case app.GitBased() && manual:
				props.Mode = "manual"
				for _, field := range u12SecretFields {
					provider := u12WebhookProvider{
						Key:         field.Key,
						Name:        field.Name,
						URL:         fmt.Sprintf("%s/webhooks/source/%s/events/manual", base, field.Key),
						Description: field.Description,
					}
					if canUpdate {
						provider.Secret = u12StoredSecret(app, field.Key)
					}
					props.Providers = append(props.Providers, provider)
				}
			case app.SourceType != nil && *app.SourceType == models.GitlabAppMorphName:
				props.Mode = "gitlab-app"
				props.GitlabApp = base + "/webhooks/source/gitlab/events"
			default:
				props.Mode = "managed"
			}
		}

		return "Project/Shared/Resource/Webhooks", inertia.Props{"webhooks": props}, nil
	})
}

// U12WebhooksSave answers the secrets form. Only a secret that changed is
// validated, so an older short secret keeps saving until it is changed.
func U12WebhooksSave(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	var form struct {
		Github    *string `json:"github"`
		Gitlab    *string `json:"gitlab"`
		Bitbucket *string `json:"bitbucket"`
		Gitea     *string `json:"gitea"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	submitted := map[string]*string{"github": form.Github, "gitlab": form.Gitlab, "bitbucket": form.Bitbucket, "gitea": form.Gitea}

	var invalid validation.Errors
	values := db.Values{}
	for _, field := range u12SecretFields {
		value := submitted[field.Key]
		if value == nil {
			continue
		}
		current := u12StoredSecret(page.Resource.Application, field.Key)
		if *value != current && *value != "" && len([]rune(*value)) < u12WebhookMinLength {
			invalid.Add(field.Key, fmt.Sprintf("The %s webhook secret must be at least %d characters.", field.Name, u12WebhookMinLength))

			continue
		}
		if subtle.ConstantTimeCompare([]byte(*value), []byte(current)) == 1 {
			continue
		}
		values[field.Column] = u12SecretValue(*value)
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	if len(values) > 0 {
		values["updated_at"] = date.Now(r.Context())
		if _, err := db.Table("applications").WhereEq("id", page.Resource.ID).Update(r.Context(), values); err != nil {
			return web.Fail(fmt.Errorf("save the webhook secrets of application %s: %w", page.Resource.UUID, err))
		}
	}
	u12Toast(r, "success", "Webhook secrets saved.")

	return u12Back(page, "webhooks")
}

func u12SecretValue(secret string) any {
	if secret == "" {
		return nil
	}

	return crypt.NewEncrypted(secret)
}

// U12WebhooksGenerate answers the generate button: a random secret, saved at once.
func U12WebhooksGenerate(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12OnlyApplication)
	if failure != nil {
		return failure
	}
	var form struct {
		Provider string `json:"provider"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	for _, field := range u12SecretFields {
		if field.Key != form.Provider {
			continue
		}
		if _, err := db.Table("applications").WhereEq("id", page.Resource.ID).Update(r.Context(), db.Values{
			field.Column: crypt.NewEncrypted(str.Random(40)),
			"updated_at": date.Now(r.Context()),
		}); err != nil {
			return web.Fail(fmt.Errorf("generate the %s webhook secret of application %s: %w", field.Key, page.Resource.UUID, err))
		}
		u12Toast(r, "success", fmt.Sprintf("New %s webhook secret generated and saved.", field.Name))

		return u12Back(page, "webhooks")
	}

	return web.Invalid("provider", "Unknown webhook provider.")
}
