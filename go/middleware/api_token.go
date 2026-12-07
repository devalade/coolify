package middleware

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

type apiTokenKey struct{}

// CurrentAPIToken returns the personal access token that APIAuthenticate
// accepted, or nil on a route that authenticates a session instead.
func CurrentAPIToken(ctx context.Context) *models.PersonalAccessToken {
	token, _ := ctx.Value(apiTokenKey{}).(*models.PersonalAccessToken)

	return token
}

// APIAuthenticate authenticates a request by the personal access token in its
// Authorization header, the way Sanctum does. The database stores only the
// SHA-256 hash of the secret, a paused or expired token does not authenticate,
// and a valid request records when the token was last used.
type APIAuthenticate struct{}

// Handle rejects every request without a valid token with 401 Unauthenticated.
func (APIAuthenticate) Handle(r *web.Request, next web.Next) *web.Response {
	user, token, err := authenticateToken(r)
	if err != nil {
		return web.Fail(err)
	}

	ctx := auth.WithUser(r.Context(), user)
	ctx = context.WithValue(ctx, apiTokenKey{}, token)

	return next(r.WithContext(ctx))
}

func authenticateToken(r *web.Request) (*models.User, *models.PersonalAccessToken, error) {
	raw := r.BearerToken()
	if !wellFormedToken(raw) {
		return nil, nil, auth.ErrUnauthenticated
	}

	token, err := models.FindPersonalAccessToken(r.Context(), raw)
	if db.IsNotFound(err) {
		return nil, nil, auth.ErrUnauthenticated
	}
	if err != nil {
		return nil, nil, fmt.Errorf("find API token: %w", err)
	}

	now := date.Now(r.Context())
	if token.TokenableType != models.UserMorphName || token.IsPaused() || token.IsExpired(now) {
		return nil, nil, auth.ErrUnauthenticated
	}

	user, err := model.Find[models.User](r.Context(), token.TokenableID)
	if db.IsNotFound(err) {
		return nil, nil, auth.ErrUnauthenticated
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load the owner of API token %d: %w", token.ID, err)
	}

	if err := model.Update(r.Context(), token, db.Values{"last_used_at": now}); err != nil {
		return nil, nil, fmt.Errorf("record the last use of API token %d: %w", token.ID, err)
	}

	return &user, token, nil
}

// wellFormedToken reports whether raw has a shape Sanctum accepts: a bare
// secret, or "id|secret" with a numeric id and a non-empty secret. It keeps a
// malformed id out of the lookup, where it would be a cast error instead of a
// 401.
func wellFormedToken(raw string) bool {
	if raw == "" {
		return false
	}

	id, secret, found := strings.Cut(raw, "|")
	if !found {
		return true
	}

	return secret != "" && isDigits(id)
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}
