package jobs

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
	"time"

	"app/models"
)

func TestE15CACertificateIsACA(t *testing.T) {
	certificatePEM, privateKeyPEM, err := e15GenerateCACertificate()
	if err != nil {
		t.Fatal(err)
	}

	block, _ := pem.Decode([]byte(certificatePEM))
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("the certificate is not PEM: %q", certificatePEM)
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !certificate.IsCA || certificate.Subject.CommonName != "Coolify CA Certificate" {
		t.Fatalf("certificate is not the Coolify CA: %+v", certificate.Subject)
	}
	if certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Error("the certificate cannot sign other certificates")
	}
	if certificate.NotAfter.Sub(certificate.NotBefore) < 9*365*24*time.Hour {
		t.Errorf("the certificate is valid for %s", certificate.NotAfter.Sub(certificate.NotBefore))
	}

	keyBlock, _ := pem.Decode([]byte(privateKeyPEM))
	if keyBlock == nil {
		t.Fatal("the private key is not PEM")
	}
	if _, err := x509.ParseECPrivateKey(keyBlock.Bytes); err != nil {
		t.Fatalf("the private key is not an EC key: %v", err)
	}
}

func TestE15CACertificateFileCommands(t *testing.T) {
	commands := e15CACertificateFileCommands("-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n")
	joined := strings.Join(commands, "\n")

	for _, want := range []string{
		"mkdir -p /data/coolify/ssl",
		"chown 9999:root /data/coolify/ssl",
		"chmod 700 /data/coolify/ssl",
		"coolify-ca.crt",
		"chmod 644 /data/coolify/ssl/coolify-ca.crt",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the commands do not contain %q", want)
		}
	}
}

func TestE15ParseMetadata(t *testing.T) {
	output := strings.Join([]string{
		"---PRETTY_NAME---",
		"Ubuntu 24.04.1 LTS",
		"---ARCH---",
		"x86_64",
		"---KERNEL---",
		"6.8.0-45-generic",
		"---CPUS---",
		"8",
		"---MEMORY---",
		"16777216000",
		"---UPTIME_SINCE---",
		"2026-06-01 10:00:00",
		"---DOCKER---",
		"27.3.1",
		"---COMPOSE---",
		"2.30.3",
		"---GPUS---",
		"0, GPU-1234, 24576, NVIDIA GeForce RTX 4090",
		"---NVIDIA_TOOLKIT---",
		"/usr/bin/nvidia-ctk",
	}, "\n")

	metadata := e15ParseMetadata(output)
	if metadata["os"] != "Ubuntu 24.04.1 LTS" || metadata["arch"] != "x86_64" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if metadata["cpus"] != 8 || metadata["memory_bytes"] != 16777216000 {
		t.Fatalf("cpu or memory = %+v", metadata)
	}
	if metadata["nvidia_container_toolkit"] != true {
		t.Error("the NVIDIA toolkit is missing")
	}
	gpus, ok := metadata["gpus"].([]map[string]any)
	if !ok || len(gpus) != 1 {
		t.Fatalf("gpus = %+v", metadata["gpus"])
	}
	if gpus[0]["name"] != "NVIDIA GeForce RTX 4090" || gpus[0]["memory_mb"] != 24576 {
		t.Fatalf("gpu = %+v", gpus[0])
	}
}

func TestE15SSHTargetUsesTheServerSettings(t *testing.T) {
	hostKey := "ssh-ed25519 AAAA"
	server := &models.Server{
		UUID: "goldenserver000000000001",
		IP:   "10.0.0.1",
		Port: 2222,
		User: "ubuntu",
		Settings: &models.ServerSetting{
			SSHHostKey:                &hostKey,
			IsCloudflareTunnel:        true,
			IsSSHHostKeyCheckEnforced: true,
			ForceDisabled:             true,
		},
	}

	target := e15SSHTarget(server, "/tmp/key")
	if target.UUID != server.UUID || target.Host != "10.0.0.1" || target.Port != 2222 || target.User != "ubuntu" {
		t.Fatalf("target = %+v", target)
	}
	if target.KeyPath != "/tmp/key" || target.HostKey != hostKey {
		t.Fatalf("target key = %+v", target)
	}
	if !target.CloudflareTunnel || !target.HostKeyCheckEnforced || !target.ForceDisabled {
		t.Fatalf("target flags = %+v", target)
	}
}

// TestE20fValidateAndInstallLoadsRelationsByTheirNames is the gate of the E-20f fix: the job asked for "Settings" and
// "PrivateKey", which the model does not know, so the job of every imported server panicked until it failed.
func TestE20fValidateAndInstallLoadsRelationsByTheirNames(t *testing.T) {
	defer func() {
		// Without an application context the load stops at the database. A wrong relationship name stops before that.
		if recovered := recover(); recovered != nil && strings.Contains(fmt.Sprint(recovered), "has no relationship") {
			t.Fatalf("the job names a relationship that the server model does not have: %v", recovered)
		}
	}()
	_ = ValidateAndInstallServer{Server: models.Server{ID: 1}}.Handle(context.Background())
}

// TestE20fFunctionalValuesMarkAValidatedServerAsWorking is the gate of the E-20f ordering fix: the metadata of a server
// is collected only when it is reachable and usable, and the job stored those flags after it collected the metadata.
func TestE20fFunctionalValuesMarkAValidatedServerAsWorking(t *testing.T) {
	values := e15FunctionalValues(&models.ServerSetting{})
	if values["is_reachable"] != true || values["is_usable"] != true {
		t.Fatalf("values = %v", values)
	}
	if got := e15FunctionalValues(&models.ServerSetting{IsReachable: true, IsUsable: true}); len(got) != 0 {
		t.Fatalf("a working server needs no update: %v", got)
	}
	if got := e15FunctionalValues(nil); len(got) != 0 {
		t.Fatalf("a server without settings needs no update: %v", got)
	}
}
