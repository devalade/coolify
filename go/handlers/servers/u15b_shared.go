package servers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/serveractions"
	"app/models"
	"app/policies"
)

// U15b's screens are the server pages that U-15 left: the resources and
// unmanaged containers, the log drains, the metrics charts, the GitHub runners
// with their executions and Sysbox status, the transfer and its finish list,
// the Cloudflare tunnel, the validation checkpoints, and the legacy redirects
// of the security page.

// u15bContainerNamePattern is ValidationPatterns::isValidContainerName.
var u15bContainerNamePattern = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// u15bPageServer loads the server of a page request, redirecting to the
// dashboard when the session has no team.
func u15bPageServer(r *web.Request) (*models.Server, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, web.RedirectRoute("dashboard")
	}

	return u13RequireServer(r, teamID)
}

// u15bRequireView answers 403 unless the user may read the server.
func u15bRequireView(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ViewServer(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u15bRequireManage answers 403 unless the user may change the server.
func u15bRequireManage(r *web.Request, server *models.Server) *web.Response {
	return u13RequireManage(r, server)
}

// u15bCanManage reports whether the page may show its write controls.
func u15bCanManage(r *web.Request, server *models.Server) (bool, error) {
	return u13CanManage(r, server)
}

// u15bSettings loads the settings row of the server.
func u15bSettings(ctx context.Context, server *models.Server) (*models.ServerSetting, error) {
	return a04Settings(ctx, server)
}

// u15bExecutor builds the SSH executor of the server.
func u15bExecutor(ctx context.Context, server *models.Server) (serveractions.Executor, error) {
	return u14ExecutorFor(ctx, server)
}

// u15bSaveSettings writes the submitted settings columns and audits the
// changed field names under event.
func u15bSaveSettings(r *web.Request, server *models.Server, event string, values db.Values) *web.Response {
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(fmt.Errorf("update the settings of server %d: %w", server.ID, err))
	}

	changed := make([]string, 0, len(values))
	for field := range values {
		if field != "updated_at" {
			changed = append(changed, field)
		}
	}
	if len(changed) > 0 {
		audit.LogRequest(r, event, map[string]any{
			"team_id":        server.TeamID,
			"server_uuid":    server.UUID,
			"server_name":    server.Name,
			"changed_fields": changed,
		}, "")
	}

	return nil
}

// u15bServerMetadata reads a nested key of server_metadata.
func u15bServerMetadata(server *models.Server, path ...string) any {
	if server.ServerMetadata == nil {
		return nil
	}

	var current any = server.ServerMetadata.V
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}

	return current
}

// u15bMetadataMap reads a nested object of server_metadata.
func u15bMetadataMap(server *models.Server, path ...string) map[string]any {
	value, _ := u15bServerMetadata(server, path...).(map[string]any)

	return value
}

// u15bMetadataString reads a nested string of server_metadata.
func u15bMetadataString(server *models.Server, path ...string) string {
	value, _ := u15bServerMetadata(server, path...).(string)

	return value
}

// u15bStringSlice turns a metadata list of strings into a Go slice.
func u15bStringSlice(value any) []string {
	raw, ok := value.([]any)
	if !ok {
		return nil
	}
	items := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok && text != "" {
			items = append(items, text)
		}
	}

	return items
}

// u15bOptionalString trims a submitted string into a nullable column value.
func u15bOptionalString(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

// u15bValidURL is Laravel's url rule.
func u15bValidURL(value string) bool {
	parsed, err := url.Parse(value)

	return err == nil && parsed.Scheme != "" && parsed.Host != ""
}

// u15bHeadline is str()->headline(): snake_case and kebab-case words are
// capitalized and separated by spaces.
func u15bHeadline(value string) string {
	words := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(value)))
	for index, word := range words {
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}

	return strings.Join(words, " ")
}
