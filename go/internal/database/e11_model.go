package database

import (
	"regexp"
	"time"

	"app/models"
)

// e11ModelFields are the per-engine columns that the start of a Redis-family
// database reads. The shared columns come from the server, environment and
// relation rows.
type e11ModelFields struct {
	Type     string
	UUID     string
	Name     string
	Image    string
	Conf     *string
	Password string

	PortsMappings []string

	LimitsMemory            string
	LimitsMemorySwap        string
	LimitsMemorySwappiness  int32
	LimitsMemoryReservation string
	LimitsCpus              string
	LimitsCpuset            *string
	LimitsCpuShares         int32

	HealthCheck HealthCheck

	EnableSSL              bool
	IsPublic               bool
	PublicPort             *int32
	PublicPortTimeout      *int32
	CustomDockerRunOptions *string

	LegacyPasswordQuoting          bool
	IncludeCoolifyDefaultVariables bool
}

// RedisResource builds the input of the Redis start from the models of M-07 and
// M-08 and the rows that belong to the database. The caller loads the
// environment with its project and passes the storages, certificates and
// environment variables, because their polymorphic owner arrives with M-16.
func RedisResource(
	database *models.StandaloneRedis,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) E11Resource {
	return e11ResourceFromModels(server, environment, network, storages, files, certificates, variables,
		e11ModelFields{
			Type:     E11RedisType,
			UUID:     database.UUID,
			Name:     database.Name,
			Image:    database.Image,
			Conf:     database.RedisConf,
			Password: e11VariableValue(variables, "REDIS_PASSWORD"),

			PortsMappings: database.PortsMappingsArray(),

			LimitsMemory:            database.LimitsMemory,
			LimitsMemorySwap:        database.LimitsMemorySwap,
			LimitsMemorySwappiness:  database.LimitsMemorySwappiness,
			LimitsMemoryReservation: database.LimitsMemoryReservation,
			LimitsCpus:              database.LimitsCpus,
			LimitsCpuset:            database.LimitsCpuset,
			LimitsCpuShares:         database.LimitsCPUShares,

			HealthCheck: e11HealthCheckFromModel(database.HealthCheck()),

			EnableSSL:              database.EnableSSL,
			IsPublic:               database.IsPublic,
			PublicPort:             database.PublicPort,
			PublicPortTimeout:      database.PublicPortTimeout,
			CustomDockerRunOptions: database.CustomDockerRunOptions,

			LegacyPasswordQuoting:          database.LegacyPasswordQuoting,
			IncludeCoolifyDefaultVariables: database.IncludeCoolifyDefaultVariables,
		}, now)
}

// KeydbResource builds the input of the KeyDB start.
func KeydbResource(
	database *models.StandaloneKeydb,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) E11Resource {
	return e11ResourceFromModels(server, environment, network, storages, files, certificates, variables,
		e11ModelFields{
			Type:     E11KeydbType,
			UUID:     database.UUID,
			Name:     database.Name,
			Image:    database.Image,
			Conf:     database.KeydbConf,
			Password: database.KeydbPassword.Value,

			PortsMappings: database.PortsMappingsArray(),

			LimitsMemory:            database.LimitsMemory,
			LimitsMemorySwap:        database.LimitsMemorySwap,
			LimitsMemorySwappiness:  database.LimitsMemorySwappiness,
			LimitsMemoryReservation: database.LimitsMemoryReservation,
			LimitsCpus:              database.LimitsCpus,
			LimitsCpuset:            database.LimitsCpuset,
			LimitsCpuShares:         database.LimitsCPUShares,

			HealthCheck: e11HealthCheckFromModel(database.HealthCheck()),

			EnableSSL:              database.EnableSSL,
			IsPublic:               database.IsPublic,
			PublicPort:             database.PublicPort,
			PublicPortTimeout:      database.PublicPortTimeout,
			CustomDockerRunOptions: database.CustomDockerRunOptions,

			LegacyPasswordQuoting:          database.LegacyPasswordQuoting,
			IncludeCoolifyDefaultVariables: database.IncludeCoolifyDefaultVariables,
		}, now)
}

// DragonflyResource builds the input of the Dragonfly start.
func DragonflyResource(
	database *models.StandaloneDragonfly,
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	now time.Time,
) E11Resource {
	return e11ResourceFromModels(server, environment, network, storages, files, certificates, variables,
		e11ModelFields{
			Type:     E11DragonflyType,
			UUID:     database.UUID,
			Name:     database.Name,
			Image:    database.Image,
			Password: database.DragonflyPassword.Value,

			PortsMappings: database.PortsMappingsArray(),

			LimitsMemory:            database.LimitsMemory,
			LimitsMemorySwap:        database.LimitsMemorySwap,
			LimitsMemorySwappiness:  database.LimitsMemorySwappiness,
			LimitsMemoryReservation: database.LimitsMemoryReservation,
			LimitsCpus:              database.LimitsCpus,
			LimitsCpuset:            database.LimitsCpuset,
			LimitsCpuShares:         database.LimitsCPUShares,

			HealthCheck: e11HealthCheckFromModel(database.HealthCheck()),

			EnableSSL:              database.EnableSSL,
			IsPublic:               database.IsPublic,
			PublicPort:             database.PublicPort,
			PublicPortTimeout:      database.PublicPortTimeout,
			CustomDockerRunOptions: database.CustomDockerRunOptions,

			LegacyPasswordQuoting:          database.LegacyPasswordQuoting,
			IncludeCoolifyDefaultVariables: database.IncludeCoolifyDefaultVariables,
		}, now)
}

// e11ResourceFromModels assembles the resource that the start engine sees.
func e11ResourceFromModels(
	server *models.Server,
	environment *models.Environment,
	network string,
	storages []models.LocalPersistentVolume,
	files []models.LocalFileVolume,
	certificates []models.SslCertificate,
	variables []models.EnvironmentVariable,
	fields e11ModelFields,
	now time.Time,
) E11Resource {
	resource := E11Resource{
		Type:            fields.Type,
		Now:             now,
		UUID:            fields.UUID,
		Name:            fields.Name,
		Image:           fields.Image,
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

		Conf:                  fields.Conf,
		Password:              fields.Password,
		LegacyPasswordQuoting: fields.LegacyPasswordQuoting,

		PortsMappings: fields.PortsMappings,

		LimitsMemory:            fields.LimitsMemory,
		LimitsMemorySwap:        fields.LimitsMemorySwap,
		LimitsMemorySwappiness:  fields.LimitsMemorySwappiness,
		LimitsMemoryReservation: fields.LimitsMemoryReservation,
		LimitsCpus:              fields.LimitsCpus,
		LimitsCpuset:            fields.LimitsCpuset,
		LimitsCpuShares:         fields.LimitsCpuShares,

		HealthCheck: fields.HealthCheck,

		EnableSSL:              fields.EnableSSL,
		IsPublic:               fields.IsPublic,
		PublicPort:             fields.PublicPort,
		PublicPortTimeout:      fields.PublicPortTimeout,
		CustomDockerRunOptions: fields.CustomDockerRunOptions,

		IncludeCoolifyDefaultVariables: fields.IncludeCoolifyDefaultVariables,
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
		resource.EnvironmentVariables = append(resource.EnvironmentVariables, e11VariableFromModel(variable))
	}

	return resource
}

// e11VariableFromModel converts a variable row. The row value is the resolved
// one: shared variables and remote secret references are substituted by the
// caller.
func e11VariableFromModel(variable models.EnvironmentVariable) E11Variable {
	value := variable.PlainValue()

	return E11Variable{
		Key:                variable.Key,
		Value:              value,
		IsLiteral:          variable.IsLiteral,
		IsMultiline:        variable.IsMultiline,
		UsesLegacyEscaping: variable.UsesLegacyEscaping,
		FromSecretManager:  !variable.IsLiteral && e11RemoteSecretReferencePattern.MatchString(value),
	}
}

// e11RemoteSecretReferencePattern is the {{vault.KEY}} reference of the PHP
// RemoteSecretReferences.
var e11RemoteSecretReferencePattern = regexp.MustCompile(`{{\s*vault\.([A-Za-z0-9_]+)\s*}}`)

// e11VariableValue is the value of the first variable with the key, empty when
// the resource has none.
func e11VariableValue(variables []models.EnvironmentVariable, key string) string {
	for _, variable := range variables {
		if variable.Key == key {
			return variable.PlainValue()
		}
	}

	return ""
}

// e11HealthCheckFromModel converts the health check columns.
func e11HealthCheckFromModel(healthCheck models.StandaloneDatabaseHealthCheck) HealthCheck {
	return HealthCheck{
		Enabled:     healthCheck.Enabled,
		Interval:    healthCheck.Interval,
		Timeout:     healthCheck.Timeout,
		Retries:     healthCheck.Retries,
		StartPeriod: healthCheck.StartPeriod,
	}
}
