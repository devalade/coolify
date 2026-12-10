package servers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/proxy"
	"app/jobs"
	"app/models"
)

// U14ProxyCertificate is one certificate of acme.json with the in_use flag of
// GetTraefikCertificates.
type U14ProxyCertificate struct {
	ID         string   `json:"id"`
	Resolver   string   `json:"resolver"`
	MainDomain string   `json:"main_domain"`
	SANs       []string `json:"sans"`
	Store      *string  `json:"store"`
	ExpiresAt  *string  `json:"expires_at"`
	InUse      *bool    `json:"in_use"`
}

// U14ProxyCertificates answers GET /server/{server_uuid}/proxy/certificates,
// the screen of App\Livewire\Server\Proxy\CertificatesShow.
func U14ProxyCertificates(r *web.Request) *web.Response {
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

	return inertia.Render("Server/ProxyCertificates", inertia.Props{
		"server":         u13Summary(server),
		"canManage":      canManage,
		"isFunctional":   server.IsFunctional(),
		"isTraefik":      server.ProxyType() == models.ProxyTraefik,
		"pendingRestart": u14ProxyPendingRestart(server) != "",
	})
}

// U14ProxyCertificateData answers GET
// /server/{server_uuid}/proxy/certificates/data.
func U14ProxyCertificateData(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	certificates := []U14ProxyCertificate{}
	errorMessage := ""
	if server.ProxyType() == models.ProxyTraefik && server.IsFunctional() {
		certificates, err = u14ListTraefikCertificates(r.Context(), server)
		if err != nil {
			errorMessage = err.Error()
		}
	}
	backups := []proxy.E14ACMEBackup{}
	if canManage && errorMessage == "" {
		backups, err = u14ListTraefikBackups(r.Context(), server)
		if err != nil {
			errorMessage = err.Error()
		}
	}

	return web.JSON(map[string]any{
		"certificates": certificates,
		"backups":      backups,
		"error":        errorMessage,
	})
}

// U14ProxyCertificateDeleteRequest is one certificate id.
type U14ProxyCertificateDeleteRequest struct {
	ID *string `json:"id"`
}

// U14ProxyCertificateDelete answers POST
// /server/{server_uuid}/proxy/certificates/delete.
func U14ProxyCertificateDelete(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxyCertificateDeleteRequest]()
	if err != nil {
		return web.Fail(err)
	}
	id := strings.TrimSpace(u14StringOf(form.ID))
	if id == "" {
		return web.Invalid("id", "The certificate id is required.")
	}

	if err := u14DeleteTraefikCertificates(r.Context(), server, []string{id}); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	u14Audit(r, "ui.proxy.certificate_deleted", server, map[string]any{"certificate_id": id})
	u14FlashToast(r, "success", "TLS certificate deleted. Restart Traefik to remove it from the running proxy.")

	return web.Back()
}

// U14ProxyCertificateDeleteUnused answers POST
// /server/{server_uuid}/proxy/certificates/delete-unused.
func U14ProxyCertificateDeleteUnused(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	certificates, err := u14ListTraefikCertificates(r.Context(), server)
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	unused := []string{}
	for _, certificate := range certificates {
		if certificate.InUse != nil && !*certificate.InUse {
			unused = append(unused, certificate.ID)
		}
	}
	if len(unused) == 0 {
		u14FlashToast(r, "info", "No unused TLS certificates found.")

		return web.Back()
	}
	if err := u14DeleteTraefikCertificates(r.Context(), server, unused); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	for range unused {
		u14Audit(r, "ui.proxy.certificate_deleted", server, nil)
	}
	u14FlashToast(r, "success", fmt.Sprintf("%d unused TLS certificates deleted. Restart Traefik to remove them from the running proxy.", len(unused)))

	return web.Back()
}

// U14ProxyAcmeRestoreRequest is one backup name and the restart checkbox.
type U14ProxyAcmeRestoreRequest struct {
	Name    *string `json:"name"`
	Restart *string `json:"restart"`
}

// U14ProxyAcmeRestore answers POST
// /server/{server_uuid}/proxy/certificates/backups/restore.
func U14ProxyAcmeRestore(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxyAcmeRestoreRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name, err := u14ResolveAcmeBackup(r.Context(), server, u14StringOf(form.Name))
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	if err := u14RestoreTraefikAcmeBackup(r.Context(), server, name); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	u14Audit(r, "ui.proxy.acme_backup_restored", server, map[string]any{"backup": name})

	if u14FormBool(form.Restart) {
		proxyJSON := u14ProxyJSON(server)
		proxyJSON["status"] = "starting"
		if err := u14SaveProxyJSON(r.Context(), server, proxyJSON); err != nil {
			return web.Fail(err)
		}
		if _, err := queue.Dispatch(r.Context(), jobs.U14ProxyStart{Server: *server, Restart: true}); err != nil {
			return web.Fail(fmt.Errorf("queue the proxy restart of server %d: %w", server.ID, err))
		}
		u14Audit(r, "ui.proxy.restarted", server, nil)
		u14FlashToast(r, "success", "acme.json restored. The proxy is restarting to load the restored certificates.")
	} else {
		u14FlashToast(r, "success", "acme.json restored. Restart the proxy to load the restored certificates.")
	}

	return web.Back()
}

// U14ProxyAcmeDelete answers POST
// /server/{server_uuid}/proxy/certificates/backups/delete.
func U14ProxyAcmeDelete(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxyAcmeRestoreRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name, err := u14ResolveAcmeBackup(r.Context(), server, u14StringOf(form.Name))
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	if _, err := u14RunSSH(r.Context(), server, []string{proxy.E14ACMEDeleteCommand(u14ProxyPath(r.Context(), server), name)}, false); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}
	u14Audit(r, "ui.proxy.acme_backup_deleted", server, map[string]any{"backup": name})
	u14FlashToast(r, "success", "acme.json backup deleted.")

	return web.Back()
}

// u14ListTraefikCertificates is GetTraefikCertificates::run().
func u14ListTraefikCertificates(ctx context.Context, server *models.Server) ([]U14ProxyCertificate, error) {
	if server.ProxyType() != models.ProxyTraefik {
		return []U14ProxyCertificate{}, nil
	}
	contents, exists, err := u14AcmeContents(ctx, server)
	if err != nil {
		return nil, err
	}
	if !exists {
		return []U14ProxyCertificate{}, nil
	}
	parsed, err := proxy.ACMECertificates(contents)
	if err != nil {
		return nil, err
	}
	if len(parsed) == 0 {
		return []U14ProxyCertificate{}, nil
	}

	hostnames := u14RoutingHostnames(ctx, server)
	certificates := make([]U14ProxyCertificate, 0, len(parsed))
	for _, certificate := range parsed {
		inUse := false
		if hostnames != nil {
			inUse = proxy.IsCertificateInUse(certificate, hostnames)
		}
		var inUsePointer *bool
		if hostnames != nil {
			inUsePointer = &inUse
		}
		certificates = append(certificates, U14ProxyCertificate{
			ID:         certificate.ID,
			Resolver:   certificate.Resolver,
			MainDomain: certificate.MainDomain,
			SANs:       certificate.SANs,
			Store:      certificate.Store,
			ExpiresAt:  certificate.ExpiresAt,
			InUse:      inUsePointer,
		})
	}

	return certificates, nil
}

// u14AcmeContents reads acme.json, with the 10 MiB limit of
// GetTraefikCertificates.
func u14AcmeContents(ctx context.Context, server *models.Server) (string, bool, error) {
	path := proxy.ShellQuote(strings.TrimSuffix(u14ProxyPath(ctx, server), "/") + "/acme.json")
	script := "if [ ! -f " + path + " ]; then exit 0; elif [ \"$(wc -c < " + path + ")\" -gt 10485760 ]; then echo '__COOLIFY_ACME_FILE_TOO_LARGE__'; else head -c 10485761 " + path + " | base64 | tr -d '\\n'; fi"
	output, err := u14RunSSH(ctx, server, []string{"sh -c " + proxy.ShellQuote(script)}, true)
	if err != nil {
		return "", false, fmt.Errorf("read acme.json of server %d: %w", server.ID, err)
	}
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return "", false, nil
	}
	if trimmed == "__COOLIFY_ACME_FILE_TOO_LARGE__" {
		return "", false, fmt.Errorf("The Traefik ACME file exceeds the 10 MiB size limit.")
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil || len(decoded) > 10485760 {
		return "", false, fmt.Errorf("The Traefik ACME file could not be read safely.")
	}

	return string(decoded), true, nil
}

// u14RoutingHostnames is the text that names the domains the proxy can serve,
// or nil when Coolify could not read it.
func u14RoutingHostnames(ctx context.Context, server *models.Server) map[string]bool {
	proxyPath := proxy.ShellQuote(strings.TrimSuffix(u14ProxyPath(ctx, server), "/"))
	script := strings.Join([]string{
		"docker ps -aq --filter label=traefik.enable=true | xargs -r docker inspect --format '{{json .Config.Labels}}' 2>/dev/null",
		"docker service ls -q 2>/dev/null | xargs -r docker service inspect --format '{{json .Spec.Labels}}' 2>/dev/null",
		"cat " + proxyPath + "/docker-compose.yml " + proxyPath + "/dynamic/*.yaml " + proxyPath + "/dynamic/*.yml 2>/dev/null",
		"true",
	}, "; ")
	output, err := u14RunSSH(ctx, server, []string{"sh -c " + proxy.ShellQuote(script)}, true)
	if err != nil {
		return nil
	}

	domains, err := u14ServerDomains(ctx, server)
	if err != nil {
		return nil
	}

	return proxy.Hostnames(output + "\n" + strings.Join(domains, "\n"))
}

// u14ServerDomains lists the domains of the resources of the server, including
// the stopped ones that have no container.
func u14ServerDomains(ctx context.Context, server *models.Server) ([]string, error) {
	destinations := map[string][]int64{}
	for _, table := range []struct {
		name  string
		morph string
	}{
		{"standalone_dockers", models.StandaloneDockerMorphName},
		{"swarm_dockers", models.SwarmDockerMorphName},
	} {
		rows, err := db.Table(table.name).Select("id").WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
		if err != nil {
			return nil, fmt.Errorf("list the %s of server %d: %w", table.name, server.ID, err)
		}
		destinations[table.morph] = rows
	}

	applicationIDs := []int64{}
	domains := []string{}
	for morph, ids := range destinations {
		if len(ids) == 0 {
			continue
		}
		applications, err := model.Query[models.Application]().
			WhereEq("destination_type", morph).
			WhereIn("destination_id", ids).
			WhereNull("deleted_at").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the applications of server %d: %w", server.ID, err)
		}
		for index := range applications {
			application := &applications[index]
			applicationIDs = append(applicationIDs, application.ID)
			domains = append(domains, application.FQDNs()...)
			if application.DockerComposeDomains != nil {
				domains = append(domains, *application.DockerComposeDomains)
			}
		}
	}
	if len(applicationIDs) > 0 {
		previews, err := model.Query[models.ApplicationPreview]().
			WhereIn("application_id", applicationIDs).
			WhereNull("deleted_at").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the previews of server %d: %w", server.ID, err)
		}
		for index := range previews {
			if previews[index].FQDN != nil {
				domains = append(domains, *previews[index].FQDN)
			}
			if previews[index].DockerComposeDomains != nil {
				domains = append(domains, *previews[index].DockerComposeDomains)
			}
		}
	}

	services, err := model.Query[models.Service]().
		WhereEq("server_id", server.ID).
		WhereNull("deleted_at").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of server %d: %w", server.ID, err)
	}
	if len(services) > 0 {
		serviceIDs := make([]int64, 0, len(services))
		for _, service := range services {
			serviceIDs = append(serviceIDs, service.ID)
		}
		applications, err := model.Query[models.ServiceApplication]().
			WhereIn("service_id", serviceIDs).
			WhereNull("deleted_at").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the service applications of server %d: %w", server.ID, err)
		}
		for index := range applications {
			if applications[index].FQDN != nil {
				domains = append(domains, *applications[index].FQDN)
			}
		}
	}

	if server.IsLocalhost() {
		if settings, err := models.InstanceSettingsFor(ctx); err == nil && settings.FQDN != nil {
			domains = append(domains, *settings.FQDN)
		}
	}

	filtered := domains[:0]
	for _, domain := range domains {
		if strings.TrimSpace(domain) != "" {
			filtered = append(filtered, domain)
		}
	}

	return filtered, nil
}

// u14DeleteTraefikCertificates deletes the certificates in one write, so
// acme.json gets one backup, as DeleteTraefikCertificate::run() does.
func u14DeleteTraefikCertificates(ctx context.Context, server *models.Server, certificateIDs []string) error {
	contents, exists, err := u14AcmeContents(ctx, server)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("The Traefik ACME file could not be found.")
	}
	updated, err := proxy.DeleteACMECertificates(contents, certificateIDs)
	if err != nil {
		return err
	}
	if err := u14WriteAcme(ctx, server, updated); err != nil {
		return err
	}
	proxyJSON := u14ProxyJSON(server)
	proxyJSON["certificates_restart_required"] = true

	return u14SaveProxyJSON(ctx, server, proxyJSON)
}

// u14WriteAcme writes acme.json and keeps the current file as a backup.
func u14WriteAcme(ctx context.Context, server *models.Server, contents string) error {
	proxyPath := u14ProxyPath(ctx, server)
	suffix := u14RandomHex(8)
	temporaryPath := strings.TrimSuffix(proxyPath, "/") + "/.acme.json.coolify-" + suffix
	backupScript, backupTemporary := proxy.E14ACMEBackupCommands(proxyPath, time.Now(), u14RandomHex(4))
	temporary := proxy.ShellQuote(temporaryPath)
	encoded := base64.StdEncoding.EncodeToString([]byte(contents))
	trap := proxy.ShellQuote("rm -f -- " + proxy.ShellQuote(temporaryPath) + " " + proxy.ShellQuote(backupTemporary))
	script := strings.Join([]string{
		"set -e",
		"trap " + trap + " EXIT",
		"umask 077",
		"echo " + proxy.ShellQuote(encoded) + " | base64 -d > " + temporary,
		"chmod 600 " + temporary,
		backupScript,
		"mv -- " + temporary + " " + proxy.ShellQuote(strings.TrimSuffix(proxyPath, "/")+"/acme.json"),
		proxy.E14ACMEPruneCommand(proxyPath),
	}, "; ")
	if _, err := u14RunSSH(ctx, server, []string{"sh -c " + proxy.ShellQuote(script)}, false); err != nil {
		return fmt.Errorf("write acme.json of server %d: %w", server.ID, err)
	}

	return nil
}

// u14ListTraefikBackups is ListTraefikAcmeBackups::run().
func u14ListTraefikBackups(ctx context.Context, server *models.Server) ([]proxy.E14ACMEBackup, error) {
	if server.ProxyType() != models.ProxyTraefik || !server.IsFunctional() {
		return []proxy.E14ACMEBackup{}, nil
	}
	output, err := u14RunSSH(ctx, server, []string{proxy.E14ACMEListCommand(u14ProxyPath(ctx, server))}, false)
	if err != nil {
		return nil, fmt.Errorf("list the acme.json backups of server %d: %w", server.ID, err)
	}

	return proxy.E14ACMEBackups(output), nil
}

// u14ResolveAcmeBackup checks a backup name against the backups on the server.
func u14ResolveAcmeBackup(ctx context.Context, server *models.Server, name string) (string, error) {
	if server.ProxyType() != models.ProxyTraefik {
		return "", fmt.Errorf("TLS certificates can only be managed for Traefik proxies.")
	}
	backups, err := u14ListTraefikBackups(ctx, server)
	if err != nil {
		return "", err
	}
	for _, backup := range backups {
		if backup.Name == name && proxy.E14ValidACMEBackupName(name) {
			return name, nil
		}
	}

	return "", fmt.Errorf("The selected acme.json backup could not be found.")
}

// u14RestoreTraefikAcmeBackup replaces acme.json with a backup and keeps the
// current file as a new backup.
func u14RestoreTraefikAcmeBackup(ctx context.Context, server *models.Server, name string) error {
	now := time.Now()
	script, _ := proxy.E14ACMERestoreScript(u14ProxyPath(ctx, server), name, now, u14RandomHex(4), u14RandomHex(8))
	if _, err := u14RunSSH(ctx, server, []string{"sh -c " + proxy.ShellQuote(script)}, false); err != nil {
		return fmt.Errorf("restore the acme.json backup of server %d: %w", server.ID, err)
	}
	proxyJSON := u14ProxyJSON(server)
	proxyJSON["certificates_restart_required"] = true

	return u14SaveProxyJSON(ctx, server, proxyJSON)
}

// u14RandomHex is bin2hex(random_bytes(n)).
func u14RandomHex(bytes int) string {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000000")))
	}

	return hex.EncodeToString(buffer)
}
