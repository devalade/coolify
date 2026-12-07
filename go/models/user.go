package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// User is an account. Its teams are rows of team_user, carrying the member's
// role and access grants.
type User struct {
	ID                           int64      `json:"id"`
	Name                         string     `json:"name" db:",default"`
	Email                        string     `json:"email"`
	EmailVerifiedAt              *time.Time `json:"email_verified_at"`
	Password                     *string    `json:"-"`
	RememberToken                *string    `json:"-"`
	CreatedAt                    *time.Time `json:"created_at"`
	UpdatedAt                    *time.Time `json:"updated_at"`
	TwoFactorSecret              *string    `json:"-"`
	TwoFactorRecoveryCodes       *string    `json:"-"`
	TwoFactorConfirmedAt         *time.Time `json:"two_factor_confirmed_at"`
	ForcePasswordReset           bool       `json:"force_password_reset" db:",default"`
	MarketingEmails              bool       `json:"marketing_emails" db:",default"`
	PendingEmail                 *string    `json:"pending_email"`
	EmailChangeCode              *string    `json:"email_change_code"`
	EmailChangeCodeExpiresAt     *time.Time `json:"email_change_code_expires_at"`
	AvatarPath                   *string    `json:"avatar_path"`
	AvatarStorageType            *string    `json:"avatar_storage_type"`
	AvatarS3StorageID            *int64     `json:"avatar_s3_storage_id"`
	CurrentTeamID                *int64     `json:"current_team_id"`
	CreatedBeforeOauthIdentities bool       `json:"-" db:",default"`
	CreatedByInvitation          bool       `json:"-" db:",default"`

	Teams  []UserTeam            `json:"teams,omitzero" model:"belongs_to_many"`
	Tokens []PersonalAccessToken `json:"tokens,omitzero" model:"has_many,foreign_key=tokenable_id,scope=ForUsers"`
}

// CurrentUser returns the authenticated user from ctx, or nil for a guest.
func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}

// UserByEmail returns the user with the given email address, ignoring case the
// way the email column is stored.
func UserByEmail(ctx context.Context, email string) (*User, error) {
	user, err := model.Query[User]().WhereEq("email", strings.ToLower(email)).First(ctx)
	if err != nil {
		return nil, err
	}

	return &user, nil
}

// Creating lowercases the email columns, as the PHP setters do.
func (u *User) Creating(_ context.Context) error {
	u.Email = strings.ToLower(u.Email)
	u.PendingEmail = lowercasePointer(u.PendingEmail)

	return nil
}

// Updating lowercases an email change submitted through db.Values.
func (u *User) Updating(_ context.Context, values db.Values) error {
	if email, ok := values["email"].(string); ok {
		values["email"] = strings.ToLower(email)
	}
	if pending, ok := values["pending_email"].(string); ok {
		values["pending_email"] = strings.ToLower(pending)
	}

	return nil
}

// RoleInTeam returns the user's role in teamID. An empty Role means the user
// is not a member of that team.
func (u *User) RoleInTeam(ctx context.Context, teamID int64) (Role, error) {
	role, err := db.Table("team_user").
		Where("user_id", "=", u.ID).
		Where("team_id", "=", teamID).
		Value[Role](ctx, "role")
	if db.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	return role, nil
}

// IsAdminOfTeam reports whether the user is an admin or owner of teamID.
func (u *User) IsAdminOfTeam(ctx context.Context, teamID int64) (bool, error) {
	role, err := u.RoleInTeam(ctx, teamID)
	if err != nil {
		return false, err
	}

	return role.IsAdmin(), nil
}

// IsInstanceAdmin reports whether the user is an admin or owner of the root
// team, which owns the Coolify instance.
func (u *User) IsInstanceAdmin(ctx context.Context) (bool, error) {
	return u.IsAdminOfTeam(ctx, RootTeamID)
}

// CanAccessSystemResources reports whether the user may read or change rows
// owned by the instance itself (team_id 0).
func (u *User) CanAccessSystemResources(ctx context.Context) (bool, error) {
	return u.IsInstanceAdmin(ctx)
}

// HasPassword reports whether the account has a password, which an account
// created through an OAuth identity may not.
func (u *User) HasPassword() bool {
	return u.Password != nil && *u.Password != ""
}

func lowercasePointer(value *string) *string {
	if value == nil {
		return nil
	}
	lowered := strings.ToLower(*value)

	return &lowered
}
