package models_test

import (
	"fmt"
	"hash/crc32"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestPersonalTeamName(t *testing.T) {
	cases := map[string]string{
		"Ada Lovelace":        "Ada Lovelace Team",
		"  Ada   Lovelace  ":  "Ada   Lovelace Team",
		"Ada <b>Lovelace</b>": "Ada Lovelace Team",
		`Ada / Ops & (CI) #1`: "Ada / Ops & (CI) #1 Team",
		`Ada\Lovelace`:        "AdaLovelace Team",
		"":                    "Personal Team",
		"<>":                  "Personal Team",
		"Jean-Pierre O'Neil":  "Jean-Pierre ONeil Team",
		"  Zoë  ":             "Zoë Team",
	}

	for given, want := range cases {
		if got := models.PersonalTeamName(given); got != want {
			t.Errorf("PersonalTeamName(%q) = %q, want %q", given, got, want)
		}
	}
}

func TestPersonalTeamNameTruncatesToTheColumn(t *testing.T) {
	got := models.PersonalTeamName(strings.Repeat("a", 300))
	if len([]rune(got)) > 255 {
		t.Fatalf("the name holds %d runes, want 255 at most", len([]rune(got)))
	}
	if !strings.HasSuffix(got, " Team") {
		t.Fatalf("the name %q does not end in Team", got)
	}
}

func TestGenerateTokenSecretEndsWithItsChecksum(t *testing.T) {
	secret := models.GenerateTokenSecret()
	if len(secret) != 48 {
		t.Fatalf("the secret has %d characters, want 48", len(secret))
	}

	entropy := secret[:40]
	if checksum := crc32.ChecksumIEEE([]byte(entropy)); secret[40:] != fmt.Sprintf("%08x", checksum) {
		t.Fatalf("the checksum is %q, want %08x", secret[40:], checksum)
	}
}

func TestHashTokenIsTheSanctumHash(t *testing.T) {
	if got := models.HashToken("secret"); got != "2bb80d537b1da3e38bd30361aa855686bde0eacd7162fef6a25fe97bf527a25b" {
		t.Fatalf("HashToken(secret) = %q", got)
	}
}

func TestPersonalAccessTokenAbilities(t *testing.T) {
	token := models.PersonalAccessToken{Name: "Deploy"}
	if token.Can("read") {
		t.Fatal("a token without abilities grants read")
	}

	abilities := db.NewJSON([]string{"read", "write"})
	token = models.PersonalAccessToken{Abilities: &abilities}
	if !token.Can("read") || !token.Can("write") || token.Can("deploy") || !token.Cant("deploy") {
		t.Fatalf("abilities %v do not grant read and write only", token.Abilities.V)
	}

	wildcard := db.NewJSON([]string{"*"})
	token = models.PersonalAccessToken{Abilities: &wildcard}
	if !token.Can("deploy") {
		t.Fatal("a * ability does not grant deploy")
	}
}

func TestTeamInvitationHasExpired(t *testing.T) {
	created := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	invitation := models.TeamInvitation{CreatedAt: &created}

	if !invitation.HasExpired(created.AddDate(0, 0, 4), 3) {
		t.Fatal("an invitation 4 days old has not expired after 3 days")
	}
	if invitation.HasExpired(created.AddDate(0, 0, 3), 3) {
		t.Fatal("an invitation 3 days old has expired after 3 days")
	}
}

func TestSwitchUpdateChannel(t *testing.T) {
	previous := "preview"
	settings := models.InstanceSettings{UpdateChannel: "nightly", PreviousUpdateChannel: &previous}

	settings.SwitchUpdateChannel("stable")

	if settings.UpdateChannel != "stable" {
		t.Fatalf("the channel is %q", settings.UpdateChannel)
	}
	if settings.PreviousUpdateChannel == nil || *settings.PreviousUpdateChannel != "nightly" {
		t.Fatalf("the followed channel is %v, want nightly", settings.PreviousUpdateChannel)
	}

	settings = models.InstanceSettings{UpdateChannel: "stable"}
	settings.SwitchUpdateChannel("nightly")
	if settings.UpdateChannel != "nightly" || settings.PreviousUpdateChannel != nil {
		t.Fatalf("a move to nightly kept %v", settings.PreviousUpdateChannel)
	}
}

func TestRoleAdmin(t *testing.T) {
	for role, want := range map[models.Role]bool{
		models.RoleMember: false,
		models.RoleAdmin:  true,
		models.RoleOwner:  true,
		"":                false,
	} {
		if got := role.IsAdmin(); got != want {
			t.Errorf("%q.IsAdmin() = %v, want %v", role, got, want)
		}
	}
}
