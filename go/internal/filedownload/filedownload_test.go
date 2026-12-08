package filedownload

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/containerfiles"
	"app/models"
)

func TestPresignMatchesTheAwsExample(t *testing.T) {
	s := signer{
		credentials: Credentials{
			Key:    "AKIAIOSFODNN7EXAMPLE",
			Secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		},
		region: "us-east-1",
		scheme: "https",
		host:   "examplebucket.s3.amazonaws.com",
		now:    time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC),
	}

	query := s.presign(http.MethodGet, "/test.txt", url.Values{}, nil, 24*time.Hour)

	if !strings.Contains(query, "X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404") {
		t.Fatalf("presigned query = %s", query)
	}
	if !strings.Contains(query, "X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request") {
		t.Fatalf("presigned query = %s", query)
	}
	if !strings.Contains(query, "X-Amz-SignedHeaders=host") {
		t.Fatalf("presigned query = %s", query)
	}
}

type recordingCommands struct {
	Commands map[string]string `json:"commands"`
}

func phpCommands(t *testing.T) recordingCommands {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("..", "containerfiles", "testdata", "e25", "recordings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recordings map[string]recordingCommands
	if err := json.Unmarshal(raw, &recordings); err != nil {
		t.Fatal(err)
	}

	return recordings["list"]
}

func TestCommandsMatchPhp(t *testing.T) {
	recording := phpCommands(t)

	sizeCommand, err := BuildHostFileSizeCommand("/data/coolify/backups/db.dump")
	if err != nil {
		t.Fatal(err)
	}
	if sizeCommand != recording.Commands["host_file_size"] {
		t.Fatalf("host file size:\nphp: %s\ngo:  %s", recording.Commands["host_file_size"], sizeCommand)
	}

	headers := [][2]string{{"Content-Type", "application/octet-stream"}}
	uploadCommand, err := BuildHostFileUploadCommand("/data/coolify/backups/db.dump", "https://downloads.example.com/bucket/key?X-Amz-Signature=deadbeef", headers)
	if err != nil {
		t.Fatal(err)
	}
	if uploadCommand != recording.Commands["host_file_upload"] {
		t.Fatalf("host file upload:\nphp: %s\ngo:  %s", recording.Commands["host_file_upload"], uploadCommand)
	}

	if got, want := containerfiles.CurlHeaderArgs([][2]string{
		{"Content-Type", "application/octet-stream"},
		{"Content-Disposition", `attachment; filename="db.dump"`},
	}), recording.Commands["curl_headers"]; got != want {
		t.Fatalf("curl headers:\nphp: %s\ngo:  %s", want, got)
	}

	if got, want := ContentDisposition("héllo wörld.tar.gz"), recording.Commands["content_disposition"]; got != want {
		t.Fatalf("content disposition:\nphp: %s\ngo:  %s", want, got)
	}
	if got, want := ContentDisposition("---"), recording.Commands["content_disposition_fallback"]; got != want {
		t.Fatalf("content disposition fallback:\nphp: %s\ngo:  %s", want, got)
	}
}

func TestPresignedURLsAddressTheObject(t *testing.T) {
	storage := testStorage("https://s3.example.com")
	now := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)

	uploadURL, headers, err := UploadURL(storage, "coolify-file-downloads/abc", "backup.tar.gz", now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uploadURL, "https://s3.example.com/coolify/coolify-file-downloads/abc?X-Amz-Algorithm=") {
		t.Fatalf("upload url = %s", uploadURL)
	}
	if len(headers) != 1 || headers[0][0] != "Content-Disposition" || !strings.Contains(headers[0][1], `filename="backup.tar.gz"`) {
		t.Fatalf("headers = %v", headers)
	}
	if !strings.Contains(uploadURL, "X-Amz-SignedHeaders=content-disposition%3Bhost") {
		t.Fatalf("the upload url does not sign the disposition header: %s", uploadURL)
	}

	downloadURL, err := DownloadURL(storage, "coolify-file-downloads/abc", now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(downloadURL, "https://s3.example.com/coolify/coolify-file-downloads/abc?") ||
		!strings.Contains(downloadURL, "X-Amz-Expires=900") ||
		!strings.Contains(downloadURL, "X-Amz-SignedHeaders=host") {
		t.Fatalf("download url = %s", downloadURL)
	}
}

func TestObjectKeyShape(t *testing.T) {
	key, err := ObjectKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, Prefix) || len(key) != len(Prefix)+48 {
		t.Fatalf("key = %q", key)
	}
	for _, r := range strings.TrimPrefix(key, Prefix) {
		if !strings.ContainsRune("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", r) {
			t.Fatalf("key %q holds %q", key, r)
		}
	}
}

func testStorage(endpoint string) *models.S3Storage {
	bucket := "coolify"
	region := "us-east-1"
	pathStyle := true
	storage := &models.S3Storage{Bucket: &bucket, Region: region, UsePathStyleEndpoint: pathStyle}
	storage.Endpoint = &endpoint
	storage.Key.Value = "key"
	storage.Secret.Value = "secret"

	return storage
}

func TestEnsureLifecycleRuleKeepsOtherRules(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `<LifecycleConfiguration><Rule><ID>keep-me</ID><Filter><Prefix>backups/</Prefix></Filter><Status>Enabled</Status><Expiration><Days>30</Days></Expiration></Rule><Rule><ID>coolify-file-downloads</ID><Filter><Prefix>coolify-file-downloads/</Prefix></Filter><Status>Enabled</Status><Expiration><Days>1</Days></Expiration></Rule></LifecycleConfiguration>`)
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			body = string(raw)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	if err := EnsureLifecycleRule(context.Background(), server.Client(), testStorage(server.URL)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "<ID>keep-me</ID>") {
		t.Fatalf("the other rule was dropped: %s", body)
	}
	if strings.Count(body, "<ID>coolify-file-downloads</ID>") != 1 {
		t.Fatalf("the download rule appears %d times: %s", strings.Count(body, "<ID>coolify-file-downloads</ID>"), body)
	}
	if !strings.Contains(body, "<Prefix>coolify-file-downloads/</Prefix>") {
		t.Fatalf("the download rule is missing its prefix: %s", body)
	}
}

func TestEnsureBucketIsPrivate(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer private.Close()
	if err := EnsureBucketIsPrivate(context.Background(), private.Client(), testStorage(private.URL)); err != nil {
		t.Fatalf("private bucket: %v", err)
	}

	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<ListBucketResult/>`)
	}))
	defer public.Close()
	err := EnsureBucketIsPrivate(context.Background(), public.Client(), testStorage(public.URL))
	if err == nil || !strings.Contains(err.Error(), "allows anonymous listing") {
		t.Fatalf("public bucket error = %v", err)
	}

	internal := testStorage("http://coolify-minio:9000")
	internal.UUID = "minio"
	err = EnsureBucketIsPrivate(context.Background(), http.DefaultClient, internal)
	if err == nil || !strings.Contains(err.Error(), "internal Docker host name") {
		t.Fatalf("internal endpoint error = %v", err)
	}
}
