package middleware

import (
	"testing"
)

func TestWellFormedToken(t *testing.T) {
	cases := map[string]bool{
		"":                  false,
		"secret":            true,
		"12|secret":         true,
		"12|":               false,
		"abc|secret":        false,
		"-1|secret":         false,
		"12|secret|tail":    true,
		" 12|secret":        false,
		"00000000000000001": true,
	}

	for token, want := range cases {
		if got := wellFormedToken(token); got != want {
			t.Errorf("wellFormedToken(%q) = %v, want %v", token, got, want)
		}
	}
}

func TestParseAccessLevels(t *testing.T) {
	levels, ok := parseAccessLevels([]string{"read", "read", "write"})
	if !ok || len(levels) != 2 {
		t.Fatalf("parseAccessLevels(read, read, write) = %v, %v", levels, ok)
	}

	for _, abilities := range [][]string{{"*"}, {"write:sensitive"}, {"read", "bogus"}} {
		if _, ok := parseAccessLevels(abilities); ok {
			t.Errorf("parseAccessLevels(%v) accepted an ability that is not a level", abilities)
		}
	}
}

func TestUserHoldsTokenAccess(t *testing.T) {
	read := []accessLevel{levelRead}
	write := []accessLevel{levelWrite}

	member := []accessGrant{{scope: "team", levels: read}}

	if !userHoldsTokenAccess(member, []accessGrant{{scope: "team", levels: read}}) {
		t.Fatal("a team read grant does not hold a team read token")
	}
	if userHoldsTokenAccess(member, []accessGrant{{scope: "team", levels: write}}) {
		t.Fatal("a team read grant holds a team write token")
	}
	if !userHoldsTokenAccess(
		[]accessGrant{{scope: "team", levels: write}},
		[]accessGrant{{scope: "team", levels: read}},
	) {
		t.Fatal("a team write grant does not hold a team read token")
	}

	scoped := []accessGrant{{scope: "project", uuid: "p1", levels: read}}
	if !userHoldsTokenAccess(scoped, []accessGrant{{scope: "project", uuid: "p1", levels: read}}) {
		t.Fatal("a project grant does not hold a token on the same project")
	}
	if userHoldsTokenAccess(scoped, []accessGrant{{scope: "project", uuid: "p2", levels: read}}) {
		t.Fatal("a project grant holds a token on another project")
	}
	if userHoldsTokenAccess(scoped, []accessGrant{{scope: "team", levels: read}}) {
		t.Fatal("a project grant holds a team token")
	}
}

func TestIPInAllowlist(t *testing.T) {
	cases := []struct {
		ip      string
		entries []string
		want    bool
	}{
		{"192.0.2.5", []string{"192.0.2.5"}, true},
		{"192.0.2.5", []string{"192.0.2.6"}, false},
		{"192.0.2.5", []string{"192.0.2.0/24"}, true},
		{"192.0.3.5", []string{"192.0.2.0/24"}, false},
		{"2001:db8::1", []string{"2001:db8::/32"}, true},
		{"2001:db9::1", []string{"2001:db8::/32"}, false},
		{"203.0.113.9", []string{"0.0.0.0"}, true},
		{"203.0.113.9", []string{"0.0.0.0/8"}, true},
		{"203.0.113.9", []string{"not-an-ip", ""}, false},
		{"not-an-ip", []string{"0.0.0.0/0"}, false},
	}

	for _, test := range cases {
		if got := ipInAllowlist(test.ip, test.entries); got != test.want {
			t.Errorf("ipInAllowlist(%q, %v) = %v, want %v", test.ip, test.entries, got, test.want)
		}
	}
}

func TestAbilityForMethod(t *testing.T) {
	cases := map[string]string{
		"GET":     "read",
		"HEAD":    "read",
		"DELETE":  "delete",
		"POST":    "write",
		"PATCH":   "write",
		"OPTIONS": "write",
	}

	for method, want := range cases {
		if got := abilityForMethod(method); got != want {
			t.Errorf("abilityForMethod(%q) = %q, want %q", method, got, want)
		}
	}
}

func TestScopedAccessRoute(t *testing.T) {
	cases := map[string]bool{
		"/api/v1/projects":       true,
		"/api/v1/applications/1": true,
		"/api/v1/version":        true,
		"/api/v1/deploy":         true,
		"/api/v1/servers":        false,
		"/api/v1/teams":          false,
		"/api/v1":                false,
		"/api/v1/":               false,
		"/api/v2/projects":       false,
		"/api/v1/service":        false,
	}

	for path, want := range cases {
		if got := scopedAccessRoute(path); got != want {
			t.Errorf("scopedAccessRoute(%q) = %v, want %v", path, got, want)
		}
	}
}
