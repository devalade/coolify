// Package containerfiles ports the container file browser of the PHP app:
// listing, reading, writing, editing and downloading files inside a container,
// optionally through a short-lived helper container that reaches the files of
// an image without a shell.
package containerfiles

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"app/internal/ssh"
)

const (
	// MaxInlineWriteSize is the largest content that travels as one shell
	// argument. Linux caps one argument at ~128 KiB and base64 inflates by 4/3.
	MaxInlineWriteSize = 64 * 1024
	// MaxDownloadSize is the largest file, or uncompressed folder, that the
	// file browser may download.
	MaxDownloadSize = 1024 * 1024 * 1024
	// MaxContentSize is the largest editable file, the cap of LocalFileVolume.
	MaxContentSize = 5_242_880
)

// ErrNotEditable is returned for a file that the browser will not show.
var ErrNotEditable = errors.New("File is not editable (binary or too large).")

// ErrFileNotFound is returned for a download path that does not exist.
var ErrFileNotFound = errors.New("File not found.")

// ShellUnavailableError is returned when the container cannot run a shell, so
// listing through the container itself is impossible. Its message is the stderr
// of the failed exec, as the PHP exception shows it.
type ShellUnavailableError struct {
	Err error
}

func (e *ShellUnavailableError) Error() string { return e.Err.Error() }

func (e *ShellUnavailableError) Unwrap() error { return e.Err }

// ErrUploadTempDir is returned when the staging directory of an upload cannot
// be created on the server.
var ErrUploadTempDir = errors.New("Could not create a temporary upload directory on the server.")

// Capabilities are the Linux capability names by bit number, as Docker takes
// them in --cap-add.
var Capabilities = []string{
	"CHOWN", "DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER", "FSETID", "KILL", "SETGID", "SETUID",
	"SETPCAP", "LINUX_IMMUTABLE", "NET_BIND_SERVICE", "NET_BROADCAST", "NET_ADMIN", "NET_RAW",
	"IPC_LOCK", "IPC_OWNER", "SYS_MODULE", "SYS_RAWIO", "SYS_CHROOT", "SYS_PTRACE", "SYS_PACCT",
	"SYS_ADMIN", "SYS_BOOT", "SYS_NICE", "SYS_RESOURCE", "SYS_TIME", "SYS_TTY_CONFIG", "MKNOD",
	"LEASE", "AUDIT_WRITE", "AUDIT_CONTROL", "SETFCAP", "MAC_OVERRIDE", "MAC_ADMIN", "SYSLOG",
	"WAKE_ALARM", "BLOCK_SUSPEND", "AUDIT_READ", "PERFMON", "BPF", "CHECKPOINT_RESTORE",
}

// Entry is one file of a listing.
type Entry struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Perms string `json:"perms"`
	Owner string `json:"owner"`
	Group string `json:"group"`
}

// IsDir reports whether the entry is a directory.
func (e Entry) IsDir() bool {
	return e.Type == "dir"
}

// IsEditableCandidate reports whether the file browser may open the entry.
func (e Entry) IsEditableCandidate() bool {
	return !e.IsDir()
}

// Sort lists directories first and then by name without case, as the browser
// reads it. The order is stable, so two names that differ only in case keep the
// order of the listing.
func Sort(entries []Entry) []Entry {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}

		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	return entries
}

// RemoteOptions change one remote call.
type RemoteOptions struct {
	NoSudo       bool
	Timeout      time.Duration
	IgnoreErrors bool
}

// Remote is the transport that the service uses. The SSH runner applies sudo
// for a non-root server, so the service only builds the command lines.
type Remote interface {
	// RunLines runs the lines as one batch script on the server.
	RunLines(ctx context.Context, lines []string, options RemoteOptions) (string, error)
	// RunCommand runs one command and passes input on its stdin.
	RunCommand(ctx context.Context, command, input string, options RemoteOptions) (string, error)
	// Upload copies a local file to a path on the server.
	Upload(ctx context.Context, localPath, remotePath string) error
	// Stream runs the lines and passes each stdout chunk to write.
	Stream(ctx context.Context, lines []string, write func([]byte) error, options RemoteOptions) error
}

// Identity is the effective user, supplementary groups and permitted
// capabilities of the main process of the target container.
type Identity struct {
	User         string
	Groups       []string
	Capabilities []string
}

// Service works on the files of one container.
type Service struct {
	Container     string
	UseHelper     bool
	Remote        Remote
	HelperImage   string
	HelperVersion string

	identity *Identity
}

// HelperImageName is the image that the helper container runs.
func (s *Service) HelperImageName() string {
	return s.HelperImage + ":" + s.HelperVersion
}

// TimeoutCommand bounds a remote command with `timeout`, as the PHP helper does.
func TimeoutCommand(command string, seconds int) string {
	return fmt.Sprintf("timeout -k 5s %ds %s", seconds, command)
}

// ShellArgument quotes one argument the way PHP's escapeshellarg does.
func ShellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// ValidatePath rejects a path that could break out of its quotes.
func ValidatePath(path, context string) error {
	return validateShellSafePath(path, context)
}

// validateShellSafePath rejects a path that could break out of its quotes.
func validateShellSafePath(path, context string) error {
	forbidden := []struct {
		char        string
		description string
	}{
		{"`", "backtick (command substitution)"},
		{"$(", "command substitution"},
		{"${", "variable substitution with potential command injection"},
		{"|", "pipe operator"},
		{"&", "background/AND operator"},
		{";", "command separator"},
		{"\n", "newline (command separator)"},
		{"\r", "carriage return"},
		{"\t", "tab (token separator)"},
		{">", "output redirection"},
		{"<", "input redirection"},
	}
	for _, item := range forbidden {
		if strings.Contains(path, item.char) {
			return fmt.Errorf("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, item.char, item.description)
		}
	}

	return nil
}

// escapePath validates the path and quotes it, pointing into the target's root
// when the helper container reaches the files.
func (s *Service) escapePath(path, label string) (string, error) {
	if err := validateShellSafePath(path, label); err != nil {
		return "", err
	}
	if s.UseHelper {
		path = "/proc/1/root" + path
	}

	return ShellArgument(path), nil
}

func (s *Service) dockerExecShell(ctx context.Context, inner string) (string, error) {
	container := ShellArgument(s.Container)
	if !s.UseHelper {
		return "docker exec " + container + " sh -c " + ShellArgument(inner), nil
	}

	identity, err := s.helperIdentity(ctx)
	if err != nil {
		return "", err
	}
	options := []string{"--rm", "--pid container:" + container, "--user " + ShellArgument(identity.User)}
	for _, group := range identity.Groups {
		options = append(options, "--group-add "+ShellArgument(group))
	}
	options = append(options, "--cap-drop ALL")
	for _, capability := range identity.Capabilities {
		options = append(options, "--cap-add "+capability)
	}
	options = append(options,
		"--security-opt no-new-privileges",
		"--network none",
		"--ipc none",
		"--read-only",
		"--log-driver none",
		"--pids-limit 64",
		"--label coolify.file-browser=true",
		"--entrypoint ''",
	)

	return "docker run " + strings.Join(options, " ") + " " + ShellArgument(s.HelperImageName()) + " sh -c " +
		ShellArgument("[ -x /proc/1/root/ ] || exit 126; "+inner), nil
}

// helperIdentity reads the user, groups and capabilities of the main process of
// the container. It is read once per service.
func (s *Service) helperIdentity(ctx context.Context) (Identity, error) {
	if s.identity != nil {
		return *s.identity, nil
	}
	command := "cat /proc/$(docker inspect --format '{{.State.Pid}}' " + ShellArgument(s.Container) + ")/status"
	status, err := s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})
	if err != nil {
		return Identity{}, err
	}
	identity, err := ParseProcessStatus(status)
	if err != nil {
		return Identity{}, err
	}
	s.identity = &identity

	return identity, nil
}

// ParseProcessStatus reads Uid, Gid, Groups and CapPrm from /proc/<pid>/status.
func ParseProcessStatus(status string) (Identity, error) {
	fields := map[string][]string{}
	for _, line := range strings.Split(status, "\n") {
		key, value, _ := strings.Cut(line, ":")
		fields[strings.TrimSpace(key)] = strings.Fields(value)
	}

	uid := fieldAt(fields["Uid"], 1)
	gid := fieldAt(fields["Gid"], 1)
	mask := fieldAt(fields["CapPrm"], 0)
	if !isDigits(uid) || !isDigits(gid) || !isHex(mask) || len(mask) > 16 {
		return Identity{}, errors.New("Could not read the user of the container process.")
	}

	groups := make([]string, 0, len(fields["Groups"]))
	for _, group := range fields["Groups"] {
		if isDigits(group) && group != gid {
			groups = append(groups, group)
		}
	}

	// Read the mask one hex digit at a time: a 64-bit mask does not fit a float.
	digits := reverse(mask)
	capabilities := make([]string, 0, len(Capabilities))
	for bit, name := range Capabilities {
		index := bit / 4
		nibble := byte('0')
		if index < len(digits) {
			nibble = digits[index]
		}
		if hexNibble(nibble)&(1<<(bit%4)) != 0 {
			capabilities = append(capabilities, name)
		}
	}

	return Identity{User: uid + ":" + gid, Groups: groups, Capabilities: capabilities}, nil
}

func fieldAt(values []string, index int) string {
	if index < len(values) {
		return values[index]
	}

	return ""
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

func isHex(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		isDigit := r >= '0' && r <= '9'
		isLower := r >= 'a' && r <= 'f'
		isUpper := r >= 'A' && r <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}

	return true
}

func hexNibble(value byte) byte {
	switch {
	case value >= '0' && value <= '9':
		return value - '0'
	case value >= 'a' && value <= 'f':
		return value - 'a' + 10
	case value >= 'A' && value <= 'F':
		return value - 'A' + 10
	}

	return 0
}

func reverse(value string) string {
	runes := []rune(value)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}

	return string(runes)
}

// BuildListCommand is the shell that lists one directory with batched stat calls.
func (s *Service) BuildListCommand(ctx context.Context, path string) (string, error) {
	escapedPath, err := s.escapePath(path, "list path")
	if err != nil {
		return "", err
	}

	tab := "\t"
	format := "%F" + tab + "%s" + tab + "%Y" + tab + "%a" + tab + "%U" + tab + "%G" + tab + "%n"
	inner := "command -v find >/dev/null && command -v stat >/dev/null || exit 127; " +
		"cd " + escapedPath + " 2>/dev/null || exit 0; " +
		"find . ! -name . -prune -exec stat -c \"" + format + "\" -- {} + 2>/dev/null; exit 0"

	return s.dockerExecShell(ctx, inner)
}

// List lists one directory of the container. A docker exec that cannot start a
// shell or the listing tools is ErrShellUnavailable; any other failure lists as
// an empty folder, and in helper mode every failure is reported.
func (s *Service) List(ctx context.Context, path string) ([]Entry, error) {
	command, err := s.BuildListCommand(ctx, path)
	if err != nil {
		return nil, err
	}
	raw, err := s.Remote.RunLines(ctx, []string{TimeoutCommand(command, 30)}, RemoteOptions{Timeout: 45 * time.Second})
	if err != nil {
		shellMissing := false
		var commandError *ssh.CommandError
		if errors.As(err, &commandError) {
			shellMissing = commandError.ExitCode == 126 || commandError.ExitCode == 127
		}
		if s.UseHelper || shellMissing {
			return nil, &ShellUnavailableError{Err: err}
		}

		return nil, nil
	}

	return ParseListing(raw), nil
}

// ParseListing reads the stat output of the listing.
func ParseListing(raw string) []Entry {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []Entry{}
	}

	entries := []Entry{}
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 7)
		var (
			entry            Entry
			perms, owner     string
			group            string
			sizeText, mtimeT string
		)
		switch len(parts) {
		case 7:
			entry.Type, sizeText, mtimeT, perms, owner, group, entry.Name = parts[0], parts[1], parts[2], parts[3], parts[4], parts[5], parts[6]
		case 5:
			entry.Type, sizeText, mtimeT, perms, entry.Name = parts[0], parts[1], parts[2], parts[3], parts[4]
		case 4:
			entry.Type, sizeText, mtimeT, entry.Name = parts[0], parts[1], parts[2], parts[3]
		default:
			continue
		}
		entry.Name = strings.TrimPrefix(entry.Name, "./")
		if entry.Name == "" || entry.Name == "." || entry.Name == ".." {
			continue
		}
		entry.Type = normalizeType(entry.Type)
		entry.Size, _ = strconv.ParseInt(strings.TrimSpace(sizeText), 10, 64)
		entry.Mtime, _ = strconv.ParseInt(strings.TrimSpace(mtimeT), 10, 64)
		entry.Perms = strings.TrimSpace(perms)
		entry.Owner = strings.TrimSpace(owner)
		entry.Group = strings.TrimSpace(group)
		entries = append(entries, entry)
	}

	return Sort(entries)
}

func normalizeType(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case value == "dir" || strings.Contains(value, "directory"):
		return "dir"
	case value == "symlink" || strings.Contains(value, "symbolic link"):
		return "symlink"
	default:
		return "file"
	}
}

// Read returns an editable text file in one round trip.
func (s *Service) Read(ctx context.Context, path string) (string, error) {
	escaped, err := s.escapePath(path, "read path")
	if err != nil {
		return "", err
	}
	command := "[ -f " + escaped + " ] && [ -r " + escaped + " ] || exit 1; " +
		"sz=$(stat -Lc %s -- " + escaped + ") || exit 1; " +
		"if [ \"$sz\" -gt " + strconv.Itoa(MaxContentSize) + " ]; then echo TOOBIG; exit 0; fi; " +
		"if [ -s " + escaped + " ] && ! grep -qI '' -- " + escaped + "; then echo BINARY; exit 0; fi; " +
		"echo OK; base64 -- " + escaped + " || exit 1"

	shell, err := s.dockerExecShell(ctx, command)
	if err != nil {
		return "", err
	}
	raw, err := s.Remote.RunLines(ctx, []string{TimeoutCommand(shell, 30)}, RemoteOptions{Timeout: 45 * time.Second})
	if err != nil {
		return "", err
	}

	status, payload, hasNewline := strings.Cut(raw, "\n")
	if !hasNewline {
		payload = ""
	}
	status = strings.TrimSpace(status)
	if status == "TOOBIG" || status == "BINARY" {
		return "", ErrNotEditable
	}
	content, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	if status != "OK" || decodeErr != nil || len(content) > MaxContentSize {
		return "", errors.New("Could not read file.")
	}
	// BusyBox grep ignores -I, so a binary file can pass the remote probe.
	if strings.Contains(string(content), "\x00") {
		return "", ErrNotEditable
	}

	return string(content), nil
}

// BuildWriteCommand writes a file through echo | base64 -d.
func (s *Service) BuildWriteCommand(ctx context.Context, path, content string) (string, error) {
	escaped, err := s.escapePath(path, "write path")
	if err != nil {
		return "", err
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(content))

	return s.dockerExecShell(ctx, "echo "+encoded+" | base64 -d > "+escaped)
}

// Write stores content in a file. Content too large for one argument is staged
// locally and uploaded.
func (s *Service) Write(ctx context.Context, path, content string) error {
	if len(content) > MaxInlineWriteSize {
		return s.writeViaUpload(ctx, path, content)
	}
	command, err := s.BuildWriteCommand(ctx, path, content)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

func (s *Service) writeViaUpload(ctx context.Context, path, content string) error {
	if err := validateShellSafePath(path, "write path"); err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "coolify-write-")
	if err != nil {
		return fmt.Errorf("stage the content for %s: %w", path, err)
	}
	defer func() { _ = os.RemoveAll(directory) }()

	local := filepath.Join(directory, "content")
	if err := os.WriteFile(local, []byte(content), 0o600); err != nil {
		return fmt.Errorf("stage the content for %s: %w", path, err)
	}

	return s.Upload(ctx, local, path)
}

// BuildMkdirCommand creates a directory and its parents.
func (s *Service) BuildMkdirCommand(ctx context.Context, path string) (string, error) {
	escaped, err := s.escapePath(path, "mkdir path")
	if err != nil {
		return "", err
	}

	return s.dockerExecShell(ctx, "mkdir -p -- "+escaped)
}

// MakeDirectory creates a directory and its parents.
func (s *Service) MakeDirectory(ctx context.Context, path string) error {
	command, err := s.BuildMkdirCommand(ctx, path)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

// BuildCreateFileCommand creates an empty file only when it is absent.
func (s *Service) BuildCreateFileCommand(ctx context.Context, path string) (string, error) {
	escaped, err := s.escapePath(path, "create file path")
	if err != nil {
		return "", err
	}

	return s.dockerExecShell(ctx, "[ -e "+escaped+" ] || : > "+escaped)
}

// CreateFile creates an empty file without truncating an existing one.
func (s *Service) CreateFile(ctx context.Context, path string) error {
	command, err := s.BuildCreateFileCommand(ctx, path)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

// BuildChmodCommand changes the permission mode of a path.
func (s *Service) BuildChmodCommand(ctx context.Context, path, mode string) (string, error) {
	mode, err := normalizeMode(mode)
	if err != nil {
		return "", err
	}
	escaped, err := s.escapePath(path, "chmod path")
	if err != nil {
		return "", err
	}

	return s.dockerExecShell(ctx, "chmod "+mode+" -- "+escaped)
}

// ErrInvalidMode is returned for a permission mode that is not octal.
var ErrInvalidMode = errors.New("Invalid permission mode. Use octal like 644 or 0755.")

var octalMode = regexp.MustCompile(`^[0-7]{3,4}$`)

func normalizeMode(mode string) (string, error) {
	mode = strings.TrimSpace(mode)
	if !octalMode.MatchString(mode) {
		return "", ErrInvalidMode
	}

	return mode, nil
}

// Chmod changes the permission mode of a path.
func (s *Service) Chmod(ctx context.Context, path, mode string) error {
	command, err := s.BuildChmodCommand(ctx, path, mode)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

// BuildRenameCommand moves a path.
func (s *Service) BuildRenameCommand(ctx context.Context, from, to string) (string, error) {
	escapedFrom, err := s.escapePath(from, "rename source")
	if err != nil {
		return "", err
	}
	escapedTo, err := s.escapePath(to, "rename target")
	if err != nil {
		return "", err
	}

	return s.dockerExecShell(ctx, "mv -- "+escapedFrom+" "+escapedTo)
}

// Rename moves a path.
func (s *Service) Rename(ctx context.Context, from, to string) error {
	command, err := s.BuildRenameCommand(ctx, from, to)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

// BuildDeleteCommand removes a path and everything below it.
func (s *Service) BuildDeleteCommand(ctx context.Context, path string) (string, error) {
	escaped, err := s.escapePath(path, "delete path")
	if err != nil {
		return "", err
	}

	return s.dockerExecShell(ctx, "rm -rf -- "+escaped)
}

// Delete removes a path and everything below it.
func (s *Service) Delete(ctx context.Context, path string) error {
	command, err := s.BuildDeleteCommand(ctx, path)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{})

	return err
}

// DefaultRoot is the working directory of the container, or "/".
func (s *Service) DefaultRoot(ctx context.Context) (string, error) {
	command := "docker inspect --format '{{.Config.WorkingDir}}' " + ShellArgument(s.Container)
	output, err := s.Remote.RunLines(ctx, []string{TimeoutCommand(command, 30)}, RemoteOptions{
		Timeout:      45 * time.Second,
		IgnoreErrors: true,
	})
	if err != nil {
		return "", err
	}
	workingDirectory := strings.TrimSpace(output)
	if workingDirectory == "" {
		return "/", nil
	}

	return workingDirectory, nil
}

// Upload copies a local file into the container through a staging directory on
// the server, so other users of the server cannot read it.
func (s *Service) Upload(ctx context.Context, localPath, destination string) error {
	if err := validateShellSafePath(destination, "upload path"); err != nil {
		return err
	}
	output, err := s.Remote.RunLines(ctx, []string{"mktemp -d /tmp/coolify-upload-XXXXXXXXXX"}, RemoteOptions{NoSudo: true})
	if err != nil {
		return err
	}
	directory := strings.TrimSpace(output)
	if !uploadTempDir.MatchString(directory) {
		return ErrUploadTempDir
	}
	staged := directory + "/upload"

	err = s.Remote.Upload(ctx, localPath, staged)
	if err == nil {
		_, err = s.Remote.RunLines(ctx, []string{"docker cp " + ShellArgument(staged) + " " + ShellArgument(s.Container+":"+destination)}, RemoteOptions{})
	}
	// The staging directory is removed also when ctx is canceled: a canceled
	// upload is the case that leaves the file behind.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), uploadCleanupTimeout)
	defer cancel()
	_, _ = s.Remote.RunLines(cleanup, []string{"rm -rf " + ShellArgument(directory)}, RemoteOptions{IgnoreErrors: true})

	return err
}

const uploadCleanupTimeout = time.Minute

var uploadTempDir = regexp.MustCompile(`^/tmp/coolify-upload-[A-Za-z0-9]{10}$`)

// DownloadInfo is the shape and size of a download target.
type DownloadInfo struct {
	IsDir bool
	Size  int64
}

// DownloadInfo inspects a download target. Folder size is the uncompressed disk
// usage, so the archive is never larger than reported.
func (s *Service) DownloadInfo(ctx context.Context, path string) (DownloadInfo, error) {
	escaped, err := s.escapePath(path, "download path")
	if err != nil {
		return DownloadInfo{}, err
	}
	command := "if [ -d " + escaped + " ]; then echo \"dir $(du -sk " + escaped + " | cut -f1)\"; " +
		"elif [ -e " + escaped + " ]; then echo \"file $(stat -L -c %s " + escaped + ")\"; fi"
	shell, err := s.dockerExecShell(ctx, command)
	if err != nil {
		return DownloadInfo{}, err
	}
	raw, err := s.Remote.RunLines(ctx, []string{shell}, RemoteOptions{})
	if err != nil {
		return DownloadInfo{}, err
	}

	kind, sizeText, _ := strings.Cut(strings.TrimSpace(raw), " ")
	if (kind != "dir" && kind != "file") || !isDigits(sizeText) {
		return DownloadInfo{}, ErrFileNotFound
	}
	size, _ := strconv.ParseInt(sizeText, 10, 64)
	if kind == "dir" {
		size *= 1024
	}

	return DownloadInfo{IsDir: kind == "dir", Size: size}, nil
}

// BuildDownloadCommand is the command that streams a file, or a folder as
// .tar.gz, from the container.
func (s *Service) BuildDownloadCommand(ctx context.Context, path string, isDir bool) (string, error) {
	escaped, err := s.escapePath(path, "download path")
	if err != nil {
		return "", err
	}
	inner := "cat -- " + escaped
	if isDir {
		inner = "tar czf - -C " + escaped + " ."
	}
	if s.UseHelper {
		return s.dockerExecShell(ctx, inner)
	}

	return "docker exec " + ShellArgument(s.Container) + " " + inner, nil
}

// StreamDownload pipes a file, or a folder as .tar.gz, from the container to
// write in chunks. Nothing is stored on the Coolify host or the managed server.
func (s *Service) StreamDownload(ctx context.Context, path string, isDir bool, write func([]byte) error) error {
	command, err := s.BuildDownloadCommand(ctx, path, isDir)
	if err != nil {
		return err
	}

	return s.Remote.Stream(ctx, []string{command}, write, RemoteOptions{})
}

// BuildS3UploadCommand stages the download on the server and PUTs it to a
// presigned URL, because S3 needs a Content-Length.
func (s *Service) BuildS3UploadCommand(ctx context.Context, path string, isDir bool, url string, headers [][2]string) (string, error) {
	download, err := s.BuildDownloadCommand(ctx, path, isDir)
	if err != nil {
		return "", err
	}
	script := "tmp=$(mktemp /tmp/coolify-download-XXXXXXXXXX) || exit 1; " +
		"trap 'rm -f \"$tmp\"' EXIT; " +
		download + " > \"$tmp\" && " +
		"curl -fsS --retry 2 " + CurlHeaderArgs(headers) + " -T \"$tmp\" " + ShellArgument(url)

	return "sh -c " + ShellArgument(script), nil
}

// UploadToS3 stages a download on the server and PUTs it to a presigned URL.
func (s *Service) UploadToS3(ctx context.Context, path string, isDir bool, url string, headers [][2]string) error {
	command, err := s.BuildS3UploadCommand(ctx, path, isDir, url, headers)
	if err != nil {
		return err
	}
	_, err = s.Remote.RunLines(ctx, []string{command}, RemoteOptions{Timeout: time.Hour})

	return err
}

// CurlHeaderArgs is the -H list of an upload, in the order the storage gave it.
func CurlHeaderArgs(headers [][2]string) string {
	parts := make([]string, 0, len(headers))
	for _, header := range headers {
		parts = append(parts, "-H "+ShellArgument(header[0]+": "+header[1]))
	}

	return strings.Join(parts, " ")
}
