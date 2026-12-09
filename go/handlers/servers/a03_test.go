package servers

import "testing"

func TestA03DomainHostStripsSchemePathAndPort(t *testing.T) {
	cases := map[string]string{
		"https://app.example.com:8443": "app.example.com",
		"https://www.example.com/app":  "www.example.com",
		"http://[2a01:4f8::1]:8080":    "[2a01:4f8::1]",
		"example.com":                  "example.com",
	}
	for input, want := range cases {
		if got := a03DomainHost(input); got != want {
			t.Errorf("a03DomainHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestA03AggregateStatusesKeepsThePriorityOrder(t *testing.T) {
	cases := []struct {
		statuses []string
		want     string
	}{
		{[]string{"running:healthy", "exited"}, "degraded:unhealthy"},
		{[]string{"running:healthy", "running:unhealthy"}, "running:unhealthy"},
		{[]string{"running:unknown"}, "running:unknown"},
		{[]string{"restarting:unknown"}, "degraded:unhealthy"},
		{[]string{"exited"}, "exited"},
	}
	for _, testCase := range cases {
		if got := a03AggregateStatuses(testCase.statuses); got != testCase.want {
			t.Errorf("a03AggregateStatuses(%v) = %q, want %q", testCase.statuses, got, testCase.want)
		}
	}
}

func TestA03CreateErrorsMatchesThePHPValidation(t *testing.T) {
	errors := a03CreateErrors(map[string]any{
		"name":        "Invalid",
		"port":        float64(22),
		"unexpected":  "value",
		"private_key": nil,
	})
	if got := errors["ip"]; len(got) != 1 || got[0] != "This field is required." {
		t.Fatalf("ip errors = %v", got)
	}
	if got := errors["private_key_uuid"]; len(got) != 1 || got[0] != "This field is required." {
		t.Fatalf("private_key_uuid errors = %v", got)
	}
	if got := errors["unexpected"]; len(got) != 1 || got[0] != "This field is not allowed." {
		t.Fatalf("unexpected errors = %v", got)
	}
}
