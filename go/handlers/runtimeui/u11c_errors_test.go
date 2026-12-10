package runtimeui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"app/models"
)

func TestU11CPublicErrorHidesSSHDetails(t *testing.T) {
	err := fmt.Errorf("ssh: /var/www/html/storage/app/ssh/keys/ssh_key@abc: Permission denied (publickey)")

	message := u11cPublicError(context.Background(), &models.Server{Name: "prod-server"}, err)

	if !strings.Contains(message, "prod-server") {
		t.Fatalf("message %q does not name the server", message)
	}
	for _, detail := range []string{"ssh_key", "/var/www", "Permission denied"} {
		if strings.Contains(message, detail) {
			t.Fatalf("message %q contains %q", message, detail)
		}
	}
}

func TestU11CPublicErrorSaysWhenTheServerTimedOut(t *testing.T) {
	err := fmt.Errorf("dial the server: %w", context.DeadlineExceeded)

	message := u11cPublicError(context.Background(), &models.Server{Name: "prod-server"}, err)

	if !strings.Contains(message, "prod-server") || !strings.Contains(message, "took too long to answer") {
		t.Fatalf("message %q does not report the timeout of the server", message)
	}
	if strings.Contains(message, "dial the server") {
		t.Fatalf("message %q contains the raw error", message)
	}
}

func TestU11CPublicErrorWithoutAServerSaysTheServer(t *testing.T) {
	message := u11cPublicError(context.Background(), nil, fmt.Errorf("boom"))

	if !strings.HasPrefix(message, "Could not connect to the server.") {
		t.Fatalf("message %q", message)
	}
}
