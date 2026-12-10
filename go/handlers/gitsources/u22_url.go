package gitsources

import (
	"go.laravel.com/web"
)

// U22SafeGitURLMessages applies the SafeExternalUrl::forGitSource rule to a
// URL a Git source form sends. It returns the messages of the failed rule, or
// nothing when the URL is allowed. The source pages (U-22) share the A-17 rule
// so that the API and the pages refuse the same addresses.
func U22SafeGitURLMessages(r *web.Request, field, raw string) []string {
	err := a17CheckGitURL(r, raw)
	if err == nil {
		return nil
	}

	messages := a17Errors{}
	a17SafeURLMessage(r, messages, field, err)

	return messages[field]
}

// U22IsURL is the url validation rule: a scheme and a host.
func U22IsURL(value string) bool {
	return a17IsURL(value)
}
