package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
)

// e09CertificateMountPaths are the certificate files that a database without
// SSL must not keep as file storages.
var e09CertificateMountPaths = []string{
	e09MySQLCertsMountPath + "/server.crt",
	e09MySQLCertsMountPath + "/server.key",
}

// StartMysql starts a standalone MySQL database: it writes the Compose file,
// the README and the custom configuration, pulls the image, recreates the
// container, and refreshes the stored status. A public database then gets its
// TCP proxy.
func StartMysql(ctx context.Context, transport Transport, resource MysqlResource) (StartResult, error) {
	conf := resource.MysqlConf

	return e09StartMySQLFamily(ctx, transport, resource.Resource, conf, func(r Resource) (string, error) {
		return MysqlComposeFile(MysqlResource{
			Resource:          r,
			MysqlRootPassword: resource.MysqlRootPassword,
			MysqlUser:         resource.MysqlUser,
			MysqlDatabase:     resource.MysqlDatabase,
			MysqlPassword:     resource.MysqlPassword,
			MysqlConf:         resource.MysqlConf,
		})
	})
}

// StartMariadb starts a standalone MariaDB database, as StartMysql does for
// MySQL.
func StartMariadb(ctx context.Context, transport Transport, resource MariadbResource) (StartResult, error) {
	conf := resource.MariadbConf

	return e09StartMySQLFamily(ctx, transport, resource.Resource, conf, func(r Resource) (string, error) {
		return MariadbComposeFile(MariadbResource{
			Resource:            r,
			MariadbRootPassword: resource.MariadbRootPassword,
			MariadbUser:         resource.MariadbUser,
			MariadbDatabase:     resource.MariadbDatabase,
			MariadbPassword:     resource.MariadbPassword,
			MariadbConf:         resource.MariadbConf,
		})
	})
}

// e09StartMySQLFamily is the start that MySQL and MariaDB share. The compose
// closure builds the Compose file from the resource after the certificate
// files are part of its file storages.
func e09StartMySQLFamily(
	ctx context.Context,
	transport Transport,
	base Resource,
	conf *string,
	compose func(Resource) (string, error),
) (StartResult, error) {
	if !base.Server.IsFunctional {
		return StartResult{}, errors.New("server is not functional")
	}
	now := base.Now
	if now.IsZero() {
		now = time.Now()
	}
	resource := base
	workdir := resource.ConfigurationDir()

	commands := []string{
		"echo 'Starting database.'",
		"echo 'Creating directories.'",
		"mkdir -p " + workdir,
		"echo 'Directories created successfully.'",
	}

	files := append([]FileStorage(nil), resource.FileStorages...)
	if !resource.EnableSSL {
		commands = append(commands, "rm -rf "+workdir+"/ssl")
		files = e09WithoutCertificateFiles(files)
	} else {
		commands = append(commands, "echo 'Setting up SSL for this database.'", "mkdir -p "+workdir+"/ssl")
		if resource.CACertificate == nil || resource.CACertificate.CertificatePEM == "" || resource.CACertificate.PrivateKeyPEM == "" {
			return StartResult{}, e08ErrNoCertificate
		}
		commands = append(commands, CACertificateFileCommands(resource.CACertificate.CertificatePEM, BaseConfigurationDir)...)

		if resource.CurrentCertificate == nil {
			commands = append(commands, "echo 'No SSL certificate found, generating new SSL certificate for this database.'")
			generated, err := GenerateServerCertificate(
				resource.UUID,
				resource.Server.IP,
				resource.CACertificate.CertificatePEM,
				resource.CACertificate.PrivateKeyPEM,
				now,
			)
			if err != nil {
				return StartResult{}, fmt.Errorf("generate the certificate of database %s: %w", resource.UUID, err)
			}
			certificateFiles := []FileStorage{
				{
					FsPath:    workdir + "/ssl/server.crt",
					MountPath: e09MySQLCertsMountPath + "/server.crt",
					Content:   generated.CertificatePEM,
					Chmod:     e08StringPointer("644"),
				},
				{
					FsPath:    workdir + "/ssl/server.key",
					MountPath: e09MySQLCertsMountPath + "/server.key",
					Content:   generated.PrivateKeyPEM,
					Chmod:     e08StringPointer("600"),
				},
			}
			// A new file storage is written right away, as the PHP model hook
			// does before the start commands run.
			for _, file := range certificateFiles {
				if err := e08WriteFileStorage(ctx, transport, workdir, file); err != nil {
					return StartResult{}, err
				}
			}
			files = append(files, certificateFiles...)
		}
	}
	resource.FileStorages = files

	echoCommands, err := e08EnsureContentFiles(ctx, transport, workdir, files)
	if err != nil {
		return StartResult{}, err
	}
	commands = append(commands, echoCommands...)

	if !e08Blank(conf) {
		confPath := workdir + "/custom-config.cnf"
		commands = append(commands,
			"echo '"+e08Base64(*conf)+"' | base64 -d | tee "+confPath+" > /dev/null",
			// The container user must read the read-only mount; a strict
			// server umask leaves the file unreadable.
			"chmod 644 "+confPath,
		)
	}

	composeFile, err := compose(resource)
	if err != nil {
		return StartResult{}, fmt.Errorf("build the compose file of database %s: %w", resource.UUID, err)
	}
	commands = append(commands,
		"echo '"+e08Base64(composeFile)+"' | base64 -d | tee "+workdir+"/docker-compose.yml > /dev/null",
		"echo '"+e08Readme(resource.Name, now)+"' | tee "+workdir+"/README.md > /dev/null",
		"echo "+e08EscapeShellValue("Pulling "+resource.Image+" image."),
		e08DockerConfigPrefix(resource.Server)+"docker compose -f "+workdir+"/docker-compose.yml pull",
	)
	if resource.EnableSSL {
		commands = append(commands, "docker compose -f "+workdir+"/docker-compose.yml run --rm --no-deps --user root --entrypoint chown "+
			resource.UUID+" mysql:mysql "+e09MySQLCertsMountPath+"/server.key "+e09MySQLCertsMountPath+"/server.crt < /dev/null")
	}
	commands = append(commands,
		docker.DockerStopCommand(30, resource.UUID, resource.Server.DockerVersion)+" 2>/dev/null || true",
		"docker rm -f "+resource.UUID+" 2>/dev/null || true",
		"docker compose -f "+workdir+"/docker-compose.yml up -d",
		"echo 'Database started.'",
	)

	if _, err := transport.Run(ctx, commands); err != nil {
		return StartResult{}, err
	}

	result := StartResult{}
	inspect := "docker container inspect " + e08EscapeShellValue(resource.UUID) + " --format '{{json .}}'"
	if output, inspectErr := transport.Run(ctx, []string{inspect}); inspectErr == nil {
		result.ContainerInspect = strings.TrimSpace(output)
	}

	if resource.IsPublic && resource.PublicPort != nil && *resource.PublicPort != 0 {
		if err := StartDatabaseProxy(ctx, transport, resource); err != nil {
			return result, err
		}
		result.ProxyStarted = true
	}

	return result, nil
}

// e09WithoutCertificateFiles drops the MySQL server certificates of a database
// that turned SSL off.
func e09WithoutCertificateFiles(files []FileStorage) []FileStorage {
	kept := make([]FileStorage, 0, len(files))
	for _, file := range files {
		if e09IsCertificateMountPath(file.MountPath) {
			continue
		}
		kept = append(kept, file)
	}

	return kept
}

func e09IsCertificateMountPath(mountPath string) bool {
	for _, certificatePath := range e09CertificateMountPaths {
		if mountPath == certificatePath {
			return true
		}
	}

	return false
}
