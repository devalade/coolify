package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
)

// StartRedis starts a standalone Redis database: it writes the Compose file,
// the README and the configuration file, pulls the image, recreates the
// container, and refreshes the stored status. A public database then gets its
// TCP proxy.
func StartRedis(ctx context.Context, transport Transport, resource E11Resource) (StartResult, error) {
	if resource.Type != E11RedisType {
		return StartResult{}, fmt.Errorf("start redis got a %s database", resource.Type)
	}

	return e11Start(ctx, transport, resource)
}

// StartKeydb starts a standalone KeyDB database.
func StartKeydb(ctx context.Context, transport Transport, resource E11Resource) (StartResult, error) {
	if resource.Type != E11KeydbType {
		return StartResult{}, fmt.Errorf("start keydb got a %s database", resource.Type)
	}

	return e11Start(ctx, transport, resource)
}

// StartDragonfly starts a standalone Dragonfly database.
func StartDragonfly(ctx context.Context, transport Transport, resource E11Resource) (StartResult, error) {
	if resource.Type != E11DragonflyType {
		return StartResult{}, fmt.Errorf("start dragonfly got a %s database", resource.Type)
	}

	return e11Start(ctx, transport, resource)
}

// e11Start is the start that Redis, KeyDB and Dragonfly share. The engine of
// the resource decides the command, the configuration file and the health
// check.
func e11Start(ctx context.Context, transport Transport, resource E11Resource) (StartResult, error) {
	if !resource.Server.IsFunctional {
		return StartResult{}, errors.New("server is not functional")
	}
	kind, err := e11KindOf(resource.Type)
	if err != nil {
		return StartResult{}, err
	}
	now := resource.Now
	if now.IsZero() {
		now = time.Now()
	}
	workdir := e11ConfigurationDir(resource)

	commands := []string{
		"echo 'Starting database.'",
		"echo 'Creating directories.'",
		"mkdir -p " + workdir,
		"echo 'Directories created successfully.'",
	}

	files := append([]FileStorage(nil), resource.FileStorages...)
	if !resource.EnableSSL {
		commands = append(commands, "rm -rf "+workdir+"/ssl")
		files = e11WithoutCertificateFiles(files, kind)
	} else {
		commands = append(commands, "echo 'Setting up SSL for this database.'", "mkdir -p "+workdir+"/ssl")
		if resource.CACertificate == nil || resource.CACertificate.CertificatePEM == "" || resource.CACertificate.PrivateKeyPEM == "" {
			return StartResult{}, e08ErrNoCertificate
		}
		commands = append(commands, CACertificateFileCommands(resource.CACertificate.CertificatePEM, BaseConfigurationDir)...)

		if resource.CurrentCertificate == nil {
			commands = append(commands, "echo 'No SSL certificate found, generating new SSL certificate for this database.'")
			certificateFiles, err := e11CertificateFiles(resource, kind, now)
			if err != nil {
				return StartResult{}, err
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

	if e11HasConfiguration(resource, kind) {
		name, _ := e11ConfigurationFile(kind)
		commands = append(commands, "echo '"+e08Base64(*resource.Conf)+"' | base64 -d | tee "+workdir+"/"+name+" > /dev/null")
	}

	environment, password, fromSecretManager := e11Environment(resource, kind)
	compose, err := e11ComposeFile(resource, kind, environment, password, fromSecretManager)
	if err != nil {
		return StartResult{}, fmt.Errorf("build the compose file of database %s: %w", resource.UUID, err)
	}

	composeFile := workdir + "/docker-compose.yml"
	commands = append(commands,
		"echo '"+e08Base64(compose)+"' | base64 -d | tee "+composeFile+" > /dev/null",
		"echo '"+e08Readme(resource.Name, now)+"' | tee "+workdir+"/README.md > /dev/null",
		"echo "+e08EscapeShellValue("Pulling "+resource.Image+" image."),
		e08DockerConfigPrefix(resource.Server)+"docker compose -f "+composeFile+" pull",
	)
	if resource.EnableSSL {
		commands = append(commands, "chown -R 999:999 "+workdir+"/ssl/server.key "+workdir+"/ssl/server.crt")
	}
	if e11HasConfiguration(resource, kind) {
		name, _ := e11ConfigurationFile(kind)
		commands = append(commands, "chown 999:999 "+workdir+"/"+name)
	}
	commands = append(commands,
		docker.DockerStopCommand(30, resource.UUID, resource.Server.DockerVersion)+" 2>/dev/null || true",
		"docker rm -f "+resource.UUID+" 2>/dev/null || true",
		"docker compose -f "+composeFile+" up -d",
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
		if err := StartDatabaseProxy(ctx, transport, e11ProxyResource(resource)); err != nil {
			return result, err
		}
		result.ProxyStarted = true
	}

	return result, nil
}

// e11CertificateFiles is the certificate and the key of a database, written
// next to the Compose file and mounted into the container.
func e11CertificateFiles(r E11Resource, kind e11Kind, now time.Time) ([]FileStorage, error) {
	generated, err := GenerateServerCertificate(
		r.UUID,
		r.Server.IP,
		r.CACertificate.CertificatePEM,
		r.CACertificate.PrivateKeyPEM,
		now,
	)
	if err != nil {
		return nil, fmt.Errorf("generate the certificate of database %s: %w", r.UUID, err)
	}
	workdir := e11ConfigurationDir(r)
	directory := e11CertificateDir(kind)

	return []FileStorage{
		{
			FsPath:    workdir + "/ssl/server.crt",
			MountPath: directory + "/server.crt",
			Content:   generated.CertificatePEM,
			Chmod:     e08StringPointer("644"),
		},
		{
			FsPath:    workdir + "/ssl/server.key",
			MountPath: directory + "/server.key",
			Content:   generated.PrivateKeyPEM,
			Chmod:     e08StringPointer("600"),
		},
	}, nil
}

// e11ProxyResource is the input of the public TCP proxy.
func e11ProxyResource(r E11Resource) Resource {
	return Resource{
		Type:              r.Type,
		UUID:              r.UUID,
		Network:           r.Network,
		Server:            r.Server,
		EnableSSL:         r.EnableSSL,
		IsPublic:          r.IsPublic,
		PublicPort:        r.PublicPort,
		PublicPortTimeout: r.PublicPortTimeout,
	}
}
