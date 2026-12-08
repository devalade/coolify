package containerfiles

import (
	"context"

	"app/models"
)

// DefaultHelperImage is the helper image when the instance has no registry
// override, the default of config/constants.php.
const DefaultHelperImage = "docker.io/coollabsio/coolify-helper"

// DefaultHelperVersion is the helper version of upstream.json, used until the
// instance fetched a newer one.
const DefaultHelperVersion = "1.0.19"

// HelperImage is the image of the short-lived file browser helper.
func HelperImage() string {
	return DefaultHelperImage
}

// HelperVersion is the helper version of the instance, or the upstream one.
func HelperVersion(ctx context.Context) string {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings == nil {
		return DefaultHelperVersion
	}
	if settings.HelperVersion != "" {
		return settings.HelperVersion
	}

	return DefaultHelperVersion
}
