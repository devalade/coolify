package deploy

import "strings"

// e06RawRedirectReplacement is escape_redirect_replacement_for_compose: false,
// which generateLabelsApplication() passes for both the exact and the default
// label set. The redirect replacement keeps its raw $1, and the container label
// escape doubles it afterwards (or leaves it raw when that escape is off).
func e06RawRedirectReplacement(labels []string) []string {
	for index, label := range labels {
		if strings.Contains(label, "redirectregex.replacement=") {
			labels[index] = strings.ReplaceAll(label, "$$", "$")
		}
	}

	return labels
}
