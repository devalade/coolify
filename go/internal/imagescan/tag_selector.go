package imagescan

import (
	"regexp"
	"strconv"
	"strings"
)

// MaxTags is the number of registry tags TagSelector reads.
const MaxTags = 10000

var (
	e21PreReleaseTag = regexp.MustCompile(`(?i)(?:^|[._-])(?:rc|beta|alpha|dev|nightly|edge|preview|canary)[0-9]*(?:$|[._-])`)
	e21SBOMTag       = regexp.MustCompile(`\.(sig|att|sbom)$`)
	e21VersionTag    = regexp.MustCompile(`^([^0-9]*)([0-9]{1,9}(?:\.[0-9]{1,9})*)((?:[-_+].*)?)$`)
	e21BadPrefix     = regexp.MustCompile(`(?i)[-_.v]$`)
	e21SHAPrefix     = regexp.MustCompile(`(?i)^sha[-_]?$`)
)

// TagCandidates is the result of picking newer tags of an image.
type TagCandidates struct {
	Line     *string `json:"line"`
	Patch    *string `json:"patch"`
	Major    *string `json:"major"`
	Floating bool    `json:"floating"`
}

// TagSelector picks newer version tags from a registry tag list.
type TagSelector struct{}

type e21ParsedTag struct {
	prefix string
	parts  []int
	suffix string
}

// Select returns the newest tag of the same major (line), the smallest patch
// update, and a newer major version.
func (TagSelector) Select(currentTag string, tags []string) TagCandidates {
	current, ok := e21ParseVersionTag(currentTag)
	if !ok {
		return TagCandidates{}
	}

	names := []string{}
	parsed := map[string]e21ParsedTag{}
	for index, tag := range tags {
		if index >= MaxTags {
			break
		}
		value, ok := e21ParseVersionTag(tag)
		if !ok || value.prefix != current.prefix || value.suffix != current.suffix {
			continue
		}
		if _, seen := parsed[tag]; seen {
			continue
		}
		names = append(names, tag)
		parsed[tag] = value
	}

	floating := false
	for _, tag := range names {
		parts := parsed[tag].parts
		if len(parts) > len(current.parts) && e21SameParts(parts[:len(current.parts)], current.parts) {
			floating = true
			break
		}
	}

	sameShape := func(parts []int) bool { return len(parts) == len(current.parts) }
	lineTags := []string{}
	for _, tag := range names {
		parts := parsed[tag].parts
		if sameShape(parts) && parts[0] == current.parts[0] && e21CompareParts(parts, current.parts) >= 0 {
			lineTags = append(lineTags, tag)
		}
	}
	line := e21Newest(lineTags, parsed)
	if line != nil && *line == currentTag && !floating {
		line = nil
	}

	var patch *string
	if !floating && len(current.parts) >= 3 {
		patchTags := []string{}
		for _, tag := range names {
			parts := parsed[tag].parts
			if sameShape(parts) && parts[0] == current.parts[0] && parts[1] == current.parts[1] &&
				e21CompareParts(parts, current.parts) > 0 {
				patchTags = append(patchTags, tag)
			}
		}
		patch = e21Newest(patchTags, parsed)
		if patch != nil && line != nil && *patch == *line {
			patch = nil
		}
	}

	majorTags := []string{}
	anyMajorTags := []string{}
	for _, tag := range names {
		parts := parsed[tag].parts
		if parts[0] > current.parts[0] {
			anyMajorTags = append(anyMajorTags, tag)
			if sameShape(parts) {
				majorTags = append(majorTags, tag)
			}
		}
	}
	major := e21Newest(majorTags, parsed)
	if major == nil {
		major = e21Newest(anyMajorTags, parsed)
	}

	return TagCandidates{Line: line, Patch: patch, Major: major, Floating: floating}
}

// IsVersion reports whether a tag is a version that other tags compare with.
func (TagSelector) IsVersion(tag string) bool {
	_, ok := e21ParseVersionTag(tag)

	return ok
}

func e21ParseVersionTag(tag string) (e21ParsedTag, bool) {
	if !IsValidImageTag(tag) || strings.HasPrefix(tag, "sha256-") || e21SBOMTag.MatchString(tag) ||
		e21PreReleaseTag.MatchString(tag) {
		return e21ParsedTag{}, false
	}

	match := e21VersionTag.FindStringSubmatch(tag)
	if match == nil {
		return e21ParsedTag{}, false
	}

	prefix := match[1]
	if prefix != "" && (!e21BadPrefix.MatchString(prefix) || e21SHAPrefix.MatchString(prefix)) {
		return e21ParsedTag{}, false
	}

	parts := []int{}
	for _, value := range strings.Split(match[2], ".") {
		number, err := strconv.Atoi(value)
		if err != nil {
			return e21ParsedTag{}, false
		}
		parts = append(parts, number)
	}

	return e21ParsedTag{prefix: prefix, parts: parts, suffix: match[3]}, true
}

func e21Newest(tags []string, parsed map[string]e21ParsedTag) *string {
	var newest *string
	for _, tag := range tags {
		parts := parsed[tag].parts
		if newest == nil || e21CompareParts(parts, parsed[*newest].parts) > 0 {
			value := tag
			newest = &value
		}
	}

	return newest
}

func e21CompareParts(a, b []int) int {
	length := len(a)
	if len(b) > length {
		length = len(b)
	}
	for index := 0; index < length; index++ {
		left, right := 0, 0
		if index < len(a) {
			left = a[index]
		}
		if index < len(b) {
			right = b[index]
		}
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
	}

	return 0
}

func e21SameParts(a, b []int) bool {
	return e21CompareParts(a, b) == 0
}
