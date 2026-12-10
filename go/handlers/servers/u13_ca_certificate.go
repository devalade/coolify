package servers

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/database"
	"app/jobs"
	"app/models"
)

// U13Certificate is the CA certificate shown by the screen.
type U13Certificate struct {
	Exists     bool   `json:"exists"`
	CommonName string `json:"commonName"`
	ValidUntil string `json:"validUntil"`
	Status     string `json:"status"`
	StatusType string `json:"statusType"`
	Content    string `json:"content"`
}

// U13CaCertificatePageProps are the props of the CA certificate screen.
type U13CaCertificatePageProps struct {
	Server      U13ServerSummary `json:"server"`
	Certificate U13Certificate   `json:"certificate"`
	CanManage   bool             `json:"canManage"`
	MountPath   string           `json:"mountPath"`
}

// u13CaCertificateMount is the read-only mount that the screen documents, as
// the PHP view does.
const u13CaCertificateMount = "- /data/coolify/ssl/coolify-ca.crt:/etc/ssl/certs/coolify-ca.crt:ro"

// U13CaCertificateShow answers GET /server/{server_uuid}/ca-certificate, the
// screen of App\Livewire\Server\CaCertificate\Show.
func U13CaCertificateShow(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}

	certificate, err := u13CaCertificate(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	props := U13Certificate{}
	if certificate != nil {
		props.Exists = true
		props.CommonName = certificate.CommonName
		props.ValidUntil = certificate.ValidUntil.UTC().Format(time.RFC3339)
		props.Status, props.StatusType = u13CertificateStatus(certificate.ValidUntil, time.Now())
		if certificate.SSLCertificate != nil {
			props.Content = certificate.SSLCertificate.Value
		}
	}

	return inertia.Render("Server/CaCertificate", inertia.Props{
		"server":      u13Summary(server),
		"certificate": props,
		"canManage":   canManage,
		"mountPath":   u13CaCertificateMount,
	})
}

// U13CaCertificateRequest is the editor of the CA certificate.
type U13CaCertificateRequest struct {
	Certificate string `json:"certificate"`
}

// U13CaCertificateStore answers POST /server/{server_uuid}/ca-certificate: save
// a pasted certificate for the CA key of the server.
func U13CaCertificateStore(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u13RequireManage(r, server); response != nil {
		return response
	}

	form, err := r.Validate[U13CaCertificateRequest]()
	if err != nil {
		return web.Fail(err)
	}
	content := strings.TrimSpace(form.Certificate)
	if content == "" {
		return web.Invalid("certificate", "Certificate content cannot be empty.")
	}
	parsed, message := u13ParseCertificate(content)
	if message != "" {
		return web.Invalid("certificate", message)
	}
	cleaned := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: parsed.Raw}))

	certificate, err := u13CaCertificate(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if certificate == nil {
		u13FlashToast(r, "error", "This server has no CA certificate to replace. Regenerate it first.")

		return web.Back()
	}
	if certificate.SSLPrivateKey == nil || !u13CertificateMatchesKey(parsed, certificate.SSLPrivateKey.Value) {
		return web.Invalid("certificate", "This certificate does not match the CA private key of this server. Coolify signs database certificates with that key, so clients would fail with a certificate signature error.")
	}

	if err := models.F14Update(r.Context(), certificate, db.Values{
		"ssl_certificate": &crypt.Encrypted[string]{Value: cleaned},
	}); err != nil {
		return web.Fail(fmt.Errorf("store the CA certificate of server %d: %w", server.ID, err))
	}
	u13WriteCaCertificate(r.Context(), server, cleaned)
	u13DispatchRegenerate(r, server)
	audit.LogRequest(r, "ui.server.ca_certificate.updated", u13AuditContext(server), "")

	u13FlashToast(r, "success", "CA Certificate saved successfully.")

	return web.Back()
}

// U13CaCertificateRegenerate answers POST
// /server/{server_uuid}/ca-certificate/regenerate: replace the CA certificate
// and its key with a newly generated pair.
func U13CaCertificateRegenerate(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u13RequireManage(r, server); response != nil {
		return response
	}

	generated, err := database.GenerateCACertificate("Coolify CA Certificate", time.Now())
	if err != nil {
		return web.Fail(fmt.Errorf("generate the CA certificate of server %d: %w", server.ID, err))
	}

	if _, err := model.Query[models.SslCertificate]().
		WhereEq("server_id", server.ID).
		WhereEq("is_ca_certificate", true).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("delete the old CA certificate of server %d: %w", server.ID, err))
	}
	certificate := models.SslCertificate{
		ServerID:        server.ID,
		CommonName:      "Coolify CA Certificate",
		ValidUntil:      time.Now().AddDate(0, 0, 3650),
		IsCaCertificate: true,
		SSLCertificate:  &crypt.Encrypted[string]{Value: generated.CertificatePEM},
		SSLPrivateKey:   &crypt.Encrypted[string]{Value: generated.PrivateKeyPEM},
	}
	if err := model.Create(r.Context(), &certificate); err != nil {
		return web.Fail(fmt.Errorf("store the CA certificate of server %d: %w", server.ID, err))
	}

	u13WriteCaCertificate(r.Context(), server, generated.CertificatePEM)
	u13DispatchRegenerate(r, server)
	audit.LogRequest(r, "ui.server.ca_certificate.regenerated", u13AuditContext(server), "")

	u13FlashToast(r, "success", "CA Certificate regenerated successfully.")

	return web.Back()
}

// u13CaCertificate loads the CA certificate row of the server.
func u13CaCertificate(ctx context.Context, serverID int64) (*models.SslCertificate, error) {
	certificate, err := model.Query[models.SslCertificate]().
		WhereEq("server_id", serverID).
		WhereEq("is_ca_certificate", true).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the CA certificate of server %d: %w", serverID, err)
	}

	return &certificate, nil
}

// u13ParseCertificate reads a PEM certificate and returns why it is invalid,
// or "" when it is.
func u13ParseCertificate(content string) (*x509.Certificate, string) {
	block, _ := pem.Decode([]byte(content))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, "Invalid certificate format."
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, "Invalid certificate format."
	}

	return certificate, ""
}

// u13CertificateMatchesKey reports whether the certificate belongs to the
// stored CA private key, as openssl_x509_check_private_key does.
func u13CertificateMatchesKey(certificate *x509.Certificate, keyPEM string) bool {
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil {
		return false
	}
	var key any
	var err error
	switch keyBlock.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(keyBlock.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	default:
		return false
	}
	if err != nil {
		return false
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return false
	}
	certificateKey, err := x509.MarshalPKIXPublicKey(certificate.PublicKey)
	if err != nil {
		return false
	}
	privateKey, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return false
	}

	return bytes.Equal(certificateKey, privateKey)
}

// u13WriteCaCertificate writes the CA file on the server. The save succeeds
// even when the server is unreachable, as the PHP remote_process call only
// queues the write.
func u13WriteCaCertificate(ctx context.Context, server *models.Server, certificate string) {
	if server.Settings != nil && !server.Settings.IsReachable {
		return
	}
	commands := database.CACertificateFileCommands(certificate, database.BaseConfigurationDir)
	if err := u13RunCommands(ctx, server, commands); err != nil {
		slog.WarnContext(ctx, "failed to write the CA certificate", "server_id", server.ID, "error", err)
	}
}

// u13DispatchRegenerate queues RegenerateSslCertJob with force_regeneration, as
// the PHP screen does after a change.
func u13DispatchRegenerate(r *web.Request, server *models.Server) {
	serverID := server.ID
	if _, err := queue.Dispatch(r, jobs.RegenerateSslCert{ServerID: &serverID, Force: true}); err != nil {
		slog.WarnContext(r.Context(), "failed to queue the certificate regeneration", "server_id", server.ID, "error", err)
	}
}

// u13AuditContext identifies the server without ever carrying key material.
func u13AuditContext(server *models.Server) map[string]any {
	return map[string]any{
		"team_id":     server.TeamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}
}
