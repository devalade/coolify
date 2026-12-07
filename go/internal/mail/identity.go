package mail

import "strings"

// NormalizeEmailIdentity returns the address as services treat it: lower case,
// trimmed, and for Gmail also without dots and the plus suffix. ok is false when
// the address is blank or has no local part or domain.
func NormalizeEmailIdentity(email string) (string, bool) {
	email = strings.TrimSpace(email)
	if email == "" || !strings.Contains(email, "@") {
		return "", false
	}

	localPart, domain, _ := strings.Cut(strings.ToLower(email), "@")

	if domain == "gmail.com" || domain == "googlemail.com" {
		if before, _, found := strings.Cut(localPart, "+"); found {
			localPart = before
		}
		localPart = strings.ReplaceAll(localPart, ".", "")
	}

	if localPart == "" || domain == "" {
		return "", false
	}

	return localPart + "@" + domain, true
}
