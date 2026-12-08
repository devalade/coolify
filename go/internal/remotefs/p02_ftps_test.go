package remotefs_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/remotefs"
)

// ftpsServer is an explicit-TLS FTP server for the tests. It keeps its files
// in memory and answers the commands that the adapter sends.
type ftpsServer struct {
	t        *testing.T
	listener net.Listener
	address  string
	config   *tls.Config
	roots    *x509.CertPool

	mu          sync.Mutex
	files       map[string][]byte
	directories map[string]bool
	commands    []string
	listeners   []net.Listener
	stallSize   bool
}

func newFTPSServer(t *testing.T) *ftpsServer {
	t.Helper()

	certificate, roots := ftpsTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := &ftpsServer{
		t:           t,
		listener:    listener,
		address:     listener.Addr().String(),
		config:      &tls.Config{Certificates: []tls.Certificate{certificate}},
		roots:       roots,
		files:       map[string][]byte{},
		directories: map[string]bool{"/": true},
	}
	t.Cleanup(server.close)
	go server.serve()

	return server
}

func (s *ftpsServer) close() {
	_ = s.listener.Close()
	s.mu.Lock()
	for _, listener := range s.listeners {
		_ = listener.Close()
	}
	s.mu.Unlock()
}

func (s *ftpsServer) port() int {
	_, port, err := net.SplitHostPort(s.address)
	if err != nil {
		s.t.Fatalf("split the server address: %v", err)
	}
	value, err := strconv.Atoi(port)
	if err != nil {
		s.t.Fatalf("parse the server port: %v", err)
	}

	return value
}

func (s *ftpsServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *ftpsServer) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReader(conn)
	write := func(line string) {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(conn, line+"\r\n")
	}
	write("220 Fake FTPS")

	var dataListener net.Listener
	renameFrom := ""

	for {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.record(line)
		command, argument, _ := strings.Cut(line, " ")

		switch strings.ToUpper(command) {
		case "AUTH":
			write("234 TLS")
			tlsConn := tls.Server(conn, s.config)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			reader = bufio.NewReader(conn)
		case "USER":
			write("331 Password required")
		case "PASS":
			write("230 Logged in")
		case "PBSZ", "PROT", "TYPE":
			write("200 OK")
		case "PWD":
			write(`257 "/" is the current directory`)
		case "CWD":
			if s.directoryExists(argument) {
				write("250 OK")
			} else {
				write("550 No such directory")
			}
		case "MKD":
			if s.directoryExists(argument) {
				write("550 Already exists")
			} else {
				s.mu.Lock()
				s.directories[argument] = true
				s.mu.Unlock()
				write("257 Created")
			}
		case "SIZE":
			if s.stallSize {
				time.Sleep(time.Second)

				return
			}
			s.mu.Lock()
			content, ok := s.files[argument]
			s.mu.Unlock()
			if ok {
				write("213 " + strconv.Itoa(len(content)))
			} else {
				write("550 No such file")
			}
		case "MDTM":
			s.mu.Lock()
			_, ok := s.files[argument]
			s.mu.Unlock()
			if ok {
				write("213 20260101120000")
			} else {
				write("550 No such file")
			}
		case "EPSV":
			listener, err := s.passiveListener()
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			dataListener = listener
			_, port, _ := net.SplitHostPort(listener.Addr().String())
			write("229 Entering Extended Passive Mode (|||" + port + "|)")
		case "PASV":
			listener, err := s.passiveListener()
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			dataListener = listener
			_, port, _ := net.SplitHostPort(listener.Addr().String())
			value, _ := strconv.Atoi(port)
			write("227 Entering Passive Mode (127,0,0,1," + strconv.Itoa(value/256) + "," + strconv.Itoa(value%256) + ")")
		case "STOR":
			write("150 Opening data connection")
			data, err := s.acceptData(dataListener)
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			content, readErr := io.ReadAll(io.LimitReader(data, 64<<20))
			_ = data.Close()
			if readErr != nil {
				write("426 Transfer aborted")
				continue
			}
			s.mu.Lock()
			s.files[argument] = content
			s.mu.Unlock()
			write("226 Transfer complete")
		case "RETR":
			s.mu.Lock()
			content, ok := s.files[argument]
			s.mu.Unlock()
			if !ok {
				write("550 No such file")
				continue
			}
			write("150 Opening data connection")
			data, err := s.acceptData(dataListener)
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			_, _ = data.Write(content)
			_ = data.Close()
			write("226 Transfer complete")
		case "NLST":
			if !s.directoryExists(argument) {
				write("550 No such directory")
				continue
			}
			write("150 Opening data connection")
			data, err := s.acceptData(dataListener)
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			_, _ = io.WriteString(data, strings.Join(s.names(argument), "\r\n")+"\r\n")
			_ = data.Close()
			write("226 Transfer complete")
		case "DELE":
			s.mu.Lock()
			_, ok := s.files[argument]
			delete(s.files, argument)
			s.mu.Unlock()
			if ok {
				write("250 Deleted")
			} else {
				write("550 No such file")
			}
		case "RMD":
			if s.removeDirectory(argument) {
				write("250 Removed")
			} else {
				write("550 Directory not empty")
			}
		case "RNFR":
			if s.exists(argument) {
				renameFrom = argument
				write("350 Ready for RNTO")
			} else {
				write("550 No such file")
			}
		case "RNTO":
			if renameFrom == "" {
				write("503 RNFR required first")
				continue
			}
			s.rename(renameFrom, argument)
			renameFrom = ""
			write("250 Renamed")
		case "QUIT":
			write("221 Bye")

			return
		default:
			write("502 Not implemented")
		}
	}
}

func (s *ftpsServer) passiveListener() (net.Listener, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, listener)
	s.mu.Unlock()

	return listener, nil
}

func (s *ftpsServer) acceptData(listener net.Listener) (net.Conn, error) {
	if listener == nil {
		return nil, errors.New("no passive listener")
	}
	if tcp, ok := listener.(*net.TCPListener); ok {
		_ = tcp.SetDeadline(time.Now().Add(5 * time.Second))
	}
	raw, err := listener.Accept()
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	secure := tls.Server(raw, s.config)
	if err := secure.Handshake(); err != nil {
		_ = raw.Close()

		return nil, err
	}
	_ = secure.SetDeadline(time.Now().Add(5 * time.Second))

	return secure, nil
}

func (s *ftpsServer) record(line string) {
	s.mu.Lock()
	s.commands = append(s.commands, line)
	s.mu.Unlock()
}

func (s *ftpsServer) directoryExists(path string) bool {
	path = strings.TrimRight(path, "/")
	if path == "" {
		path = "/"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.directories[path] {
		return true
	}
	for name := range s.files {
		if strings.HasPrefix(name, path+"/") {
			return true
		}
	}

	return false
}

func (s *ftpsServer) exists(path string) bool {
	s.mu.Lock()
	_, ok := s.files[path]
	s.mu.Unlock()

	return ok || s.directoryExists(path)
}

func (s *ftpsServer) names(directory string) []string {
	prefix := strings.TrimRight(directory, "/") + "/"
	seen := map[string]bool{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.files {
		if strings.HasPrefix(name, prefix) {
			seen[strings.SplitN(strings.TrimPrefix(name, prefix), "/", 2)[0]] = true
		}
	}
	for name := range s.directories {
		if strings.HasPrefix(name, prefix) {
			seen[strings.SplitN(strings.TrimPrefix(name, prefix), "/", 2)[0]] = true
		}
	}
	result := make([]string, 0, len(seen))
	for name := range seen {
		result = append(result, name)
	}
	sort.Strings(result)

	return result
}

func (s *ftpsServer) removeDirectory(path string) bool {
	path = strings.TrimRight(path, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.files {
		if strings.HasPrefix(name, path+"/") {
			return false
		}
	}
	for name := range s.directories {
		if name != path && strings.HasPrefix(name, path+"/") {
			return false
		}
	}
	if !s.directories[path] {
		return false
	}
	delete(s.directories, path)

	return true
}

func (s *ftpsServer) rename(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if content, ok := s.files[from]; ok {
		delete(s.files, from)
		s.files[to] = content
	}
	for name := range s.directories {
		if name == from {
			delete(s.directories, from)
			s.directories[to] = true
		}
	}
}

func TestFTPSRoundTrip(t *testing.T) {
	server := newFTPSServer(t)
	filesystem := ftpsFilesystem(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	content := bytes.Repeat([]byte("backup contents\n"), 1000)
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
		t.Fatalf("stat = %+v", entry)
	}
	if entry.Modified == nil {
		t.Fatal("the server did not return the modification time")
	}
	entry, err = filesystem.Stat(ctx, "dir/sub")
	if err != nil || entry == nil || entry.Type != remotefs.EntryDirectory {
		t.Fatalf("stat of the directory = %+v, %v", entry, err)
	}
	entry, err = filesystem.Stat(ctx, "dir/missing.sql")
	if err != nil || entry != nil {
		t.Fatalf("stat of a missing file = %+v, %v", entry, err)
	}

	entries, err := filesystem.List(ctx, "dir/sub", false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "dir/sub/file.sql" {
		t.Fatalf("listing = %+v", entries)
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
	if entry, err := filesystem.Stat(ctx, "dir/sub/file.sql"); err != nil || entry != nil {
		t.Fatalf("the source of the move still exists: %+v, %v", entry, err)
	}
	if err := filesystem.Delete(ctx, "dir/sub/moved.sql"); err != nil {
		t.Fatalf("delete the file: %v", err)
	}
	if deleted, err := filesystem.DeleteEmptyDirectory(ctx, "dir/sub"); err != nil || !deleted {
		t.Fatalf("delete an empty directory = %v, %v", deleted, err)
	}
	if deleted, err := filesystem.DeleteEmptyDirectory(ctx, "dir"); err != nil || !deleted {
		t.Fatalf("delete the parent directory = %v, %v", deleted, err)
	}
}

func TestFTPSUsesTheUsernameAsOneValue(t *testing.T) {
	server := newFTPSServer(t)
	filesystem := ftpsFilesystem(t, server)

	ctx := context.Background()
	if err := filesystem.CreateDirectory(ctx, "dir"); err != nil {
		t.Fatalf("create a directory: %v", err)
	}
	if _, err := filesystem.List(ctx, "dir", false); err != nil {
		t.Fatalf("list: %v", err)
	}

	server.mu.Lock()
	commands := append([]string(nil), server.commands...)
	server.mu.Unlock()
	if !contains(commands, "USER backup:user") || !contains(commands, "PASS secret") {
		t.Fatalf("commands = %v", commands)
	}
}

func TestFTPSFailsAStalledRequest(t *testing.T) {
	server := newFTPSServer(t)
	server.stallSize = true
	filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
		Host:           "localhost",
		Port:           server.port(),
		Username:       "backup",
		Password:       "secret",
		PinnedIP:       "127.0.0.1",
		ConnectTimeout: 5 * time.Second,
		RequestTimeout: 300 * time.Millisecond,
		StallTimeout:   time.Second,
		TLSConfig:      &tls.Config{RootCAs: server.roots},
	})
	if err != nil {
		t.Fatalf("new ftps: %v", err)
	}

	started := time.Now()
	if _, err := filesystem.Stat(context.Background(), "backup.sql"); err == nil {
		t.Fatal("a stalled reply must be an error")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the stalled request took %s", elapsed)
	}
}

func TestFTPSRejectsControlCharactersBeforeARequest(t *testing.T) {
	filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
		Host:           "127.0.0.1",
		Port:           1,
		Username:       "user",
		Password:       "password",
		ConnectTimeout: time.Second,
	})
	if err != nil {
		t.Fatalf("new ftps: %v", err)
	}

	if err := filesystem.Delete(context.Background(), "backup.sql\r\nRMD /victim"); err == nil ||
		!strings.Contains(err.Error(), "control characters") {
		t.Fatalf("delete error = %v", err)
	}
	if err := filesystem.Move(context.Background(), "backup.sql\nDELE x", "other.sql"); err == nil ||
		!strings.Contains(err.Error(), "control characters") {
		t.Fatalf("move error = %v", err)
	}
}

func ftpsFilesystem(t *testing.T, server *ftpsServer) *remotefs.FTPS {
	t.Helper()

	filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
		Host:           "localhost",
		Port:           server.port(),
		Username:       "backup:user",
		Password:       "secret",
		Root:           "backups",
		PinnedIP:       "127.0.0.1",
		ConnectTimeout: 5 * time.Second,
		RequestTimeout: 5 * time.Second,
		StallTimeout:   5 * time.Second,
		TLSConfig:      &tls.Config{RootCAs: server.roots},
	})
	if err != nil {
		t.Fatalf("new ftps: %v", err)
	}

	return filesystem
}

func ftpsTestCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate the key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create the certificate: %v", err)
	}
	keyDer, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal the key: %v", err)
	}
	certificate, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDer}),
	)
	if err != nil {
		t.Fatalf("load the certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse the certificate: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)

	return certificate, roots
}
