package database_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"app/internal/database"
)

// e12bJobTransport records the batches and the stdin of an import from a
// storage.
type e12bJobTransport struct {
	calls  []string
	inputs []string
}

func (t *e12bJobTransport) Run(_ context.Context, lines []string) (string, error) {
	t.calls = append(t.calls, strings.Join(lines, "\n"))

	return "", nil
}

func (t *e12bJobTransport) RunWithInput(_ context.Context, lines []string, input string) (string, error) {
	t.calls = append(t.calls, strings.Join(lines, "\n"))
	t.inputs = append(t.inputs, input)

	return "", nil
}

func (t *e12bJobTransport) Copy(_ context.Context, _, _ string) error { return nil }

// e12bJobObjects answers the object lookup of an import without a provider.
type e12bJobObjects struct {
	url string
}

func (o e12bJobObjects) Exists(_ context.Context, _ string) (bool, error) { return true, nil }
func (o e12bJobObjects) Size(_ context.Context, _ string) (int64, error)  { return 2048, nil }

func (o e12bJobObjects) DownloadURL(_ context.Context, _ string) (string, error) {
	return o.url, nil
}

const e12bTestOperation = "11111111-1111-4111-8111-111111111111"

const e12bTestKey = "data/coolify/backups/databases/golden-1/golden-postgres-goldenpostgres0000000001/dump.sql"

func e12bTestResource() database.ImportResource {
	return database.ImportResource{
		Type:      "standalone-postgresql",
		UUID:      "goldenpostgres0000000001",
		Name:      "golden-postgres",
		Image:     "postgres:18-alpine",
		Status:    "running:healthy",
		ServerID:  1,
		Server:    database.Server{IP: "10.0.0.1", User: "root", IsFunctional: true},
		Network:   "coolify",
		Container: "goldenpostgres0000000001",
	}
}

func e12bTestOptions(storage database.E12bS3Storage, objects database.E12bS3Objects) database.ImportOptions {
	return database.ImportOptions{
		OperationID: e12bTestOperation,
		HelperImage: "docker.io/coollabsio/coolify-helper:1.0.0-golden",
		RcloneImage: "docker.io/rclone/rclone:1.0.0-golden",
		TeamID:      1,
		Network:     "coolify",
		Now:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		S3Storage:   &storage,
		S3Objects:   objects,
	}
}

// TestE12bImportWithACurlEndpoint ports the one download that the golden
// fixtures cannot repeat: an endpoint with a path needs a presigned URL, whose
// signature carries the time of the run. The test fixes the clock, so the
// config and the command stay the same on every run.
func TestE12bImportWithACurlEndpoint(t *testing.T) {
	pathStyle := true
	storage := database.E12bS3Storage{
		Name:         "golden-bucket-storage",
		Type:         "s3",
		Bucket:       "golden-bucket",
		Endpoint:     "https://s3.example.com/storage/v1/s3",
		Region:       "eu-west-1",
		Key:          "fixture-s3-key",
		Secret:       "fixture-s3-secret",
		UsePathStyle: &pathStyle,
		// The pinned address and the TLS setting reach the curl config.
		SkipTLSVerification: true,
		ResolveEntries:      []string{"s3.example.com:443=10.0.0.1"},
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	presigned, err := database.E12bPresignDownload(storage, e12bTestKey, now, database.E12bS3ImportCurlTTL)
	if err != nil {
		t.Fatal(err)
	}

	transport := &e12bJobTransport{}
	_, err = database.ImportDatabase(context.Background(), transport, e12bTestResource(),
		database.ImportSource{Type: "s3", S3StorageUUID: "goldenstorage00000000001", Path: e12bTestKey},
		e12bTestOptions(storage, e12bJobObjects{url: presigned}))
	if err != nil {
		t.Fatal(err)
	}

	helper := "s3-restore-" + e12bTestOperation
	wantFirst := "docker rm -f 's3-restore-" + e12bTestOperation + "' 2>/dev/null || true\n" +
		"docker run -d --network 'coolify' --name 's3-restore-" + e12bTestOperation + "' -e 'MC_REGION=eu-west-1' -e MC_INSECURE=true " +
		"'docker.io/coollabsio/coolify-helper:1.0.0-golden' sleep 86400"
	if transport.calls[0] != wantFirst {
		t.Fatalf("start helper:\n got %s\nwant %s", transport.calls[0], wantFirst)
	}
	wantWrite := "docker exec -i '" + helper + "' sh -c 'umask 077 && cat > /tmp/s3-transfer.curl'"
	if transport.calls[1] != wantWrite {
		t.Fatalf("write config:\n got %s\nwant %s", transport.calls[1], wantWrite)
	}
	wantConfig := "url = \"" + presigned + "\"\nsilent\nshow-error\noutput = \"/tmp/restore\"\nfail\n" +
		"resolve = \"s3.example.com:443:10.0.0.1\"\ninsecure\n"
	if transport.inputs[0] != wantConfig {
		t.Fatalf("curl config:\n got %q\nwant %q", transport.inputs[0], wantConfig)
	}
	wantDownload := "docker exec '" + helper + "' curl --config /tmp/s3-transfer.curl"
	if first := strings.Split(transport.calls[2], "\n")[0]; first != wantDownload {
		t.Fatalf("download:\n got %s\nwant %s", first, wantDownload)
	}
}

// TestE12bImportFromARcloneStorage proves the commands of an SFTP storage,
// which rclone serves instead of the MinIO client.
func TestE12bImportFromARcloneStorage(t *testing.T) {
	hostKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGoldenHostKey"
	privateKey := "-----BEGIN OPENSSH PRIVATE KEY-----\nfixture\n-----END OPENSSH PRIVATE KEY-----"
	storage := database.E12bS3Storage{
		Name:          "golden-sftp-storage",
		Type:          "sftp",
		Endpoint:      "sftp://sftp.example.com",
		Region:        "eu-west-1",
		Key:           "fixture-sftp-user",
		HostKey:       &hostKey,
		PrivateKeyPEM: &privateKey,
	}

	transport := &e12bJobTransport{}
	_, err := database.ImportDatabase(context.Background(), transport, e12bTestResource(),
		database.ImportSource{Type: "s3", S3StorageUUID: "goldenstorage00000000002", Path: e12bTestKey},
		e12bTestOptions(storage, e12bJobObjects{url: "https://presigned.example.com/object"}))
	if err != nil {
		t.Fatal(err)
	}

	helper := "s3-restore-" + e12bTestOperation
	wantStart := "docker rm -f '" + helper + "' >/dev/null 2>&1 || true\n" +
		"docker run -d --rm --name '" + helper + "' --label coolify.type=rclone --network 'coolify' " +
		"--entrypoint sleep 'docker.io/rclone/rclone:1.0.0-golden' 86400 >/dev/null"
	if transport.calls[0] != wantStart {
		t.Fatalf("start rclone:\n got %s\nwant %s", transport.calls[0], wantStart)
	}
	wantConfig := fmt.Sprintf("[storage]\ntype = sftp\nhost = sftp.example.com\nport = 22\nshell_type = none\nhost_keys = %s\nuser = fixture-sftp-user\nkey_pem = -----BEGIN OPENSSH PRIVATE KEY-----\\nfixture\\n-----END OPENSSH PRIVATE KEY-----\n", hostKey)
	if transport.inputs[0] != wantConfig {
		t.Fatalf("rclone config:\n got %q\nwant %q", transport.inputs[0], wantConfig)
	}
	wantDownload := "docker exec '" + helper + "' rclone --config /tmp/rclone.conf --contimeout 15s copyto 'storage:" + e12bTestKey + "' /tmp/restore"
	if first := strings.Split(transport.calls[2], "\n")[0]; first != wantDownload {
		t.Fatalf("download:\n got %s\nwant %s", first, wantDownload)
	}
}
