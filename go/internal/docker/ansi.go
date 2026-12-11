package docker

import "regexp"

// ansiColors is the pattern of removeAnsiColors(): an escape, a bracket, one
// letter or digit, an optional semicolon, digits, and an optional "m".
var ansiColors = regexp.MustCompile(`\x1b\[[A-Za-z0-9];?[0-9]*m?`)

// RemoveAnsiColors drops the terminal colour codes of container output, as
// getContainerLogs() does before it returns the logs.
func RemoveAnsiColors(text string) string {
	return ansiColors.ReplaceAllString(text, "")
}
