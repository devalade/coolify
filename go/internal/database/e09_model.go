package database

import (
	"time"

	"app/models"
)

// MysqlResourceFromModels builds the input of the MySQL start from the models
// of M-07 and the rows that belong to the database. The caller loads the
// environment with its project and passes the storages, certificates and
// environment variables, because their polymorphic owner arrives with M-16.
func MysqlResourceFromModels(
	database *models.StandaloneMysql,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) MysqlResource {
	resource := e09ServerResource(Resource{
		Type:            "standalone-mysql",
		Now:             now,
		UUID:            database.UUID,
		Name:            database.Name,
		Image:           database.Image,
		ProjectName:     e08ProjectName(environment),
		EnvironmentName: e08EnvironmentName(environment),
		Network:         network,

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
	}, server, storages, files, certificates, variables)

	if database.PublicPort != nil {
		resource.PublicPort = database.PublicPort
	}
	if database.PublicPortTimeout != nil {
		resource.PublicPortTimeout = database.PublicPortTimeout
	}

	return MysqlResource{
		Resource: resource,

		MysqlRootPassword: database.MysqlRootPassword.Value,
		MysqlUser:         database.MysqlUser,
		MysqlDatabase:     database.MysqlDatabase,
		MysqlPassword:     database.MysqlPassword.Value,
		MysqlConf:         database.MysqlConf,
	}
}

// MariadbResourceFromModels builds the input of the MariaDB start.
func MariadbResourceFromModels(
	database *models.StandaloneMariadb,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) MariadbResource {
	resource := e09ServerResource(Resource{
		Type:            "standalone-mariadb",
		Now:             now,
		UUID:            database.UUID,
		Name:            database.Name,
		Image:           database.Image,
		ProjectName:     e08ProjectName(environment),
		EnvironmentName: e08EnvironmentName(environment),
		Network:         network,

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
	}, server, storages, files, certificates, variables)

	if database.PublicPort != nil {
		resource.PublicPort = database.PublicPort
	}
	if database.PublicPortTimeout != nil {
		resource.PublicPortTimeout = database.PublicPortTimeout
	}

	return MariadbResource{
		Resource: resource,

		MariadbRootPassword: database.MariadbRootPassword.Value,
		MariadbUser:         database.MariadbUser,
		MariadbDatabase:     database.MariadbDatabase,
		MariadbPassword:     database.MariadbPassword.Value,
		MariadbConf:         database.MariadbConf,
	}
}

// e09ServerResource adds the server and the rows that belong to the database to
// a resource. It is the part of e08PostgresResource that every standalone
// database shares.
func e09ServerResource(
	resource Resource,
	server *models.Server,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
) Resource {
	resource.Server = Server{
		UUID:         server.UUID,
		Name:         server.Name,
		IP:           server.IP,
		User:         server.User,
		IsFunctional: server.IsFunctional(),
	}
	if server.Settings != nil {
		resource.Server.DockerVersion = server.Settings.DockerVersion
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
