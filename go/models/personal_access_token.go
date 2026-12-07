package models

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// UserMorphName is the tokenable_type Coolify stores for a user's API token.
const UserMorphName = `App\Models\User`

// TokenScope is one access grant stored in personal_access_tokens.scopes.
type TokenScope struct {
	Scope string `json:"scope"`
	UUID  string `json:"uuid"`
}

// PersonalAccessToken is a Sanctum API token. Only the SHA-256 hash of the
// secret is stored; the plain token is shown once, when it is created.
type PersonalAccessToken struct {
	ID                              int64                  `json:"id"`
	TokenableType                   string                 `json:"tokenable_type"`
	TokenableID                     int64                  `json:"tokenable_id"`
	Name                            string                 `json:"name"`
	Token                           string                 `json:"-"`
	TeamID                          string                 `json:"team_id"`
	Abilities                       *db.JSON[[]string]     `json:"abilities"`
	LastUsedAt                      *time.Time             `json:"last_used_at"`
	ExpiresAt                       *time.Time             `json:"expires_at"`
	CreatedAt                       *time.Time             `json:"created_at"`
	UpdatedAt                       *time.Time             `json:"updated_at"`
	APITokenExpirationWarningSentAt *time.Time             `json:"api_token_expiration_warning_sent_at"`
	Scopes                          *db.JSON[[]TokenScope] `json:"scopes"`
	PausedAt                        *time.Time             `json:"paused_at"`
}

// ForUsers keeps the token rows that belong to users, so a user's Tokens
// relationship never picks up a token of another tokenable type with the same
// id.
func (PersonalAccessToken) ForUsers(q *model.Builder[PersonalAccessToken]) *model.Builder[PersonalAccessToken] {
	return q.WhereEq("tokenable_type", UserMorphName)
}

// FindPersonalAccessToken returns the token whose plain secret is token,
// accepting either the "id|secret" form or the bare secret. It returns a
// *db.NotFoundError when no token matches.
func FindPersonalAccessToken(ctx context.Context, token string) (*PersonalAccessToken, error) {
	if id, secret, found := strings.Cut(token, "|"); found {
		stored, err := model.Find[PersonalAccessToken](ctx, id)
		if err != nil {
			return nil, err
		}
		if subtle.ConstantTimeCompare([]byte(stored.Token), []byte(HashToken(secret))) != 1 {
			return nil, &db.NotFoundError{Table: "personal_access_tokens"}
		}

		return &stored, nil
	}

	stored, err := model.Query[PersonalAccessToken]().WhereEq("token", HashToken(token)).First(ctx)
	if err != nil {
		return nil, err
	}

	return &stored, nil
}

// IsPaused reports whether the token is kept but does not authenticate.
func (t *PersonalAccessToken) IsPaused() bool {
	return t.PausedAt != nil
}

// IsExpired reports whether the token has passed its expiry time.
func (t *PersonalAccessToken) IsExpired(now time.Time) bool {
	return t.ExpiresAt != nil && now.After(*t.ExpiresAt)
}

// Can reports whether the token grants ability.
func (t *PersonalAccessToken) Can(ability string) bool {
	if t.Abilities == nil {
		return false
	}
	for _, granted := range t.Abilities.V {
		if granted == "*" || granted == ability {
			return true
		}
	}

	return false
}

// Cant reports whether the token does not grant ability.
func (t *PersonalAccessToken) Cant(ability string) bool {
	return !t.Can(ability)
}

// Roll replaces the secret, keeping the abilities, scopes and expiry, and
// returns the new plain token. The previous secret stops working at once.
func (t *PersonalAccessToken) Roll(ctx context.Context) (string, error) {
	secret := GenerateTokenSecret()
	if err := model.Update(ctx, t, db.Values{"token": HashToken(secret), "last_used_at": nil}); err != nil {
		return "", err
	}

	return fmt.Sprintf("%d|%s", t.ID, secret), nil
}

// GenerateTokenSecret returns a new plain API token: 40 random alphanumeric
// characters followed by their CRC-32 checksum, like Sanctum's token secret.
func GenerateTokenSecret() string {
	entropy := str.Random(40)

	return fmt.Sprintf("%s%08x", entropy, crc32.ChecksumIEEE([]byte(entropy)))
}

// HashToken returns the value stored in personal_access_tokens.token.
func HashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}
