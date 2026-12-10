package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// TeamInvitation invites an email address into a team. The link holds a
// signed URL, encrypted at rest like the PHP model's encrypted cast.
type TeamInvitation struct {
	ID        int64                   `json:"id"`
	UUID      string                  `json:"uuid"`
	TeamID    int64                   `json:"team_id"`
	Email     string                  `json:"email"`
	Role      string                  `json:"role" db:",default"`
	Link      crypt.Encrypted[string] `json:"-"`
	Via       string                  `json:"via" db:",default"`
	CreatedAt *time.Time              `json:"created_at"`
	UpdatedAt *time.Time              `json:"updated_at"`
	Access    *db.JSON[any]           `json:"access"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// TeamInvitationsByEmail returns every pending invitation for email.
func TeamInvitationsByEmail(ctx context.Context, email string) ([]TeamInvitation, error) {
	return model.Query[TeamInvitation]().WhereEq("email", strings.ToLower(email)).Get(ctx)
}

// Creating gives the invitation its public id and lowercases the email.
func (i *TeamInvitation) Creating(_ context.Context) error {
	if i.UUID == "" {
		i.UUID = newPublicID()
	}
	i.Email = strings.ToLower(i.Email)

	return nil
}

// Updating lowercases an email submitted through db.Values.
func (i *TeamInvitation) Updating(_ context.Context, values db.Values) error {
	if email, ok := values["email"].(string); ok {
		values["email"] = strings.ToLower(email)
	}

	return nil
}

// PlainLink returns the invitation URL the user opens.
func (i *TeamInvitation) PlainLink() string {
	return i.Link.Value
}

// HasExpired is TeamInvitation::hasExpired(). Carbon 3 returns a fractional
// diffInDays, so the invitation expires as soon as it is older than
// expirationDays full days, not at the next whole day.
func (i *TeamInvitation) HasExpired(now time.Time, expirationDays int) bool {
	if i.CreatedAt == nil {
		return false
	}

	return now.Sub(*i.CreatedAt) > time.Duration(expirationDays)*24*time.Hour
}

// Membership returns the team_user columns an accepted invitation writes.
// Access grants apply only to the member role.
func (i *TeamInvitation) Membership() db.Values {
	values := db.Values{"role": i.Role}
	if i.Role == string(RoleMember) && i.Access != nil {
		values["access"] = i.Access
	} else {
		values["access"] = nil
	}

	return values
}

// newPublicID is the 24-character lowercase id the PHP BaseModel puts in
// uuid columns.
func newPublicID() string {
	return strings.ToLower(str.Random(24))
}
