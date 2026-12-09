package jobs

// J-04: RegenerateSslCertJob renews the certificates of the databases of a
// server that expire soon, and writes the new certificate and key as file
// storages so the next deployment mounts them.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/database"
	"app/models"
	"app/notifications"
)

// j04SSLValidityDays is the lifetime of a regenerated certificate.
const j04SSLValidityDays = 365

// j04SSLWarningDays is how long before expiry the scheduled job renews a
// certificate.
const j04SSLWarningDays = 14

// RegenerateSslCert is the Go port of RegenerateSslCertJob.
type RegenerateSslCert struct {
	// ServerID limits the run to one server.
	ServerID *int64 `json:"server_id"`
	// Force regenerates every certificate, also the ones that are still valid.
	Force bool `json:"force"`
	// TeamID is the team the job tells about the renewal. The scheduled run
	// passes none, as the PHP kernel does.
	TeamID *int64 `json:"team_id"`
	// AppURL builds the notification links.
	AppURL string `json:"app_url"`
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time `json:"-"`
}

func (RegenerateSslCert) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   3,
		Backoff: []time.Duration{60 * time.Second},
		Timeout: 5 * time.Minute,
	}
}

func (j RegenerateSslCert) Handle(ctx context.Context) error {
	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}

	query := model.Query[models.SslCertificate]().WhereEq("is_ca_certificate", false)
	if j.ServerID != nil {
		query = query.WhereEq("server_id", *j.ServerID)
	}
	if !j.Force {
		query = query.WhereLe("valid_until", now.AddDate(0, 0, j04SSLWarningDays))
	}

	regenerated := make([]notifications.SslResource, 0)
	for certificate, err := range query.Cursor(ctx) {
		if err != nil {
			return fmt.Errorf("list the certificates: %w", err)
		}

		ca, err := j04ServerCaCertificate(ctx, certificate.ServerID)
		if err != nil {
			return err
		}
		if ca == nil {
			slog.ErrorContext(ctx, "no CA certificate found for the server", "server_id", certificate.ServerID)

			continue
		}

		renewed, err := j04RegenerateCertificate(ctx, &certificate, ca, now)
		if err != nil {
			slog.ErrorContext(ctx, "failed to regenerate an SSL certificate", "certificate_id", certificate.ID, "error", err)

			continue
		}

		if j.TeamID != nil {
			if resource, ok := j04SSLResource(ctx, renewed.ResourceType, renewed.ResourceID); ok {
				regenerated = append(regenerated, resource)
			}
		}
	}

	if len(regenerated) == 0 || j.TeamID == nil {
		return nil
	}

	team, err := model.Find[models.Team](ctx, *j.TeamID)
	if err != nil {
		return fmt.Errorf("load team %d: %w", *j.TeamID, err)
	}

	return notifications.Queue(ctx, &team, notifications.NewSslExpiration(regenerated, j.AppURL))
}

// j04ServerCaCertificate is the CA certificate that signs the certificates of
// a server.
func j04ServerCaCertificate(ctx context.Context, serverID int64) (*models.SslCertificate, error) {
	ca, err := model.Query[models.SslCertificate]().
		WhereEq("server_id", serverID).
		WhereEq("is_ca_certificate", true).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the CA certificate of server %d: %w", serverID, err)
	}

	return &ca, nil
}

// j04RegenerateCertificate signs a new certificate with the CA and replaces the
// stored row and its file storages, as SslHelper::generateSslCertificate does.
func j04RegenerateCertificate(ctx context.Context, certificate *models.SslCertificate, ca *models.SslCertificate, now time.Time) (models.SslCertificate, error) {
	if certificate.SSLCertificate == nil || ca.SSLCertificate == nil || ca.SSLPrivateKey == nil {
		return models.SslCertificate{}, fmt.Errorf("certificate %d or its CA has no key material", certificate.ID)
	}

	server, err := model.Find[models.Server](ctx, certificate.ServerID)
	if err != nil {
		return models.SslCertificate{}, fmt.Errorf("load server %d: %w", certificate.ServerID, err)
	}

	generated, err := database.GenerateServerCertificate(
		certificate.CommonName,
		server.IP,
		ca.SSLCertificate.Value,
		ca.SSLPrivateKey.Value,
		now,
	)
	if err != nil {
		return models.SslCertificate{}, err
	}

	// PHP replaces the row: the old certificate of the resource is deleted and
	// a new one is created, so the id changes.
	if _, err := model.Query[models.SslCertificate]().
		WhereEq("resource_type", certificate.ResourceType).
		WhereEq("resource_id", certificate.ResourceID).
		WhereEq("server_id", certificate.ServerID).
		Delete(ctx); err != nil {
		return models.SslCertificate{}, fmt.Errorf("delete the old certificate: %w", err)
	}

	validUntil := now.AddDate(0, 0, j04SSLValidityDays)
	renewed := models.SslCertificate{
		SSLCertificate:          j04EncryptedPtr(generated.CertificatePEM),
		SSLPrivateKey:           j04EncryptedPtr(generated.PrivateKeyPEM),
		ConfigurationDir:        certificate.ConfigurationDir,
		MountPath:               certificate.MountPath,
		ResourceType:            certificate.ResourceType,
		ResourceID:              certificate.ResourceID,
		ServerID:                certificate.ServerID,
		CommonName:              certificate.CommonName,
		SubjectAlternativeNames: certificate.SubjectAlternativeNames,
		ValidUntil:              validUntil,
		IsCaCertificate:         false,
	}
	if err := model.Create(ctx, &renewed); err != nil {
		return models.SslCertificate{}, fmt.Errorf("store the new certificate: %w", err)
	}

	if certificate.ConfigurationDir == nil || certificate.MountPath == nil || certificate.ResourceType == nil || certificate.ResourceID == nil {
		return renewed, nil
	}

	if err := j04WriteCertificateFiles(ctx, &renewed, generated); err != nil {
		return renewed, err
	}

	return renewed, nil
}

// j04WriteCertificateFiles replaces the file storages that mount the
// certificate into the database container.
func j04WriteCertificateFiles(ctx context.Context, certificate *models.SslCertificate, generated database.Certificate) error {
	configurationDir := *certificate.ConfigurationDir
	mountPath := *certificate.MountPath
	resourceType := *certificate.ResourceType
	resourceID := *certificate.ResourceID

	mounted := []string{
		mountPath + "/server.crt",
		mountPath + "/server.key",
		mountPath + "/server.pem",
	}
	if _, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", resourceType).
		WhereEq("resource_id", resourceID).
		WhereIn("mount_path", mounted).
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the old certificate files: %w", err)
	}

	files := make([]models.LocalFileVolume, 0, 2)
	if certificate.RequiresPemKeyFile() {
		files = append(files, j04CertificateFile(resourceType, resourceID,
			configurationDir+"/ssl/server.pem", mountPath+"/server.pem",
			generated.CertificatePEM+"\n"+generated.PrivateKeyPEM, "600"))
	} else {
		files = append(files,
			j04CertificateFile(resourceType, resourceID,
				configurationDir+"/ssl/server.crt", mountPath+"/server.crt",
				generated.CertificatePEM, "644"),
			j04CertificateFile(resourceType, resourceID,
				configurationDir+"/ssl/server.key", mountPath+"/server.key",
				generated.PrivateKeyPEM, "600"),
		)
	}

	for index := range files {
		if err := model.Create(ctx, &files[index]); err != nil {
			return fmt.Errorf("store the certificate file %s: %w", files[index].FsPath, err)
		}
	}

	return nil
}

// j04EncryptedPtr wraps a plaintext in the encrypted column type.
func j04EncryptedPtr(value string) *crypt.Encrypted[string] {
	return &crypt.Encrypted[string]{Value: value}
}

func j04CertificateFile(resourceType string, resourceID int64, fsPath, mountPath, content, chmod string) models.LocalFileVolume {
	return models.LocalFileVolume{
		FsPath:       fsPath,
		MountPath:    &mountPath,
		Content:      j04EncryptedPtr(content),
		ResourceType: &resourceType,
		ResourceID:   &resourceID,
		IsDirectory:  false,
		Chmod:        &chmod,
	}
}

// j04SSLResource reads the resource a renewed certificate belongs to, for the
// renewal notification.
func j04SSLResource(ctx context.Context, resourceType *string, resourceID *int64) (notifications.SslResource, bool) {
	if resourceType == nil || resourceID == nil {
		return notifications.SslResource{}, false
	}

	table, ok := j04MorphTable(*resourceType)
	if !ok {
		return notifications.SslResource{}, false
	}

	name, err := db.SelectOne[string](ctx, `select "name" from "`+table+`" where "id" = ?`, *resourceID)
	if err != nil {
		return notifications.SslResource{}, false
	}
	uuid, err := db.SelectOne[string](ctx, `select "uuid" from "`+table+`" where "id" = ?`, *resourceID)
	if err != nil {
		return notifications.SslResource{}, false
	}
	environmentID, err := db.SelectOne[int64](ctx, `select "environment_id" from "`+table+`" where "id" = ?`, *resourceID)
	if err != nil {
		return notifications.SslResource{Name: name, UUID: uuid}, true
	}

	resource := notifications.SslResource{Name: name, UUID: uuid}

	environmentUUID, err := db.SelectOne[string](ctx, `select "uuid" from "environments" where "id" = ?`, environmentID)
	if err != nil {
		return resource, true
	}
	resource.EnvironmentUUID = environmentUUID

	projectID, err := db.SelectOne[int64](ctx, `select "project_id" from "environments" where "id" = ?`, environmentID)
	if err != nil {
		return resource, true
	}
	if projectUUID, err := db.SelectOne[string](ctx, `select "uuid" from "projects" where "id" = ?`, projectID); err == nil {
		resource.ProjectUUID = projectUUID
	}

	return resource, true
}

// j04MorphTable maps the certificate's resource_type to its table.
func j04MorphTable(morph string) (string, bool) {
	tables := map[string]string{
		models.StandalonePostgresqlMorphName: "standalone_postgresqls",
		models.StandaloneMysqlMorphName:      "standalone_mysqls",
		models.StandaloneMariadbMorphName:    "standalone_mariadbs",
		models.StandaloneMongodbMorphName:    "standalone_mongodbs",
		models.StandaloneRedisMorphName:      "standalone_redis",
		models.StandaloneKeydbMorphName:      "standalone_keydbs",
		models.StandaloneDragonflyMorphName:  "standalone_dragonflies",
		models.StandaloneClickhouseMorphName: "standalone_clickhouses",
		models.StandaloneSqliteMorphName:     "standalone_sqlites",
	}
	table, ok := tables[morph]

	return table, ok
}
