package database

import (
	"time"

	"go.laravel.com/crypt"

	"app/models"
)

// PostgresResource builds the input of the PostgreSQL start from the models of
// M-07 and the rows that belong to the database. The caller loads the
// environment with its project and passes the storages, certificates and
// environment variables, because their polymorphic owner arrives with M-16.
func PostgresResource(
	database *models.StandalonePostgresql,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) Resource {
	resource := Resource{
		Type:            "standalone-postgresql",
		Now:             now,
		UUID:            database.UUID,
		Name:            database.Name,
		Image:           database.Image,
		ProjectName:     e08ProjectName(environment),
		EnvironmentName: e08EnvironmentName(environment),
		Network:         network,
		Server: Server{
			UUID:         server.UUID,
			Name:         server.Name,
			IP:           server.IP,
			User:         server.User,
			IsFunctional: server.IsFunctional(),
		},

		PostgresUser:     database.PostgresUser,
		PostgresPassword: database.PostgresPassword.Value,
		PostgresDatabase: database.PostgresDb,
		PostgresConf:     database.PostgresConf,
		PostgresInitdb:   database.PostgresInitdbArgs,
		PostgresAuth:     database.PostgresHostAuthMethod,

		PortsMappings: database.PortsMappingsArray(),

		LimitsMemory:            database.LimitsMemory,
		LimitsMemorySwap:        database.LimitsMemorySwap,
		LimitsMemorySwappiness:  database.LimitsMemorySwappiness,
		LimitsMemoryReservation: database.LimitsMemoryReservation,
		LimitsCpus:              database.LimitsCpus,
		LimitsCpuset:            database.LimitsCpuset,
		LimitsCpuShares:         database.LimitsCPUShares,

		HealthCheck: HealthCheck{
			Enabled:     database.HealthCheckEnabled,
			Interval:    database.HealthCheckInterval,
			Timeout:     database.HealthCheckTimeout,
			Retries:     database.HealthCheckRetries,
			StartPeriod: database.HealthCheckStartPeriod,
		},

		EnableSSL: database.EnableSSL,
		IsPublic:  database.IsPublic,

		CustomDockerRunOptions: database.CustomDockerRunOptions,

		IncludeCoolifyDefaultVariables: database.IncludeCoolifyDefaultVariables,
	}
	if server.Settings != nil {
		resource.Server.DockerVersion = server.Settings.DockerVersion
	}
	if database.PublicPort != nil {
		resource.PublicPort = database.PublicPort
	}
	if database.PublicPortTimeout != nil {
		resource.PublicPortTimeout = database.PublicPortTimeout
	}
	if database.InitScripts != nil {
		resource.InitScripts = e08InitScripts(database.InitScripts.V)
	}
	for _, storage := range storages {
		resource.PersistentStorages = append(resource.PersistentStorages, PersistentStorage{
			Name:      storage.Name,
			HostPath:  storage.HostPath,
			MountPath: storage.MountPath,
		})
	}
	for _, file := range files {
		resource.FileStorages = append(resource.FileStorages, FileStorage{
			FsPath:      file.FsPath,
			MountPath:   e08StringValue(file.MountPath),
			Content:     e08EncryptedValue(file.Content),
			Chmod:       file.Chmod,
			Chown:       file.Chown,
			IsDirectory: file.IsDirectory,
		})
	}
	for index := range certificates {
		certificate := certificates[index]
		value := Certificate{
			CertificatePEM: e08EncryptedValue(certificate.SSLCertificate),
			PrivateKeyPEM:  e08EncryptedValue(certificate.SSLPrivateKey),
		}
		if certificate.IsCaCertificate {
			resource.CACertificate = &value

			continue
		}
		resource.CurrentCertificate = &value
	}
	for _, variable := range variables {
		resource.EnvironmentVariables = append(resource.EnvironmentVariables, Variable{
			Key:                variable.Key,
			Value:              variable.PlainValue(),
			IsLiteral:          variable.IsLiteral,
			IsMultiline:        variable.IsMultiline,
			UsesLegacyEscaping: variable.UsesLegacyEscaping,
		})
	}

	return resource
}

func e08InitScripts(items []any) []InitScript {
	scripts := make([]InitScript, 0, len(items))
	for _, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			continue
		}
		filename, _ := fields["filename"].(string)
		content, _ := fields["content"].(string)
		if filename == "" {
			continue
		}
		scripts = append(scripts, InitScript{Filename: filename, Content: content})
	}

	return scripts
}

func e08ProjectName(environment *models.Environment) string {
	if environment == nil || environment.Project == nil {
		return ""
	}

	return environment.Project.Name
}

func e08EnvironmentName(environment *models.Environment) string {
	if environment == nil {
		return ""
	}

	return environment.Name
}

func e08StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// e08EncryptedValue reads a decrypted column, empty when the column is NULL.
func e08EncryptedValue(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}
