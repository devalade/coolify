package ssh

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	hostKeyTypePattern = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)$`)

	hostKeyChangedWarningPattern = regexp.MustCompile(`\A@+\r?\n@\s+WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\s+@\r?\n@+\r?\n` +
		`(?:[^@\r\n].*\r?\n){0,20}?Offending .+ key in .+\r?\n(?:  remove with:\r?\n  ssh-keygen .+\r?\n)?` +
		`(?:(?:.+ is disabled to avoid man-in-the-middle attacks\.|UpdateHostkeys is disabled because the host key is not trusted\.)\r?\n)*`)

	knownHostsSuffixPattern = regexp.MustCompile(`_[0-9a-f]{16}$`)
)

// hostKeyOptions is the option string that decides whether the server is
// verified. Without a pinned key it cannot check, so warn mode trusts and
// enforce mode refuses.
func (r *Runner) hostKeyOptions(t Target) (string, error) {
	mode := r.hostKeyMode(t)
	if mode == ModeOff {
		return "-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null ", nil
	}

	if strings.TrimSpace(t.HostKey) == "" {
		if mode == ModeEnforce {
			return "", ErrHostKeyUnavailable
		}

		return "-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null ", nil
	}

	path, err := r.syncKnownHostsFile(t.UUID, t.HostKey)
	if err != nil {
		return "", fmt.Errorf("write the known_hosts file of server %s: %w", t.UUID, err)
	}
	strict := "no"
	if mode == ModeEnforce {
		strict = "yes"
	}

	return "-o HostKeyAlias=" + shellQuote(hostKeyAlias(t.UUID)) +
		" -o UserKnownHostsFile=" + shellQuote(path) +
		" -o StrictHostKeyChecking=" + strict + " ", nil
}

// syncKnownHostsFile writes the pinned key of the server and returns the file.
// The file name contains a hash of its content, so a process that loaded an
// older key cannot overwrite the file of the current key.
func (r *Runner) syncKnownHostsFile(serverUUID, pinnedKey string) (string, error) {
	path, content := r.knownHostsFile(serverUUID, pinnedKey)

	current, err := os.ReadFile(path)
	if err == nil && string(current) == content {
		return path, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(r.options.KnownHostsDir, r.options.KnownHostsDirPermission); err != nil {
		return "", err
	}
	temporary := path + "." + p01RandomSuffix()
	if err := os.WriteFile(temporary, []byte(content), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)

		return "", err
	}

	return path, nil
}

func (r *Runner) knownHostsFile(serverUUID, pinnedKey string) (string, string) {
	alias := hostKeyAlias(serverUUID)
	var builder strings.Builder
	for _, line := range strings.Split(pinnedKey, "\n") {
		key := strings.TrimSpace(line)
		if key == "" {
			continue
		}
		builder.WriteString(alias + " " + key + "\n")
	}
	content := builder.String()
	sum := sha256.Sum256([]byte(content))
	name := "known_hosts_" + serverUUID + "_" + hex.EncodeToString(sum[:])[:16]

	return filepath.Join(r.options.KnownHostsDir, name), content
}

func hostKeyAlias(serverUUID string) string {
	return "coolify-" + serverUUID
}

// DeleteStaleKnownHostsFiles removes the known_hosts files of old keys of a
// server. Pass an empty pinnedKey to remove every file of the server.
func (r *Runner) DeleteStaleKnownHostsFiles(serverUUID, pinnedKey string) error {
	keep := ""
	if strings.TrimSpace(pinnedKey) != "" {
		keep, _ = r.knownHostsFile(serverUUID, pinnedKey)
	}
	entries, err := os.ReadDir(r.options.KnownHostsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "known_hosts_"+serverUUID+"_") || !knownHostsSuffixPattern.MatchString(name) {
			continue
		}
		path := filepath.Join(r.options.KnownHostsDir, name)
		if path == keep {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	return nil
}

// ScanHostKey reads the host key that the server sends now. The probe has
// every login method off, so it offers no key and runs no command: ssh saves
// the host key during the key exchange, then the login fails by design.
func (r *Runner) ScanHostKey(ctx context.Context, t Target) (string, error) {
	if err := t.Validate(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(r.options.KnownHostsDir, r.options.KnownHostsDirPermission); err != nil {
		return "", err
	}

	connectTimeout := min(t.connectionTimeout(r.options), r.options.HostKeyScanMaxTimeout)
	scanFile := filepath.Join(r.options.KnownHostsDir, "scan_"+t.UUID+"_"+p01RandomSuffix())
	defer func() {
		_ = os.Remove(scanFile)
		_ = os.Remove(scanFile + ".old")
	}()

	command, err := r.scanHostKeyCommand(t, scanFile, seconds(connectTimeout))
	if err != nil {
		return "", err
	}

	result := runLocal(ctx, command, strings.NewReader(""), connectTimeout+5*time.Second, nil, nil)
	raw, readErr := os.ReadFile(scanFile)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return "", readErr
	}
	normalized := NormalizeHostKeys(string(raw))
	if normalized != "" {
		return normalized, nil
	}

	detail := strings.TrimSpace(result.Stderr)
	if result.TimedOut {
		detail = "The connection timed out."
	} else if result.StartErr != nil {
		detail = result.StartErr.Error()
	}
	if detail != "" {
		detail = truncate(detail, 300)
	}

	return "", fmt.Errorf("read the SSH host key of server %s: %s", t.UUID, detail)
}

func (r *Runner) scanHostKeyCommand(t Target, scanFile string, connectTimeoutSeconds int) (string, error) {
	userAtHost, err := t.userAtHost()
	if err != nil {
		return "", err
	}

	command := "ssh "
	if t.CloudflareTunnel {
		command += "-o ProxyCommand='cloudflared access ssh --hostname %h' "
	}
	command += "-F /dev/null -o HostKeyAlias=" + shellQuote(hostKeyAlias(t.UUID)) + " " +
		"-o UserKnownHostsFile=" + shellQuote(scanFile) + " -o GlobalKnownHostsFile=/dev/null " +
		"-o StrictHostKeyChecking=accept-new -o BatchMode=yes " +
		"-o PubkeyAuthentication=no -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no " +
		"-o HostbasedAuthentication=no " +
		"-o ConnectTimeout=" + strconv.Itoa(connectTimeoutSeconds) + " -o LogLevel=ERROR " +
		"-p " + shellQuote(strconv.Itoa(t.port())) + " " +
		"-- " + userAtHost + " true"

	return command, nil
}

// IsHostKeyMismatch reports whether ssh reported that the server sent a host
// key that does not match the pinned key.
func IsHostKeyMismatch(stderr string) bool {
	return strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED") ||
		strings.Contains(stderr, "Host key verification failed")
}

// StripHostKeyChangedWarning removes the changed host key warning of OpenSSH
// from the start of the output. A warning later in the output is from a program
// on the server (git) and stays.
func StripHostKeyChangedWarning(output string) string {
	if loc := hostKeyChangedWarningPattern.FindStringIndex(output); loc != nil && loc[0] == 0 {
		return output[loc[1]:]
	}

	return output
}

// HostKeyFilter holds the first chunks of stderr while they can still be the
// changed host key warning, and returns them without it afterwards. Start with
// the zero value; pass final when the process ended or stdout arrived.
type HostKeyFilter struct {
	held string
	done bool
}

// Filter takes one stderr chunk and returns the text that may be shown.
func (f *HostKeyFilter) Filter(chunk string, final bool) string {
	if f.done {
		return chunk
	}
	if len(f.held)+len(chunk) > 16384 {
		f.done = true
		output := f.held + chunk
		f.held = ""

		return StripHostKeyChangedWarning(output)
	}
	f.held += chunk
	if !final && mayBeHostKeyChangedWarning(f.held) {
		return ""
	}
	output := StripHostKeyChangedWarning(f.held)
	f.held = ""
	f.done = true

	return output
}

func mayBeHostKeyChangedWarning(output string) bool {
	if output == "" {
		return true
	}
	if !strings.HasPrefix(output, "@") || len(output) > 16384 {
		return false
	}
	loc := hostKeyChangedWarningPattern.FindStringIndex(output)
	if loc == nil {
		return true
	}
	rest := output[loc[1]:]
	// The rest of the warning can follow until a complete line arrives that
	// is not part of it.
	if end := strings.IndexByte(rest, '\n'); end >= 0 {
		return strings.HasPrefix(rest[:end], "  remove with:")
	}

	return true
}

// NormalizeHostKeys reads public key lines ("type base64 [comment]") or
// known_hosts lines ("host type base64") and returns them as "type base64"
// lines. It returns "" when there is no valid key, like the PHP helper.
func NormalizeHostKeys(input string) string {
	var keys []string
	seen := map[string]bool{}
	for _, line := range strings.FieldsFunc(input, func(r rune) bool { return r == '\n' || r == '\r' }) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") || strings.HasPrefix(fields[0], "@") {
			continue
		}
		if !hostKeyTypePattern.MatchString(fields[0]) {
			fields = fields[1:]
		}
		if len(fields) < 2 {
			continue
		}
		keyType, blob := fields[0], fields[1]
		if !hostKeyTypePattern.MatchString(keyType) || hostKeyBlobType(blob) != keyType {
			continue
		}
		key := keyType + " " + blob
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}

	return strings.Join(keys, "\n")
}

// hostKeyBlobType reads the key type out of the SSH wire format of a key blob.
func hostKeyBlobType(blob string) string {
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || len(raw) < 4 {
		return ""
	}
	length := int(binary.BigEndian.Uint32(raw[:4]))
	if length <= 0 || 4+length > len(raw) {
		return ""
	}

	return string(raw[4 : 4+length])
}

func p01RandomSuffix() string {
	var buffer [8]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}

	return hex.EncodeToString(buffer[:])
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}

	return value[:limit]
}
