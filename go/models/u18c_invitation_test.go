package models_test

import (
	"testing"
	"time"

	"app/models"
)

// Carbon 3 counts fractional days, so the invitation expires the moment it is
// older than three days.
func TestU18CTeamInvitationExpiresAfterThreeFullDays(t *testing.T) {
	created := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	invitation := models.TeamInvitation{CreatedAt: &created}

	cases := []struct {
		age     time.Duration
		expired bool
	}{
		{71*time.Hour + 59*time.Minute, false},
		{72 * time.Hour, false},
		{72*time.Hour + time.Minute, true},
	}
	for _, c := range cases {
		if got := invitation.HasExpired(created.Add(c.age), 3); got != c.expired {
			t.Fatalf("expired at age %s = %v, want %v", c.age, got, c.expired)
		}
	}
}
