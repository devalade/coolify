package middleware

import (
	"slices"

	"go.laravel.com/config"
	laravelmiddleware "go.laravel.com/middleware"
	"go.laravel.com/web"
)

// U007PlainHTTPCookies keeps a plain HTTP visit from sharing cookie names with
// an HTTPS visit to the same host, as App\Http\Middleware\TrustProxies does
// when SESSION_SECURE_COOKIE is unset. A browser never sends a Secure cookie
// over plain HTTP and never lets plain HTTP overwrite one, so shared names
// would fail the login with "419 Page Expired" (#4313).
type U007PlainHTTPCookies struct{}

// Handle renames the decrypted session and XSRF cookies for the middleware
// inside it, and names them again on the framework's way out.
func (U007PlainHTTPCookies) Handle(r *web.Request, next web.Next) *web.Response {
	cfg := config.From(r).Session
	if !u007Config.PlainHTTPCookieNames || cfg.Secure != config.SecureAuto || r.IsSecure() || cfg.Cookie == "" {
		return next(r)
	}

	sessionCookie := cfg.Cookie
	plainSessionCookie := sessionCookie + "_http"
	const (
		xsrfCookie      = "XSRF-TOKEN"
		plainXSRFCookie = "XSRF-TOKEN-HTTP"
	)

	u007RenameRequestCookie(r, plainSessionCookie, sessionCookie)
	u007RenameRequestCookie(r, plainXSRFCookie, xsrfCookie)

	res := next(r)

	u007RenameResponseCookie(res, sessionCookie, plainSessionCookie)
	u007RenameResponseCookie(res, xsrfCookie, plainXSRFCookie)

	return res
}

// U007InsertPlainHTTPCookies puts the cookie-name split between EncryptCookies
// and StartSession. The cookie name is part of the encrypted value, so the
// split must see the names the browser uses, while StartSession reads the
// configured one.
func U007InsertPlainHTTPCookies(stack *web.Stack) {
	for i, current := range *stack {
		if _, ok := current.(laravelmiddleware.StartSession); ok {
			*stack = slices.Insert(*stack, i, web.Middleware(U007PlainHTTPCookies{}))

			return
		}
	}

	stack.Append(U007PlainHTTPCookies{})
}

func u007RenameRequestCookie(r *web.Request, from, to string) {
	cookies := r.Cookies()
	renamed := false
	for _, cookie := range cookies {
		if cookie.Name == from {
			cookie.Name = to
			renamed = true
		}
	}
	if renamed {
		r.SetCookies(cookies)
	}
}

func u007RenameResponseCookie(res *web.Response, from, to string) {
	for _, cookie := range res.Cookies() {
		if cookie.Name == from {
			cookie.Name = to
		}
	}
}
