package database_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/crypt"

	"app/internal/database"
	"app/internal/filedownload"
	"app/internal/secretmanagers"
	"app/models"
)

// u07bFakeS3 is a storage endpoint that records the requests it gets.
type u07bFakeS3 struct {
	mu       sync.Mutex
	requests []string
	redirect string
	size     string
}

func (s *u07bFakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, request.Method+" "+request.URL.Path)
	s.mu.Unlock()
	if s.redirect != "" {
		http.Redirect(writer, request, s.redirect, http.StatusFound)

		return
	}
	if !strings.HasSuffix(request.URL.Path, "/dump.sql") {
		http.NotFound(writer, request)

		return
	}
	writer.Header().Set("Content-Length", s.size)
	writer.WriteHeader(http.StatusOK)
}

func (s *u07bFakeS3) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.requests)
}

// u07bResolve makes every test host resolve to the given address and applies
// the policy, so no test sends a DNS query or reads the instance settings.
func u07bResolve(t *testing.T, policy secretmanagers.URLPolicy, address string) {
	t.Helper()

	previousResolver, previousPolicy := filedownload.U23Resolver, filedownload.U23Policy
	filedownload.U23Resolver = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(address)}, nil
	}
	filedownload.U23Policy = func(context.Context) secretmanagers.URLPolicy { return policy }
	t.Cleanup(func() { filedownload.U23Resolver, filedownload.U23Policy = previousResolver, previousPolicy })
}

func u07bStorage(t *testing.T, server *httptest.Server, host string) *models.S3Storage {
	t.Helper()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + host + ":" + port
	bucket := "u07b-bucket"

	return &models.S3Storage{
		UUID: "u07b-storage", Name: "Fake S3", Type: models.BackupStorageS3, Endpoint: &endpoint, Bucket: &bucket,
		Region: "us-east-1", UsePathStyleEndpoint: true, IsUsable: true,
		Key: crypt.NewEncrypted("AKIAEXAMPLE"), Secret: crypt.NewEncrypted("secret-value"),
	}
}

const u07bKey = "data/coolify/backups/databases/golden-1/golden-postgres-goldenpostgres0000000001/dump.sql"

func TestU07bImportDownloadsAndRestoresFromAnS3Server(t *testing.T) {
	fake := &u07bFakeS3{size: "4096"}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	u07bResolve(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"s3.example.test"}}, "127.0.0.1")
	storage := u07bStorage(t, server, "s3.example.test")

	prepared, objects, err := database.U07bPrepareImportStorage(t.Context(), storage)
	if err != nil {
		t.Fatalf("prepare the storage: %v", err)
	}
	transport := &e12bJobTransport{}
	options := e12bTestOptions(*prepared, objects)
	if _, err := database.ImportDatabase(t.Context(), transport, e12bTestResource(),
		database.ImportSource{Type: "s3", S3StorageUUID: storage.UUID, Path: u07bKey}, options); err != nil {
		t.Fatalf("import: %v", err)
	}

	if fake.count() < 2 || !strings.HasPrefix(fake.requests[0], "HEAD /u07b-bucket/"+u07bKey) {
		t.Fatalf("the server got %v, want a HEAD for the object", fake.requests)
	}
	all := strings.Join(transport.calls, "\n")
	for _, want := range []string{"mc cp", "s3temp/u07b-bucket/" + u07bKey, "--resolve", "s3.example.test:", "=127.0.0.1", "/tmp/restore"} {
		if !strings.Contains(all, want) {
			t.Fatalf("the restore commands lack %q:\n%s", want, all)
		}
	}
	if len(transport.inputs) == 0 || !strings.Contains(transport.inputs[0], "AKIAEXAMPLE") {
		t.Fatalf("the credentials did not go over stdin: %v", transport.inputs)
	}
}

func TestU07bImportRefusesADisallowedEndpoint(t *testing.T) {
	fake := &u07bFakeS3{size: "4096"}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	// The host resolves to a private address and nothing allowlists it.
	u07bResolve(t, secretmanagers.URLPolicy{}, "10.0.0.5")
	storage := u07bStorage(t, server, "internal.example.test")

	_, _, err := database.U07bPrepareImportStorage(t.Context(), storage)
	var refusal database.ImportError
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "not allowed") {
		t.Fatalf("prepare: err = %v, want a refusal of the endpoint", err)
	}
	if fake.count() != 0 {
		t.Fatalf("the refused endpoint got %d requests", fake.count())
	}

	// A real loopback address is refused as well, with the default policy.
	u07bResolve(t, secretmanagers.URLPolicy{}, "127.0.0.1")
	if _, _, err := database.U07bPrepareImportStorage(t.Context(), u07bStorage(t, server, "s3.example.test")); err == nil {
		t.Fatal("a loopback endpoint was accepted")
	}
	if fake.count() != 0 {
		t.Fatalf("the refused endpoint got %d requests", fake.count())
	}
}

func TestU07bImportDoesNotFollowARedirect(t *testing.T) {
	target := &u07bFakeS3{size: "1"}
	targetServer := httptest.NewServer(target)
	t.Cleanup(targetServer.Close)
	fake := &u07bFakeS3{redirect: targetServer.URL + "/stolen"}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	u07bResolve(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"s3.example.test"}}, "127.0.0.1")
	storage := u07bStorage(t, server, "s3.example.test")

	prepared, objects, err := database.U07bPrepareImportStorage(t.Context(), storage)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.ImportDatabase(t.Context(), &e12bJobTransport{}, e12bTestResource(),
		database.ImportSource{Type: "s3", S3StorageUUID: storage.UUID, Path: u07bKey}, e12bTestOptions(*prepared, objects))
	if err == nil {
		t.Fatal("a redirect from the storage was accepted as the backup")
	}
	if fake.count() == 0 || target.count() != 0 {
		t.Fatalf("storage requests = %d, redirect target requests = %d; the redirect must not be followed", fake.count(), target.count())
	}
}

func TestU07bCheckImportFileReportsTheSizeAndRefusesOtherBackups(t *testing.T) {
	objects := e12bJobObjects{}
	size, err := database.U07bCheckImportFile(t.Context(), e12bTestResource(), "/"+e12bTestKey, 1, false, objects)
	if err != nil || size != 2048 {
		t.Fatalf("check = %d, %v; want 2048", size, err)
	}
	other := "data/coolify/backups/databases/golden-1/other-database-uuid00000000000001/dump.sql"
	if _, err := database.U07bCheckImportFile(t.Context(), e12bTestResource(), other, 1, false, objects); err == nil {
		t.Fatal("a backup of another database was accepted")
	}
	if _, err := database.U07bCheckImportFile(t.Context(), e12bTestResource(), "a;b/dump.sql", 1, true, objects); err == nil {
		t.Fatal("an unsafe path was accepted")
	}
}
