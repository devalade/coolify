// Package phpsession keeps Laravel Go's sessions in the table the Laravel PHP
// application already uses.
//
// A PHP session row holds base64(PHP-encrypted(PHP-serialized attributes)) and
// last_activity as Unix seconds. Go stores JSON payloads and timestamps, so the
// stock database store writes rows PHP cannot read. This store is the adapter:
// the Go session keeps its shape, and every read and write crosses the PHP
// format, so either application picks up a session the other one started.
//
// Register it for the database driver:
//
//	Options{
//		SessionStores: map[string]session.Store{"database": phpsession.New()},
//	}
//
// The auth key translation is part of the adapter. A PHP login keeps the user
// ID under login_web_<sha1>, and the Go guard keeps it under _auth.web.id with
// a signed password fingerprint. Go writes both keys and reads either, and
// finds the fingerprint for a PHP login from the user's password hash, so a
// visitor who signs in on one stack stays signed in on the other.
package phpsession

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/session"

	"app/internal/phpcrypt"
)

// usersTable is where the fingerprint lookup reads the password hash. It is the
// table the PHP User model uses.
const usersTable = "users"

// Store reads and writes the PHP sessions table.
type Store struct{}

// New returns a store for the PHP sessions table. The table name, the session
// lifetime, and whether payloads are encrypted come from the application's
// session configuration for each request; rows use the default database
// connection, as Coolify leaves SESSION_CONNECTION unset.
func New() *Store {
	return &Store{}
}

// Read returns the session payload for id, or nil when there is no session or
// it has been idle longer than the lifetime. The PHP row is decoded into the
// JSON document Laravel Go's session expects, encrypted when the application
// encrypts its payloads.
func (s *Store) Read(ctx context.Context, id string) ([]byte, error) {
	table, err := tableName(ctx)
	if err != nil {
		return nil, err
	}

	row, err := connection(ctx).SelectOne[sessionRow](ctx,
		"select payload, last_activity from "+table+" where id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read session %s: %w", id, err)
	}

	if row.LastActivity < date.Now(ctx).Add(-config.From(ctx).Session.Lifetime).Unix() {
		return nil, nil
	}

	encoded, err := s.decode(ctx, row.Payload)
	if err != nil {
		// The PHP store starts an empty session for a payload it cannot
		// decrypt, so one row this version cannot read does not fail the
		// request. The next save writes the row in the format both read.
		return nil, nil
	}

	payload, err := json.Marshal(encoded)
	if err != nil {
		return nil, fmt.Errorf("encode session %s: %w", id, err)
	}
	if !config.From(ctx).Session.Encrypt {
		return payload, nil
	}

	encrypter, err := crypt.From(ctx)
	if err != nil {
		return nil, err
	}

	return []byte(encrypter.EncryptString(string(payload))), nil
}

// Write stores payload for id in the PHP format and records the request's IP
// address, user agent, and signed-in user. When write.Existing is true, the row
// is updated only if it still exists, like the PHP handler, so a logout that
// ran beside this request is not undone.
func (s *Store) Write(ctx context.Context, id string, payload []byte, write session.Write) error {
	table, err := tableName(ctx)
	if err != nil {
		return err
	}

	encoded, err := decodeGoPayload(ctx, string(payload))
	if err != nil {
		return fmt.Errorf("write session %s: %w", id, err)
	}
	if err := s.keepFingerprint(ctx, encoded); err != nil {
		return fmt.Errorf("write session %s: %w", id, err)
	}

	stored, err := s.encode(ctx, encoded)
	if err != nil {
		return fmt.Errorf("write session %s: %w", id, err)
	}

	values := []any{stored, date.Now(ctx).Unix(), nullable(write.IP), nullable(write.UserAgent), userID(write.UserID)}
	conn := connection(ctx)
	if write.Existing {
		_, err = conn.Exec(ctx, "update "+table+" set payload = ?, last_activity = ?, ip_address = ?, user_agent = ?, user_id = ? where id = ?",
			append(values, id)...)

		return wrapWrite(err, id)
	}

	_, err = conn.Exec(ctx, "insert into "+table+" (payload, last_activity, ip_address, user_agent, user_id, id) values (?, ?, ?, ?, ?, ?) on conflict (id) do update set payload = excluded.payload, last_activity = excluded.last_activity, ip_address = excluded.ip_address, user_agent = excluded.user_agent, user_id = excluded.user_id",
		append(values, id)...)

	return wrapWrite(err, id)
}

// Destroy deletes the session row for id.
func (s *Store) Destroy(ctx context.Context, id string) error {
	table, err := tableName(ctx)
	if err != nil {
		return err
	}

	_, err = connection(ctx).Exec(ctx, "delete from "+table+" where id = ?", id)

	return wrapWrite(err, id)
}

// DestroyOthers deletes every session of userID except the one with ID except,
// so a password change ends the other sessions.
func (s *Store) DestroyOthers(ctx context.Context, userID, except string) error {
	table, err := tableName(ctx)
	if err != nil {
		return err
	}

	id, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		return fmt.Errorf("destroy the sessions of user %q: %w", userID, err)
	}

	_, err = connection(ctx).Exec(ctx, "delete from "+table+" where user_id = ? and id <> ?", id, except)

	return err
}

// CollectGarbage deletes sessions idle longer than the session lifetime.
func (s *Store) CollectGarbage(ctx context.Context) error {
	table, err := tableName(ctx)
	if err != nil {
		return err
	}

	_, err = connection(ctx).Exec(ctx, "delete from "+table+" where last_activity <= ?", date.Now(ctx).Add(-config.From(ctx).Session.Lifetime).Unix())

	return err
}

type sessionRow struct {
	Payload      string
	LastActivity int64
}

// decode turns a stored PHP payload into the Go session document. It accepts
// payloads the Go framework wrote before this adapter existed, so a deployment
// can switch stores without signing everyone out.
func (s *Store) decode(ctx context.Context, stored string) (*encodedSession, error) {
	attributes, err := s.decodePHP(ctx, stored)
	if err == nil {
		encoded, needsFingerprint := sessionFromPHP(attributes)
		if needsFingerprint {
			id, _ := getPath(encoded.Data, session.UserIDKey)
			if fingerprint := s.fingerprint(ctx, text(id)); fingerprint != "" {
				setPath(encoded.Data, fingerprintKey, fingerprint)
			}
		}

		return encoded, nil
	}

	encoded, goErr := decodeGoPayload(ctx, stored)
	if goErr != nil {
		return nil, fmt.Errorf("decode the PHP session (%v) or the Go session (%w)", err, goErr)
	}

	return encoded, nil
}

// decodePHP reads base64(PHP-encrypt(PHP-serialize(attributes))).
func (s *Store) decodePHP(ctx context.Context, stored string) (map[string]any, error) {
	encrypter, err := s.phpEncrypter(ctx)
	if err != nil {
		return nil, err
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(stored))
	if err != nil {
		return nil, fmt.Errorf("decode base64: %w", err)
	}

	plaintext, err := encrypter.DecryptString(string(raw))
	if err != nil {
		return nil, err
	}

	value, err := decodePHP(plaintext)
	if err != nil {
		return nil, err
	}

	// PHP's EncryptedStore encrypts serialize($attributes), so the decrypted
	// value is a serialized string. A caller that used encryptString leaves the
	// array itself.
	if serialized, ok := value.(string); ok {
		value, err = decodePHP(serialized)
		if err != nil {
			return nil, err
		}
	}

	attributes, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: the session is a %T, not an array", ErrSerialize, value)
	}

	return attributes, nil
}

// encode writes the PHP row: base64(PHP-encrypt(PHP-serialize(attributes))).
func (s *Store) encode(ctx context.Context, encoded *encodedSession) (string, error) {
	encrypter, err := s.phpEncrypter(ctx)
	if err != nil {
		return "", err
	}

	serialized, err := encodePHP(encoded.phpAttributes())
	if err != nil {
		return "", err
	}
	// The PHP EncryptedStore encrypts serialize($data), which serializes the
	// session string once more.
	wrapped, err := encodePHP(serialized)
	if err != nil {
		return "", err
	}

	ciphertext, err := encrypter.EncryptString(wrapped)
	if err != nil {
		return "", err
	}

	return base64.StdEncoding.EncodeToString([]byte(ciphertext)), nil
}

// decodeGoPayload reads the JSON a session middleware hands the store, either
// plain or encrypted with the application's key.
func decodeGoPayload(ctx context.Context, payload string) (*encodedSession, error) {
	plain := []byte(payload)
	if !json.Valid(plain) {
		encrypter, err := crypt.From(ctx)
		if err != nil {
			return nil, err
		}
		decoded, err := encrypter.DecryptString(payload)
		if err != nil {
			return nil, err
		}
		plain = []byte(decoded)
	}

	return parseSession(plain)
}

func parseSession(payload []byte) (*encodedSession, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	var encoded encodedSession
	if err := decoder.Decode(&encoded); err != nil {
		return nil, fmt.Errorf("decode the session JSON: %w", err)
	}
	if encoded.Data == nil {
		encoded.Data = map[string]any{}
	}

	return &encoded, nil
}

// keepFingerprint signs the password hash for a session that carries a user ID
// without a fingerprint, such as one a Go login wrote after reading the ID from
// the request.
func (s *Store) keepFingerprint(ctx context.Context, encoded *encodedSession) error {
	id, signedIn := getPath(encoded.Data, session.UserIDKey)
	if !signedIn {
		return nil
	}
	if _, fingerprinted := getPath(encoded.Data, fingerprintKey); fingerprinted {
		return nil
	}

	fingerprint, err := s.fingerprintFor(ctx, text(id))
	if err != nil {
		return err
	}
	if fingerprint != "" {
		setPath(encoded.Data, fingerprintKey, fingerprint)
	}

	return nil
}

// fingerprint returns the signed password hash of a user, or "" when the user
// has no password or no longer exists. A session without it fails the Go
// guard's check, so the visitor signs in again instead of staying signed in
// with a stale password.
func (s *Store) fingerprint(ctx context.Context, id string) string {
	fingerprint, err := s.fingerprintFor(ctx, id)
	if err != nil {
		return ""
	}

	return fingerprint
}

func (s *Store) fingerprintFor(ctx context.Context, id string) (string, error) {
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", nil
	}

	password, err := connection(ctx).SelectOne[string](ctx,
		"select coalesce(password, '') from "+usersTable+" where id = ?", userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the password of user %d: %w", userID, err)
	}

	return sign(ctx, password)
}

// sign writes the password fingerprint the Go guard stores: the hex
// HMAC-SHA256 of the hash under the current application key.
func sign(ctx context.Context, password string) (string, error) {
	key, err := phpcrypt.ParseKey(config.From(ctx).App.Key)
	if err != nil {
		return "", err
	}

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(password))

	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Store) phpEncrypter(ctx context.Context) (*phpcrypt.Encrypter, error) {
	app := config.From(ctx).App

	return phpcrypt.New(app.Key, app.PreviousKeys, app.Cipher.String())
}

// connection returns the writer of the default database, so a write is visible
// to the next request even when reads go to a replica. Coolify leaves
// SESSION_CONNECTION unset, so the PHP application reads the same database.
func connection(ctx context.Context) *db.DB {
	return db.From(ctx).Writer()
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// tableName returns the configured session table, refusing a name that could
// carry SQL into one of the store's statements.
func tableName(ctx context.Context) (string, error) {
	table := config.From(ctx).Session.Table
	if !identifier.MatchString(table) {
		return "", fmt.Errorf("the session table %q is not a plain table name", table)
	}

	return table, nil
}

func nullable(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func userID(value string) any {
	if id, err := strconv.ParseInt(value, 10, 64); err == nil {
		return id
	}

	return nil
}

func wrapWrite(err error, id string) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("write session %s: %w", id, err)
}
