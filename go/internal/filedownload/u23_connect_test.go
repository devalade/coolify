package filedownload

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/crypt"

	"app/internal/secretmanagers"
	"app/models"
)

// u23Fakes replaces the resolver and the policy of the instance, so the test
// sends no DNS query and reads no database.
func u23Fakes(t *testing.T, policy secretmanagers.URLPolicy, hosts map[string]string) {
	t.Helper()

	previousResolver, previousPolicy := U23Resolver, U23Policy
	U23Resolver = func(_ context.Context, host string) ([]netip.Addr, error) {
		address, ok := hosts[host]
		if !ok {
			return nil, errors.New("no such host")
		}

		return []netip.Addr{netip.MustParseAddr(address)}, nil
	}
	U23Policy = func(context.Context) secretmanagers.URLPolicy { return policy }
	t.Cleanup(func() { U23Resolver, U23Policy = previousResolver, previousPolicy })
}

func u23Storage(uuid string, storageType models.BackupStorageType, endpoint string) *models.S3Storage {
	bucket := "backups"

	return &models.S3Storage{
		UUID: uuid, Type: storageType, Endpoint: &endpoint, Bucket: &bucket, Region: "us-east-1",
		UsePathStyleEndpoint: true,
		Key:                  crypt.NewEncrypted("AKIAEXAMPLEKEY"), Secret: crypt.NewEncrypted("top-secret-value"),
	}
}

func TestU23CheckEndpointRefusesInternalTargets(t *testing.T) {
	u23Fakes(t, secretmanagers.URLPolicy{}, map[string]string{
		"s3.example.com":       "93.184.216.34",
		"internal.example.com": "10.0.0.5",
		"coolify-minio":        "172.18.0.9",
	})

	refused := map[string]string{
		"https://internal.example.com":  "private",
		"https://169.254.169.254":       "link-local",
		"http://127.0.0.1:9000":         "loopback",
		"https://[::1]":                 "loopback",
		"sftp://169.254.169.254:22/tmp": "link-local",
		"https://localhost":             "localhost",
		"https://unknown.example.com":   "unresolved",
	}
	for endpoint, kind := range refused {
		storageType := models.BackupStorageS3
		if strings.HasPrefix(endpoint, "sftp:") {
			storageType = models.BackupStorageSftp
		}
		if _, err := U23CheckEndpoint(t.Context(), u23Storage("storage-uuid", storageType, endpoint)); err == nil {
			t.Fatalf("%s endpoint %s passed the check", kind, endpoint)
		}
	}

	if _, err := U23CheckEndpoint(t.Context(), u23Storage("storage-uuid", models.BackupStorageSftp, "sftp://s3.example.com:2222/backups")); err != nil {
		t.Fatalf("a public SFTP host was refused: %v", err)
	}
	if pin, err := U23CheckEndpoint(t.Context(), u23Storage("storage-uuid", models.BackupStorageS3, "https://s3.example.com")); err != nil || len(pin.Addresses) != 1 {
		t.Fatalf("a public endpoint: pin = %+v, err = %v", pin, err)
	}
}

func TestU23MinioException(t *testing.T) {
	u23Fakes(t, secretmanagers.URLPolicy{}, map[string]string{"coolify-minio": "172.18.0.9", "other-minio": "172.18.0.9"})

	if _, err := U23CheckEndpoint(t.Context(), u23Storage("minio", models.BackupStorageS3, "http://coolify-minio:9000")); err != nil {
		t.Fatalf("the bundled MinIO storage was refused: %v", err)
	}
	if _, err := U23CheckEndpoint(t.Context(), u23Storage("another", models.BackupStorageS3, "http://coolify-minio:9000")); err == nil {
		t.Fatal("another storage reached the coolify-minio host")
	}
	if _, err := U23CheckEndpoint(t.Context(), u23Storage("minio", models.BackupStorageS3, "http://other-minio:9000")); err == nil {
		t.Fatal("the minio storage reached another private host")
	}
}

func TestU23GuardedDialConnectsOnlyToTheCheckedAddress(t *testing.T) {
	u23Fakes(t, secretmanagers.URLPolicy{}, map[string]string{
		"s3.example.com":        "93.184.216.34",
		"rebinding.example.com": "10.0.0.5",
	})
	var dialed []string
	previous := u23Dial
	u23Dial = func(_ context.Context, _, address string) (net.Conn, error) {
		dialed = append(dialed, address)

		return nil, errors.New("not connected")
	}
	t.Cleanup(func() { u23Dial = previous })
	dial := u23GuardedDial(secretmanagers.URLPolicy{})

	_, _ = dial(t.Context(), "tcp", "s3.example.com:443")
	if len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Fatalf("dialed = %v, want only the resolved public address", dialed)
	}
	for _, address := range []string{"rebinding.example.com:443", "169.254.169.254:80", "127.0.0.1:22", "10.0.0.5:22"} {
		if _, err := dial(t.Context(), "tcp", address); err == nil || !errors.Is(err, secretmanagers.ErrURLNotAllowed) {
			t.Fatalf("dial %s: err = %v, want a refused address", address, err)
		}
	}
	if len(dialed) != 1 {
		t.Fatalf("dialed = %v, a refused address was dialed", dialed)
	}
}

func TestU23ConnectionTestDoesNotFollowRedirects(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)

	// The test servers are on loopback, so the policy allows exactly them.
	u23Fakes(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"127.0.0.1"}}, nil)

	err := U23TestConnection(t.Context(), u23Storage("storage-uuid", models.BackupStorageS3, redirector.URL), true)
	if err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("err = %v, want the redirect refused as an S3 error", err)
	}
	if hits.Load() != 0 {
		t.Fatal("the redirect target was requested")
	}

	// The same server without the allowlist is refused before any request.
	u23Fakes(t, secretmanagers.URLPolicy{}, nil)
	err = U23TestConnection(t.Context(), u23Storage("storage-uuid", models.BackupStorageS3, redirector.URL), true)
	if err == nil || !errors.Is(err, secretmanagers.ErrURLNotAllowed) {
		t.Fatalf("err = %v, want a loopback endpoint refused", err)
	}
}
