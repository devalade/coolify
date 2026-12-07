package models

import (
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
)

// RootTeamID is the primary key of the instance team. Like the localhost
// server, it is a sentinel row seeded at id 0, not an auto-incrementing row.
const RootTeamID int64 = 0

// Role is a member's role in a team, as stored in team_user.role.
type Role string

const (
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
	RoleOwner  Role = "owner"
)

// IsAdmin reports whether the role may manage the team.
func (r Role) IsAdmin() bool {
	return r == RoleAdmin || r == RoleOwner
}

// IsOwner reports whether the role owns the team.
func (r Role) IsOwner() bool {
	return r == RoleOwner
}

// IsMember reports whether the role is a plain member.
func (r Role) IsMember() bool {
	return r == RoleMember
}

// Team is a team that owns projects, servers and resources.
type Team struct {
	ID                           int64      `json:"id"`
	Name                         string     `json:"name"`
	Description                  *string    `json:"description"`
	PersonalTeam                 bool       `json:"personal_team" db:",default"`
	CreatedAt                    *time.Time `json:"created_at"`
	UpdatedAt                    *time.Time `json:"updated_at"`
	ShowBoarding                 bool       `json:"show_boarding" db:",default"`
	CustomServerLimit            *int32     `json:"custom_server_limit"`
	IsMcpServerEnabled           bool       `json:"is_mcp_server_enabled" db:",default"`
	IsBuildServerFallbackEnabled bool       `json:"is_build_server_fallback_enabled" db:",default"`
	AvatarPath                   *string    `json:"avatar_path"`
	AvatarStorageType            *string    `json:"avatar_storage_type"`
	AvatarS3StorageID            *int64     `json:"avatar_s3_storage_id"`
	IsTwoFactorRequired          bool       `json:"is_two_factor_required" db:",default"`
	ScanImagesOnNewServers       bool       `json:"scan_images_on_new_servers" db:",default"`

	Members     []TeamMember     `json:"members,omitzero" model:"belongs_to_many"`
	Invitations []TeamInvitation `json:"invitations,omitzero" model:"has_many"`
}

// TeamMembership is a row of team_user: a member's role and access grants.
type TeamMembership struct {
	Role   Role          `json:"role" db:",default"`
	Access *db.JSON[any] `json:"access"`
}

// TeamMember is one of a team's members, with its team_user row.
type TeamMember struct {
	User
	Join TeamMembership `json:"join" model:"join"`
}

// UserTeam is one of a user's teams, with its team_user row.
type UserTeam struct {
	Team
	Join TeamMembership `json:"join" model:"join"`
}

// IsAdmin reports whether the membership may manage the team.
func (m TeamMembership) IsAdmin() bool {
	return m.Role.IsAdmin()
}

var (
	invalidTeamNameCharacters = regexp.MustCompile(`[^\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]`)
	htmlTags                  = regexp.MustCompile(`<[^>]*>`)
)

// PersonalTeamName builds "<user name> Team", the name of the team a user
// gets when they register. Characters the team settings reject are removed, so
// the name saves without a rename.
func PersonalTeamName(userName string) string {
	name := invalidTeamNameCharacters.ReplaceAllString(htmlTags.ReplaceAllString(userName, ""), "")
	name = strings.TrimSpace(truncateRunes(name, 250))
	if name == "" {
		return "Personal Team"
	}

	return name + " Team"
}

// NewPersonalTeam builds the team a new user owns, with the defaults the team
// model declares.
func NewPersonalTeam(userName string) Team {
	return Team{
		Name:                         PersonalTeamName(userName),
		PersonalTeam:                 true,
		ShowBoarding:                 true,
		IsMcpServerEnabled:           true,
		IsBuildServerFallbackEnabled: true,
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit])
}
