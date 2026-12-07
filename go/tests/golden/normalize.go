package golden

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The PEM block of a generated certificate or key.
var pemPattern = regexp.MustCompile(`(?s)-----BEGIN ([A-Z0-9 ]+)-----\n.*?\n-----END ([A-Z0-9 ]+)-----`)

// Values that a fixture cannot fix, replaced by first appearance.
var normalizerPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`\$2[aby]\$\d\d\$[./A-Za-z0-9]{53}`), "<bcrypt>"},
	{regexp.MustCompile(`\$argon2(id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/]+\$[A-Za-z0-9+/]+`), "<argon2>"},
	{regexp.MustCompile(`/tmp/coolify-upload-[A-Za-z0-9]+`), "/tmp/coolify-upload-<tmp>"},
	{regexp.MustCompile(`COOLIFY_BUILD_SECRETS_HASH=[0-9a-f]{64}`), "COOLIFY_BUILD_SECRETS_HASH=<hash>"},
}

// Normalize replaces the values that a fixture cannot fix: generated ids (<cuid:N>), PEM blocks
// (<pem:TYPE:N>), salted password hashes, the build secrets hash and random temporary names.
// Labels are assigned in order of appearance, so the files keep the order of their first write.
func Normalize(transcript Transcript, generatedIDs []string) Transcript {
	normalizer := newNormalizer(generatedIDs)

	calls := make([]Call, len(transcript.Calls))
	for i, call := range transcript.Calls {
		calls[i] = Call{
			Via:     normalizer.text(call.Via),
			Host:    normalizer.text(call.Host),
			Script:  normalizer.text(call.Script),
			Command: normalizer.text(call.Command),
			Input:   normalizer.text(call.Input),
			Upload:  normalizer.text(call.Upload),
		}
	}

	files := make([]File, 0, len(transcript.Files))
	for _, file := range transcript.Files {
		files = append(files, File{Path: normalizer.text(file.Path), Content: normalizer.text(file.Content)})
	}

	return Transcript{Calls: calls, Files: files}
}

type normalizer struct {
	ids      []string
	pems     map[string]map[string]string
	assigned map[string]string
	pattern  *regexp.Regexp
	next     int
}

func newNormalizer(generatedIDs []string) *normalizer {
	ids := make([]string, 0, len(generatedIDs))
	for _, id := range generatedIDs {
		if id != "" {
			ids = append(ids, id)
		}
	}

	return &normalizer{ids: ids, pems: map[string]map[string]string{}, assigned: map[string]string{}}
}

func (n *normalizer) text(value string) string {
	value = n.replacePEM(value)
	for _, replacement := range normalizerPatterns {
		value = replacement.pattern.ReplaceAllString(value, replacement.replacement)
	}

	return n.replaceIDs(value)
}

func (n *normalizer) replacePEM(value string) string {
	matches := pemPattern.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return value
	}

	var out strings.Builder
	last := 0
	for _, match := range matches {
		beginType := value[match[2]:match[3]]
		endType := value[match[4]:match[5]]
		out.WriteString(value[last:match[0]])
		if beginType != endType {
			// The types differ, so this is not one block: leave the text untouched.
			out.WriteString(value[match[0]:match[1]])
		} else {
			out.WriteString(n.pemLabel(beginType, value[match[0]:match[1]]))
		}
		last = match[1]
	}
	out.WriteString(value[last:])

	return out.String()
}

func (n *normalizer) pemLabel(pemType, block string) string {
	labels := n.pems[pemType]
	if labels == nil {
		labels = map[string]string{}
		n.pems[pemType] = labels
	}
	if label, ok := labels[block]; ok {
		return label
	}
	label := "<pem:" + strings.ReplaceAll(pemType, " ", "_") + ":" + strconv.Itoa(len(labels)+1) + ">"
	labels[block] = label

	return label
}

func (n *normalizer) replaceIDs(value string) string {
	if len(n.ids) == 0 {
		return value
	}
	if n.pattern == nil {
		// Longest first, so an id that contains another id is replaced as a whole.
		sorted := make([]string, len(n.ids))
		copy(sorted, n.ids)
		sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
		quoted := make([]string, len(sorted))
		for i, id := range sorted {
			quoted[i] = regexp.QuoteMeta(id)
		}
		n.pattern = regexp.MustCompile(strings.Join(quoted, "|"))
	}

	return n.pattern.ReplaceAllStringFunc(value, func(match string) string {
		if label, ok := n.assigned[match]; ok {
			return label
		}
		n.next++
		label := "<cuid:" + strconv.Itoa(n.next) + ">"
		n.assigned[match] = label

		return label
	})
}
