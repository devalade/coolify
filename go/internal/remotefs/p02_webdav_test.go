package remotefs_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/remotefs"
)

type davFile struct {
	content  []byte
	modified time.Time
}

type davServer struct {
	prefix   string
	mu       sync.Mutex
	files    map[string]davFile
	dirs     map[string]bool
	requests []string
	stall    bool
}

func newDAVServer(t *testing.T, prefix string) (*davServer, *httptest.Server) {
	t.Helper()

	server := &davServer{
		prefix: prefix,
		files:  map[string]davFile{},
		dirs:   map[string]bool{"": true},
	}
	httpServer := httptest.NewServer(server)
	t.Cleanup(httpServer.Close)

	return server, httpServer
}

func (s *davServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, request.Method+" "+request.URL.Path)
	s.mu.Unlock()

	path := request.URL.Path
	if !strings.HasPrefix(path, s.prefix) {
		http.NotFound(writer, request)

		return
	}
	relative := strings.Trim(path[len(s.prefix):], "/")

	if s.stall && relative == "stall.sql" {
		time.Sleep(time.Second)
		writer.WriteHeader(http.StatusOK)

		return
	}

	switch request.Method {
	case http.MethodGet:
		s.mu.Lock()
		file, ok := s.files[relative]
		s.mu.Unlock()
		if !ok {
			http.NotFound(writer, request)

			return
		}
		writer.Header().Set("Last-Modified", file.modified.UTC().Format(http.TimeFormat))
		_, _ = writer.Write(file.content)
	case http.MethodPut:
		content, err := io.ReadAll(request.Body)
		if err != nil {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}
		s.mu.Lock()
		s.files[relative] = davFile{content: content, modified: time.Now().UTC()}
		s.mu.Unlock()
		writer.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		s.mu.Lock()
		_, isFile := s.files[relative]
		wasDirectory := s.dirs[relative]
		delete(s.files, relative)
		for name := range s.files {
			if strings.HasPrefix(name, relative+"/") {
				delete(s.files, name)
			}
		}
		for name := range s.dirs {
			if name != relative && strings.HasPrefix(name, relative+"/") {
				delete(s.dirs, name)
			}
		}
		delete(s.dirs, relative)
		s.mu.Unlock()
		if !isFile && !wasDirectory {
			http.NotFound(writer, request)

			return
		}
		writer.WriteHeader(http.StatusNoContent)
	case "MKCOL":
		s.mu.Lock()
		_, exists := s.dirs[relative]
		parent := ""
		if index := strings.LastIndex(relative, "/"); index >= 0 {
			parent = relative[:index]
		}
		parentExists := s.dirs[parent]
		if !exists && parentExists {
			s.dirs[relative] = true
		}
		s.mu.Unlock()
		switch {
		case exists:
			writer.WriteHeader(http.StatusMethodNotAllowed)
		case !parentExists:
			writer.WriteHeader(http.StatusConflict)
		default:
			writer.WriteHeader(http.StatusCreated)
		}
	case "PROPFIND":
		s.propfind(writer, request, relative)
	case "MOVE", "COPY":
		s.transfer(writer, request, relative)
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *davServer) propfind(writer http.ResponseWriter, request *http.Request, relative string) {
	s.mu.Lock()
	_, isFile := s.files[relative]
	isDirectory := s.dirs[relative]
	var children []string
	if request.Header.Get("Depth") == "1" {
		seen := map[string]bool{}
		for name := range s.files {
			if strings.HasPrefix(name, relative+"/") || relative == "" {
				remainder := strings.TrimPrefix(strings.TrimPrefix(name, relative), "/")
				if index := strings.Index(remainder, "/"); index >= 0 {
					remainder = remainder[:index]
				}
				if remainder != "" {
					seen[remainder] = true
				}
			}
		}
		for name := range s.dirs {
			if name == "" || name == relative {
				continue
			}
			if strings.HasPrefix(name, relative+"/") || relative == "" {
				remainder := strings.TrimPrefix(strings.TrimPrefix(name, relative), "/")
				if index := strings.Index(remainder, "/"); index >= 0 {
					remainder = remainder[:index]
				}
				if remainder != "" {
					seen[remainder] = true
				}
			}
		}
		for name := range seen {
			children = append(children, name)
		}
	}
	s.mu.Unlock()

	if !isFile && !isDirectory {
		http.NotFound(writer, request)

		return
	}

	var body strings.Builder
	body.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
	writeEntry := func(name string) {
		full := relative
		if name != "" {
			if relative == "" {
				full = name
			} else {
				full = relative + "/" + name
			}
		}
		s.mu.Lock()
		file, fileOK := s.files[full]
		directory := s.dirs[full]
		s.mu.Unlock()

		href := (&url.URL{Path: s.prefix + full}).EscapedPath()
		if directory && !strings.HasSuffix(href, "/") {
			href += "/"
		}
		body.WriteString("<d:response><d:href>" + href)
		body.WriteString(`</d:href><d:propstat><d:prop>`)
		if directory {
			body.WriteString(`<d:resourcetype><d:collection/></d:resourcetype>`)
		} else {
			body.WriteString(`<d:resourcetype/>`)
			body.WriteString("<d:getcontentlength>" + strconv.Itoa(len(file.content)) + "</d:getcontentlength>")
			body.WriteString("<d:getlastmodified>" + file.modified.UTC().Format(http.TimeFormat) + "</d:getlastmodified>")
			body.WriteString("<d:getcontenttype>application/sql</d:getcontenttype>")
		}
		body.WriteString(`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
		_ = fileOK
	}

	writeEntry("")
	for _, child := range children {
		writeEntry(child)
	}
	body.WriteString(`</d:multistatus>`)

	writer.Header().Set("Content-Type", "application/xml; charset=utf-8")
	writer.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(writer, body.String())
}

func (s *davServer) transfer(writer http.ResponseWriter, request *http.Request, relative string) {
	destination := request.Header.Get("Destination")
	parsed, err := url.Parse(destination)
	if err != nil || !strings.HasPrefix(parsed.Path, s.prefix) {
		writer.WriteHeader(http.StatusBadGateway)

		return
	}
	target := strings.Trim(parsed.Path[len(s.prefix):], "/")

	s.mu.Lock()
	defer s.mu.Unlock()
	if file, ok := s.files[relative]; ok {
		s.files[target] = file
		if request.Method == "MOVE" {
			delete(s.files, relative)
		}
		writer.WriteHeader(http.StatusCreated)

		return
	}
	writer.WriteHeader(http.StatusNotFound)
}

func (s *davServer) directoryExists(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.dirs[path]
}

func TestWebDAVRoundTrip(t *testing.T) {
	server, httpServer := newDAVServer(t, "/dav/My Backups/")

	filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{
		BaseURL:        httpServer.URL + "/dav/My%20Backups/",
		RequestTimeout: 5 * time.Second,
		StallTimeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new webdav: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	content := bytes.Repeat([]byte("webdav backup\n"), 1000)
	if err := filesystem.CreateDirectory(ctx, "dir/sub"); err != nil {
		t.Fatalf("create directories: %v", err)
	}
	if err := filesystem.Write(ctx, "dir/sub/file.sql", content); err != nil {
		t.Fatalf("write a file: %v", err)
	}
	readBack, err := filesystem.Read(ctx, "dir/sub/file.sql")
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if !bytes.Equal(readBack, content) {
		t.Fatalf("read %d bytes, want %d", len(readBack), len(content))
	}

	entry, err := filesystem.Stat(ctx, "dir/sub/file.sql")
	if err != nil {
		t.Fatalf("stat the file: %v", err)
	}
	if entry == nil || entry.Type != remotefs.EntryFile || entry.Size == nil || *entry.Size != int64(len(content)) {
		size := int64(-1)
		if entry != nil && entry.Size != nil {
			size = *entry.Size
		}
		t.Fatalf("stat size = %d, want %d", size, len(content))
	}
	if entry.Modified == nil {
		t.Fatal("the server did not return the modification time")
	}
	if entry.MimeType != "application/sql" {
		t.Fatalf("mime type = %q", entry.MimeType)
	}
	if entry, err := filesystem.Stat(ctx, "dir/missing.sql"); err != nil || entry != nil {
		t.Fatalf("stat of a missing file = %+v, %v", entry, err)
	}

	entries, err := filesystem.List(ctx, "dir/sub", false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "dir/sub/file.sql" {
		t.Fatalf("listing = %+v", entries)
	}
	entries, err = filesystem.List(ctx, "", true)
	if err != nil {
		t.Fatalf("list deeply: %v", err)
	}
	if !hasEntry(entries, "dir/sub/file.sql", remotefs.EntryFile) {
		t.Fatalf("the deep listing has no file: %+v", entries)
	}

	var limited bytes.Buffer
	err = filesystem.Download(ctx, "dir/sub/file.sql", &limited, 10)
	if err == nil || !strings.Contains(err.Error(), "more data than the file size") {
		t.Fatalf("limited download error = %v", err)
	}
	if limited.Len() > 10 {
		t.Fatalf("the limited download wrote %d bytes", limited.Len())
	}

	if err := filesystem.Move(ctx, "dir/sub/file.sql", "dir/sub/moved.sql"); err != nil {
		t.Fatalf("move the file: %v", err)
	}
	if err := filesystem.Copy(ctx, "dir/sub/moved.sql", "dir/sub/copied.sql"); err != nil {
		t.Fatalf("copy the file: %v", err)
	}
	if entry, err := filesystem.Stat(ctx, "dir/sub/copied.sql"); err != nil || entry == nil {
		t.Fatalf("the copied file does not exist: %+v, %v", entry, err)
	}
	if err := filesystem.Delete(ctx, "dir/sub/copied.sql"); err != nil {
		t.Fatalf("delete the file: %v", err)
	}
	if err := filesystem.Delete(ctx, "dir/sub/copied.sql"); err != nil {
		t.Fatalf("deleting a file that is gone must succeed: %v", err)
	}

	if err := filesystem.DeleteDirectory(ctx, "dir"); err != nil {
		t.Fatalf("delete the directory with its content: %v", err)
	}
	if entry, err := filesystem.Stat(ctx, "dir"); err != nil || entry != nil {
		t.Fatalf("the deleted directory still exists: %+v, %v", entry, err)
	}

	server.mu.Lock()
	requests := append([]string(nil), server.requests...)
	server.mu.Unlock()
	if !contains(requests, "PROPFIND /dav/My Backups/dir/sub/file.sql") {
		t.Fatalf("requests = %v", requests)
	}
}

func TestWebDAVRejectsControlCharactersBeforeARequest(t *testing.T) {
	server, httpServer := newDAVServer(t, "/")
	filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{
		BaseURL:        httpServer.URL,
		RequestTimeout: time.Second,
		StallTimeout:   time.Second,
	})
	if err != nil {
		t.Fatalf("new webdav: %v", err)
	}

	if err := filesystem.Delete(context.Background(), "backup.sql\r\nX-Injected: 1"); err == nil ||
		!strings.Contains(err.Error(), "control characters") {
		t.Fatalf("delete error = %v", err)
	}
	server.mu.Lock()
	requests := len(server.requests)
	server.mu.Unlock()
	if requests != 0 {
		t.Fatalf("the server got %d requests", requests)
	}
}

func TestWebDAVFailsAStalledRequest(t *testing.T) {
	server, httpServer := newDAVServer(t, "/")
	server.stall = true

	filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{
		BaseURL:        httpServer.URL,
		RequestTimeout: 300 * time.Millisecond,
		StallTimeout:   300 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new webdav: %v", err)
	}

	started := time.Now()
	if _, err := filesystem.Read(context.Background(), "stall.sql"); err == nil {
		t.Fatal("a stalled response must be an error")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the stalled request took %s", elapsed)
	}
}
