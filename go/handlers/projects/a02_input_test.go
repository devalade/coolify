package projects

import (
	"reflect"
	"testing"
)

// TestA02ValidationMatchesThePhpBodies pins the messages and the extra-field
// rejection of ValidationPatterns, which the recorded cases compare byte for
// byte.
func TestA02ValidationMatchesThePhpBodies(t *testing.T) {
	cases := map[string]struct {
		input map[string]any
		want  map[string][]string
	}{
		"short name": {
			input: map[string]any{"name": "ab"},
			want:  map[string][]string{"name": {"The name must be at least 3 characters."}},
		},
		"tag in name": {
			input: map[string]any{"name": "bad<script>"},
			want: map[string][]string{"name": {
				"The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +",
			}},
		},
		"unknown field": {
			input: map[string]any{"name": "Valid Project", "team_id": float64(9)},
			want:  map[string][]string{"team_id": {"This field is not allowed."}},
		},
		"tag in description": {
			input: map[string]any{"description": "bad^description"},
			want: map[string][]string{"description": {
				"The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &",
			}},
		},
		"valid": {
			input: map[string]any{"name": "New Project", "description": "Created by the API."},
			want:  nil,
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := a02Validate(c.input, a02NameFields(false), a02DescriptionField())
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("a02Validate = %#v, want %#v", got, c.want)
			}
		})
	}
}

// TestA02BlankInputBecomesNullMatchesThePhpMiddleware proves the trim and
// empty-to-null rules of the global request middleware, so a required name of
// only spaces fails as required instead of as too short.
func TestA02BlankInputBecomesNullMatchesThePhpMiddleware(t *testing.T) {
	if got := a02NormalizeInput("   "); got != nil {
		t.Fatalf("a blank value = %#v, want nil", got)
	}
	if got := a02NormalizeInput("  New Project  "); got != "New Project" {
		t.Fatalf("a padded value = %#v, want %q", got, "New Project")
	}

	errors := a02Validate(map[string]any{"name": nil}, a02NameFields(true))
	want := map[string][]string{"name": {"The name field is required."}}
	if !reflect.DeepEqual(errors, want) {
		t.Fatalf("a02Validate(nil name) = %#v, want %#v", errors, want)
	}
}

func TestA02TruthyJSONMatchesJsonDecode(t *testing.T) {
	cases := []struct {
		value any
		want  bool
	}{
		{nil, false},
		{false, false},
		{float64(0), false},
		{"", false},
		{"0", false},
		{[]any{}, false},
		{"1", true},
		{[]any{"one"}, true},
		{map[string]any{}, true},
	}

	for _, c := range cases {
		if got := a02TruthyJSON(c.value); got != c.want {
			t.Fatalf("a02TruthyJSON(%#v) = %v, want %v", c.value, got, c.want)
		}
	}
}
