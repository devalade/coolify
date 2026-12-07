package git

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// GithubURLHost returns the lowercase host of a GitHub URL, or "" when the URL
// is blank or has no parseable host.
func GithubURLHost(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}

	return strings.ToLower(parsed.Hostname())
}

// GithubURLOrigin returns scheme://host[:port] for a GitHub URL. It fails for a
// blank, scheme-less or malformed URL, because the input would not be an origin.
func GithubURLOrigin(raw string) (string, error) {
	scheme := rawScheme(raw)
	host := GithubURLHost(raw)
	if scheme == "" || host == "" {
		return "", errors.New("GitHub URL must include a valid scheme and host.")
	}

	port := ""
	if parsed, err := url.Parse(raw); err == nil {
		port = parsed.Port()
	}

	if port != "" {
		return fmt.Sprintf("%s://%s:%s", scheme, host, port), nil
	}

	return scheme + "://" + host, nil
}

// rawScheme returns the scheme exactly as the input spells it. PHP's parse_url
// keeps the case, which callers use to rebuild the origin.
func rawScheme(raw string) string {
	index := strings.Index(raw, "://")
	if index <= 0 {
		return ""
	}

	return raw[:index]
}

// IsGithubDotComHost reports whether the URL points at github.com.
func IsGithubDotComHost(htmlURL string) bool {
	return GithubURLHost(htmlURL) == "github.com"
}

// IsGheDotComHost reports whether the URL points at a *.ghe.com GitHub
// Enterprise Cloud host.
func IsGheDotComHost(htmlURL string) bool {
	host := GithubURLHost(htmlURL)

	return host != "" && strings.HasSuffix(host, ".ghe.com") && !strings.HasPrefix(host, "api.")
}

// IsGithubCloudFamilyHost reports whether the URL belongs to github.com or the
// *.ghe.com cloud family.
func IsGithubCloudFamilyHost(htmlURL string) bool {
	return IsGithubDotComHost(htmlURL) || IsGheDotComHost(htmlURL)
}

// IsGithubEnterpriseServerHost reports whether the URL belongs to a
// self-hosted GitHub Enterprise Server.
func IsGithubEnterpriseServerHost(htmlURL string) bool {
	return strings.TrimSpace(htmlURL) != "" && !IsGithubCloudFamilyHost(htmlURL)
}

// GithubAPIURLFromHTMLURL derives the REST API base from a GitHub HTML URL:
// api.github.com, api.<host> for *.ghe.com, and <origin>/api/v3 for GHES.
func GithubAPIURLFromHTMLURL(htmlURL string) (string, error) {
	if IsGithubDotComHost(htmlURL) {
		return "https://api.github.com", nil
	}

	if IsGheDotComHost(htmlURL) {
		return "https://api." + GithubURLHost(htmlURL), nil
	}

	origin, err := GithubURLOrigin(htmlURL)
	if err != nil {
		return "", err
	}

	return origin + "/api/v3", nil
}

// NormalizeGithubOrganization trims the slashes and whitespace around an
// organization slug.
func NormalizeGithubOrganization(organization string) string {
	if strings.TrimSpace(organization) == "" {
		return ""
	}

	return strings.Trim(organization, "/ \t\n\r\x00\x0B")
}

// EncodeGithubPathSegment URL-encodes one path segment the way PHP's
// rawurlencode does: every byte except A-Z a-z 0-9 - _ . ~ becomes %XX.
func EncodeGithubPathSegment(segment string) string {
	var builder strings.Builder
	for i := 0; i < len(segment); i++ {
		character := segment[i]
		if isUnreserved(character) {
			builder.WriteByte(character)
			continue
		}
		fmt.Fprintf(&builder, "%%%02X", character)
	}

	return builder.String()
}

func isUnreserved(character byte) bool {
	return (character >= 'a' && character <= 'z') ||
		(character >= 'A' && character <= 'Z') ||
		(character >= '0' && character <= '9') ||
		character == '-' || character == '_' || character == '.' || character == '~'
}

// kebab ports Str::kebab: spaces are folded away, a separator goes before every
// uppercase letter, and the result is lowercased. A value that is already all
// lowercase comes back unchanged.
func kebab(value string) string {
	if isLowerLetters(value) {
		return value
	}

	runes := []rune(strings.Join(strings.Fields(toUpperWords(value)), ""))
	var builder strings.Builder
	for i, current := range runes {
		if i > 0 && current >= 'A' && current <= 'Z' {
			builder.WriteByte('-')
		}
		builder.WriteRune(current)
	}

	return strings.ToLower(builder.String())
}

// toUpperWords ports ucwords: it uppercases the first letter of every
// whitespace-separated word.
func toUpperWords(value string) string {
	runes := []rune(value)
	start := true
	for i, current := range runes {
		if start && current >= 'a' && current <= 'z' {
			runes[i] = current - ('a' - 'A')
		}
		start = current == ' ' || current == '\t' || current == '\n' || current == '\r' || current == '\f' || current == '\v'
	}

	return string(runes)
}

func isLowerLetters(value string) bool {
	if value == "" {
		return true
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 'a' || value[i] > 'z' {
			return false
		}
	}

	return true
}
