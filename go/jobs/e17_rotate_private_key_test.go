package jobs

import (
	"errors"
	"testing"

	"app/models"
)

func TestE17HumanDelay(t *testing.T) {
	cases := map[int]string{
		3600:  "1 hour",
		3900:  "1 hour 5 minutes",
		86400: "1 day",
		90000: "1 day 1 hour",
		45:    "45 seconds",
		0:     "0 seconds",
		7200:  "2 hours",
	}
	for seconds, want := range cases {
		if got := e17HumanDelay(seconds); got != want {
			t.Errorf("e17HumanDelay(%d) = %q, want %q", seconds, got, want)
		}
	}
}

func TestRemoveRotatedAuthorizedKeyDelay(t *testing.T) {
	server := &models.Server{Settings: &models.ServerSetting{DynamicTimeout: 600}}
	if got := RemoveRotatedAuthorizedKeyDelay(server); got != 3600 {
		t.Errorf("short timeout: %d", got)
	}
	server.Settings.DynamicTimeout = 7200
	if got := RemoveRotatedAuthorizedKeyDelay(server); got != 7500 {
		t.Errorf("long timeout: %d", got)
	}
}

func TestRotatePrivateKeyErrorWithoutHost(t *testing.T) {
	server := &models.Server{IP: "10.0.0.1", Name: "golden-server"}
	got := RotatePrivateKeyErrorWithoutHost(server, errors.New("ssh: connect to host 10.0.0.1 port 22: Connection refused"))
	if got != "Connection refused" {
		t.Fatalf("message = %q", got)
	}
}
