package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	laravel "go.laravel.com"

	"app/internal/audit"
	"app/models"
)

// UserAllowSsoLink lets the next SSO sign-in link an account that an
// invitation created, and removes the credentials of the invited account.
type UserAllowSsoLink struct {
	Force bool
}

func (*UserAllowSsoLink) Name() string { return "user:allow-sso-link" }

func (*UserAllowSsoLink) Description() string {
	return "Let the next SSO sign-in link an account that an invitation created, and remove its password, passkeys, two-factor authentication, sessions, and API tokens"
}

func (*UserAllowSsoLink) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "email", Description: "The email address of the account", Required: true}}
}

func (c *UserAllowSsoLink) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.Force, "force", false, "Do not ask for confirmation")
}

func (c *UserAllowSsoLink) Run(ctx context.Context, con *console.Console) error {
	if len(con.Args) < 1 {
		return console.Usagef("the argument `email` is required")
	}

	email := strings.ToLower(strings.TrimSpace(con.Args[0]))
	user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			con.Error("No account has this email address.")

			return console.Exit(1)
		}

		return fmt.Errorf("load user %q: %w", email, err)
	}

	if !user.CreatedByInvitation {
		con.Error("An invitation did not create this account, or SSO can link it already.")

		return console.Exit(1)
	}

	con.Warnf("This removes the password, passkeys, two-factor authentication, sessions, and API tokens of %s.", user.Email)
	con.Warn("Do this only when you know that the owner of this email address asks for it.")

	if !c.Force {
		confirmed, err := con.Confirm(ctx, "Continue?", false)
		if err != nil {
			return err
		}
		if !confirmed {
			return console.Exit(1)
		}
	}

	if _, err := db.Table("passkeys").WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("delete the passkeys of user %d: %w", user.ID, err)
	}

	values := db.Values{
		"password":                  nil,
		"remember_token":            str.Random(60),
		"force_password_reset":      false,
		"two_factor_secret":         nil,
		"two_factor_recovery_codes": nil,
		"two_factor_confirmed_at":   nil,
		"created_by_invitation":     false,
	}
	if _, err := db.Table("users").WhereEq("id", user.ID).Update(ctx, values); err != nil {
		return fmt.Errorf("clear the credentials of user %d: %w", user.ID, err)
	}

	if _, err := db.Table("sessions").WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("delete the sessions of user %d: %w", user.ID, err)
	}

	if _, err := j05RevokeUserTokens(ctx, user.ID, "sso_link_allowed"); err != nil {
		return err
	}

	audit.Log(ctx, "cli.user.sso_link_allowed", map[string]any{
		"resource":          "user",
		"target_user_id":    user.ID,
		"target_user_email": user.Email,
	}, models.AuditLevelInfo)

	con.Infof("The next SSO sign-in of %s links this account.", user.Email)

	return nil
}

// j05RevokedToken is one API token that a command deletes.
type j05RevokedToken struct {
	ID           int64  `db:"id"`
	Name         string `db:"name"`
	TeamID       string `db:"team_id"`
	TokenOwnerID int64  `db:"tokenable_id"`
}

// j05RevokeUserTokens deletes every API token of a user and records why, as
// RevokeUserTeamTokens::forUser does.
func j05RevokeUserTokens(ctx context.Context, userID int64, reason string) (int64, error) {
	tokens, err := db.Table("personal_access_tokens").
		Select("id", "name", "team_id", "tokenable_id").
		WhereEq("tokenable_type", models.UserMorphName).
		WhereEq("tokenable_id", userID).
		Get[j05RevokedToken](ctx)
	if err != nil {
		return 0, fmt.Errorf("load the API tokens of user %d: %w", userID, err)
	}
	if len(tokens) == 0 {
		return 0, nil
	}

	ids := make([]int64, len(tokens))
	for i, token := range tokens {
		ids[i] = token.ID
	}

	deleted, err := db.Table("personal_access_tokens").WhereIn("id", ids).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete the API tokens of user %d: %w", userID, err)
	}

	for _, token := range tokens {
		attrs := map[string]any{
			"team_id":        nil,
			"api_token_name": token.Name,
			"token_owner_id": token.TokenOwnerID,
			"reason":         reason,
		}
		if teamID, err := strconv.ParseInt(token.TeamID, 10, 64); err == nil {
			attrs["team_id"] = teamID
		}

		audit.Log(ctx, "system.api_token.revoked", attrs, models.AuditLevelInfo)
	}

	return deleted, nil
}

// j05RevokeTeamTokens deletes the API tokens of a user in one team.
func j05RevokeTeamTokens(ctx context.Context, userID, teamID int64) (int64, error) {
	tokens, err := db.Table("personal_access_tokens").
		Select("id", "name", "team_id", "tokenable_id").
		WhereEq("tokenable_type", models.UserMorphName).
		WhereEq("tokenable_id", userID).
		WhereEq("team_id", strconv.FormatInt(teamID, 10)).
		Get[j05RevokedToken](ctx)
	if err != nil {
		return 0, fmt.Errorf("load the API tokens of user %d in team %d: %w", userID, teamID, err)
	}
	if len(tokens) == 0 {
		return 0, nil
	}

	ids := make([]int64, len(tokens))
	for i, token := range tokens {
		ids[i] = token.ID
	}

	deleted, err := db.Table("personal_access_tokens").WhereIn("id", ids).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete the API tokens of user %d in team %d: %w", userID, teamID, err)
	}

	for _, token := range tokens {
		audit.Log(ctx, "system.api_token.revoked", map[string]any{
			"team_id":        teamID,
			"api_token_name": token.Name,
			"token_owner_id": token.TokenOwnerID,
			"reason":         "user_deleted",
		}, models.AuditLevelInfo)
	}

	return deleted, nil
}

// j05RevokeAllTeamTokens deletes every API token of a team, whoever owns it.
func j05RevokeAllTeamTokens(ctx context.Context, teamID int64) (int64, error) {
	team := strconv.FormatInt(teamID, 10)

	tokens, err := db.Table("personal_access_tokens").
		Select("id", "name", "team_id", "tokenable_id").
		WhereEq("team_id", team).
		Get[j05RevokedToken](ctx)
	if err != nil {
		return 0, fmt.Errorf("load the API tokens of team %d: %w", teamID, err)
	}
	if len(tokens) == 0 {
		return 0, nil
	}

	ids := make([]int64, len(tokens))
	for i, token := range tokens {
		ids[i] = token.ID
	}

	deleted, err := db.Table("personal_access_tokens").WhereIn("id", ids).Delete(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete the API tokens of team %d: %w", teamID, err)
	}

	for _, token := range tokens {
		audit.Log(ctx, "system.api_token.revoked", map[string]any{
			"team_id":        teamID,
			"api_token_name": token.Name,
			"token_owner_id": token.TokenOwnerID,
			"reason":         "team_deleted",
		}, models.AuditLevelInfo)
	}

	return deleted, nil
}
