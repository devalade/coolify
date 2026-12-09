package database

import (
	"strings"
	"testing"
)

// TestE10MongoTLSFlagsPerMode proves the TLS flags of every ssl_mode, as the
// PHP StartMongodb action builds them from its match. No fixture covers the
// modes other than require, so the table comes from the PHP source.
func TestE10MongoTLSFlagsPerMode(t *testing.T) {
	cases := []struct {
		mode     string
		expected []any
	}{
		{"allow", []any{"--tlsMode=allowTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames"}},
		{"prefer", []any{"--tlsMode=preferTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames"}},
		{"require", []any{"--tlsMode=requireTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames"}},
		{"verify-full", []any{"--tlsMode=requireTLS", "--tlsAllowInvalidHostnames"}},
		{"", nil},
	}

	for _, testCase := range cases {
		resource := MongoResource{SSLMode: testCase.mode}
		command := e10MongoTLSCommand(resource)
		if len(command) < 1 || command[0] != "mongod" {
			t.Fatalf("mode %q: command does not start with mongod: %v", testCase.mode, command)
		}
		flags := command[1 : len(command)-4]
		if strings.Join(e10Strings(flags), " ") != strings.Join(e10Strings(testCase.expected), " ") {
			t.Errorf("mode %q: flags = %v, want %v", testCase.mode, flags, testCase.expected)
		}
		if command[len(command)-4] != "--tlsCAFile" || command[len(command)-1] != MongoCertificateMountPath {
			t.Errorf("mode %q: certificate arguments are missing: %v", testCase.mode, command)
		}
	}
}

// TestE10MongoHealthCheckUsesTLSFlags proves that the health check of a
// verify-full database presents the PEM certificate, and that the legacy shell
// uses the SSL flags of its image.
func TestE10MongoHealthCheckUsesTLSFlags(t *testing.T) {
	resource := MongoResource{SSLMode: "verify-full", EnableSSL: true}
	resource.UUID = "goldenmongodb00000000001"

	test := resource.e10MongoHealthCheckTest()
	if len(test) != 2 || test[0] != "CMD-SHELL" {
		t.Fatalf("health check = %v, want a CMD-SHELL command", test)
	}
	script, _ := test[1].(string)
	for _, expected := range []string{
		"'mongosh' '--quiet' '--host' 'goldenmongodb00000000001' '--tls' '--tlsCAFile' '/etc/mongo/certs/ca.pem' '--tlsCertificateKeyFile' '/etc/mongo/certs/server.pem'",
		"'mongo' '--quiet' '--host' 'goldenmongodb00000000001' '--ssl' '--sslCAFile' '/etc/mongo/certs/ca.pem' '--sslPEMKeyFile' '/etc/mongo/certs/server.pem'",
	} {
		if !strings.Contains(script, expected) {
			t.Errorf("health check %q does not contain %q", script, expected)
		}
	}
}

func e10Strings(values []any) []string {
	items := make([]string, len(values))
	for index, value := range values {
		items[index], _ = value.(string)
	}

	return items
}
