package jobs

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serverops"
	"app/models"
)

// e15BaseConfigPath mirrors constants.coolify.base_config_path. The typed
// config service is not wired yet; the value is the one that the PHP app
// stores for a container install.
const e15BaseConfigPath = "/data/coolify"

// e15GenerateCACertificate creates the self-signed CA that signs the
// certificates of the server's databases. It matches SslHelper: an EC P-521
// key, a ten-year validity, and the Coolify subject.
func e15GenerateCACertificate() (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		return "", "", err
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 62)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return "", "", err
	}

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Coolify CA Certificate", Organization: []string{"Coolify"}, Country: []string{"XX"}, Province: []string{"Default"}},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(0, 0, 10*365),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})),
		nil
}

// e15CACertificateFileCommands writes the CA certificate to the shared CA file
// that the database containers bind-mount. The file is rewritten in place: a
// replaced file leaves the containers with the old inode.
func e15CACertificateFileCommands(certificate string) []string {
	directory := e15BaseConfigPath + "/ssl"
	path := directory + "/coolify-ca.crt"
	encoded := base64.StdEncoding.EncodeToString([]byte(certificate))

	return []string{
		"mkdir -p " + directory,
		"chown 9999:root " + directory,
		"chmod 700 " + directory,
		"find " + directory + " -mindepth 1 -maxdepth 1 -name coolify-ca.crt -type d -exec rm -rf {} +",
		"echo '" + encoded + "' | base64 -d | tee " + path + " > /dev/null",
		"chmod 644 " + path,
	}
}

// e15MetadataCommand prints the server details in labelled sections.
const e15MetadataCommand = `echo "---PRETTY_NAME---" && grep PRETTY_NAME /etc/os-release | cut -d= -f2 | tr -d '"' && echo "---ARCH---" && uname -m && echo "---KERNEL---" && uname -r && echo "---CPUS---" && nproc && echo "---MEMORY---" && free -b | awk '/Mem:/{print $2}' && echo "---UPTIME_SINCE---" && uptime -s && echo "---DOCKER---" && (docker version --format '{{.Server.Version}}' 2>/dev/null || true) && echo "---COMPOSE---" && (docker compose version --short 2>/dev/null || true) && echo "---GPUS---" && (nvidia-smi --query-gpu=index,uuid,memory.total,name --format=csv,noheader,nounits 2>/dev/null || true) && echo "---NVIDIA_TOOLKIT---" && (command -v nvidia-container-runtime-hook nvidia-ctk 2>/dev/null || true)`

// e15GatherServerMetadata collects the OS, CPU, memory, uptime, GPU and
// Docker details of a functional server and merges them into server_metadata.
func e15GatherServerMetadata(ctx context.Context, server *models.Server, exec serverops.Executor) error {
	if !server.IsFunctional() {
		slog.InfoContext(ctx, "server metadata skipped: the server is not functional", "server_id", server.ID)

		return nil
	}

	output, err := exec.Execute(ctx, []string{e15MetadataCommand}, serverops.ExecOptions{})
	if err != nil {
		return err
	}
	if output == "" {
		slog.InfoContext(ctx, "server metadata skipped: the command printed nothing", "server_id", server.ID)

		return nil
	}

	metadata := e15ParseMetadata(output)
	// The transfer checklist writes server_metadata at the same time. Merge into the row as it is now, not into the
	// copy the job was queued with.
	if fresh, err := model.Find[models.Server](ctx, server.ID); err == nil {
		server.ServerMetadata = fresh.ServerMetadata
	}
	if server.ServerMetadata == nil {
		server.ServerMetadata = &db.JSON[map[string]any]{V: metadata}
	} else {
		for key, value := range metadata {
			server.ServerMetadata.V[key] = value
		}
	}

	// The map above is changed in place, so model.Update sees no change against it and writes nothing. The row is
	// written directly, as the transfer does.
	if _, err := db.Table("servers").Where("id", "=", server.ID).Update(ctx, db.Values{"server_metadata": db.NewJSON(server.ServerMetadata.V)}); err != nil {
		return fmt.Errorf("store the metadata of server %d: %w", server.ID, err)
	}
	slog.InfoContext(ctx, "server metadata stored", "server_id", server.ID, "keys", len(server.ServerMetadata.V))

	return nil
}

func e15ParseMetadata(output string) map[string]any {
	sections := map[string]string{}
	lines := map[string][]string{}
	current := ""
	for _, raw := range strings.Split(strings.TrimSpace(output), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "---") && strings.HasSuffix(line, "---") {
			current = strings.Trim(line, "-")
			continue
		}
		if current == "" {
			continue
		}
		sections[current] = line
		if line != "" {
			lines[current] = append(lines[current], line)
		}
	}

	return map[string]any{
		"os":                       e15ValueOr(sections["PRETTY_NAME"], "Unknown"),
		"arch":                     e15ValueOr(sections["ARCH"], "Unknown"),
		"kernel":                   e15ValueOr(sections["KERNEL"], "Unknown"),
		"cpus":                     e15Int(sections["CPUS"]),
		"memory_bytes":             e15Int(sections["MEMORY"]),
		"uptime_since":             sections["UPTIME_SINCE"],
		"gpus":                     e15ParseGPUs(lines["GPUS"]),
		"nvidia_container_toolkit": len(lines["NVIDIA_TOOLKIT"]) > 0,
		"collected_at":             time.Now().UTC().Format("2006-01-02T15:04:05-07:00"),
	}
}

func e15ParseGPUs(lines []string) []map[string]any {
	gpus := []map[string]any{}
	for _, line := range lines {
		columns := strings.SplitN(line, ",", 4)
		if len(columns) != 4 || !e15Digits(strings.TrimSpace(columns[0])) {
			continue
		}
		gpus = append(gpus, map[string]any{
			"index":     strings.TrimSpace(columns[0]),
			"uuid":      strings.TrimSpace(columns[1]),
			"memory_mb": e15Int(strings.TrimSpace(columns[2])),
			"name":      strings.TrimSpace(columns[3]),
		})
	}

	return gpus
}

func e15ValueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

func e15Int(value string) int {
	number, _ := strconv.Atoi(strings.TrimSpace(value))

	return number
}

func e15Digits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}
