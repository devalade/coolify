package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
)

// StartResult reports what a start produced.
type StartResult struct {
	// ContainerInspect is the JSON that the status refresh read back, empty
	// when the container could not be read.
	ContainerInspect string
	// ProxyStarted reports whether the public TCP proxy was started.
	ProxyStarted bool
}

// StartPostgres starts a standalone PostgreSQL database: it writes the
// Compose file, the README and the configuration files, pulls the image,
// recreates the container, and refreshes the stored status. A public database
// then gets its TCP proxy.
func StartPostgres(ctx context.Context, transport Transport, resource Resource) (StartResult, error) {
	if !resource.Server.IsFunctional {
		return StartResult{}, errors.New("server is not functional")
	}
	now := resource.Now
	if now.IsZero() {
		now = time.Now()
	}
	workdir := resource.ConfigurationDir()

	commands := []string{
		"echo 'Starting database.'",
		"echo 'Creating directories.'",
		"mkdir -p " + workdir,
		"mkdir -p " + workdir + "/docker-entrypoint-initdb.d/",
		"echo 'Directories created successfully.'",
	}

	files := append([]FileStorage(nil), resource.FileStorages...)
	if !resource.EnableSSL {
		commands = append(commands, "rm -rf "+workdir+"/ssl")
		files = e08WithoutCertificateFiles(files)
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
					MountPath: "/var/lib/postgresql/certs/server.crt",
					Content:   generated.CertificatePEM,
					Chmod:     e08StringPointer("644"),
				},
				{
					FsPath:    workdir + "/ssl/server.key",
					MountPath: "/var/lib/postgresql/certs/server.key",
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

	// find instead of a shell glob: a non-root SSH user cannot read the
	// directory to expand it.
	commands = append(commands, "find "+workdir+"/docker-entrypoint-initdb.d -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null || true")
	initScripts := make([]InitScript, 0, len(resource.InitScripts))
	for _, script := range resource.InitScripts {
		filename := e08BaseName(script.Filename)
		target := workdir + "/docker-entrypoint-initdb.d/" + filename
		commands = append(commands, "echo '"+e08Base64(script.Content)+"' | base64 -d | tee "+e08EscapeShellValue(target)+" > /dev/null")
		// The entrypoint runs init scripts as the postgres user; a strict
		// server umask leaves the file unreadable.
		commands = append(commands, "chmod 644 "+e08EscapeShellValue(target))
		initScripts = append(initScripts, InitScript{Filename: filename, Content: script.Content})
	}
	resource.InitScripts = initScripts

	confPath := workdir + "/custom-postgres.conf"
	if e08Blank(resource.PostgresConf) {
		commands = append(commands, "rm -f "+confPath)
		resource.PostgresConf = nil
	} else {
		content := *resource.PostgresConf
		if !strings.Contains(content, "listen_addresses") {
			content += "\nlisten_addresses = '*'"
			resource.PostgresConf = &content
		}
		commands = append(commands, "echo '"+e08Base64(content)+"' | base64 -d | tee "+confPath+" > /dev/null")
		// The container user must read the read-only mount; a strict server
		// umask leaves the file unreadable.
		commands = append(commands, "chmod 644 "+confPath)
	}

	compose, err := PostgresComposeFile(resource)
	if err != nil {
		return StartResult{}, fmt.Errorf("build the compose file of database %s: %w", resource.UUID, err)
	}
	commands = append(commands,
		"echo '"+e08Base64(compose)+"' | base64 -d | tee "+workdir+"/docker-compose.yml > /dev/null",
		"echo '"+e08Readme(resource.Name, now)+"' | tee "+workdir+"/README.md > /dev/null",
		"echo "+e08EscapeShellValue("Pulling "+resource.Image+" image."),
		e08DockerConfigPrefix(resource.Server)+"docker compose -f "+workdir+"/docker-compose.yml pull",
	)
	if resource.EnableSSL {
		commands = append(commands, "docker compose -f "+workdir+"/docker-compose.yml run --rm --no-deps --user root --entrypoint chown "+
			resource.UUID+" postgres:postgres /var/lib/postgresql/certs/server.key /var/lib/postgresql/certs/server.crt < /dev/null")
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

// e08DockerConfigPrefix makes a host Docker command use the SSH user's Docker
// config, also under sudo, which resets HOME to /root.
func e08DockerConfigPrefix(server Server) string {
	return docker.DockerConfigPrefix(server.IsNonRoot())
}

// e08WithoutCertificateFiles drops the certificate files of a database that
// turned SSL off.
func e08WithoutCertificateFiles(files []FileStorage) []FileStorage {
	kept := make([]FileStorage, 0, len(files))
	for _, file := range files {
		if file.MountPath == "/var/lib/postgresql/certs/server.crt" || file.MountPath == "/var/lib/postgresql/certs/server.key" {
			continue
		}
		kept = append(kept, file)
	}

	return kept
}

// e08Blank mirrors PHP blank(): an empty string, whitespace and "0" are blank.
func e08Blank(value *string) bool {
	if value == nil {
		return true
	}
	trimmed := strings.TrimSpace(*value)

	return trimmed == "" || trimmed == "0"
}

func e08StringPointer(value string) *string {
	return &value
}
