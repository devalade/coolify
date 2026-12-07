package routing

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/web"
)

// Proxy forwards the requests that the Go application does not answer to the
// PHP application. Register it as global middleware so it runs before the
// session and the router.
type Proxy struct {
	Config
}

// Handle passes a flagged path to the Go application and forwards the rest to
// the PHP application.
func (p Proxy) Handle(r *web.Request, next web.Next) *web.Response {
	if p.RoutesToGo(r.URL.Path) {
		return next(r)
	}

	res, err := p.forward(r)
	if err != nil {
		return web.Fail(err)
	}

	out := web.Proxy(res)

	// web.Proxy drops Set-Cookie so an upstream cannot set cookies on this
	// domain. The PHP session cookie still has to reach the browser while
	// both stacks answer one host.
	for _, cookie := range res.Header.Values("Set-Cookie") {
		out.Header.Add("Set-Cookie", cookie)
	}

	return out
}

func (p Proxy) forward(r *web.Request) (*http.Response, error) {
	target := *p.Upstream
	target.Path = joinPath(target.Path, r.URL.Path)
	target.RawPath = ""
	target.RawQuery = r.URL.RawQuery

	out, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		return nil, fmt.Errorf("forward %s %s: %w", r.Method, r.URL.Path, err)
	}

	out.Header = r.Header.Clone()
	removeHopByHop(out.Header)
	out.Host = r.Host
	out.ContentLength = r.ContentLength
	if ip := r.IP(); ip != "" {
		out.Header.Set("X-Forwarded-For", ip)
	}
	out.Header.Set("X-Forwarded-Host", r.Host)
	out.Header.Set("X-Forwarded-Proto", scheme(r.IsSecure()))

	res, err := forwardingClient.Do(out)
	if err != nil {
		return nil, fmt.Errorf("forward %s %s to %s: %w", r.Method, r.URL.Path, p.Upstream.Redacted(), err)
	}

	return res, nil
}

var forwardingClient = &http.Client{
	Transport: http.DefaultTransport,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func joinPath(base, path string) string {
	switch {
	case base == "" || base == "/":
		return path
	case path == "" || path == "/":
		return base
	default:
		return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
	}
}

func scheme(secure bool) string {
	if secure {
		return "https"
	}

	return "http"
}

func removeHopByHop(header http.Header) {
	for _, names := range header.Values("Connection") {
		for name := range strings.SplitSeq(names, ",") {
			header.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range []string{
		"Connection",
		"Proxy-Connection",
		"Keep-Alive",
		"Proxy-Authenticate",
		"Proxy-Authorization",
		"Te",
		"Trailer",
		"Transfer-Encoding",
		"Upgrade",
	} {
		header.Del(name)
	}
}
