package filedownload

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"app/internal/secretmanagers"
	"app/models"
)

// u07bDAV is a WebDAV share with one file of a given size. A download writes
// zeros, so the test needs neither disk nor memory for the file.
type u07bDAV struct {
	size     int64
	mu       sync.Mutex
	requests []string
	deleted  bool
	redirect string
}

func (d *u07bDAV) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	d.mu.Lock()
	d.requests = append(d.requests, request.Method+" "+request.URL.Path)
	d.mu.Unlock()
	if d.redirect != "" {
		http.Redirect(writer, request, d.redirect, http.StatusFound)

		return
	}
	const file = "/backups/data/dump.sql.gz"
	if request.URL.Path != file {
		http.NotFound(writer, request)

		return
	}
	switch request.Method {
	case "PROPFIND":
		writer.Header().Set("Content-Type", "application/xml; charset=utf-8")
		writer.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(writer, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>`+file+
			`</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>`+strconv.FormatInt(d.size, 10)+
			`</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	case http.MethodGet:
		writer.Header().Set("Content-Length", strconv.FormatInt(d.size, 10))
		block := make([]byte, 64<<10)
		for written := int64(0); written < d.size; {
			chunk := min(int64(len(block)), d.size-written)
			if _, err := writer.Write(block[:chunk]); err != nil {
				return
			}
			written += chunk
		}
	case http.MethodDelete:
		d.mu.Lock()
		d.deleted = true
		d.mu.Unlock()
		writer.WriteHeader(http.StatusNoContent)
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

type u07bCounter struct{ bytes atomic.Int64 }

func (c *u07bCounter) Write(p []byte) (int, error) {
	c.bytes.Add(int64(len(p)))

	return len(p), nil
}

func u07bDAVStorage(t *testing.T, server *httptest.Server, host string) *models.S3Storage {
	t.Helper()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}

	return u23Storage("dav-storage", models.BackupStorageWebdav, "http://"+host+":"+port+"/backups")
}

// TestU07bAWebDAVCopyStreamsWithoutBuffering proves that the memory of a
// download does not grow with the file: 256 MiB pass through while the run
// allocates a few MiB. Reading the file whole would allocate it at least once.
func TestU07bAWebDAVCopyStreamsWithoutBuffering(t *testing.T) {
	const size = 256 << 20

	dav := &u07bDAV{size: size}
	server := httptest.NewServer(dav)
	t.Cleanup(server.Close)
	u23Fakes(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"dav.example.test"}}, map[string]string{"dav.example.test": "127.0.0.1"})
	storage := u07bDAVStorage(t, server, "dav.example.test")

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	file := U07bOpenBackup(t.Context(), storage, "/data/dump.sql.gz")
	if file == nil {
		t.Fatal("the copy was not found")
	}
	defer file.Close()
	counter := &u07bCounter{}
	if err := file.WriteTo(t.Context(), counter); err != nil {
		t.Fatalf("download: %v", err)
	}
	runtime.ReadMemStats(&after)

	if file.Size != size || counter.bytes.Load() != size {
		t.Fatalf("size = %d, streamed = %d, want %d", file.Size, counter.bytes.Load(), int64(size))
	}
	if file.Name() != "dump.sql.gz" {
		t.Fatalf("name = %q", file.Name())
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("a %d MiB download allocated %d MiB; it must stream", size>>20, allocated>>20)
	}
}

func TestU07bDeleteBackupRemovesAWebDAVCopy(t *testing.T) {
	dav := &u07bDAV{size: 10}
	server := httptest.NewServer(dav)
	t.Cleanup(server.Close)
	u23Fakes(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"dav.example.test"}}, map[string]string{"dav.example.test": "127.0.0.1"})

	if err := U07bDeleteBackup(t.Context(), u07bDAVStorage(t, server, "dav.example.test"), "/data/dump.sql.gz"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !dav.deleted {
		t.Fatalf("the share got %v, want a DELETE of the file", dav.requests)
	}
}

func TestU07bRemoteCopyRefusesADisallowedHostAndRedirects(t *testing.T) {
	target := &u07bDAV{size: 1}
	targetServer := httptest.NewServer(target)
	t.Cleanup(targetServer.Close)
	dav := &u07bDAV{size: 1, redirect: targetServer.URL + "/backups/data/dump.sql.gz"}
	server := httptest.NewServer(dav)
	t.Cleanup(server.Close)

	// Not allowlisted: a loopback address is refused and no request is sent.
	u23Fakes(t, secretmanagers.URLPolicy{}, map[string]string{"dav.example.test": "127.0.0.1"})
	storage := u07bDAVStorage(t, server, "dav.example.test")
	if file := U07bOpenBackup(t.Context(), storage, "/data/dump.sql.gz"); file != nil {
		t.Fatal("a loopback share was opened")
	}
	if err := U07bDeleteBackup(t.Context(), storage, "/data/dump.sql.gz"); err == nil {
		t.Fatal("a loopback share was deleted from")
	}
	if len(dav.requests) != 0 {
		t.Fatalf("the refused share got %v", dav.requests)
	}

	// Allowed share that redirects: the redirect is not followed.
	u23Fakes(t, secretmanagers.URLPolicy{AllowLocalhost: true, Allowlist: []string{"dav.example.test"}}, map[string]string{"dav.example.test": "127.0.0.1"})
	if file := U07bOpenBackup(t.Context(), storage, "/data/dump.sql.gz"); file != nil {
		t.Fatal("a redirected share was opened")
	}
	if len(dav.requests) == 0 || len(target.requests) != 0 {
		t.Fatalf("share requests = %v, redirect target requests = %v", dav.requests, target.requests)
	}
}
