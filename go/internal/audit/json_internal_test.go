package audit

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// TestPHPJSONMatchesJSONEncode checks the encoder that both stacks hash for
// the failure-deduplication key. php_json.json is written by generate_json.php
// with the installed PHP, so a change in either encoder shows up here.
func TestPHPJSONMatchesJSONEncode(t *testing.T) {
	raw, err := os.ReadFile("testdata/p11/php_json.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var fixture struct {
		Cases []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
			JSON  string          `json:"json"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("fixture has no cases")
	}

	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			decoder := json.NewDecoder(bytes.NewReader(c.Value))
			decoder.UseNumber()

			var value []any
			if err := decoder.Decode(&value); err != nil {
				t.Fatalf("decode value: %v", err)
			}

			if got := phpJSON(value); got != c.JSON {
				t.Errorf("phpJSON = %s, PHP json_encode = %s", got, c.JSON)
			}
		})
	}
}
