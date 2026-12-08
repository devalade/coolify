package remotefs

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const webdavPropfindBody = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/><d:getcontenttype/></d:prop></d:propfind>`

// WebDAVOptions is a WebDAV backup storage. All paths are relative to the base
// URL. PinnedIP is the address to connect to when the host of the base URL is
// a name; the certificate is still checked against the name.
type WebDAVOptions struct {
	BaseURL        string
	PinnedIP       string
	Client         *http.Client
	ConnectTimeout time.Duration
	RequestTimeout time.Duration
	StallTimeout   time.Duration
}

// WebDAV is a backup storage on a WebDAV server.
type WebDAV struct {
	origin      string
	basePath    string
	decodedBase string
	client      *http.Client
	options     WebDAVOptions
}

func NewWebDAV(options WebDAVOptions) (*WebDAV, error) {
	parsed, err := url.Parse(strings.TrimSpace(options.BaseURL))
	if err != nil {
		return nil, fmt.Errorf("webdav: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("webdav: the base URL must use http or https")
	}
	if parsed.Host == "" {
		return nil, errors.New("webdav: the base URL has no host")
	}
	if options.ConnectTimeout <= 0 {
		options.ConnectTimeout = defaultConnectTimeout
	}
	if options.RequestTimeout <= 0 {
		options.RequestTimeout = defaultRequestTimeout
	}
	if options.StallTimeout <= 0 {
		options.StallTimeout = defaultStallTimeout
	}

	basePath := strings.TrimRight(parsed.EscapedPath(), "/") + "/"
	if basePath == "" {
		basePath = "/"
	}
	client := options.Client
	if client == nil {
		client = webdavClient(options)
	}

	return &WebDAV{
		origin:      parsed.Scheme + "://" + parsed.Host,
		basePath:    basePath,
		decodedBase: strings.TrimRight(parsed.Path, "/") + "/",
		client:      client,
		options:     options,
	}, nil
}

// Close ends the idle connections of the client.
func (w *WebDAV) Close() error {
	w.client.CloseIdleConnections()

	return nil
}

func (w *WebDAV) Stat(ctx context.Context, name string) (*Entry, error) {
	entries, err := w.propfind(ctx, name, 0, false)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}
	if len(entries) == 0 {
		return nil, nil
	}

	return &entries[0], nil
}

func (w *WebDAV) List(ctx context.Context, name string, deep bool) ([]Entry, error) {
	return w.list(ctx, name, deep)
}

func (w *WebDAV) list(ctx context.Context, name string, deep bool) ([]Entry, error) {
	entries, err := w.propfind(ctx, name, 1, true)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", name, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("list %q: The directory does not exist on the WebDAV server.", name)
	}

	self := strings.Trim(name, "/")
	result := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if strings.Trim(entry.Path, "/") == self {
			continue
		}
		result = append(result, entry)
		if deep && entry.Type == EntryDirectory {
			children, err := w.list(ctx, entry.Path, true)
			if err != nil {
				return nil, err
			}
			result = append(result, children...)
		}
	}

	return result, nil
}

func (w *WebDAV) Read(ctx context.Context, name string) ([]byte, error) {
	var contents bytes.Buffer
	if err := w.Download(ctx, name, &contents, 0); err != nil {
		return nil, err
	}

	return contents.Bytes(), nil
}

func (w *WebDAV) Download(ctx context.Context, name string, dst io.Writer, maxBytes int64) error {
	if hasControlCharacters(name) {
		return controlCharactersError()
	}

	response, err := w.request(ctx, http.MethodGet, name, false, nil, nil)
	if err != nil {
		return fmt.Errorf("download %q: %w", name, err)
	}
	defer func() { _ = response.Body.Close() }()
	if err := expectSuccess(response); err != nil {
		return fmt.Errorf("download %q: %w", name, err)
	}

	buffer := make([]byte, 32*1024)
	var written int64
	for {
		read, readErr := response.Body.Read(buffer)
		if read > 0 {
			if maxBytes > 0 && written+int64(read) > maxBytes {
				return fmt.Errorf("download %q: The server sent more data than the file size.", name)
			}
			if _, err := dst.Write(buffer[:read]); err != nil {
				return fmt.Errorf("download %q: %w", name, err)
			}
			written += int64(read)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("download %q: %w", name, readErr)
		}
	}
}

func (w *WebDAV) Write(ctx context.Context, name string, contents []byte) error {
	return w.WriteStream(ctx, name, bytes.NewReader(contents))
}

func (w *WebDAV) WriteStream(ctx context.Context, name string, src io.Reader) error {
	if hasControlCharacters(name) {
		return controlCharactersError()
	}
	if parent := slashDir(name); parent != "." {
		if err := w.CreateDirectory(ctx, parent); err != nil {
			return fmt.Errorf("write %q: %w", name, err)
		}
	}
	response, err := w.request(ctx, http.MethodPut, name, false, src, nil)
	if err != nil {
		return fmt.Errorf("write %q: %w", name, err)
	}
	defer func() { _ = response.Body.Close() }()
	if err := expectSuccess(response); err != nil {
		return fmt.Errorf("write %q: %w", name, err)
	}

	return nil
}

func (w *WebDAV) Delete(ctx context.Context, name string) error {
	if hasControlCharacters(name) {
		return controlCharactersError()
	}
	requestContext, cancel := context.WithTimeout(ctx, w.options.RequestTimeout)
	defer cancel()
	response, err := w.request(requestContext, http.MethodDelete, name, false, nil, nil)
	if err != nil {
		return fmt.Errorf("delete %q: %w", name, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if err := expectSuccess(response); err != nil {
		return fmt.Errorf("delete %q: %w", name, err)
	}

	return nil
}

func (w *WebDAV) DeleteDirectory(ctx context.Context, name string) error {
	if hasControlCharacters(name) {
		return controlCharactersError()
	}
	requestContext, cancel := context.WithTimeout(ctx, w.options.RequestTimeout)
	defer cancel()
	response, err := w.request(requestContext, http.MethodDelete, name, true, nil, nil)
	if err != nil {
		return fmt.Errorf("delete directory %q: %w", name, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if err := expectSuccess(response); err != nil {
		return fmt.Errorf("delete directory %q: %w", name, err)
	}

	return nil
}

func (w *WebDAV) CreateDirectory(ctx context.Context, name string) error {
	if hasControlCharacters(name) {
		return controlCharactersError()
	}
	current := ""
	for _, segment := range strings.Split(name, "/") {
		if segment == "" {
			continue
		}
		current += segment + "/"
		requestContext, cancel := context.WithTimeout(ctx, w.options.RequestTimeout)
		response, err := w.request(requestContext, "MKCOL", current, true, nil, nil)
		if err != nil {
			cancel()

			return fmt.Errorf("create directory %q: %w", name, err)
		}
		// 405: the directory exists already.
		if response.StatusCode != http.StatusMethodNotAllowed {
			if err := expectSuccess(response); err != nil {
				_ = response.Body.Close()
				cancel()

				return fmt.Errorf("create directory %q: %w", name, err)
			}
		}
		_ = response.Body.Close()
		cancel()
	}

	return nil
}

func (w *WebDAV) Move(ctx context.Context, source, destination string) error {
	if err := w.transfer(ctx, "MOVE", source, destination); err != nil {
		return fmt.Errorf("move %q to %q: %w", source, destination, err)
	}

	return nil
}

func (w *WebDAV) Copy(ctx context.Context, source, destination string) error {
	if err := w.transfer(ctx, "COPY", source, destination); err != nil {
		return fmt.Errorf("copy %q to %q: %w", source, destination, err)
	}

	return nil
}

func (w *WebDAV) LastModified(ctx context.Context, name string) (time.Time, error) {
	entry, err := w.Stat(ctx, name)
	if err != nil {
		return time.Time{}, err
	}
	if entry == nil || entry.Type != EntryFile || entry.Modified == nil {
		return time.Time{}, fmt.Errorf("last modified %q: The file does not exist or the server does not return this value.", name)
	}

	return *entry.Modified, nil
}

func (w *WebDAV) Size(ctx context.Context, name string) (int64, error) {
	entry, err := w.Stat(ctx, name)
	if err != nil {
		return 0, err
	}
	if entry == nil || entry.Type != EntryFile || entry.Size == nil {
		return 0, fmt.Errorf("size %q: The file does not exist or the server does not return this value.", name)
	}

	return *entry.Size, nil
}

func (w *WebDAV) MimeType(ctx context.Context, name string) (string, error) {
	entry, err := w.Stat(ctx, name)
	if err != nil {
		return "", err
	}
	if entry == nil || entry.Type != EntryFile || entry.MimeType == "" {
		return "", fmt.Errorf("mime type %q: The file does not exist or the server does not return this value.", name)
	}

	return entry.MimeType, nil
}

func (w *WebDAV) transfer(ctx context.Context, method, source, destination string) error {
	if hasControlCharacters(source) || hasControlCharacters(destination) {
		return controlCharactersError()
	}
	if parent := slashDir(destination); parent != "." {
		if err := w.CreateDirectory(ctx, parent); err != nil {
			return err
		}
	}
	headers := map[string]string{
		"Destination": w.absoluteURL(destination),
		"Overwrite":   "T",
	}
	requestContext, cancel := context.WithTimeout(ctx, w.options.RequestTimeout)
	defer cancel()
	response, err := w.request(requestContext, method, source, false, nil, headers)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	return expectSuccess(response)
}

func (w *WebDAV) propfind(ctx context.Context, name string, depth int, directory bool) ([]Entry, error) {
	if hasControlCharacters(name) {
		return nil, controlCharactersError()
	}
	headers := map[string]string{
		"Depth":        strconv.Itoa(depth),
		"Content-Type": "application/xml; charset=utf-8",
	}
	requestContext, cancel := context.WithTimeout(ctx, w.options.RequestTimeout)
	defer cancel()
	response, err := w.request(requestContext, "PROPFIND", name, directory, bytes.NewReader([]byte(webdavPropfindBody)), headers)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if err := expectSuccess(response); err != nil {
		return nil, err
	}

	var multistatus davMultistatus
	decoder := xml.NewDecoder(io.LimitReader(response.Body, 16<<20))
	if err := decoder.Decode(&multistatus); err != nil {
		return nil, fmt.Errorf("The WebDAV server returned an invalid PROPFIND response: %w", err)
	}

	entries := make([]Entry, 0, len(multistatus.Responses))
	for _, item := range multistatus.Responses {
		relative := w.relativePath(item.Href)
		var (
			entry        = Entry{Path: relative}
			hasDirectory bool
			hasFile      bool
		)
		for _, propstat := range item.Propstats {
			if !strings.Contains(propstat.Status, " 200 ") {
				continue
			}
			if propstat.Prop.ResourceType.Collection != nil {
				hasDirectory = true

				continue
			}
			hasFile = true
			if size := strings.TrimSpace(propstat.Prop.ContentLength); size != "" {
				if value, err := strconv.ParseInt(size, 10, 64); err == nil {
					entry.Size = &value
				}
			}
			if modified := strings.TrimSpace(propstat.Prop.LastModified); modified != "" {
				if value, err := http.ParseTime(modified); err == nil {
					entry.Modified = &value
				}
			}
			if mimeType := strings.TrimSpace(propstat.Prop.ContentType); mimeType != "" {
				entry.MimeType = mimeType
			}
		}
		if hasDirectory {
			entry.Type = EntryDirectory
		} else if hasFile {
			entry.Type = EntryFile
		} else {
			continue
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

func (w *WebDAV) request(ctx context.Context, method, name string, directory bool, body io.Reader, headers map[string]string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, w.urlFor(name, directory), body)
	if err != nil {
		return nil, err
	}
	for header, value := range headers {
		request.Header.Set(header, value)
	}

	return w.client.Do(request)
}

func (w *WebDAV) urlFor(name string, directory bool) string {
	return w.origin + w.basePath + w.uri(name, directory)
}

func (w *WebDAV) absoluteURL(name string) string {
	return w.origin + w.basePath + w.uri(name, false)
}

func (w *WebDAV) uri(name string, directory bool) string {
	segments := strings.Split(name, "/")
	encoded := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		encoded = append(encoded, url.PathEscape(segment))
	}
	result := strings.Join(encoded, "/")
	if result != "" && directory {
		result += "/"
	}

	return result
}

func (w *WebDAV) relativePath(href string) string {
	value := strings.TrimSpace(href)
	if parsed, err := url.Parse(value); err == nil {
		value = parsed.Path
	}
	if strings.HasPrefix(value, w.decodedBase) {
		value = value[len(w.decodedBase):]
	} else {
		value = strings.TrimLeft(value, "/")
	}

	return strings.Trim(value, "/")
}

func expectSuccess(response *http.Response) error {
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}

	return &HTTPStatusError{Status: response.StatusCode, Reason: http.StatusText(response.StatusCode)}
}

func webdavClient(options WebDAVOptions) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = options.StallTimeout
	transport.TLSHandshakeTimeout = options.ConnectTimeout

	dialer := &net.Dialer{Timeout: options.ConnectTimeout}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if options.PinnedIP != "" {
			_, port, err := net.SplitHostPort(address)
			if err == nil {
				address = net.JoinHostPort(strings.Trim(options.PinnedIP, "[]"), port)
			}
		}
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}

		return &stallConn{Conn: conn, stall: options.StallTimeout}, nil
	}

	return &http.Client{Transport: transport}
}

// stallConn fails a transfer that moves no data for the stall duration.
type stallConn struct {
	net.Conn
	stall time.Duration
}

func (c *stallConn) Read(buffer []byte) (int, error) {
	if c.stall > 0 {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.stall))
	}

	return c.Conn.Read(buffer)
}

func (c *stallConn) Write(buffer []byte) (int, error) {
	if c.stall > 0 {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.stall))
	}

	return c.Conn.Write(buffer)
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ResourceType  davResourceType `xml:"resourcetype"`
	ContentLength string          `xml:"getcontentlength"`
	LastModified  string          `xml:"getlastmodified"`
	ContentType   string          `xml:"getcontenttype"`
}

type davResourceType struct {
	Collection *davCollection `xml:"collection"`
}

type davCollection struct{}
