package serveractions

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"app/models"
)

// OldKeyNotFound is the exit code of Add when ~/.ssh/authorized_keys has no
// line with the old key.
const OldKeyNotFound = 3

// CanRunOn reports whether Coolify may edit authorized_keys of the server.
func CanRunOn(server *models.Server) bool {
	return !server.IsTransferredAway() && !server.SkipServer()
}

// AddOptions holds the keys and the caller's same-host decision of one Add.
type AddOptions struct {
	// AuthorizedKeysLine is PrivateKey::authorizedKeysLine().
	AuthorizedKeysLine string
	// OldPublicKeyBody is the key type and data of the key to replace.
	OldPublicKeyBody string
}

// Add adds the new key with the options of every line of the old key. The old
// key stays until RemovePublicKey. It returns an error with code
// OldKeyNotFound when the file has no line with the old key.
func Add(ctx context.Context, exec Executor, server *models.Server, options AddOptions) error {
	if err := assertCanRunOn(server); err != nil {
		return err
	}

	commands := []string{
		`f="$HOME/.ssh/authorized_keys"`,
		`tmp=$(mktemp "$f.cpk-XXXXXX")`,
	}
	commands = append(commands, rotatedLinesCommands(options.AuthorizedKeysLine, options.OldPublicKeyBody, `"$tmp"`, `{ echo "The old key is not in ~/.ssh/authorized_keys of the SSH user." >&2; exit `+strconv.Itoa(OldKeyNotFound)+`; }`)...)
	commands = append(commands,
		// A last line without a final newline would be joined with the new line.
		`if [ -s "$f" ] && [ -n "$(tail -c1 "$f")" ]; then echo >> "$f"; fi`,
		// Do not add an unrestricted fallback, including on retry.
		`while IFS= read -r entry; do grep -qxF -- "$entry" "$f" || printf '%s\n' "$entry" >> "$f"; done < "$tmp"`,
	)

	return runLocked(ctx, exec, commands)
}

// UndoAddOptions holds the keys and the caller's same-host decision of UndoAdd.
type UndoAddOptions struct {
	// NewPublicKeyBody is the key type and data that Add wrote.
	NewPublicKeyBody string
	// AuthorizedKeysLine is the line that Add wrote, with its options.
	AuthorizedKeysLine string
	// OldPublicKeyBody is the key type and data of the old key.
	OldPublicKeyBody string
	// UsedOnSameHost is true when another server record for the same host and
	// user uses the new key. UndoAdd then changes nothing.
	UsedOnSameHost bool
}

// UndoAdd undoes Add after the new key could not log in: it removes only the
// exact lines that Add wrote. Other lines stay, also lines that contain the new
// key.
func UndoAdd(ctx context.Context, exec Executor, server *models.Server, options UndoAddOptions) error {
	if err := assertCanRunOn(server); err != nil {
		return err
	}
	if options.UsedOnSameHost {
		return nil
	}

	commands := []string{
		`f="$HOME/.ssh/authorized_keys"`,
		`if [ ! -f "$f" ]; then exit 0; fi`,
		`tmp=$(mktemp "$f.cpk-XXXXXX")`,
		`cp -p "$f" "$tmp"`,
	}
	// Without a line of the old key, Add wrote nothing.
	commands = append(commands, rotatedLinesCommands(options.AuthorizedKeysLine, options.OldPublicKeyBody, `"$tmp.lines"`, `exit 0`)...)
	commands = append(commands,
		`rc=0`,
		`grep -vxF -f "$tmp.lines" -- "$f" > "$tmp" || rc=$?`,
		`if [ "$rc" -gt 1 ]; then exit 1; fi`,
		`mv -f "$tmp" "$f"`,
	)

	return runLocked(ctx, exec, commands)
}

// RemovePublicKey removes every line with the public key, also lines that
// cloud-init or a cloud provider added. It changes nothing and returns nil
// when usedOnSameHost is true.
func RemovePublicKey(ctx context.Context, exec Executor, server *models.Server, publicKeyBody string, usedOnSameHost bool) error {
	if err := assertCanRunOn(server); err != nil {
		return err
	}
	if usedOnSameHost {
		return nil
	}

	return runLocked(ctx, exec, []string{
		`f="$HOME/.ssh/authorized_keys"`,
		`if [ ! -f "$f" ]; then exit 0; fi`,
		`tmp=$(mktemp "$f.cpk-XXXXXX")`,
		// Preserve the existing owner and mode before replacing the file atomically.
		`cp -p "$f" "$tmp"`,
		`rc=0`,
		`grep -vF -- ` + quote(publicKeyBody) + ` "$f" > "$tmp" || rc=$?`,
		`if [ "$rc" -gt 1 ]; then exit 1; fi`,
		`mv -f "$tmp" "$f"`,
	})
}

// Fingerprint returns the SHA-256 fingerprint in the format of
// PrivateKey::$fingerprint, or "" when the key cannot be read.
func Fingerprint(publicKeyBody string) string {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKeyBody))
	if err != nil {
		return ""
	}

	return strings.TrimPrefix(ssh.FingerprintSHA256(key), "SHA256:")
}

// rotatedLinesCommands writes to output the lines that Add writes: the new key
// with the options of each line of the old key. notFound runs when the file has
// no line with the old key.
func rotatedLinesCommands(authorizedKeysLine, oldPublicKeyBody, output, notFound string) []string {
	line := quote(authorizedKeysLine)
	oldBody := quote(oldPublicKeyBody)

	return []string{
		"old=" + oldBody,
		`type=${old%% *}; key=${old#* }`,
		`awk -v type="$type" -v key="$key" -v replacement=` + line + ` ` + quote(authorizedKeysAwk) + ` "$f" > ` + output + ` || ` + notFound,
	}
}

// authorizedKeysAwk tokenizes a line outside quoted options, so an option is
// never interpreted as a shell command.
const authorizedKeysAwk = `function token(    start,c,quoted,escaped) {
    while (substr($0,pos,1) ~ /[ \t]/ && pos <= length($0)) pos++
    start=pos; quoted=0; escaped=0
    while (pos <= length($0)) {
        c=substr($0,pos,1)
        if (escaped) escaped=0
        else if (c == "\\" && quoted) escaped=1
        else if (c == "\"") quoted=!quoted
        else if (!quoted && c ~ /[ \t]/) break
        pos++
    }
    return substr($0,start,pos-start)
}
{
    pos=1
    first=token()
    if (first == "" || substr(first,1,1) == "#") next
    prefix=""
    if (first != type) { prefix=first " "; first=token() }
    data=token()
    if (first == type && data == key) { print prefix replacement; found=1 }
}
END { if (!found) exit 1 }`

// runLocked runs the commands while holding a lock in the SSH home, so edits
// of different server records of one host never overlap.
func runLocked(ctx context.Context, exec Executor, commands []string) error {
	lines := []string{
		`if [ ! -d "$HOME/.ssh" ]; then mkdir -p "$HOME/.ssh" && chmod 700 "$HOME/.ssh"; fi`,
		`lock="$HOME/.ssh/.coolify-authorized-keys.lock"`,
		// A lock older than 10 minutes is left from an edit that crashed.
		`stale() { [ -n "$(find "$1" -maxdepth 0 -mmin +10 2>/dev/null)" ]; }`,
		// Clear a stale lock only while holding the second lock, and check its
		// age again there.
		`if stale "$lock.break"; then rm -f "$lock.break"; fi`,
		`if stale "$lock" && (set -C; : > "$lock.break") 2>/dev/null; then`,
		`if stale "$lock"; then rm -rf "$lock"; fi`,
		`rm -f "$lock.break"`,
		`fi`,
		`attempt=0`,
		`free=0`,
		`until err=$( (set -C; : > "$lock") 2>&1 ); do`,
		// Without a lock file, no edit holds the lock: it was released just now,
		// or ~/.ssh is not writable.
		`if [ ! -e "$lock" ]; then`,
		`free=$((free + 1))`,
		`if [ "$free" -ge 3 ]; then echo "Cannot create the lock file in ~/.ssh of the SSH user: $err" >&2; exit 1; fi`,
		`continue`,
		`fi`,
		`attempt=$((attempt + 1))`,
		`if [ "$attempt" -ge 30 ]; then echo "Another authorized_keys edit is running; try again later." >&2; exit 1; fi`,
		`sleep 1`,
		`done`,
		`tmp=""`,
		`trap '[ -z "$tmp" ] || rm -f "$tmp" "$tmp.lines"; rm -f "$lock"' EXIT`,
		`trap 'exit 1' HUP INT TERM`,
	}
	lines = append(lines, commands...)

	_, err := exec.Execute(ctx, lines, ExecOptions{NoSudo: true})

	return err
}

func assertCanRunOn(server *models.Server) error {
	if !CanRunOn(server) {
		return errors.New("Coolify does not run commands on this server.")
	}

	return nil
}
