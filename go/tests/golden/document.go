package golden

import "sort"

// HTTPCall is one outbound request of the run.
type HTTPCall struct {
	Method string
	URL    string
	Body   string
}

// Document is the transcript of one golden run: the stack-neutral document that the expected file
// holds. A ported operation builds it and compares it with AssertMatchesExpected.
type Document struct {
	Operation string
	Calls     []Call
	Files     []File
	HTTP      []HTTPCall
	// Error is nil when the operation finished, else the error that the user sees.
	Error *string
}

// Value converts the document to the value that Dump renders, in the order of the PHP document.
func (d Document) Value() Map {
	calls := make([]any, 0, len(d.Calls))
	for _, call := range d.Calls {
		calls = append(calls, call.value())
	}

	// An empty PHP array dumps as [] and a non-empty one as a mapping: files follow that, so a run
	// without writes keeps `files: []`.
	var files any = []any{}
	if len(d.Files) > 0 {
		sorted := make([]File, len(d.Files))
		copy(sorted, d.Files)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
		mapping := make(Map, 0, len(sorted))
		for _, file := range sorted {
			mapping = append(mapping, Pair{Key: file.Path, Value: file.Content})
		}
		files = mapping
	}

	requests := make([]any, 0, len(d.HTTP))
	for _, request := range d.HTTP {
		requests = append(requests, request.value())
	}

	var failure any
	if d.Error != nil {
		failure = *d.Error
	}

	return Map{
		{Key: "operation", Value: d.Operation},
		{Key: "calls", Value: calls},
		{Key: "files", Value: files},
		{Key: "http", Value: requests},
		{Key: "error", Value: failure},
	}
}

// value converts the call to its mapping, leaving out the fields that this transport does not use.
func (c Call) value() Map {
	mapping := Map{{Key: "via", Value: c.Via}}
	for _, field := range []Pair{
		{Key: "host", Value: c.Host},
		{Key: "script", Value: c.Script},
		{Key: "command", Value: c.Command},
		{Key: "input", Value: c.Input},
		{Key: "upload", Value: c.Upload},
	} {
		if text, isText := field.Value.(string); isText && text == "" {
			continue
		}
		mapping = append(mapping, field)
	}

	return mapping
}

// value converts the request to its mapping, leaving out an empty body.
func (h HTTPCall) value() Map {
	mapping := Map{
		{Key: "method", Value: h.Method},
		{Key: "url", Value: h.URL},
	}
	if h.Body != "" {
		mapping = append(mapping, Pair{Key: "body", Value: h.Body})
	}

	return mapping
}
