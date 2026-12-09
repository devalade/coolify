package webauthn

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ResolveRelyingParty picks the relying party for a request, as
// App\Support\PasskeyRelyingParty::resolve does. A passkey only works on a
// host the instance declares over HTTPS: the instance FQDN first, then
// APP_URL. localhost is allowed over its own scheme for development.
//
// fqdn and appURL are the instance setting and the application URL, host is
// the request host without its port, port is the request port, and secure
// reports whether the request arrived over HTTPS.
func ResolveRelyingParty(fqdn, appURL, host string, port int, secure bool) *RelyingParty {
	requestHost := strings.ToLower(host)

	for _, candidate := range []string{fqdn, appURL} {
		if candidate == "" {
			continue
		}
		parsed, err := url.Parse(candidate)
		if err != nil {
			continue
		}
		candidateHost := strings.ToLower(parsed.Hostname())
		if strings.ToLower(parsed.Scheme) != "https" || candidateHost != requestHost {
			continue
		}
		if net.ParseIP(strings.Trim(candidateHost, "[]")) != nil {
			continue
		}

		origin := "https://" + candidateHost
		if declared := parsed.Port(); declared != "" {
			origin += ":" + declared
		}

		origins := []string{origin}

		// The FQDN setting stores no port, so a custom port can only come from
		// the request.
		if parsed.Port() == "" && port != 80 && port != 443 {
			origins = append(origins, "https://"+candidateHost+":"+strconv.Itoa(port))
		}

		return &RelyingParty{ID: candidateHost, Origins: origins}
	}

	if requestHost == "localhost" {
		return &RelyingParty{
			ID:      "localhost",
			Origins: []string{requestOrigin(requestHost, port, secure)},
		}
	}

	return nil
}

// requestOrigin is Request::getSchemeAndHttpHost: the scheme and host, with the
// port only when it is not the scheme's default.
func requestOrigin(host string, port int, secure bool) string {
	scheme := "http"
	defaultPort := 80
	if secure {
		scheme, defaultPort = "https", 443
	}

	origin := scheme + "://" + host
	if port != defaultPort {
		origin += ":" + strconv.Itoa(port)
	}

	return origin
}

// RequestPort returns the numeric port of a host header, defaulting to the
// scheme's port.
func RequestPort(host string, secure bool) int {
	_, port, err := net.SplitHostPort(host)
	if err == nil {
		if value, err := strconv.Atoi(port); err == nil {
			return value
		}
	}
	if secure {
		return 443
	}

	return 80
}
