package notifications

import (
	"context"
	"os"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/date"
)

// n03PayloadOptions returns the values the PHP message DTOs read from config:
// the version or the cloud label in the footer, the base URL that replaces
// localhost links, and the time the message shows.
func n03PayloadOptions(ctx context.Context) PayloadOptions {
	return PayloadOptions{
		Version: n03Version(),
		Cloud:   !n03SelfHosted(),
		AppURL:  config.From(ctx).App.URL,
		Now:     date.Now(ctx),
	}
}

// n03Version is the version PHP puts in the Discord footer. The image passes
// COOLIFY_VERSION, which overrides the release file PHP falls back to. Without
// it the footer reads "Coolify v", as PHP shows when neither source has it.
func n03Version() string {
	return strings.TrimSpace(os.Getenv("COOLIFY_VERSION"))
}

// n03SelfHosted mirrors env('SELF_HOSTED', true): an instance is only Coolify
// Cloud when the setting says so.
func n03SelfHosted() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return false
	default:
		return true
	}
}
