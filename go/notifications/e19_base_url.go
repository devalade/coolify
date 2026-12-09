package notifications

import (
	"context"
	"strings"
)

// E19ResourceURL is base_url() plus the path of a resource page, as the backup
// schedule builds the link that its notifications carry. It returns "" when
// the resource has no page.
func E19ResourceURL(ctx context.Context, path string) string {
	if path == "" {
		return ""
	}

	return strings.TrimRight(n05BaseURL(ctx), "/") + path
}
