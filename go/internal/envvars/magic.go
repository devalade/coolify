package envvars

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// GeneratedCommands are the magic commands whose value Coolify generates. The
// commands of GeneratedMagicVariableCommands in models/environment_variable.go
// must stay the same set.
var GeneratedCommands = []string{
	"PASSWORD", "PASSWORD_64", "PASSWORDWITHSYMBOLS", "PASSWORDWITHSYMBOLS_64",
	"BASE64", "BASE64_32", "BASE64_64", "BASE64_128",
	"REALBASE64", "REALBASE64_32", "REALBASE64_64", "REALBASE64_128",
	"HEX_32", "HEX_64", "HEX_128",
	"USER", "LOWERCASEUSER", "SUPABASEANON", "SUPABASESERVICE",
}

// Magic is the meaning of a SERVICE_<COMMAND>_<SERVICE>[_<PORT>] key, as
// parseEnvVariable() reads it.
type Magic struct {
	Key string
	// Command is empty when the key has no magic command, for example a key with
	// four underscores or a key that does not start with SERVICE.
	Command string
	// Service is the compose service of a SERVICE_URL_/SERVICE_FQDN_ key. PHP
	// only reads it for two or three underscores, so SERVICE_FQDN_MY_APP reads
	// "MY" and not "MY_APP".
	Service string
	// Port is the last segment of a SERVICE_URL_/SERVICE_FQDN_ key with three
	// underscores, when it is an integer.
	Port *string
}

// ParseMagic is parseEnvVariable().
func ParseMagic(key string) Magic {
	magic := Magic{Key: key}
	if !strings.HasPrefix(key, "SERVICE") {
		return magic
	}

	rest := after(key, "SERVICE_")
	switch strings.Count(key, "_") {
	case 2:
		magic.Command = beforeLast(rest, "_")
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			magic.Service = afterLast(key, "_")
		}
	case 3:
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			magic.Command = before(rest, "_")
			magic.Service = before(after(rest, "_"), "_")
			if port := afterLast(key, "_"); validInt(port) {
				magic.Port = &port
			}
		} else {
			magic.Command = beforeLast(rest, "_")
		}
	}

	return magic
}

// MagicCommand is parseCommandFromMagicEnvVariable(), which Compose templates
// use to name the command of a key. It reports an empty command when the key
// does not have one.
func MagicCommand(key string) string {
	rest := after(key, "SERVICE_")
	switch strings.Count(key, "_") {
	case 2:
		return beforeLast(rest, "_")
	case 3:
		if strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") {
			return before(rest, "_")
		}

		return beforeLast(rest, "_")
	}

	return ""
}

// Options configures Generate. The zero value uses crypto/rand, the current
// time, and no Supabase signing key.
type Options struct {
	// Rand is the randomness source; tests use a fixed reader.
	Rand io.Reader
	// Now is the clock of the Supabase token.
	Now time.Time
	// SupabaseSigningKey is the value of SERVICE_PASSWORD_JWT, which signs the
	// Supabase tokens. A missing key generates nothing, as in PHP.
	SupabaseSigningKey string
}

// Generate is generateEnvValue(): the value of a magic command. It reports
// false when the command generates nothing, which is the PHP null: an unknown
// command or a Supabase token without its signing key.
func Generate(command string, options Options) (string, bool, error) {
	source := options.Rand
	if source == nil {
		source = rand.Reader
	}
	generator := &generator{source: source}

	switch command {
	case "PASSWORD":
		return generator.prepare(generator.password(32, false))
	case "PASSWORD_64":
		return generator.prepare(generator.password(64, false))
	case "PASSWORDWITHSYMBOLS":
		return generator.prepare(generator.password(32, true))
	case "PASSWORDWITHSYMBOLS_64":
		return generator.prepare(generator.password(64, true))
	case "BASE64", "BASE64_32":
		return generator.prepare(generator.alnum(32))
	case "BASE64_64":
		return generator.prepare(generator.alnum(64))
	case "BASE64_128":
		return generator.prepare(generator.alnum(128))
	case "REALBASE64", "REALBASE64_32":
		return generator.prepare(generator.realBase64(32))
	case "REALBASE64_64":
		return generator.prepare(generator.realBase64(64))
	case "REALBASE64_128":
		return generator.prepare(generator.realBase64(128))
	case "HEX_32":
		return generator.prepare(generator.hexString(16))
	case "HEX_64":
		return generator.prepare(generator.hexString(32))
	case "HEX_128":
		return generator.prepare(generator.hexString(64))
	case "USER":
		return generator.prepare(generator.alnum(16))
	case "LOWERCASEUSER":
		value, err := generator.alnum(16)
		if err != nil {
			return "", false, err
		}

		return strings.ToLower(value), true, nil
	case "SUPABASEANON":
		return supabaseToken("anon", options)
	case "SUPABASESERVICE":
		return supabaseToken("service_role", options)
	}

	return "", false, nil
}

const (
	lowerLetters = "abcdefghijklmnopqrstuvwxyz"
	upperLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digits       = "0123456789"
	// symbols is Laravel's Str::password symbol set.
	symbols = "~!#$%^&*()-_.,<>?/\\{}[]|:;"
	letters = lowerLetters + upperLetters
	alnum   = digits + letters
)

type generator struct {
	source io.Reader
}

// pick returns one unbiased character of the alphabet.
func (g *generator) pick(alphabet string) (byte, error) {
	limit := 256 - 256%len(alphabet)
	buffer := []byte{0}
	for {
		if _, err := io.ReadFull(g.source, buffer); err != nil {
			return 0, fmt.Errorf("read randomness: %w", err)
		}
		if int(buffer[0]) < limit {
			return alphabet[int(buffer[0])%len(alphabet)], nil
		}
	}
}

func (g *generator) fill(alphabet string, length int) ([]byte, error) {
	value := make([]byte, length)
	for index := range value {
		char, err := g.pick(alphabet)
		if err != nil {
			return nil, err
		}
		value[index] = char
	}

	return value, nil
}

// password is Str::password(): one letter of each case, one digit and, with
// symbols, one symbol, filled with the whole set and shuffled. PHP takes one
// letter, which can be either case; forcing both cases keeps the character set
// of every generated password the same between runs.
func (g *generator) password(length int, withSymbols bool) (string, error) {
	value := make([]byte, 0, length)
	for _, alphabet := range []string{lowerLetters, upperLetters, digits} {
		char, err := g.pick(alphabet)
		if err != nil {
			return "", err
		}
		value = append(value, char)
	}
	whole := alnum
	if withSymbols {
		char, err := g.pick(symbols)
		if err != nil {
			return "", err
		}
		value = append(value, char)
		whole += symbols
	}

	fill, err := g.fill(whole, length-len(value))
	if err != nil {
		return "", err
	}
	value = append(value, fill...)

	// Fisher-Yates with the same randomness source.
	for index := len(value) - 1; index > 0; index-- {
		swap, err := g.pickN(index + 1)
		if err != nil {
			return "", err
		}
		value[index], value[swap] = value[swap], value[index]
	}

	return string(value), nil
}

// pickN returns an unbiased integer below n.
func (g *generator) pickN(n int) (int, error) {
	limit := 256 - 256%n
	buffer := []byte{0}
	for {
		if _, err := io.ReadFull(g.source, buffer); err != nil {
			return 0, fmt.Errorf("read randomness: %w", err)
		}
		if int(buffer[0]) < limit {
			return int(buffer[0]) % n, nil
		}
	}
}

func (g *generator) alnum(length int) (string, error) {
	value, err := g.fill(alnum, length)

	return string(value), err
}

func (g *generator) realBase64(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := io.ReadFull(g.source, buffer); err != nil {
		return "", fmt.Errorf("read randomness: %w", err)
	}

	return base64.StdEncoding.EncodeToString(buffer), nil
}

func (g *generator) hexString(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := io.ReadFull(g.source, buffer); err != nil {
		return "", fmt.Errorf("read randomness: %w", err)
	}

	return hex.EncodeToString(buffer), nil
}

func (g *generator) prepare(value string, err error) (string, bool, error) {
	if err != nil {
		return "", false, err
	}

	return value, true, nil
}

// ErrSupabaseSigningKey reports a Supabase token command without a usable
// SERVICE_PASSWORD_JWT. PHP generates nothing for a missing key.
var ErrSupabaseSigningKey = errors.New("a Supabase token needs the SERVICE_PASSWORD_JWT signing key")

// supabaseToken builds the HS256 token of generateEnvValue(): issued by
// supabase, issued at the current minute, valid for 100 years, with the role
// claim.
func supabaseToken(role string, options Options) (string, bool, error) {
	if options.SupabaseSigningKey == "" {
		return "", false, nil
	}
	if len(options.SupabaseSigningKey) < 32 {
		return "", false, fmt.Errorf("%w: it must be at least 32 bytes", ErrSupabaseSigningKey)
	}

	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	issuedAt := now.Truncate(time.Minute)
	expiresAt := issuedAt.AddDate(100, 0, 0)
	signingInput := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"HS256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(
			`{"iss":"supabase","iat":%d,"exp":%d,"role":%q}`, issuedAt.Unix(), expiresAt.Unix(), role,
		)))

	mac := hmac.New(sha256.New, []byte(options.SupabaseSigningKey))
	mac.Write([]byte(signingInput))

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), true, nil
}

// validInt is filter_var($value, FILTER_VALIDATE_INT): a decimal integer with an
// optional sign and no leading zero.
func validInt(value string) bool {
	value = trimPHP(value)
	if value == "" {
		return false
	}
	body := value
	if body[0] == '+' || body[0] == '-' {
		body = body[1:]
	}
	if body == "" || (len(body) > 1 && body[0] == '0') {
		return false
	}
	for index := 0; index < len(body); index++ {
		if body[index] < '0' || body[index] > '9' {
			return false
		}
	}
	if _, err := strconv.ParseInt(value, 10, 64); err != nil {
		return false
	}

	return true
}

// after is Str::after(): the remainder after the first search, or the value
// itself when the search is not there.
func after(value, search string) string {
	if search == "" {
		return value
	}
	if index := strings.Index(value, search); index >= 0 {
		return value[index+len(search):]
	}

	return value
}

// afterLast is Str::afterLast().
func afterLast(value, search string) string {
	if search == "" {
		return value
	}
	if index := strings.LastIndex(value, search); index >= 0 {
		return value[index+len(search):]
	}

	return value
}

// before is Str::before().
func before(value, search string) string {
	if search == "" {
		return value
	}
	if index := strings.Index(value, search); index >= 0 {
		return value[:index]
	}

	return value
}

// beforeLast is Str::beforeLast().
func beforeLast(value, search string) string {
	if search == "" {
		return value
	}
	if index := strings.LastIndex(value, search); index >= 0 {
		return value[:index]
	}

	return value
}
