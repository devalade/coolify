package phpsession_test

import (
	"encoding/json"
	"testing"

	"app/internal/phpsession"
)

// TestU006TeamIDReadsBothSessionShapes proves the active team is read from the
// JSON object Laravel Go writes and from the serialized Team model PHP writes.
func TestU006TeamIDReadsBothSessionShapes(t *testing.T) {
	cases := map[string]struct {
		value any
		id    int64
		ok    bool
	}{
		"go int64":      {map[string]any{"id": int64(7), "name": "Alpha Team"}, 7, true},
		"go float64":    {map[string]any{"id": float64(7), "name": "Alpha Team"}, 7, true},
		"go number":     {map[string]any{"id": json.Number("7"), "name": "Alpha Team"}, 7, true},
		"go string":     {map[string]any{"id": "7", "name": "Alpha Team"}, 7, true},
		"root team":     {map[string]any{"id": int64(0), "name": "Root Team"}, 0, true},
		"php team":      {map[string]any{"__php_serialized": `O:15:"App\Models\Team":2:{s:2:"id";i:7;s:4:"name";s:10:"Alpha Team";}`}, 7, true},
		"php root team": {map[string]any{"__php_serialized": `O:15:"App\Models\Team":2:{s:2:"id";i:0;s:4:"name";s:9:"Root Team";}`}, 0, true},
		"no team":       {map[string]any{"name": "Alpha Team"}, 0, false},
		"missing":       {nil, 0, false},
		"not a team":    {"Alpha Team", 0, false},
	}

	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			id, ok := phpsession.U006TeamID(test.value)
			if id != test.id || ok != test.ok {
				t.Errorf("U006TeamID(%v) = (%d, %t), want (%d, %t)", test.value, id, ok, test.id, test.ok)
			}
		})
	}
}
