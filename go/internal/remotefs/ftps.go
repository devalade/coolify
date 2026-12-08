package remotefs

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FTPSOptions is an explicit-TLS FTP backup storage. PinnedIP is the address
// to connect to when Host is a name; the certificate is still checked against
// Host.
type FTPSOptions struct {
	Host           string
	Port           int
	Username       string
	Password       string
	Root           string
	PinnedIP       string
	ConnectTimeout time.Duration
	RequestTimeout time.Duration
	StallTimeout   time.Duration
	// TLSConfig replaces the default verification, which a test needs for a
	// self-signed certificate. Production leaves it nil.
	TLSConfig *tls.Config
}

// FTPS is a backup storage on explicit-TLS FTP. The PHP adapter uses curl
// because the PHP ftp extension cannot reuse the TLS session of a data
// connection; this client reuses it through the session cache of crypto/tls.
type FTPS struct {
	options FTPSOptions
	mu      sync.Mutex
	conn    *ftpsConn
	base    string
}

func NewFTPS(options FTPSOptions) (*FTPS, error) {
	if strings.TrimSpace(options.Host) == "" {
		return nil, errors.New("ftps: the host is empty")
	}
	if options.Port == 0 {
		options.Port = 21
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

	return &FTPS{options: options}, nil
}

// Close ends the control connection.
func (f *FTPS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != nil {
		f.conn.close()
		f.conn = nil
	}

	return nil
}

func (f *FTPS) Stat(ctx context.Context, name string) (*Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return nil, err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return nil, err
	}
	return f.stat(ctx, conn, name)
}

func (f *FTPS) List(ctx context.Context, name string, deep bool) ([]Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return nil, err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return nil, err
	}
	target, err := f.fullPath(name)
	if err != nil {
		return nil, err
	}
	names, err := conn.list(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", name, err)
	}

	prefix := strings.Trim(name, "/")
	entries := make([]Entry, 0, len(names))
	for _, entryName := range names {
		entries = append(entries, Entry{
			Path: strings.TrimLeft(prefix+"/"+entryName, "/"),
			Type: EntryFile,
		})
	}

	return entries, nil
}

func (f *FTPS) Read(ctx context.Context, name string) ([]byte, error) {
	var contents bytes.Buffer
	if err := f.Download(ctx, name, &contents, 0); err != nil {
		return nil, err
	}

	return contents.Bytes(), nil
}

func (f *FTPS) Download(ctx context.Context, name string, dst io.Writer, maxBytes int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	target, err := f.fullPath(name)
	if err != nil {
		return err
	}
	if err := conn.download(ctx, target, dst, maxBytes); err != nil {
		return fmt.Errorf("download %q: %w", name, err)
	}

	return nil
}

func (f *FTPS) Write(ctx context.Context, name string, contents []byte) error {
	return f.WriteStream(ctx, name, bytes.NewReader(contents))
}

func (f *FTPS) WriteStream(ctx context.Context, name string, src io.Reader) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	if parent := slashDir(name); parent != "." {
		if err := f.mkdirAll(ctx, conn, parent); err != nil {
			return fmt.Errorf("write %q: %w", name, err)
		}
	}
	target, err := f.fullPath(name)
	if err != nil {
		return err
	}
	if err := conn.upload(ctx, target, src); err != nil {
		return fmt.Errorf("write %q: %w", name, err)
	}

	return nil
}

func (f *FTPS) Delete(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	target, err := f.fullPath(name)
	if err != nil {
		return err
	}
	if err := conn.commandOK(ctx, "DELE "+target, conn.options.RequestTimeout); err != nil {
		return fmt.Errorf("delete %q: %w", name, err)
	}

	return nil
}

func (f *FTPS) DeleteDirectory(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	target, err := f.fullPath(name)
	if err != nil {
		return err
	}
	if err := conn.commandOK(ctx, "RMD "+target, conn.options.RequestTimeout); err != nil {
		return fmt.Errorf("delete directory %q: %w", name, err)
	}

	return nil
}

func (f *FTPS) DeleteEmptyDirectory(ctx context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return false, err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return false, err
	}
	target, err := f.fullPath(name)
	if err != nil {
		return false, err
	}
	code, message, err := conn.command(ctx, "RMD "+target, conn.options.RequestTimeout)
	if err != nil {
		return false, err
	}
	if code >= 200 && code < 300 {
		return true, nil
	}
	_ = message

	return false, nil
}

func (f *FTPS) CreateDirectory(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(name); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	if err := f.mkdirAll(ctx, conn, name); err != nil {
		return fmt.Errorf("create directory %q: %w", name, err)
	}

	return nil
}

func (f *FTPS) Move(ctx context.Context, source, destination string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validate(source); err != nil {
		return err
	}
	if err := f.validate(destination); err != nil {
		return err
	}
	conn, err := f.connection(ctx)
	if err != nil {
		return err
	}
	from, err := f.fullPath(source)
	if err != nil {
		return err
	}
	to, err := f.fullPath(destination)
	if err != nil {
		return err
	}
	code, message, err := conn.command(ctx, "RNFR "+from, conn.options.RequestTimeout)
	if err != nil {
		return fmt.Errorf("move %q to %q: %w", source, destination, err)
	}
	if code != 350 && code != 250 {
		return fmt.Errorf("move %q to %q: %w", source, destination, &FTPReplyError{Code: code, Message: message})
	}
	if err := conn.commandOK(ctx, "RNTO "+to, conn.options.RequestTimeout); err != nil {
		return fmt.Errorf("move %q to %q: %w", source, destination, err)
	}

	return nil
}

func (f *FTPS) Copy(ctx context.Context, source, destination string) error {
	return fmt.Errorf("copy %q to %q: %w", source, destination, ErrUnsupported)
}

func (f *FTPS) LastModified(ctx context.Context, name string) (time.Time, error) {
	entry, err := f.Stat(ctx, name)
	if err != nil {
		return time.Time{}, err
	}
	if entry == nil || entry.Type != EntryFile || entry.Modified == nil {
		return time.Time{}, fmt.Errorf("last modified %q: The server does not return the modification time.", name)
	}

	return *entry.Modified, nil
}

func (f *FTPS) Size(ctx context.Context, name string) (int64, error) {
	entry, err := f.Stat(ctx, name)
	if err != nil {
		return 0, err
	}
	if entry == nil || entry.Type != EntryFile || entry.Size == nil {
		return 0, fmt.Errorf("size %q: The server does not return the file size.", name)
	}

	return *entry.Size, nil
}

func (f *FTPS) MimeType(ctx context.Context, name string) (string, error) {
	return "", fmt.Errorf("mime type %q: FTPS storages do not return MIME types.", name)
}

func (f *FTPS) connection(ctx context.Context) (*ftpsConn, error) {
	if f.conn != nil && !f.conn.broken {
		return f.conn, nil
	}
	if f.conn != nil {
		f.conn.close()
		f.conn = nil
	}
	conn, err := dialFTPS(ctx, f.options)
	if err != nil {
		return nil, err
	}
	f.conn = conn
	f.base = conn.base

	return conn, nil
}

func (f *FTPS) stat(ctx context.Context, conn *ftpsConn, name string) (*Entry, error) {
	target, err := f.fullPath(name)
	if err != nil {
		return nil, err
	}
	code, message, err := conn.command(ctx, "SIZE "+target, conn.options.RequestTimeout)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}
	if code == 213 {
		size, parseErr := strconv.ParseInt(strings.TrimSpace(message), 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("stat %q: the server sent the size %q", name, message)
		}
		entry := &Entry{Path: name, Type: EntryFile, Size: &size}
		if modified, err := conn.modified(ctx, target); err == nil && modified != nil {
			entry.Modified = modified
		}

		return entry, nil
	}
	if code != 550 {
		return nil, fmt.Errorf("stat %q: %w", name, &FTPReplyError{Code: code, Message: message})
	}

	code, message, err = conn.command(ctx, "CWD "+target, conn.options.RequestTimeout)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}
	if code >= 200 && code < 300 {
		return &Entry{Path: name, Type: EntryDirectory}, nil
	}
	if code == 550 {
		return nil, nil
	}

	return nil, fmt.Errorf("stat %q: %w", name, &FTPReplyError{Code: code, Message: message})
}

func (f *FTPS) mkdirAll(ctx context.Context, conn *ftpsConn, name string) error {
	target, err := f.fullPath(name)
	if err != nil {
		return err
	}
	if target == "" || target == "/" {
		return nil
	}

	current := ""
	for _, segment := range strings.Split(strings.Trim(target, "/"), "/") {
		if segment == "" {
			continue
		}
		current += "/" + segment
		code, message, err := conn.command(ctx, "CWD "+current, conn.options.RequestTimeout)
		if err != nil {
			return err
		}
		if code >= 200 && code < 300 {
			continue
		}
		if code != 550 {
			return &FTPReplyError{Code: code, Message: message}
		}
		code, message, err = conn.command(ctx, "MKD "+current, conn.options.RequestTimeout)
		if err != nil {
			return err
		}
		if code != 257 && code != 250 {
			return &FTPReplyError{Code: code, Message: message}
		}
	}

	return nil
}

// fullPath is the path on the server. FTPS commands run against the login
// directory, so a relative root is joined with the directory of the login.
func (f *FTPS) validate(name string) error {
	if hasControlCharacters(name, f.options.Root) {
		return controlCharactersError()
	}

	return nil
}

func (f *FTPS) fullPath(name string) (string, error) {
	if hasControlCharacters(name, f.options.Root) {
		return "", controlCharactersError()
	}

	path := strings.Trim(name, "/")
	root := strings.TrimRight(f.options.Root, "/")

	var joined string
	switch {
	case path == "":
		if root == "" && strings.HasPrefix(f.options.Root, "/") {
			joined = "/"
		} else {
			joined = root
		}
	case root == "":
		joined = path
	default:
		joined = root + "/" + path
	}
	if strings.HasPrefix(joined, "/") {
		return joined, nil
	}

	base := strings.TrimRight(f.base, "/")
	if base == "" || base == "/" {
		return "/" + joined, nil
	}

	return base + "/" + joined, nil
}

type ftpsConn struct {
	options FTPSOptions
	control net.Conn
	reader  *bufio.Reader
	tls     *tls.Config
	base    string
	broken  bool
}

func dialFTPS(ctx context.Context, options FTPSOptions) (*ftpsConn, error) {
	address := options.Host
	if options.PinnedIP != "" {
		address = options.PinnedIP
	}
	dialer := net.Dialer{Timeout: options.ConnectTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(strings.Trim(address, "[]"), strconv.Itoa(options.Port)))
	if err != nil {
		return nil, &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}

	conn := &ftpsConn{options: options, control: raw, reader: bufio.NewReader(raw), tls: ftpsTLSConfig(options)}

	code, message, err := conn.readReply(ctx, options.ConnectTimeout)
	if err != nil {
		conn.control.Close()

		return nil, err
	}
	if code != 220 {
		conn.control.Close()

		return nil, &FTPReplyError{Code: code, Message: message}
	}

	if code, message, err = conn.command(ctx, "AUTH TLS", options.ConnectTimeout); err != nil {
		conn.control.Close()

		return nil, err
	}
	if code != 234 && code != 220 {
		conn.control.Close()

		return nil, &FTPReplyError{Code: code, Message: message}
	}

	tlsConn := tls.Client(raw, conn.tls)
	if err := tlsConn.SetDeadline(time.Now().Add(options.ConnectTimeout)); err != nil {
		conn.control.Close()

		return nil, err
	}
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		conn.control.Close()

		return nil, &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}
	_ = tlsConn.SetDeadline(time.Time{})
	conn.control = tlsConn
	conn.reader = bufio.NewReader(tlsConn)

	for _, command := range []string{"PBSZ 0", "PROT P", "TYPE I"} {
		if code, message, err = conn.command(ctx, command, options.ConnectTimeout); err != nil {
			conn.control.Close()

			return nil, err
		}
		if code < 200 || code >= 300 {
			conn.control.Close()

			return nil, &FTPReplyError{Code: code, Message: message}
		}
	}

	if code, message, err = conn.command(ctx, "USER "+options.Username, options.ConnectTimeout); err != nil {
		conn.control.Close()

		return nil, err
	}
	if code == 331 || code == 332 {
		if code, message, err = conn.command(ctx, "PASS "+options.Password, options.ConnectTimeout); err != nil {
			conn.control.Close()

			return nil, err
		}
	}
	if code != 230 && code != 202 {
		conn.control.Close()

		return nil, &FTPReplyError{Code: code, Message: message}
	}

	if code, message, err = conn.command(ctx, "PWD", options.ConnectTimeout); err != nil {
		conn.control.Close()

		return nil, err
	}
	if code == 257 {
		conn.base = ftpsQuotedPath(message)
	}

	return conn, nil
}

func ftpsTLSConfig(options FTPSOptions) *tls.Config {
	config := options.TLSConfig
	if config == nil {
		config = &tls.Config{MinVersion: tls.VersionTLS12}
	} else {
		config = config.Clone()
	}
	config.ServerName = strings.Trim(options.Host, "[]")
	if config.ClientSessionCache == nil {
		config.ClientSessionCache = tls.NewLRUClientSessionCache(8)
	}

	return config
}

func ftpsQuotedPath(message string) string {
	start := strings.Index(message, `"`)
	if start < 0 {
		return ""
	}
	var builder strings.Builder
	for i := start + 1; i < len(message); i++ {
		if message[i] == '"' {
			if i+1 < len(message) && message[i+1] == '"' {
				builder.WriteByte('"')
				i++

				continue
			}

			break
		}
		builder.WriteByte(message[i])
	}

	return builder.String()
}

func (c *ftpsConn) close() {
	if c.control == nil {
		return
	}
	// A QUIT is best effort: a server that is gone must not block a close.
	_ = c.control.SetDeadline(time.Now().Add(time.Second))
	_, _ = io.WriteString(c.control, "QUIT\r\n")
	_ = c.control.Close()
	c.control = nil
	c.broken = true
}

func (c *ftpsConn) command(ctx context.Context, line string, timeout time.Duration) (int, string, error) {
	if c.control == nil {
		return 0, "", &ConnectionError{Message: "FTPS connection failed: the connection is closed."}
	}
	if hasControlCharacters(line) {
		return 0, "", controlCharactersError()
	}
	if deadline, ok := ctx.Deadline(); ok {
		writeDeadline := time.Now().Add(timeout)
		if deadline.Before(writeDeadline) {
			writeDeadline = deadline
		}
		_ = c.control.SetWriteDeadline(writeDeadline)
	} else {
		_ = c.control.SetWriteDeadline(time.Now().Add(timeout))
	}
	if _, err := io.WriteString(c.control, line+"\r\n"); err != nil {
		c.broken = true

		return 0, "", &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}

	return c.readReply(ctx, timeout)
}

func (c *ftpsConn) commandOK(ctx context.Context, line string, timeout time.Duration) error {
	code, message, err := c.command(ctx, line, timeout)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return &FTPReplyError{Code: code, Message: message}
	}

	return nil
}

func (c *ftpsConn) readReply(ctx context.Context, timeout time.Duration) (int, string, error) {
	line, err := c.readLine(ctx, timeout)
	if err != nil {
		return 0, "", err
	}
	if len(line) < 3 {
		c.broken = true

		return 0, "", &ConnectionError{Message: "FTPS connection failed: the server sent a malformed reply."}
	}
	code, err := strconv.Atoi(line[0:3])
	if err != nil {
		c.broken = true

		return 0, "", &ConnectionError{Message: "FTPS connection failed: the server sent a malformed reply."}
	}

	message := strings.TrimSpace(line[3:])
	if len(line) > 3 && line[3] == '-' {
		for {
			next, err := c.readLine(ctx, timeout)
			if err != nil {
				return 0, "", err
			}
			if len(next) >= 4 {
				message += "\n" + strings.TrimSpace(next[3:])
			} else {
				message += "\n" + next
			}
			if len(next) < 4 || (next[0:3] == line[0:3] && next[3] == ' ') {
				break
			}
		}
	}

	return code, message, nil
}

func (c *ftpsConn) readLine(ctx context.Context, timeout time.Duration) (string, error) {
	if c.control == nil {
		return "", &ConnectionError{Message: "FTPS connection failed: the connection is closed."}
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = c.control.SetReadDeadline(deadline)

	line, err := c.reader.ReadString('\n')
	if err != nil {
		c.broken = true

		return "", &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}
	if len(line) > 65536 {
		c.broken = true

		return "", &ConnectionError{Message: "FTPS connection failed: the server sent a reply that is too long."}
	}

	return strings.TrimRight(line, "\r\n"), nil
}

// dataConnection opens the passive connection of the next transfer. The
// address of the passive reply is ignored, as curl does with
// CURLOPT_FTP_SKIP_PASV_IP: the transfer goes to the host that the control
// connection reached.
func (c *ftpsConn) dataConnection(ctx context.Context) (net.Conn, int, string, error) {
	code, message, err := c.command(ctx, "EPSV", c.options.RequestTimeout)
	if err != nil {
		return nil, 0, "", err
	}
	port := 0
	if code == 229 {
		port = ftpsExtendedPassivePort(message)
	}
	if port == 0 {
		code, message, err = c.command(ctx, "PASV", c.options.RequestTimeout)
		if err != nil {
			return nil, 0, "", err
		}
		if code == 227 {
			port = ftpsPassivePort(message)
		}
	}
	if port == 0 {
		return nil, code, message, &FTPReplyError{Code: code, Message: message}
	}

	host := c.options.Host
	if c.options.PinnedIP != "" {
		host = c.options.PinnedIP
	}
	if remote, ok := c.control.RemoteAddr().(*net.TCPAddr); ok {
		host = remote.IP.String()
	}

	dialer := net.Dialer{Timeout: c.options.ConnectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port)))
	if err != nil {
		c.broken = true

		return nil, 0, "", &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}
	_ = conn.SetDeadline(time.Now().Add(c.options.ConnectTimeout))

	return conn, 0, "", nil
}

func ftpsExtendedPassivePort(message string) int {
	start := strings.Index(message, "(")
	end := strings.Index(message, ")")
	if start < 0 || end <= start {
		return 0
	}
	fields := strings.Split(message[start+1:end], "|")
	if len(fields) < 4 {
		return 0
	}
	port, err := strconv.Atoi(fields[len(fields)-2])
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}

	return port
}

func ftpsPassivePort(message string) int {
	start := strings.Index(message, "(")
	end := strings.Index(message, ")")
	if start < 0 || end <= start {
		return 0
	}
	fields := strings.Split(message[start+1:end], ",")
	if len(fields) < 6 {
		return 0
	}
	high, errHigh := strconv.Atoi(strings.TrimSpace(fields[4]))
	low, errLow := strconv.Atoi(strings.TrimSpace(fields[5]))
	if errHigh != nil || errLow != nil {
		return 0
	}
	port := high*256 + low
	if port <= 0 || port > 65535 {
		return 0
	}

	return port
}

// startData opens the data connection, sends command, and reads the 1xx reply.
func (c *ftpsConn) startData(ctx context.Context, commandLine string) (net.Conn, error) {
	raw, _, _, err := c.dataConnection(ctx)
	if err != nil {
		return nil, err
	}
	code, message, err := c.command(ctx, commandLine, c.options.RequestTimeout)
	if err != nil {
		raw.Close()

		return nil, err
	}
	if code != 150 && code != 125 {
		raw.Close()

		return nil, &FTPReplyError{Code: code, Message: message}
	}

	data := tls.Client(raw, c.tls)
	if err := data.SetDeadline(time.Now().Add(c.options.ConnectTimeout)); err != nil {
		raw.Close()

		return nil, err
	}
	if err := data.HandshakeContext(ctx); err != nil {
		raw.Close()
		c.broken = true

		return nil, &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
	}
	_ = data.SetDeadline(time.Time{})

	return data, nil
}

func (c *ftpsConn) finishData(ctx context.Context, data net.Conn) error {
	_ = data.Close()
	code, message, err := c.readReply(ctx, c.options.StallTimeout)
	if err != nil {
		return err
	}
	if code != 226 && code != 250 {
		return &FTPReplyError{Code: code, Message: message}
	}

	return nil
}

func (c *ftpsConn) upload(ctx context.Context, path string, src io.Reader) error {
	data, err := c.startData(ctx, "STOR "+path)
	if err != nil {
		return err
	}

	transferErr := c.uploadData(data, src)
	// The final reply always follows a transfer, also a transfer that the
	// caller stopped. Read it before the next command.
	finishErr := c.finishData(ctx, data)
	if transferErr != nil {
		return transferErr
	}

	return finishErr
}

func (c *ftpsConn) uploadData(data net.Conn, src io.Reader) error {
	buffer := make([]byte, 32*1024)
	for {
		read, readErr := src.Read(buffer)
		if read > 0 {
			_ = data.SetWriteDeadline(time.Now().Add(c.options.StallTimeout))
			if _, err := data.Write(buffer[:read]); err != nil {
				c.broken = true

				return &ConnectionError{Message: "FTPS connection failed: " + err.Error(), Err: err}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (c *ftpsConn) download(ctx context.Context, path string, dst io.Writer, maxBytes int64) error {
	data, err := c.startData(ctx, "RETR "+path)
	if err != nil {
		return err
	}

	transferErr := c.downloadData(data, dst, maxBytes)
	finishErr := c.finishData(ctx, data)
	if transferErr != nil {
		return transferErr
	}

	return finishErr
}

func (c *ftpsConn) downloadData(data net.Conn, dst io.Writer, maxBytes int64) error {
	buffer := make([]byte, 32*1024)
	var written int64
	for {
		_ = data.SetReadDeadline(time.Now().Add(c.options.StallTimeout))
		read, readErr := data.Read(buffer)
		if read > 0 {
			if maxBytes > 0 && written+int64(read) > maxBytes {
				return errors.New("The server sent more data than the file size.")
			}
			if _, err := dst.Write(buffer[:read]); err != nil {
				return err
			}
			written += int64(read)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			c.broken = true

			return &ConnectionError{Message: "FTPS connection failed: " + readErr.Error(), Err: readErr}
		}
	}
}

func (c *ftpsConn) list(ctx context.Context, path string) ([]string, error) {
	data, err := c.startData(ctx, "NLST "+path)
	if err != nil {
		return nil, err
	}

	contents, readErr := io.ReadAll(io.LimitReader(data, 64<<20))
	finishErr := c.finishData(ctx, data)
	if readErr != nil {
		return nil, readErr
	}
	if finishErr != nil {
		return nil, finishErr
	}

	names := make([]string, 0)
	for _, line := range strings.Split(strings.ReplaceAll(string(contents), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name := line
		if index := strings.LastIndexAny(name, "/\\"); index >= 0 {
			name = name[index+1:]
		}
		if name == "" || name == "." || name == ".." {
			continue
		}
		names = append(names, name)
	}

	return names, nil
}

func (c *ftpsConn) modified(ctx context.Context, path string) (*time.Time, error) {
	code, message, err := c.command(ctx, "MDTM "+path, c.options.RequestTimeout)
	if err != nil || code != 213 {
		return nil, err
	}
	if len(message) < 14 {
		return nil, nil
	}
	value, err := time.Parse("20060102150405", message[0:14])
	if err != nil {
		return nil, nil
	}

	return &value, nil
}

const defaultRequestTimeout = 30 * time.Second
