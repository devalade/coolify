package commands

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	laravel "go.laravel.com"

	"app/models"
)

// RekeyOauthIdentities moves linked OAuth identities to a new provider
// instance key after the provider instance was renamed.
type RekeyOauthIdentities struct {
	From  string
	To    string
	Force bool
}

func (*RekeyOauthIdentities) Name() string {
	return "oauth:rekey"
}

func (*RekeyOauthIdentities) Description() string {
	return "Move linked OAuth identities to a new provider instance key after the same instance was renamed"
}

func (*RekeyOauthIdentities) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "provider", Description: "The OAuth provider, e.g. gitlab or azure", Required: true}}
}

func (c *RekeyOauthIdentities) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.From, "from", "", "The previous base URL, tenant, or OIDC issuer")
	flags.StringVar(&c.To, "to", "", "The new base URL, tenant, or OIDC issuer (defaults to the configured instance)")
	flags.BoolVar(&c.Force, "force", false, "Rekey without asking for confirmation")
}

func (c *RekeyOauthIdentities) Run(ctx context.Context, con *console.Console) error {
	if len(con.Args) < 1 {
		return console.Usagef("the argument `provider` is required")
	}

	provider := con.Args[0]
	from := j05InstanceKey(provider, j05NilIfEmpty(c.From))

	var to *string
	if c.To != "" {
		to = j05InstanceKey(provider, &c.To)
	} else {
		to = j05ConfiguredInstanceKey(ctx, provider)
	}

	if from == nil || to == nil {
		con.Error("Could not determine the instance key. Pass --from and, if the provider is not configured, --to.")

		return console.Exit(1)
	}

	if *from == *to {
		con.Info("The previous and new instance keys are the same.")

		return nil
	}

	count, err := db.Table("oauth_identities").
		WhereEq("provider", provider).
		WhereEq("issuer", *from).
		Count(ctx)
	if err != nil {
		return fmt.Errorf("count the %s identities: %w", provider, err)
	}
	if count == 0 {
		con.Infof("No %s identities use %s.", provider, *from)

		return nil
	}

	question := fmt.Sprintf("Move %d %s %s from %s to %s?", count, provider, str.Plural("identity", count), *from, *to)
	if !c.Force {
		confirmed, err := con.Confirm(ctx, question, false)
		if err != nil {
			return err
		}
		if !confirmed {
			return console.Exit(1)
		}
	}

	conflicts, err := db.Table("oauth_identities").
		WhereEq("provider", provider).
		WhereEq("issuer", *to).
		WhereIn("provider_user_id", db.Table("oauth_identities").
			Select("provider_user_id").
			WhereEq("provider", provider).
			WhereEq("issuer", *from)).
		Count(ctx)
	if err != nil {
		return fmt.Errorf("count the %s identities already under %s: %w", provider, *to, err)
	}
	if conflicts > 0 {
		con.Errorf("%d identities already exist under %s. Nothing was changed.", conflicts, *to)

		return console.Exit(1)
	}

	updated, err := db.Table("oauth_identities").
		WhereEq("provider", provider).
		WhereEq("issuer", *from).
		Update(ctx, db.Values{"issuer": *to})
	if err != nil {
		return fmt.Errorf("move the %s identities: %w", provider, err)
	}

	con.Infof("Moved %d %s %s to %s.", updated, provider, str.Plural("identity", int(updated)), *to)

	return nil
}

// j05SelfHostableProviders are the providers that a base URL identifies, and
// the base URL used when none is configured.
var j05SelfHostableProviders = map[string]string{
	"authentik": "",
	"clerk":     "",
	"gitlab":    "https://gitlab.com",
	"zitadel":   "",
}

// j05AzureMultiTenantEndpoints accept users from any Azure tenant, so their
// object ids share one stable instance key.
var j05AzureMultiTenantEndpoints = []string{"common", "organizations", "consumers"}

func j05NilIfEmpty(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}

func j05InstanceKey(provider string, value *string) *string {
	if value == nil {
		return nil
	}

	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	if provider == models.OauthProviderOIDC {
		return &trimmed
	}

	return j05IssuerForProvider(provider, &trimmed, &trimmed)
}

func j05IssuerForSetting(setting models.OauthSetting) *string {
	return j05IssuerForProvider(setting.Provider, setting.BaseURL, setting.Tenant)
}

// j05IssuerForProvider computes the instance key stored in
// oauth_identities.issuer, as OauthIdentityIssuer::forProvider does.
func j05IssuerForProvider(provider string, baseURL, tenant *string) *string {
	if provider == models.OauthProviderOIDC {
		return nil
	}

	if fallback, selfHostable := j05SelfHostableProviders[provider]; selfHostable {
		value := ""
		if baseURL != nil {
			value = strings.TrimSpace(*baseURL)
		}
		if value == "" {
			value = fallback
		}

		return j05NormalizeBaseURL(value)
	}

	if provider == "azure" {
		value := ""
		if tenant != nil {
			value = strings.ToLower(strings.TrimSpace(*tenant))
		}
		if value == "" || slices.Contains(j05AzureMultiTenantEndpoints, value) {
			key := "azure"

			return &key
		}

		return &value
	}

	key := provider

	return &key
}

// j05NormalizeBaseURL lowercases the scheme and host, drops default ports,
// credentials, query, and fragment, and keeps the path without a trailing
// slash.
func j05NormalizeBaseURL(baseURL string) *string {
	value := strings.TrimSpace(baseURL)
	if value == "" {
		return nil
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.Scheme == "" {
		return nil
	}

	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}

	normalized := scheme + "://" + host
	if port != "" {
		normalized += ":" + port
	}
	normalized += strings.TrimRight(parsed.Path, "/")

	return &normalized
}

// j05ConfiguredInstanceKey returns the instance key of the configured
// provider, or nil when the provider is not configured or is generic OIDC.
func j05ConfiguredInstanceKey(ctx context.Context, provider string) *string {
	setting, err := model.Query[models.OauthSetting]().WhereEq("provider", provider).First(ctx)
	if err != nil {
		return nil
	}
	if provider == models.OauthProviderOIDC {
		return nil
	}

	return j05IssuerForSetting(setting)
}
