package tagsui

import (
	"sort"
	"strings"
)

// sortStrings orders names the way sortKeys(SORT_NATURAL | SORT_FLAG_CASE) does
// for plain text: ignoring case.
func sortStrings(values []string) {
	sort.SliceStable(values, func(i, j int) bool {
		return strings.ToLower(values[i]) < strings.ToLower(values[j])
	})
}
