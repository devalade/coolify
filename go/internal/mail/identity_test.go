package mail_test

import (
	"testing"

	"app/internal/mail"
)

func TestNormalizeEmailIdentity(t *testing.T) {
	for _, test := range []struct {
		email string
		want  string
		ok    bool
	}{
		{"Ke.VinMcFadden+one@Gmail.com", "kevinmcfadden@gmail.com", true},
		{"k.e.v.i.n.m.c.f.a.d.d.e.n+two@googlemail.com", "kevinmcfadden@googlemail.com", true},
		{" John.Smith+alerts@Example.com ", "john.smith+alerts@example.com", true},
		{"user@example.com", "user@example.com", true},
		{"", "", false},
		{"   ", "", false},
		{"not-an-email", "", false},
		{"@example.com", "", false},
		{"local@", "", false},
	} {
		got, ok := mail.NormalizeEmailIdentity(test.email)
		if got != test.want || ok != test.ok {
			t.Errorf("NormalizeEmailIdentity(%q) = %q, %v; want %q, %v", test.email, got, ok, test.want, test.ok)
		}
	}
}
