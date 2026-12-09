package database

import (
	"time"

	"go.laravel.com/crypt"

	"app/models"
)

// MongoResource builds the input of the MongoDB start from the models of M-07
// and the rows that belong to the database. The caller loads the environment
// with its project and passes the storages, certificates and environment
// variables, because their polymorphic owner arrives with M-16.
func NewMongoResource(
	database *models.StandaloneMongodb,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) MongoResource {
	resource := MongoResource{
		Resource: e10Resource(
			"standalone-mongodb",
			now,
			database.UUID,
			database.Name,
			database.Image,
			environment,
			network,
			server,
			database.PortsMappingsArray(),
			database.LimitsMemory,
			database.LimitsMemorySwap,
			database.LimitsMemorySwappiness,
			database.LimitsMemoryReservation,
			database.LimitsCpus,
			database.LimitsCpuset,
			database.LimitsCPUShares,
			HealthCheck{
				Enabled:     database.HealthCheckEnabled,
				Interval:    database.HealthCheckInterval,
				Timeout:     database.HealthCheckTimeout,
				Retries:     database.HealthCheckRetries,
				StartPeriod: database.HealthCheckStartPeriod,
			},
			database.EnableSSL,
			database.IsPublic,
			database.PublicPort,
			database.PublicPortTimeout,
			database.CustomDockerRunOptions,
			database.IncludeCoolifyDefaultVariables,
		),

		MongoUser:     database.MongoInitdbRootUsername,
		MongoPassword: database.MongoInitdbRootPassword.Value,
		MongoDatabase: database.MongoInitdbDatabase,
		MongoConf:     database.MongoConf,
		SSLMode:       database.SSLMode,
	}

	resource.PersistentStorages = e10PersistentStorages(storages)
	resource.FileStorages = e10FileStorages(files)
	resource.CACertificate, resource.CurrentCertificate = e10Certificates(certificates)
	resource.EnvironmentVariables = e10Variables(variables)

	return resource
}

// ClickhouseResource builds the input of the ClickHouse start from the models
// of M-08 and the rows that belong to the database.
func NewClickhouseResource(
	database *models.StandaloneClickhouse,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) ClickhouseResource {
	resource := ClickhouseResource{
		Resource: e10Resource(
			"standalone-clickhouse",
			now,
			database.UUID,
			database.Name,
			database.Image,
			environment,
			network,
			server,
			database.PortsMappingsArray(),
			database.LimitsMemory,
			database.LimitsMemorySwap,
			database.LimitsMemorySwappiness,
			database.LimitsMemoryReservation,
			database.LimitsCpus,
			database.LimitsCpuset,
			database.LimitsCPUShares,
			HealthCheck{
				Enabled:     database.HealthCheckEnabled,
				Interval:    database.HealthCheckInterval,
				Timeout:     database.HealthCheckTimeout,
				Retries:     database.HealthCheckRetries,
				StartPeriod: database.HealthCheckStartPeriod,
			},
			false,
			database.IsPublic,
			database.PublicPort,
			database.PublicPortTimeout,
			database.CustomDockerRunOptions,
			database.IncludeCoolifyDefaultVariables,
		),

		ClickhouseUser:     database.ClickhouseAdminUser,
		ClickhousePassword: database.ClickhouseAdminPassword.Value,
		ClickhouseDatabase: database.DatabaseName(),
	}

	resource.PersistentStorages = e10PersistentStorages(storages)
	resource.FileStorages = e10FileStorages(files)
	resource.CACertificate, resource.CurrentCertificate = e10Certificates(certificates)
	resource.EnvironmentVariables = e10Variables(variables)

	return resource
}

// e10Resource fills the fields that every engine shares.
func e10Resource(
	resourceType string,
	now time.Time,
	uuid, name, image string,
	environment *models.Environment,
	network string,
	server *models.Server,
	portsMappings []string,
	limitsMemory, limitsMemorySwap string,
	limitsMemorySwappiness int32,
	limitsMemoryReservation, limitsCpus string,
	limitsCpuset *string,
	limitsCPUShares int32,
	healthCheck HealthCheck,
	enableSSL, isPublic bool,
	publicPort, publicPortTimeout *int32,
	customDockerRunOptions *string,
	includeCoolifyDefaultVariables bool,
) Resource {
	resource := Resource{
		Type:            resourceType,
		Now:             now,
		UUID:            uuid,
		Name:            name,
		Image:           image,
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

		PortsMappings: portsMappings,

		LimitsMemory:            limitsMemory,
		LimitsMemorySwap:        limitsMemorySwap,
		LimitsMemorySwappiness:  limitsMemorySwappiness,
		LimitsMemoryReservation: limitsMemoryReservation,
		LimitsCpus:              limitsCpus,
		LimitsCpuset:            limitsCpuset,
		LimitsCpuShares:         limitsCPUShares,

		HealthCheck: healthCheck,

		EnableSSL: enableSSL,
		IsPublic:  isPublic,

		CustomDockerRunOptions: customDockerRunOptions,

		IncludeCoolifyDefaultVariables: includeCoolifyDefaultVariables,
	}
	if server.Settings != nil {
		resource.Server.DockerVersion = server.Settings.DockerVersion
	}
	if publicPort != nil {
		resource.PublicPort = publicPort
	}
	if publicPortTimeout != nil {
		resource.PublicPortTimeout = publicPortTimeout
	}

	return resource
}

func e10PersistentStorages(storages []models.LocalPersistentVolume) []PersistentStorage {
	if len(storages) == 0 {
		return nil
	}
	items := make([]PersistentStorage, 0, len(storages))
	for _, storage := range storages {
		items = append(items, PersistentStorage{
			Name:      storage.Name,
			HostPath:  storage.HostPath,
			MountPath: storage.MountPath,
		})
	}

	return items
}

func e10FileStorages(files []models.LocalFileVolume) []FileStorage {
	if len(files) == 0 {
		return nil
	}
	items := make([]FileStorage, 0, len(files))
	for _, file := range files {
		items = append(items, FileStorage{
			FsPath:      file.FsPath,
			MountPath:   e08StringValue(file.MountPath),
			Content:     e10EncryptedValue(file.Content),
			Chmod:       file.Chmod,
			Chown:       file.Chown,
			IsDirectory: file.IsDirectory,
		})
	}

	return items
}

func e10Certificates(certificates []models.SslCertificate) (*Certificate, *Certificate) {
	var caCertificate, currentCertificate *Certificate
	for index := range certificates {
		certificate := certificates[index]
		value := Certificate{
			CertificatePEM: e10EncryptedValue(certificate.SSLCertificate),
			PrivateKeyPEM:  e10EncryptedValue(certificate.SSLPrivateKey),
		}
		if certificate.IsCaCertificate {
			caCertificate = &value

			continue
		}
		currentCertificate = &value
	}

	return caCertificate, currentCertificate
}

func e10Variables(variables []models.EnvironmentVariable) []Variable {
	if len(variables) == 0 {
		return nil
	}
	items := make([]Variable, 0, len(variables))
	for _, variable := range variables {
		items = append(items, Variable{
			Key:                variable.Key,
			Value:              variable.PlainValue(),
			IsLiteral:          variable.IsLiteral,
			IsMultiline:        variable.IsMultiline,
			UsesLegacyEscaping: variable.UsesLegacyEscaping,
		})
	}

	return items
}

// e10EncryptedValue reads a decrypted column, empty when the column is NULL.
func e10EncryptedValue(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}
