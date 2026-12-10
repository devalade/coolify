package servers

import (
	"context"
	"encoding/base64"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/proxy"
	"app/models"
)

const (
	u14MaxConfigurationFileSize  = 1024 * 1024
	u14MaxTotalConfigurationSize = 5 * 1024 * 1024
	u14MaxConfigurationFiles     = 100
)

// U14DynamicFile is one dynamic configuration file of the proxy.
type U14DynamicFile struct {
	Name        string  `json:"name"`
	DisplayName string  `json:"displayName"`
	Content     *string `json:"content"`
	Managed     bool    `json:"managed"`
}

// U14ProxyDynamic answers GET /server/{server_uuid}/proxy/dynamic, the screen
// of App\Livewire\Server\Proxy\DynamicConfigurations.
func U14ProxyDynamic(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/ProxyDynamic", inertia.Props{
		"server":       u13Summary(server),
		"canManage":    canManage,
		"isFunctional": server.IsFunctional(),
	})
}

// U14ProxyDynamicData answers GET /server/{server_uuid}/proxy/dynamic/data.
func U14ProxyDynamicData(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	files, warning, err := u14ReadDynamicFiles(r.Context(), server, canManage)
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error(), "files": []U14DynamicFile{}}).WithStatus(422)
	}

	return web.JSON(map[string]any{"files": files, "warning": warning})
}

// u14ReadDynamicFiles lists the files and, for an editor, their contents.
func u14ReadDynamicFiles(ctx context.Context, server *models.Server, withContents bool) ([]U14DynamicFile, string, error) {
	directory := strings.TrimSuffix(u14ProxyPath(ctx, server), "/") + "/dynamic"
	limit := u14MaxConfigurationFiles + 1
	output, err := u14RunSSH(ctx, server, []string{
		"mkdir -p " + directory + " && ls -1 " + directory + " | head -n " + strconv.Itoa(limit),
	}, true)
	if err != nil {
		return nil, "", fmt.Errorf("list the dynamic configurations of server %d: %w", server.ID, err)
	}
	names := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	sort.Strings(names)
	overflow := len(names) > u14MaxConfigurationFiles
	if overflow {
		names = names[:u14MaxConfigurationFiles]
	}

	files := make([]U14DynamicFile, 0, len(names))
	if !withContents {
		for _, name := range names {
			files = append(files, U14DynamicFile{
				Name:        name,
				DisplayName: name,
				Managed:     u14ManagedProxyFile(name),
			})
		}

		return files, "", nil
	}

	skipped := []string{}
	if overflow {
		skipped = append(skipped, "additional files")
	}
	total := 0
	for _, name := range names {
		readLimit := u14MaxConfigurationFileSize + 1
		content, err := u14RunSSH(ctx, server, []string{
			"head -c " + strconv.Itoa(readLimit) + " " + proxy.ShellQuote(directory+"/"+name),
		}, true)
		if err != nil {
			skipped = append(skipped, name)

			continue
		}
		content = strings.TrimSuffix(content, "\n")
		size := len(content)
		if size > u14MaxConfigurationFileSize || total+size > u14MaxTotalConfigurationSize {
			skipped = append(skipped, name)

			continue
		}
		total += size
		value := content
		files = append(files, U14DynamicFile{
			Name:        name,
			DisplayName: name,
			Content:     &value,
			Managed:     u14ManagedProxyFile(name),
		})
	}
	warning := ""
	if len(skipped) > 0 {
		warning = "Some dynamic configurations were not loaded because they exceed the safe display limits: " + strings.Join(skipped, ", ")
	}

	return files, warning, nil
}

// U14ProxyDynamicSaveRequest is the add or edit form.
type U14ProxyDynamicSaveRequest struct {
	FileName *string `json:"file_name"`
	Value    *string `json:"value"`
	NewFile  *string `json:"new_file"`
}

// U14ProxyDynamicSave answers POST
// /server/{server_uuid}/proxy/dynamic.
func U14ProxyDynamicSave(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxyDynamicSaveRequest]()
	if err != nil {
		return web.Fail(err)
	}

	name := strings.TrimSpace(strings.ReplaceAll(u14StringOf(form.FileName), "|", "."))
	if message := u14ValidProxyFilename(name); message != "" {
		return web.Invalid("file_name", message)
	}
	value := u14StringOf(form.Value)
	if strings.TrimSpace(value) == "" {
		return web.Invalid("value", "The configuration field is required.")
	}

	proxyType := server.ProxyType()
	switch proxyType {
	case models.ProxyTraefik:
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			name += ".yaml"
		}
		if name == "coolify.yaml" {
			u14FlashToast(r, "error", "File name is reserved.")

			return web.Back()
		}
	case models.ProxyCaddy:
		if !strings.HasSuffix(name, ".caddy") {
			name += ".caddy"
		}
	}

	directory := strings.TrimSuffix(u14ProxyPath(r.Context(), server), "/") + "/dynamic"
	path := directory + "/" + name
	quoted := proxy.ShellQuote(path)
	newFile := u14FormBool(form.NewFile) || u14StringOf(form.NewFile) == ""
	if newFile {
		exists, err := u14RunSSH(r.Context(), server, []string{"test -f " + quoted + " && echo 1 || echo 0"}, true)
		if err != nil {
			return web.Fail(fmt.Errorf("check the dynamic configuration of server %d: %w", server.ID, err))
		}
		if strings.TrimSpace(exists) == "1" {
			u14FlashToast(r, "error", "File already exists")

			return web.Back()
		}
	}
	if proxyType == models.ProxyTraefik {
		parsed, err := proxy.ParseYAML(value)
		if err != nil {
			return web.Invalid("value", "The configuration is not valid YAML.")
		}
		value, err = proxy.DumpYAML(parsed)
		if err != nil {
			return web.Invalid("value", "The configuration is not valid YAML.")
		}
	}

	previous := ""
	caddy := proxyType == models.ProxyCaddy
	if caddy && !newFile {
		previous, _ = u14RunSSH(r.Context(), server, []string{"base64 -w0 " + quoted}, true)
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(previous)); err == nil {
			previous = string(decoded)
		}
	}
	if err := u14WriteDynamicFile(r.Context(), server, path, value); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	if caddy {
		if err := u14ReloadCaddyOrRestore(r.Context(), server, path, value, previous, newFile); err != nil {
			return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
		}
	}
	u14Audit(r, "ui.server.proxy.dynamic_configuration_saved", server, map[string]any{"file": name})
	u14FlashToast(r, "success", "Dynamic configuration saved.")

	return web.Back()
}

// U14ProxyDynamicDeleteRequest is the delete action.
type U14ProxyDynamicDeleteRequest struct {
	FileName *string `json:"file_name"`
}

// U14ProxyDynamicDelete answers DELETE
// /server/{server_uuid}/proxy/dynamic.
func U14ProxyDynamicDelete(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxyDynamicDeleteRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.ReplaceAll(u14StringOf(form.FileName), "|", ".")
	if message := u14ValidProxyFilename(name); message != "" {
		return web.Invalid("file_name", message)
	}
	if server.ProxyType() == models.ProxyCaddy && name == "Caddyfile" {
		u14FlashToast(r, "error", "Cannot delete Caddyfile.")

		return web.Back()
	}
	path := strings.TrimSuffix(u14ProxyPath(r.Context(), server), "/") + "/dynamic/" + name
	if _, err := u14RunSSH(r.Context(), server, []string{"rm -f " + proxy.ShellQuote(path)}, false); err != nil {
		return web.Fail(fmt.Errorf("delete the dynamic configuration of server %d: %w", server.ID, err))
	}
	if server.ProxyType() == models.ProxyCaddy {
		if err := u14ReloadCaddy(r.Context(), server); err != nil {
			return web.Fail(err)
		}
	}
	u14Audit(r, "ui.server.proxy.dynamic_configuration_deleted", server, map[string]any{"file": name})
	u14FlashToast(r, "success", "File deleted.")

	return web.Back()
}

// u14WriteDynamicFile writes one file with base64 so the exact bytes survive
// the trimmed command output.
func u14WriteDynamicFile(ctx context.Context, server *models.Server, path, value string) error {
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	command := "mkdir -p " + proxy.ShellQuote(strings.TrimSuffix(u14ProxyPath(ctx, server), "/")+"/dynamic") +
		" && echo " + proxy.ShellQuote(encoded) + " | base64 -d | tee " + proxy.ShellQuote(path) + " > /dev/null"
	if _, err := u14RunSSH(ctx, server, []string{command}, false); err != nil {
		return fmt.Errorf("write the dynamic configuration of server %d: %w", server.ID, err)
	}

	return nil
}

// u14ReloadCaddyOrRestore keeps a Caddy configuration only when Caddy accepts
// it.
func u14ReloadCaddyOrRestore(ctx context.Context, server *models.Server, path, value, previous string, created bool) error {
	running, err := u14RunSSH(ctx, server, []string{"docker inspect -f '{{.State.Status}}' coolify-proxy"}, false)
	if err != nil || strings.TrimSpace(running) != "running" {
		return nil
	}
	if err := u14ReloadCaddy(ctx, server); err != nil {
		quoted := proxy.ShellQuote(path)
		if created {
			_, _ = u14RunSSH(ctx, server, []string{"rm -f " + quoted}, false)
		} else {
			_ = u14WriteDynamicFile(ctx, server, path, previous)
		}
		hint := ""
		if u14StartsWithCaddyGlobalOptions(value) {
			hint = " Caddy reads global options only from the first block of the Caddyfile. Add them as labels of the proxy container on the Configuration page, for example caddy.email=you@example.com."
		}

		return fmt.Errorf("Caddy rejected the configuration, so it was not saved. %s%s", err, hint)
	}

	return nil
}

// u14StartsWithCaddyGlobalOptions reports a leading global options block; Caddy
// accepts it only as the first block of the Caddyfile.
func u14StartsWithCaddyGlobalOptions(caddyfile string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(caddyfile, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		return strings.HasPrefix(line, "{") && (len(line) == 1 || line[1] == ' ' || line[1] == '\t')
	}

	return false
}
