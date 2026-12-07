package versions_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/internal/versions"
)

type markdownCase struct {
	Name     string `json:"name"`
	Markdown string `json:"markdown"`
	HTML     string `json:"html"`
}

func TestMarkdownToHTMLMatchesPHP(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("testdata", "markdown.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var cases []markdownCase
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	for _, c := range cases {
		if got := versions.MarkdownToHTML(c.Markdown); got != c.HTML {
			t.Errorf("%s:\ngot  %q\nwant %q", c.Name, got, c.HTML)
		}
	}
}
