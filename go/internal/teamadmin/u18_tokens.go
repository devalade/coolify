// Package teamadmin holds the team and member operations of the team pages:
// revoking API tokens when access changes, deleting a team, and deleting a
// user the way the PHP model hooks do.
package teamadmin

import (
	"context"
	"fmt"
	"strconv"

	"go.laravel.com/db"

	"app/internal/audit"
	"app/models"
)

type u18RevokedToken struct {
	ID         int64  `db:"id"`
	Name       string `db:"name"`
	TeamID     string `db:"team_id"`
	TokenOwner int64  `db:"tokenable_id"`
}

// U18RevokeUserTeamTokens deletes the API tokens of a user in one team and
// records an audit event for each, as RevokeUserTeamTokens::forUserTeam does.
func U18RevokeUserTeamTokens(ctx context.Context, userID, teamID int64, reason string) (int64, error) {
	return u18Revoke(ctx, reason, func(q *db.Query) *db.Query {
		return q.WhereEq("tokenable_id", userID).WhereEq("team_id", strconv.FormatInt(teamID, 10))
	})
}

// U18RevokeUserTokens deletes every API token of a user, as
// RevokeUserTeamTokens::forUser does.
func U18RevokeUserTokens(ctx context.Context, userID int64, reason string) (int64, error) {
	return u18Revoke(ctx, reason, func(q *db.Query) *db.Query {
		return q.WhereEq("tokenable_id", userID)
	})
}

// U18RevokeTeamTokens deletes every API token of a team, as
// RevokeUserTeamTokens::forTeam does.
func U18RevokeTeamTokens(ctx context.Context, teamID int64, reason string) (int64, error) {
	return u18Revoke(ctx, reason, func(q *db.Query) *db.Query {
		return q.WhereEq("team_id", strconv.FormatInt(teamID, 10))
	})
}

func u18Revoke(ctx context.Context, reason string, scope func(*db.Query) *db.Query) (int64, error) {
	tokens, err := scope(db.Table("personal_access_tokens").
		Select("id", "name", "team_id", "tokenable_id").
		WhereEq("tokenable_type", models.UserMorphName)).
		Get[u18RevokedToken](ctx)
	if err != nil {
		return 0, fmt.Errorf("load the API tokens to revoke: %w", err)
	}
	if len(tokens) == 0 {
		return 0, nil
	}

	ids := make([]int64, len(tokens))
	for index, token := range tokens {
		ids[index] = token.ID
	}
	deleted, err := db.Table("personal_access_tokens").WhereIn("id", ids).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete the API tokens: %w", err)
	}

	for _, token := range tokens {
		attrs := map[string]any{
			"api_token_name": token.Name,
			"token_owner_id": token.TokenOwner,
			"reason":         reason,
		}
		if teamID, err := strconv.ParseInt(token.TeamID, 10, 64); err == nil {
			attrs["team_id"] = teamID
		}
		audit.Log(ctx, "system.api_token.revoked", attrs, models.AuditLevelInfo)
	}

	return deleted, nil
}
