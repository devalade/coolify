package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
)

// MongoResource is one standalone MongoDB database as the start engine sees
// it. The embedded Resource holds what every engine shares; this struct adds
// the MongoDB fields.
type MongoResource struct {
	Resource

	MongoUser     string
	MongoPassword string
	MongoDatabase string
	MongoConf     *string
	// SSLMode is allow, prefer, require or verify-full. It decides the TLS
	// flags of the server and of the health check.
	SSLMode string
}

// MongoCertificateMountPath is where the PEM certificate of a MongoDB
// database is mounted.
const MongoCertificateMountPath = "/etc/mongo/certs/server.pem"

// StartMongo starts a standalone MongoDB database: it writes the Compose file,
// the README, the default database script and the certificate, pulls the
// image, recreates the container, and refreshes the stored status. A public
// database then gets its TCP proxy.
func StartMongo(ctx context.Context, transport Transport, resource MongoResource) (StartResult, error) {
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
		"echo 'Directories created successfully.'",
	}

	files := append([]FileStorage(nil), resource.FileStorages...)
	if !resource.EnableSSL {
		commands = append(commands, "rm -rf "+workdir+"/ssl")
		files = e10WithoutMongoCertificateFiles(files)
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
			// The MongoDB server reads one PEM file that holds the
			// certificate and its key.
			file := FileStorage{
				FsPath:    workdir + "/ssl/server.pem",
				MountPath: MongoCertificateMountPath,
				Content:   generated.CertificatePEM + "\n" + generated.PrivateKeyPEM,
				Chmod:     e08StringPointer("600"),
			}
			// A new file storage is written right away, as the PHP model hook
			// does before the start commands run.
			if err := e08WriteFileStorage(ctx, transport, workdir, file); err != nil {
				return StartResult{}, err
			}
			files = append(files, file)
		}
	}
	resource.FileStorages = files

	echoCommands, err := e08EnsureContentFiles(ctx, transport, workdir, files)
	if err != nil {
		return StartResult{}, err
	}
	commands = append(commands, echoCommands...)

	if !e08Blank(resource.MongoConf) {
		target := workdir + "/mongod.conf"
		commands = append(commands,
			"echo '"+e08Base64(*resource.MongoConf)+"' | base64 -d | tee "+target+" > /dev/null",
			// The container user must read the read-only mount; a strict server
			// umask leaves the file unreadable.
			"chmod 644 "+target,
		)
	}

	environment, credentials := e10MongoEnvironment(resource)
	compose, err := MongoComposeFile(resource, environment)
	if err != nil {
		return StartResult{}, fmt.Errorf("build the compose file of database %s: %w", resource.UUID, err)
	}
	commands = append(commands, e10MongoDefaultDatabaseCommands(workdir, credentials)...)
	commands = append(commands,
		"echo '"+e08Base64(compose)+"' | base64 -d | tee "+workdir+"/docker-compose.yml > /dev/null",
		"echo '"+e08Readme(resource.Name, now)+"' | tee "+workdir+"/README.md > /dev/null",
		"echo "+e08EscapeShellValue("Pulling "+resource.Image+" image."),
		e08DockerConfigPrefix(resource.Server)+"docker compose -f "+workdir+"/docker-compose.yml pull",
	)
	if resource.EnableSSL {
		commands = append(commands, "docker compose -f "+workdir+"/docker-compose.yml run --rm --no-deps --user root --entrypoint chown "+
			resource.UUID+" mongodb:mongodb "+MongoCertificateMountPath+" < /dev/null")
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
		if err := StartDatabaseProxy(ctx, transport, resource.Resource); err != nil {
			return result, err
		}
		result.ProxyStarted = true
	}

	return result, nil
}

// e10WithoutMongoCertificateFiles drops the PEM certificate of a database that
// turned SSL off.
func e10WithoutMongoCertificateFiles(files []FileStorage) []FileStorage {
	kept := make([]FileStorage, 0, len(files))
	for _, file := range files {
		if file.MountPath == MongoCertificateMountPath {
			continue
		}
		kept = append(kept, file)
	}

	return kept
}

// e10MongoCredentials are the values that the default database script creates.
// A variable of the resource wins over the column.
type e10MongoCredentials struct {
	Username string
	Password string
	Database string
}

// e10MongoEnvironment builds the `KEY=value` list of the Compose file: the
// variables of the resource, then the MongoDB variables, then the Coolify
// defaults. A key that the user defines wins.
func e10MongoEnvironment(r MongoResource) ([]string, e10MongoCredentials) {
	credentials := e10MongoCredentials{
		Username: r.MongoUser,
		Password: r.MongoPassword,
		Database: r.MongoDatabase,
	}
	variables := make([]string, 0, len(r.EnvironmentVariables)+9)
	for _, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+e08FormatVariable(variable))
		switch variable.Key {
		case "MONGO_INITDB_ROOT_USERNAME":
			credentials.Username = variable.Value
		case "MONGO_INITDB_ROOT_PASSWORD":
			credentials.Password = variable.Value
		case "MONGO_INITDB_DATABASE":
			credentials.Database = variable.Value
		}
	}

	if !e08HasKey(variables, "MONGO_INITDB_ROOT_USERNAME") {
		variables = append(variables, "MONGO_INITDB_ROOT_USERNAME="+r.MongoUser)
	}
	if !e08HasKey(variables, "MONGO_INITDB_ROOT_PASSWORD") {
		variables = append(variables, "MONGO_INITDB_ROOT_PASSWORD="+r.MongoPassword)
	}
	if !e08HasKey(variables, "MONGO_INITDB_DATABASE") {
		variables = append(variables, "MONGO_INITDB_DATABASE="+r.MongoDatabase)
	}

	return append(variables, r.e08CoolifyVariables(variables)...), credentials
}

// e10MongoDefaultDatabaseCommands creates the default database and user on the
// first start, as the image's entrypoint runs it from the init directory.
func e10MongoDefaultDatabaseCommands(workdir string, credentials e10MongoCredentials) []string {
	database := e10PHPJSONString(credentials.Database)
	content := "db = db.getSiblingDB(" + database + ");db.createCollection('init_collection');db.createUser({user: " +
		e10PHPJSONString(credentials.Username) + ", pwd: " + e10PHPJSONString(credentials.Password) +
		", roles: [{role:\"readWrite\",db:" + database + "}]});"
	directory := workdir + "/docker-entrypoint-initdb.d"
	file := directory + "/01-default-database.js"

	return []string{
		"mkdir -p " + directory,
		"echo '" + e08Base64(content) + "' | base64 -d | tee " + file + " > /dev/null",
		// The entrypoint lists and reads the init directory as the mongodb
		// user; a strict server umask hides it.
		"chmod 755 " + directory,
		"chmod 644 " + file,
	}
}
