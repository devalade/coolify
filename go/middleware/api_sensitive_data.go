package middleware

import (
	"context"

	"go.laravel.com/web"

	"app/models"
)

type sensitiveDataKey struct{}

// SensitiveFlags tell a handler whether the request may read secrets. Server
// secrets are team-level, so a token limited to some projects, environments,
// or resources may read the secrets of those resources but not of a server.
type SensitiveFlags struct {
	// CanReadSensitive is true for a root or read:sensitive token of an admin
	// or owner of the token team.
	CanReadSensitive bool `json:"can_read_sensitive"`
	// HasReadSensitiveAbility is true for a root or read:sensitive token,
	// whatever the role of its owner.
	HasReadSensitiveAbility bool `json:"has_read_sensitive_ability"`
	// CanReadServerSensitive adds that the token covers the whole team.
	CanReadServerSensitive bool `json:"can_read_server_sensitive"`
}

// SensitiveFlagsFrom returns the flags APISensitiveData recorded, and false on
// a route without that middleware.
func SensitiveFlagsFrom(ctx context.Context) (SensitiveFlags, bool) {
	flags, ok := ctx.Value(sensitiveDataKey{}).(SensitiveFlags)

	return flags, ok
}

// APISensitiveData records what the request may read, so handlers mask
// secrets without repeating the token and role checks.
type APISensitiveData struct{}

// Handle puts the flags in the request context and always lets the request
// through; the handler decides what to hide.
func (APISensitiveData) Handle(r *web.Request, next web.Next) *web.Response {
	flags, err := sensitiveFlagsOf(r)
	if err != nil {
		return web.Fail(err)
	}

	return next(r.WithContext(context.WithValue(r.Context(), sensitiveDataKey{}, flags)))
}

func sensitiveFlagsOf(r *web.Request) (SensitiveFlags, error) {
	user := models.CurrentUser(r.Context())
	token := CurrentAPIToken(r.Context())
	if user == nil || token == nil {
		return SensitiveFlags{}, nil
	}

	hasAbility := token.Can("root") || token.Can("read:sensitive")
	teamID, ok := tokenTeamID(token)
	if !ok {
		return SensitiveFlags{HasReadSensitiveAbility: hasAbility}, nil
	}

	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return SensitiveFlags{}, err
	}

	flags := SensitiveFlags{
		CanReadSensitive:        hasAbility && admin,
		HasReadSensitiveAbility: hasAbility,
	}
	if !flags.CanReadSensitive {
		return flags, nil
	}

	covers, err := coversWholeTeam(r.Context(), user, token, teamID)
	if err != nil {
		return SensitiveFlags{}, err
	}
	flags.CanReadServerSensitive = covers

	return flags, nil
}
