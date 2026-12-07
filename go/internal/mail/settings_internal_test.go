package mail

import (
	"testing"
)

func TestImplicitTLS(t *testing.T) {
	for _, test := range []struct {
		encryption string
		port       int
		want       bool
	}{
		{EncryptionTLS, 587, true},
		{EncryptionTLS, 465, true},
		{EncryptionNone, 465, false},
		{EncryptionSTARTTLS, 465, false},
		{"", 465, true},
		{"", 587, false},
	} {
		if got := implicitTLS(SMTPConfig{Encryption: test.encryption, Port: test.port}); got != test.want {
			t.Errorf("implicitTLS(%q, %d) = %v, want %v", test.encryption, test.port, got, test.want)
		}
	}
}
