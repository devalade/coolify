package database

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"time"
)

// e08ValidityDays is the lifetime of a generated database certificate.
const e08ValidityDays = 365

// e08InvalidCertificateError refuses a common name that is not a plain host or
// address, as the PHP SslHelper does before it asks OpenSSL for a key.
type e08InvalidCertificateError struct {
	CommonName string
}

func (e e08InvalidCertificateError) Error() string {
	return fmt.Sprintf("invalid certificate common name %q", e.CommonName)
}

// GenerateCACertificate creates a self-signed CA certificate and its key.
func GenerateCACertificate(commonName string, now time.Time) (Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		return Certificate{}, fmt.Errorf("generate the CA key: %w", err)
	}
	serial, err := e08Serial()
	if err != nil {
		return Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{"Coolify"}, Country: []string{"XX"}, Province: []string{"Default"}},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, 10*e08ValidityDays),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return Certificate{}, fmt.Errorf("sign the CA certificate: %w", err)
	}

	return e08CertificatePEM(der, key)
}

// GenerateServerCertificate creates the certificate of one database, signed by
// the CA of its server. The server address becomes a subject alternative name,
// as the PHP SslHelper adds it.
func GenerateServerCertificate(commonName, serverIP, caCertificatePEM, caKeyPEM string, now time.Time) (Certificate, error) {
	if !e08IsValidCommonName(commonName) {
		return Certificate{}, e08InvalidCertificateError{CommonName: commonName}
	}
	caCertificate, caKey, err := e08ParseCA(caCertificatePEM, caKeyPEM)
	if err != nil {
		return Certificate{}, err
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Certificate{}, fmt.Errorf("generate the database key: %w", err)
	}
	serial, err := e08Serial()
	if err != nil {
		return Certificate{}, err
	}
	dnsNames := []string{commonName}
	ipAddresses := []net.IP{}
	if serverIP != "" {
		if address := net.ParseIP(serverIP); address != nil {
			ipAddresses = append(ipAddresses, address)
		} else {
			dnsNames = append(dnsNames, serverIP)
		}
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{"Coolify"}, Country: []string{"XX"}, Province: []string{"Default"}},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, e08ValidityDays),
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyAgreement,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, caCertificate, &key.PublicKey, caKey)
	if err != nil {
		return Certificate{}, fmt.Errorf("sign the database certificate: %w", err)
	}

	return e08CertificatePEM(der, key)
}

func e08ParseCA(certificatePEM, keyPEM string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certificateBlock, _ := pem.Decode([]byte(certificatePEM))
	if certificateBlock == nil || certificateBlock.Type != "CERTIFICATE" {
		return nil, nil, fmt.Errorf("the CA certificate is not PEM")
	}
	certificate, err := x509.ParseCertificate(certificateBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse the CA certificate: %w", err)
	}
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil {
		return nil, nil, fmt.Errorf("the CA key is not PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse the CA key: %w", err)
	}
	ecdsaKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("the CA key is not an EC key")
	}

	return certificate, ecdsaKey, nil
}

func e08CertificatePEM(der []byte, key *ecdsa.PrivateKey) (Certificate, error) {
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Certificate{}, fmt.Errorf("encode the private key: %w", err)
	}

	return Certificate{
		CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		PrivateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}, nil
}

func e08Serial() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate the certificate serial: %w", err)
	}

	return serial, nil
}

// e08IsValidCommonName accepts plain host names and addresses, up to the 64
// character X.509 limit.
func e08IsValidCommonName(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	first := value[0]
	if !e08IsAlphaNumeric(first) && first != '*' && first != '_' {
		return false
	}
	for index := 1; index < len(value); index++ {
		char := value[index]
		if !e08IsAlphaNumeric(char) && char != ' ' && char != '.' && char != '_' && char != '*' && char != '-' {
			return false
		}
	}

	return true
}

func e08IsAlphaNumeric(char byte) bool {
	return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9')
}

// CACertificateFileCommands writes the CA certificate to the shared CA file on
// the server. The file is rewritten in place, because running containers
// bind-mount it and a replaced file leaves them with the old inode.
func CACertificateFileCommands(certificate string, baseConfigurationDir string) []string {
	directory := baseConfigurationDir + "/ssl"
	file := directory + "/coolify-ca.crt"
	encoded := e08Base64(certificate)

	return []string{
		"mkdir -p " + directory,
		"chown 9999:root " + directory,
		"chmod 700 " + directory,
		"find " + directory + " -mindepth 1 -maxdepth 1 -name coolify-ca.crt -type d -exec rm -rf {} +",
		"echo '" + encoded + "' | base64 -d | tee " + file + " > /dev/null",
		"chmod 644 " + file,
	}
}
