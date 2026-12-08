package database_test

import (
	"crypto/x509"
	"encoding/pem"
	"net"
	"testing"
	"time"

	"app/internal/database"
)

// TestGeneratedDatabaseCertificateChainsToTheServerCA proves that the Go
// certificate generator produces a server certificate that the CA of the
// server signs, with the database UUID as its name and the server address as a
// subject alternative name. The golden transcript only sees PEM placeholders,
// so this checks the content that a client actually verifies.
func TestGeneratedDatabaseCertificateChainsToTheServerCA(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ca, err := database.GenerateCACertificate("Coolify CA Certificate", now)
	if err != nil {
		t.Fatalf("generate the CA: %v", err)
	}
	certificate, err := database.GenerateServerCertificate(
		"goldenpostgres0000000001",
		"10.0.0.1",
		ca.CertificatePEM,
		ca.PrivateKeyPEM,
		now,
	)
	if err != nil {
		t.Fatalf("generate the database certificate: %v", err)
	}

	caCertificate := e08ParseCertificate(t, ca.CertificatePEM)
	serverCertificate := e08ParseCertificate(t, certificate.CertificatePEM)
	if !caCertificate.IsCA {
		t.Fatal("the CA certificate is not a CA")
	}
	if err := serverCertificate.CheckSignatureFrom(caCertificate); err != nil {
		t.Fatalf("the database certificate is not signed by the CA: %v", err)
	}
	if serverCertificate.Subject.CommonName != "goldenpostgres0000000001" {
		t.Fatalf("common name is %q", serverCertificate.Subject.CommonName)
	}
	if len(serverCertificate.DNSNames) != 1 || serverCertificate.DNSNames[0] != "goldenpostgres0000000001" {
		t.Fatalf("DNS names are %v", serverCertificate.DNSNames)
	}
	if len(serverCertificate.IPAddresses) != 1 || !serverCertificate.IPAddresses[0].Equal(net.ParseIP("10.0.0.1")) {
		t.Fatalf("IP addresses are %v", serverCertificate.IPAddresses)
	}
	if block, _ := pem.Decode([]byte(certificate.PrivateKeyPEM)); block == nil || block.Type != "PRIVATE KEY" {
		t.Fatal("the private key is not a PKCS#8 PRIVATE KEY block, so the normalized PEM type would change")
	}
}

func e08ParseCertificate(t *testing.T, value string) *x509.Certificate {
	t.Helper()

	block, _ := pem.Decode([]byte(value))
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("not a PEM certificate: %q", value)
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse the certificate: %v", err)
	}

	return certificate
}
