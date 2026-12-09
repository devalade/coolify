package serveractions

import "testing"

func TestE17bLogDrainMessagesAndRule(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		parsers bool
		want    string
	}{
		{
			name:  "empty is allowed",
			value: "   ",
			want:  "",
		},
		{
			name:  "forward input is enough",
			value: "[INPUT]\n    Name forward\n[OUTPUT]\n    Name stdout\n",
			want:  "",
		},
		{
			name:  "a config without forward input",
			value: "[SERVICE]\n    Flush 5\n[OUTPUT]\n    Name stdout\n",
			want:  `it has no [INPUT] section with "Name forward". Containers send their logs to this input on port 24224.`,
		},
		{
			name:  "a denied plugin",
			value: "[INPUT]\n    Name lua\n",
			want:  "line 2 uses the lua plugin.",
		},
		{
			name:    "a section that parsers may not use",
			value:   "[INPUT]\n    Name forward\n",
			parsers: true,
			want:    "line 1 uses the [INPUT] section. Allowed sections: PARSER, MULTILINE_PARSER.",
		},
		{
			name:  "a directive outside a section",
			value: "Name forward\n",
			want:  "line 1 is outside a section.",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := E17bFluentBitConfigError(testCase.value, testCase.parsers)
			if testCase.want == "" {
				if got != nil {
					t.Fatalf("got %q, want no error", *got)
				}

				return
			}
			if got == nil || *got != testCase.want {
				t.Fatalf("got %v, want %q", got, testCase.want)
			}
		})
	}
}
