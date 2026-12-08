package remotefs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sftpHostKeyAlias is the name that the temporary known_hosts file gives the
// server. ssh rewrites the file on the first connection, and a name of our own
// keeps a hashed or bracketed host entry out of the lookup.
const sftpHostKeyAlias = "sftp-storage"

var sftpPinnedKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9@.-]+ [A-Za-z0-9+/]+={0,2}$`)

// SFTPOptions is an SFTP backup storage. Address is the IP to connect to when
// Host is a name. A PinnedHostKey ("ssh-ed25519 AAAA...") is the only key that
// ssh accepts; without one, ssh accepts the key that the server presents.
type SFTPOptions struct {
	Host           string
	Address        string
	Port           int
	Username       string
	Password       string
	PrivateKey     string
	PinnedHostKey  string
	Root           string
	ConnectTimeout time.Duration
	StallTimeout   time.Duration
}

// HostKeyFingerprint is the OpenSSH SHA256 fingerprint of a host key, as
// `ssh-keygen -l` prints it.
func HostKeyFingerprint(hostKey string) string {
	fields := strings.Split(hostKey, " ")
	value := ""
	if len(fields) > 1 {
		value = fields[1]
	}
	blob, _ := base64.StdEncoding.DecodeString(value)
	sum := sha256.Sum256(blob)

	return "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
}

// SFTP is a backup storage on the OpenSSH client. The connection speaks SFTP
// version 3 over `ssh -s sftp`, so it negotiates the same key exchanges and
// host key checks as the rest of Coolify.
type SFTP struct {
	options SFTPOptions
	prefix  string
	mu      sync.Mutex
	conn    *sftpConn
}

func NewSFTP(options SFTPOptions) *SFTP {
	if options.Port == 0 {
		options.Port = 22
	}
	if options.Address == "" {
		options.Address = options.Host
	}
	if options.ConnectTimeout <= 0 {
		options.ConnectTimeout = defaultConnectTimeout
	}
	if options.StallTimeout <= 0 {
		options.StallTimeout = defaultStallTimeout
	}

	return &SFTP{options: options, prefix: pathPrefix(options.Root)}
}

// Close ends the connection. A later call opens a new one.
func (s *SFTP) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		s.conn.disconnect()
		s.conn = nil
	}

	return nil
}

// PresentedHostKey is the key that the server presented on the last
// connection, as "<key type> <base64>". It is empty before a connection and
// when ssh did not write the key to the known hosts file.
func (s *SFTP) PresentedHostKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return ""
	}

	return s.conn.presented
}

func (s *SFTP) Stat(ctx context.Context, name string) (*Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return nil, err
	}
	stat, err := s.statLocation(ctx, conn, s.location(name))
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}
	if stat == nil {
		return nil, nil
	}

	entry := sftpEntryToEntry(name, *stat)

	return &entry, nil
}

func (s *SFTP) List(ctx context.Context, name string, deep bool) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.list(ctx, name, deep)
}

func (s *SFTP) Read(ctx context.Context, name string) ([]byte, error) {
	var contents bytes.Buffer
	if err := s.Download(ctx, name, &contents, 0); err != nil {
		return nil, err
	}

	return contents.Bytes(), nil
}

func (s *SFTP) Download(ctx context.Context, name string, dst io.Writer, maxBytes int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	if err := conn.download(ctx, s.location(name), func(chunk []byte) error {
		_, err := dst.Write(chunk)

		return err
	}, maxBytes); err != nil {
		return fmt.Errorf("download %q: %w", name, err)
	}

	return nil
}

func (s *SFTP) Write(ctx context.Context, name string, contents []byte) error {
	return s.WriteStream(ctx, name, bytes.NewReader(contents))
}

func (s *SFTP) WriteStream(ctx context.Context, name string, src io.Reader) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	location := s.location(name)
	if err := s.makeDirectory(ctx, conn, path.Dir(location)); err != nil {
		return fmt.Errorf("write %q: %w", name, err)
	}
	if err := conn.upload(ctx, location, src); err != nil {
		return fmt.Errorf("write %q: %w", name, err)
	}

	return nil
}

func (s *SFTP) Delete(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	if err := conn.remove(ctx, s.location(name)); err != nil {
		var status *StatusError
		if errors.As(err, &status) && status.Is(ErrNotFound) {
			return nil
		}

		return fmt.Errorf("delete %q: %w", name, err)
	}

	return nil
}

func (s *SFTP) DeleteDirectory(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	if err := s.deleteTree(ctx, conn, s.location(name)); err != nil {
		return fmt.Errorf("delete directory %q: %w", name, err)
	}

	return nil
}

func (s *SFTP) DeleteEmptyDirectory(ctx context.Context, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return false, err
	}
	if err := conn.removeDirectory(ctx, s.location(name)); err != nil {
		var status *StatusError
		if errors.As(err, &status) {
			return false, nil
		}

		return false, fmt.Errorf("delete empty directory %q: %w", name, err)
	}

	return true, nil
}

func (s *SFTP) CreateDirectory(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	if err := s.makeDirectory(ctx, conn, s.location(name)); err != nil {
		return fmt.Errorf("create directory %q: %w", name, err)
	}

	return nil
}

func (s *SFTP) Move(ctx context.Context, source, destination string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return err
	}
	target := s.location(destination)
	if err := s.makeDirectory(ctx, conn, path.Dir(target)); err != nil {
		return fmt.Errorf("move %q to %q: %w", source, destination, err)
	}
	if err := conn.rename(ctx, s.location(source), target); err != nil {
		return fmt.Errorf("move %q to %q: %w", source, destination, err)
	}

	return nil
}

func (s *SFTP) Copy(ctx context.Context, source, destination string) error {
	return fmt.Errorf("copy %q to %q: %w", source, destination, ErrUnsupported)
}

func (s *SFTP) LastModified(ctx context.Context, name string) (time.Time, error) {
	stat, err := s.fileStat(ctx, name, "modification time")
	if err != nil {
		return time.Time{}, err
	}
	if stat.modified == nil {
		return time.Time{}, fmt.Errorf("last modified %q: The server does not return the modification time.", name)
	}

	return *stat.modified, nil
}

func (s *SFTP) Size(ctx context.Context, name string) (int64, error) {
	stat, err := s.fileStat(ctx, name, "file size")
	if err != nil {
		return 0, err
	}
	if stat.size == nil {
		return 0, fmt.Errorf("size %q: The server does not return the file size.", name)
	}

	return *stat.size, nil
}

func (s *SFTP) MimeType(ctx context.Context, name string) (string, error) {
	return "", fmt.Errorf("mime type %q: SFTP storages do not return MIME types.", name)
}

func (s *SFTP) connection() (*sftpConn, error) {
	if s.conn != nil {
		return s.conn, nil
	}

	conn := &sftpConn{options: s.options}
	s.conn = conn

	return conn, nil
}

func (s *SFTP) list(ctx context.Context, name string, deep bool) ([]Entry, error) {
	conn, err := s.connection()
	if err != nil {
		return nil, err
	}
	entries, err := conn.listDirectory(ctx, s.location(name))
	if err != nil {
		var status *StatusError
		if errors.As(err, &status) && status.Is(ErrNotFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("list %q: %w", name, err)
	}

	prefix := strings.Trim(name, "/")
	result := make([]Entry, 0, len(entries))
	for _, directoryEntry := range entries {
		location := strings.TrimLeft(prefix+"/"+directoryEntry.name, "/")
		entry := sftpEntryToEntry(location, directoryEntry.stat)
		// A listing has files and directories: an entry whose type the
		// server left out is a file, as Flysystem reads it.
		if entry.Type != EntryDirectory {
			entry.Type = EntryFile
		}
		result = append(result, entry)
		if deep && entry.Type == EntryDirectory {
			children, err := s.list(ctx, location, true)
			if err != nil {
				return nil, err
			}
			result = append(result, children...)
		}
	}

	return result, nil
}

func (s *SFTP) fileStat(ctx context.Context, name, value string) (*sftpStat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	conn, err := s.connection()
	if err != nil {
		return nil, err
	}
	stat, err := s.statLocation(ctx, conn, s.location(name))
	if err != nil {
		return nil, fmt.Errorf("%s %q: %w", value, name, err)
	}
	if stat == nil || stat.kind != sftpKindFile {
		return nil, fmt.Errorf("%s %q: The file does not exist.", value, name)
	}

	return stat, nil
}

func (s *SFTP) statLocation(ctx context.Context, conn *sftpConn, location string) (*sftpStat, error) {
	stat, err := conn.stat(ctx, location)
	if err != nil {
		return nil, err
	}
	if stat != nil && stat.kind == sftpKindUnknown {
		return nil, fmt.Errorf("The server does not return the type of %q.", location)
	}

	return stat, nil
}

// makeDirectory creates the directory and its parents. "" and "." are the
// login directory, which exists.
func (s *SFTP) makeDirectory(ctx context.Context, conn *sftpConn, directory string) error {
	directory = strings.TrimRight(directory, "/")
	if directory == "" || directory == "." {
		return nil
	}
	stat, err := s.statLocation(ctx, conn, directory)
	if err != nil {
		return err
	}
	if stat != nil && stat.kind == sftpKindDirectory {
		return nil
	}
	if stat != nil {
		return fmt.Errorf("%q exists and is not a directory.", directory)
	}
	if err := s.makeDirectory(ctx, conn, path.Dir(directory)); err != nil {
		return err
	}
	if err := conn.makeDirectory(ctx, directory); err != nil {
		// Another upload can create the directory at the same time.
		stat, statErr := s.statLocation(ctx, conn, directory)
		if statErr != nil || stat == nil || stat.kind != sftpKindDirectory {
			return err
		}
	}

	return nil
}

func (s *SFTP) deleteTree(ctx context.Context, conn *sftpConn, directory string) error {
	entries, err := conn.listDirectory(ctx, directory)
	if err != nil {
		return err
	}
	for _, directoryEntry := range entries {
		location := strings.TrimRight(directory, "/") + "/" + directoryEntry.name
		if directoryEntry.stat.kind == sftpKindDirectory {
			if err := s.deleteTree(ctx, conn, location); err != nil {
				return err
			}

			continue
		}
		if err := conn.remove(ctx, location); err != nil {
			return err
		}
	}

	return conn.removeDirectory(ctx, directory)
}

// location is the path on the server. "." is the login directory: SFTP
// servers refuse an empty path.
func (s *SFTP) location(name string) string {
	location := prefixPath(s.prefix, strings.Trim(name, "/"))
	if location != "/" {
		location = strings.TrimRight(location, "/")
	}
	if location == "" {
		return "."
	}

	return location
}

func sftpEntryToEntry(name string, stat sftpStat) Entry {
	entry := Entry{Path: name, Size: stat.size, Modified: stat.modified}
	switch stat.kind {
	case sftpKindFile:
		entry.Type = EntryFile
	case sftpKindDirectory:
		entry.Type = EntryDirectory
	default:
		entry.Type = EntryOther
	}

	return entry
}

type sftpPacket struct {
	typ     byte
	payload []byte
	err     error
}

type sftpReply struct {
	typ     byte
	payload []byte
}

type sftpConn struct {
	options SFTPOptions

	command *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	stderr  *os.File
	wait    chan error
	done    chan struct{}
	packets chan sftpPacket

	directory string
	nextID    uint32
	pending   map[uint32]bool
	abandoned map[uint32]bool
	early     map[uint32]sftpReply

	presented   string
	posixRename bool
}

func (c *sftpConn) start(ctx context.Context) error {
	if c.command != nil {
		return nil
	}
	if c.options.Host == "" || c.options.Username == "" {
		return &ConnectionError{Message: "The SFTP storage has no host or user."}
	}
	if c.options.PinnedHostKey != "" && !sftpPinnedKeyPattern.MatchString(c.options.PinnedHostKey) {
		return &ConnectionError{Message: "The saved SFTP host key is not valid. Reset it in the storage settings."}
	}

	directory, err := os.MkdirTemp("", "coolify-sftp-")
	if err != nil {
		return &ConnectionError{Message: "Coolify could not create a temporary directory for the SFTP connection.", Err: err}
	}
	c.directory = directory
	if err := c.prepare(directory); err != nil {
		c.disconnect()

		return err
	}

	stderr, err := os.OpenFile(filepath.Join(directory, "stderr"), os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		c.disconnect()

		return &ConnectionError{Message: "Coolify could not write a temporary file for the SFTP connection.", Err: err}
	}
	c.stderr = stderr

	command := exec.Command("ssh", c.sshArgs(directory)...)
	command.Dir = directory
	command.Env = c.environment(directory)
	command.Stderr = stderr

	stdin, err := command.StdinPipe()
	if err != nil {
		c.disconnect()

		return &ConnectionError{Message: "Coolify could not start the ssh client.", Err: err}
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		c.disconnect()

		return &ConnectionError{Message: "Coolify could not start the ssh client.", Err: err}
	}
	if err := command.Start(); err != nil {
		c.disconnect()

		return &ConnectionError{Message: "Coolify could not start the ssh client.", Err: err}
	}

	c.command = command
	c.stdin = stdin
	c.stdout = stdout
	c.wait = make(chan error, 1)
	c.done = make(chan struct{})
	c.packets = make(chan sftpPacket, sftpReadsInFlight+8)
	c.pending = map[uint32]bool{}
	c.abandoned = map[uint32]bool{}
	c.early = map[uint32]sftpReply{}
	go c.readPackets(stdout, c.packets, c.done)
	go func() { c.wait <- command.Wait() }()

	if err := c.handshake(ctx); err != nil {
		c.disconnect()

		return err
	}

	return nil
}

func (c *sftpConn) prepare(directory string) error {
	if c.options.PinnedHostKey != "" {
		// One known_hosts line: a line break or a marker such as
		// @cert-authority must not get into the file.
		content := sftpHostKeyAlias + " " + c.options.PinnedHostKey + "\n"
		if err := os.WriteFile(filepath.Join(directory, "known_hosts"), []byte(content), 0o600); err != nil {
			return &ConnectionError{Message: "Coolify could not write a temporary file for the SFTP connection.", Err: err}
		}
	}
	if c.options.PrivateKey != "" {
		key := strings.TrimRight(strings.ReplaceAll(c.options.PrivateKey, "\r\n", "\n"), " \t\r\n") + "\n"
		if err := os.WriteFile(filepath.Join(directory, "identity"), []byte(key), 0o600); err != nil {
			return &ConnectionError{Message: "Coolify could not write a temporary file for the SFTP connection.", Err: err}
		}

		return nil
	}

	// ssh reads the password from this program. The password stays in the
	// environment of the process.
	script := "#!/bin/sh\nprintf '%s\\n' \"$COOLIFY_SFTP_PASSWORD\"\n"
	if err := os.WriteFile(filepath.Join(directory, "askpass"), []byte(script), 0o700); err != nil {
		return &ConnectionError{Message: "Coolify could not write a temporary file for the SFTP connection.", Err: err}
	}

	return nil
}

func (c *sftpConn) environment(directory string) []string {
	pathValue := os.Getenv("PATH")
	if pathValue == "" {
		pathValue = "/usr/local/bin:/usr/bin:/bin"
	}
	home := os.Getenv("HOME")
	if home == "" {
		home = directory
	}
	environment := []string{"PATH=" + pathValue, "HOME=" + home}
	if c.options.PrivateKey == "" {
		environment = append(environment,
			"SSH_ASKPASS="+filepath.Join(directory, "askpass"),
			"SSH_ASKPASS_REQUIRE=force",
			"COOLIFY_SFTP_PASSWORD="+c.options.Password,
		)
	}

	return environment
}

// sshArgs is the command line of the connection. It reads its files from
// directory.
func (c *sftpConn) sshArgs(directory string) []string {
	seconds := int(math.Ceil(c.options.ConnectTimeout.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	type option struct{ name, value string }
	options := []option{
		{"UserKnownHostsFile", filepath.Join(directory, "known_hosts")},
		{"GlobalKnownHostsFile", "/dev/null"},
		{"HostKeyAlias", sftpHostKeyAlias},
		{"StrictHostKeyChecking", "accept-new"},
		{"UpdateHostKeys", "no"},
		{"HashKnownHosts", "no"},
		{"CheckHostIP", "no"},
		{"ConnectTimeout", strconv.Itoa(seconds)},
		{"ServerAliveInterval", "15"},
		{"ServerAliveCountMax", "4"},
		{"ClearAllForwardings", "yes"},
		{"ForwardAgent", "no"},
		{"ForwardX11", "no"},
		{"ControlMaster", "no"},
		{"ControlPath", "none"},
		{"IdentityAgent", "none"},
		// INFO keeps the reason of a failed key exchange ("Unable to
		// negotiate ..."). connectionLost() drops the notes.
		{"LogLevel", "INFO"},
	}
	if c.options.PinnedHostKey != "" {
		options[3].value = "yes"
		// Ask for the type of the saved key, else a server with several keys
		// can present another one.
		options = append(options, option{"HostKeyAlgorithms", sftpHostKeyAlgorithms(c.options.PinnedHostKey)})
	}
	if c.options.PrivateKey != "" {
		options = append(options,
			option{"BatchMode", "yes"},
			option{"PreferredAuthentications", "publickey"},
			option{"IdentitiesOnly", "yes"},
			option{"IdentityFile", filepath.Join(directory, "identity")},
		)
	} else {
		options = append(options,
			option{"BatchMode", "no"},
			option{"PreferredAuthentications", "password,keyboard-interactive"},
			option{"PubkeyAuthentication", "no"},
			option{"NumberOfPasswordPrompts", "1"},
		)
	}

	args := []string{"-F", "/dev/null"}
	for _, value := range options {
		args = append(args, "-o", value.name+"="+value.value)
	}

	return append(args, "-p", strconv.Itoa(c.options.Port), "-l", c.options.Username, "-s", "--", c.options.Address, "sftp")
}

func sftpHostKeyAlgorithms(hostKey string) string {
	keyType := strings.SplitN(hostKey, " ", 2)[0]
	if keyType == "ssh-rsa" {
		return "rsa-sha2-512,rsa-sha2-256,ssh-rsa"
	}

	return keyType
}

func (c *sftpConn) handshake(ctx context.Context) error {
	init := make([]byte, 9)
	binary.BigEndian.PutUint32(init[0:4], 5)
	init[4] = fxpInit
	binary.BigEndian.PutUint32(init[5:9], 3)
	if err := c.write(init); err != nil {
		return err
	}

	typ, payload, err := c.nextPacket(ctx)
	if err != nil {
		return err
	}
	if typ != fxpVersion {
		return &ConnectionError{Message: "The server did not start the SFTP subsystem."}
	}
	if len(payload) < 4 {
		return &ConnectionError{Message: "The SFTP server sent a packet that is too short."}
	}
	if version := binary.BigEndian.Uint32(payload[0:4]); version != 3 {
		return &ConnectionError{Message: "The SFTP server does not support SFTP version 3."}
	}
	c.posixRename = sftpExtensions(payload[4:])[posixRename]

	if c.options.PinnedHostKey != "" {
		c.presented = c.options.PinnedHostKey
	} else {
		c.presented = knownHostKey(c.directory)
	}
	// ssh is logged in, so it does not need the key or the password program
	// anymore. A killed worker skips Close, and these files must not stay on
	// the disk then. known_hosts stays: a rekey checks the host key again.
	_ = os.Remove(filepath.Join(c.directory, "identity"))
	_ = os.Remove(filepath.Join(c.directory, "askpass"))

	return nil
}

// knownHostKey is the key that ssh accepted on the first connection and wrote
// to the known hosts file.
func knownHostKey(directory string) string {
	data, err := os.ReadFile(filepath.Join(directory, "known_hosts"))
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return ""
	}

	return fields[1] + " " + fields[2]
}

// sftpExtensions reads the extension pairs (name, data) that follow the
// version of the reply to the init.
func sftpExtensions(data []byte) map[string]bool {
	reader := newSFTPReader(data)
	extensions := map[string]bool{}
	for reader.remaining() > 0 {
		name, err := reader.str()
		if err != nil {
			// A malformed list counts as no more extensions.
			break
		}
		if _, err := reader.str(); err != nil {
			break
		}
		extensions[name] = true
	}

	return extensions
}

func (c *sftpConn) readPackets(stdout io.Reader, packets chan sftpPacket, done <-chan struct{}) {
	send := func(packet sftpPacket) {
		select {
		case packets <- packet:
		case <-done:
		}
	}
	for {
		var header [4]byte
		if _, err := io.ReadFull(stdout, header[:]); err != nil {
			send(sftpPacket{err: err})

			return
		}
		length := binary.BigEndian.Uint32(header[:])
		if length < 1 || length > sftpMaxPacketBytes {
			send(sftpPacket{err: errors.New("The SFTP server sent a packet with an invalid length.")})

			return
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(stdout, payload); err != nil {
			send(sftpPacket{err: err})

			return
		}
		send(sftpPacket{typ: payload[0], payload: payload[1:]})
	}
}

func (c *sftpConn) nextPacket(ctx context.Context) (byte, []byte, error) {
	timer := time.NewTimer(c.options.StallTimeout)
	defer timer.Stop()

	select {
	case packet := <-c.packets:
		if packet.err != nil {
			message := packet.err.Error()
			if errors.Is(packet.err, io.EOF) || errors.Is(packet.err, io.ErrClosedPipe) || errors.Is(packet.err, os.ErrClosed) {
				message = "The SFTP connection closed."
			}

			return 0, nil, c.connectionLost(message)
		}

		return packet.typ, packet.payload, nil
	case <-timer.C:
		return 0, nil, c.connectionLost(fmt.Sprintf("The SFTP server did not answer within %d seconds.", int(c.options.StallTimeout.Seconds())))
	case <-ctx.Done():
		c.disconnect()

		return 0, nil, ctx.Err()
	case <-c.done:
		return 0, nil, c.connectionLost("The SFTP connection closed.")
	}
}

func (c *sftpConn) send(ctx context.Context, typ byte, payload []byte) (uint32, error) {
	if err := c.start(ctx); err != nil {
		return 0, err
	}
	id := c.nextID
	c.nextID++

	frame := make([]byte, 9, 9+len(payload))
	binary.BigEndian.PutUint32(frame[0:4], uint32(1+4+len(payload)))
	frame[4] = typ
	binary.BigEndian.PutUint32(frame[5:9], id)
	frame = append(frame, payload...)
	if err := c.write(frame); err != nil {
		return 0, err
	}
	c.pending[id] = true

	return id, nil
}

func (c *sftpConn) reply(ctx context.Context, id uint32) (byte, []byte, error) {
	if reply, ok := c.early[id]; ok {
		delete(c.early, id)

		return reply.typ, reply.payload, nil
	}

	for {
		typ, payload, err := c.nextPacket(ctx)
		if err != nil {
			return 0, nil, err
		}
		if len(payload) < 4 {
			return 0, nil, c.connectionLost("The SFTP server sent a reply without a request ID.")
		}
		replyID := binary.BigEndian.Uint32(payload[0:4])
		if !c.pending[replyID] {
			// Only replies to sent requests are kept, so a faulty server
			// cannot fill the memory with replies.
			return 0, nil, c.connectionLost("The SFTP server sent a reply to a request that Coolify did not send.")
		}
		delete(c.pending, replyID)
		rest := payload[4:]
		if replyID == id {
			return typ, rest, nil
		}
		if c.abandoned[replyID] {
			delete(c.abandoned, replyID)
		} else {
			c.early[replyID] = sftpReply{typ: typ, payload: rest}
		}
	}
}

func (c *sftpConn) abandon(requests []sftpReadRequest) {
	for _, request := range requests {
		if _, ok := c.early[request.id]; ok {
			delete(c.early, request.id)
		} else {
			c.abandoned[request.id] = true
		}
	}
}

func (c *sftpConn) expect(typ byte, payload []byte, expected byte) ([]byte, error) {
	if typ == expected {
		return payload, nil
	}
	if typ != fxpStatus {
		return nil, &ConnectionError{Message: fmt.Sprintf("The SFTP server sent an unexpected reply (type %d).", typ)}
	}

	return nil, sftpFailure(payload)
}

func (c *sftpConn) status(ctx context.Context, id uint32) error {
	typ, payload, err := c.reply(ctx, id)
	if err != nil {
		return err
	}
	if typ != fxpStatus {
		return &ConnectionError{Message: fmt.Sprintf("The SFTP server sent an unexpected reply (type %d).", typ)}
	}
	if code := sftpStatusOf(payload); code != sftpStatusOK {
		return sftpFailure(payload)
	}

	return nil
}

func (c *sftpConn) stat(ctx context.Context, location string) (*sftpStat, error) {
	id, err := c.send(ctx, fxpStat, sftpString(location))
	if err != nil {
		return nil, err
	}
	typ, payload, err := c.reply(ctx, id)
	if err != nil {
		return nil, err
	}
	if typ == fxpStatus && sftpStatusOf(payload) == sftpStatusNoSuchFile {
		return nil, nil
	}
	payload, err = c.expect(typ, payload, fxpAttrs)
	if err != nil {
		return nil, err
	}
	stat, err := sftpAttributes(newSFTPReader(payload))
	if err != nil {
		return nil, err
	}

	return &stat, nil
}

func (c *sftpConn) listDirectory(ctx context.Context, location string) ([]sftpEntry, error) {
	handle, err := c.openHandle(ctx, fxpOpenDir, sftpString(location))
	if err != nil {
		return nil, err
	}
	defer c.closeHandle(handle)

	var entries []sftpEntry
	for {
		id, err := c.send(ctx, fxpReadDir, sftpString(handle))
		if err != nil {
			return nil, err
		}
		typ, payload, err := c.reply(ctx, id)
		if err != nil {
			return nil, err
		}
		if typ == fxpStatus && sftpStatusOf(payload) == sftpStatusEOF {
			break
		}
		payload, err = c.expect(typ, payload, fxpName)
		if err != nil {
			return nil, err
		}
		reader := newSFTPReader(payload)
		count, err := reader.uint32()
		if err != nil {
			return nil, err
		}
		for i := uint32(0); i < count; i++ {
			name, err := reader.str()
			if err != nil {
				return nil, err
			}
			if _, err := reader.str(); err != nil {
				return nil, err
			}
			stat, err := sftpAttributes(reader)
			if err != nil {
				return nil, err
			}
			if name != "." && name != ".." {
				entries = append(entries, sftpEntry{name: name, stat: stat})
			}
		}
	}

	return entries, nil
}

type sftpReadRequest struct {
	id     uint32
	length uint32
}

// download reads the file in order and passes each chunk to write. It reads at
// most maxBytes bytes: a file that grew since its size was read cannot overrun
// the caller.
func (c *sftpConn) download(ctx context.Context, location string, write func([]byte) error, maxBytes int64) error {
	payload := append(sftpString(location), 0, 0, 0, fxfRead)
	payload = append(payload, 0, 0, 0, 0)
	handle, err := c.openHandle(ctx, fxpOpen, payload)
	if err != nil {
		return err
	}
	defer c.closeHandle(handle)

	var requests []sftpReadRequest
	offset := int64(0)
	requested := int64(0)

	defer func() { c.abandon(requests) }()

	for {
		for len(requests) < sftpReadsInFlight && (maxBytes <= 0 || requested < maxBytes) {
			length := uint32(sftpChunkBytes)
			if maxBytes > 0 && maxBytes-requested < int64(length) {
				length = uint32(maxBytes - requested)
			}
			var request []byte
			request = append(request, sftpString(handle)...)
			request = append(request, sftpUint64(uint64(requested))...)
			var size [4]byte
			binary.BigEndian.PutUint32(size[:], length)
			request = append(request, size[:]...)
			id, err := c.send(ctx, fxpRead, request)
			if err != nil {
				return err
			}
			requests = append(requests, sftpReadRequest{id: id, length: length})
			requested += int64(length)
		}
		if len(requests) == 0 {
			return nil
		}

		request := requests[0]
		requests = requests[1:]
		typ, reply, err := c.reply(ctx, request.id)
		if err != nil {
			return err
		}
		if typ == fxpStatus && sftpStatusOf(reply) == sftpStatusEOF {
			return nil
		}
		reply, err = c.expect(typ, reply, fxpData)
		if err != nil {
			return err
		}
		data, err := newSFTPReader(reply).str()
		if err != nil {
			return err
		}
		if len(data) > int(request.length) {
			return &ConnectionError{Message: "The SFTP server sent more data than Coolify asked for."}
		}
		if err := write([]byte(data)); err != nil {
			return err
		}
		offset += int64(len(data))
		if len(data) < int(request.length) {
			// A short read: the next reads start at the wrong offset, so read
			// again from here.
			c.abandon(requests)
			requests = nil
			requested = offset
		}
	}
}

func (c *sftpConn) upload(ctx context.Context, location string, src io.Reader) error {
	payload := append(sftpString(location), 0, 0, 0, fxfWrite|fxfCreat|fxfTrunc)
	payload = append(payload, 0, 0, 0, 0)
	handle, err := c.openHandle(ctx, fxpOpen, payload)
	if err != nil {
		return err
	}

	buffer := make([]byte, sftpChunkBytes)
	offset := int64(0)
	for {
		read, readErr := src.Read(buffer)
		if read > 0 {
			request := append(sftpString(handle), sftpUint64(uint64(offset))...)
			request = append(request, sftpString(string(buffer[:read]))...)
			id, err := c.send(ctx, fxpWrite, request)
			if err != nil {
				c.closeHandle(handle)

				return err
			}
			if err := c.status(ctx, id); err != nil {
				c.closeHandle(handle)

				return err
			}
			offset += int64(read)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			c.closeHandle(handle)

			return readErr
		}
	}

	// The server can write the data only on close, so a failed close is a
	// failed upload.
	id, err := c.send(ctx, fxpClose, sftpString(handle))
	if err != nil {
		return err
	}

	return c.status(ctx, id)
}

func (c *sftpConn) remove(ctx context.Context, location string) error {
	id, err := c.send(ctx, fxpRemove, sftpString(location))
	if err != nil {
		return err
	}

	return c.status(ctx, id)
}

func (c *sftpConn) makeDirectory(ctx context.Context, location string) error {
	payload := append(sftpString(location), 0, 0, 0, 0)
	id, err := c.send(ctx, fxpMkdir, payload)
	if err != nil {
		return err
	}

	return c.status(ctx, id)
}

// removeDirectory is the RMDIR of the server, which refuses a directory that
// is not empty.
func (c *sftpConn) removeDirectory(ctx context.Context, location string) error {
	id, err := c.send(ctx, fxpRmdir, sftpString(location))
	if err != nil {
		return err
	}

	return c.status(ctx, id)
}

// rename replaces a file at the destination, as a move expects. The rename of
// SFTP version 3 refuses an existing destination, so without the OpenSSH
// extension the file at the destination is removed first, and only after the
// server refused the rename for it.
func (c *sftpConn) rename(ctx context.Context, source, destination string) error {
	if err := c.start(ctx); err != nil {
		return err
	}
	if c.posixRename {
		payload := append(sftpString(posixRename), sftpString(source)...)
		payload = append(payload, sftpString(destination)...)
		id, err := c.send(ctx, fxpExtended, payload)
		if err != nil {
			return err
		}

		return c.status(ctx, id)
	}

	payload := append(sftpString(source), sftpString(destination)...)
	id, err := c.send(ctx, fxpRename, payload)
	if err != nil {
		return err
	}
	err = c.status(ctx, id)
	if err == nil {
		return nil
	}
	var status *StatusError
	if !errors.As(err, &status) || status.Status != sftpStatusFailure || source == destination {
		return err
	}
	sourceStat, sourceErr := c.stat(ctx, source)
	destinationStat, destinationErr := c.stat(ctx, destination)
	if sourceErr != nil || destinationErr != nil || sourceStat == nil || destinationStat == nil ||
		sourceStat.kind != sftpKindFile || destinationStat.kind != sftpKindFile {
		return err
	}
	if err := c.remove(ctx, destination); err != nil {
		return err
	}
	id, err = c.send(ctx, fxpRename, payload)
	if err != nil {
		return err
	}

	return c.status(ctx, id)
}

func (c *sftpConn) openHandle(ctx context.Context, typ byte, payload []byte) (string, error) {
	id, err := c.send(ctx, typ, payload)
	if err != nil {
		return "", err
	}
	replyType, reply, err := c.reply(ctx, id)
	if err != nil {
		return "", err
	}
	reply, err = c.expect(replyType, reply, fxpHandle)
	if err != nil {
		return "", err
	}

	return newSFTPReader(reply).str()
}

func (c *sftpConn) closeHandle(handle string) {
	if c.command == nil {
		return
	}
	// The file or directory is done; a failed close changes nothing for the
	// caller.
	id, err := c.send(context.Background(), fxpClose, sftpString(handle))
	if err != nil {
		return
	}
	_ = c.status(context.Background(), id)
}

func (c *sftpConn) write(data []byte) error {
	for len(data) > 0 {
		written, err := c.stdin.Write(data)
		if err != nil || written == 0 {
			return c.connectionLost("The SFTP connection closed.")
		}
		data = data[written:]
	}

	return nil
}

func (c *sftpConn) connectionLost(fallback string) error {
	message := strings.TrimSpace(c.stderrText())
	c.disconnect()
	if message == "" {
		message = fallback
	}
	// A server that no longer offers the type of the saved key also changed
	// its host key.
	if c.options.PinnedHostKey != "" &&
		(strings.Contains(message, "Host key verification failed") || strings.Contains(message, "no matching host key type found")) {
		return &HostKeyChangedError{Host: c.options.Host, Err: errors.New(message)}
	}

	return &ConnectionError{Message: message}
}

func (c *sftpConn) stderrText() string {
	if c.stderr == nil {
		return ""
	}
	if _, err := c.stderr.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(c.stderr)
	if err != nil {
		return ""
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		// "** WARNING: connection is not using a post-quantum key exchange
		// algorithm" and its notes.
		if line == "" || strings.HasPrefix(line, "Warning: Permanently added") || strings.HasPrefix(line, "** ") {
			continue
		}
		kept = append(kept, line)
	}

	return strings.Join(kept, "\n")
}

func (c *sftpConn) disconnect() {
	directory := c.directory

	if c.command != nil {
		if c.done != nil {
			close(c.done)
		}
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.stdout != nil {
			_ = c.stdout.Close()
		}
		select {
		case <-c.wait:
		case <-time.After(2 * time.Second):
			if c.command.Process != nil {
				_ = c.command.Process.Kill()
			}
			<-c.wait
		}
	}
	if c.stderr != nil {
		_ = c.stderr.Close()
	}

	c.command = nil
	c.stdin = nil
	c.stdout = nil
	c.stderr = nil
	c.wait = nil
	c.packets = nil
	c.done = nil
	c.directory = ""
	c.pending = nil
	c.abandoned = nil
	c.early = nil
	c.posixRename = false

	if directory != "" {
		for _, name := range []string{"known_hosts", "identity", "askpass", "stderr"} {
			_ = os.Remove(filepath.Join(directory, name))
		}
		_ = os.Remove(directory)
	}
}

const (
	defaultConnectTimeout = 15 * time.Second
	defaultStallTimeout   = 60 * time.Second
)
