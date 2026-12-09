package middleware

import (
	"fmt"
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/internal/webauthn"
	"app/models"
)

// U003ConfigurePasskeys guards the passkey routes of task U0-03, as
// App\Http\Middleware\ConfigurePasskeys does: an instance with passkeys turned
// off, or an address that cannot hold a passkey because it is not the HTTPS
// host of the instance, answers 404 instead of starting a ceremony.
type U003ConfigurePasskeys struct{}

// Handle resolves the relying party for the request and stores it.
func (U003ConfigurePasskeys) Handle(r *web.Request, next web.Next) *web.Response {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the instance settings: %w", err))
	}
	if !settings.IsPasskeyEnabled {
		return web.Abort(http.StatusNotFound)
	}

	fqdn := ""
	if settings.FQDN != nil {
		fqdn = *settings.FQDN
	}
	relyingParty := webauthn.ResolveRelyingParty(
		fqdn,
		config.From(r).App.URL,
		r.Hostname(),
		webauthn.RequestPort(r.Host, r.IsSecure()),
		r.IsSecure(),
	)
	if relyingParty == nil {
		return web.Abort(http.StatusNotFound)
	}

	return next(r.WithContext(webauthn.WithRelyingParty(r.Context(), relyingParty)))
}
