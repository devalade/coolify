package database

import (
	"strings"
)

// MongoComposeFile is the docker-compose.yml of a MongoDB database, as the
// PHP StartMongodb action builds it.
func MongoComposeFile(r MongoResource, environment []string) (string, error) {
	container := r.UUID
	service := OrderedMap{
		{Key: "image", Value: r.Image},
		{Key: "command", Value: e10MongoComposeCommand(r)},
		{Key: "container_name", Value: container},
		{Key: "environment", Value: e08Strings(environment)},
		{Key: "restart", Value: RestartMode},
		{Key: "networks", Value: []any{r.Network}},
		{Key: "labels", Value: r.e08Labels()},
		{Key: "healthcheck", Value: r.HealthCheck.Configuration(r.e10MongoHealthCheckTest())},
		{Key: "mem_limit", Value: r.LimitsMemory},
		{Key: "memswap_limit", Value: r.LimitsMemorySwap},
		{Key: "mem_swappiness", Value: r.LimitsMemorySwappiness},
		{Key: "mem_reservation", Value: r.LimitsMemoryReservation},
		{Key: "cpus", Value: e08Float(r.LimitsCpus)},
		{Key: "cpu_shares", Value: r.LimitsCpuShares},
	}

	if r.LimitsCpuset != nil && *r.LimitsCpuset != "" {
		service.Set("cpuset", *r.LimitsCpuset)
	}

	if len(r.PortsMappings) > 0 {
		service.Set("ports", e08Strings(r.PortsMappings))
	}

	volumes := make([]any, 0, len(r.PersistentStorages)+len(r.FileStorages)+3)
	for _, storage := range r.PersistentStorages {
		if storage.HostPath != nil && *storage.HostPath != "" {
			volumes = append(volumes, *storage.HostPath+":"+storage.MountPath)

			continue
		}
		volumes = append(volumes, storage.Name+":"+storage.MountPath)
	}
	for _, file := range r.FileStorages {
		volumes = append(volumes, file.FsPath+":"+file.MountPath)
	}
	if !e08Blank(r.MongoConf) {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: r.ConfigurationDir() + "/mongod.conf"},
			{Key: "target", Value: "/etc/mongo/mongod.conf"},
			{Key: "read_only", Value: true},
		})
	}
	volumes = append(volumes, OrderedMap{
		{Key: "type", Value: "bind"},
		{Key: "source", Value: r.ConfigurationDir() + "/docker-entrypoint-initdb.d"},
		{Key: "target", Value: "/docker-entrypoint-initdb.d"},
		{Key: "read_only", Value: true},
	})
	if r.EnableSSL {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: BaseConfigurationDir + "/ssl/coolify-ca.crt"},
			{Key: "target", Value: "/etc/mongo/certs/ca.pem"},
			{Key: "read_only", Value: true},
		})
	}
	service.Set("volumes", volumes)

	service = e08ApplyCustomDockerRunOptions(service, r.CustomDockerRunOptions, r.Network)

	if r.EnableSSL {
		service.Set("command", e10MongoTLSCommand(r))
	}

	volumeNames := OrderedMap{}
	for _, storage := range r.PersistentStorages {
		if storage.HostPath != nil && *storage.HostPath != "" {
			continue
		}
		volumeNames.Set(storage.Name, OrderedMap{
			{Key: "name", Value: storage.Name},
			{Key: "external", Value: false},
		})
	}

	if !r.HealthCheck.Enabled {
		service.Delete("healthcheck")
	}

	compose := OrderedMap{
		{Key: "services", Value: OrderedMap{{Key: container, Value: service}}},
		{Key: "networks", Value: OrderedMap{{Key: r.Network, Value: OrderedMap{
			{Key: "external", Value: true},
			{Key: "name", Value: r.Network},
			{Key: "attachable", Value: true},
		}}}},
	}
	if len(volumeNames) > 0 {
		compose.Set("volumes", volumeNames)
	}

	return DumpYAML(compose, 4, 10)
}

// e10MongoComposeCommand is the container command: the plain server, or the
// server with the configuration file of the resource.
func e10MongoComposeCommand(r MongoResource) any {
	if !e08Blank(r.MongoConf) {
		return []any{"mongod", "--config", "/etc/mongo/mongod.conf"}
	}

	return "mongod"
}

// e10MongoTLSCommand is the server command of a database with SSL on: the
// configuration file, then the TLS mode of ssl_mode and the certificate files.
func e10MongoTLSCommand(r MongoResource) []any {
	command := []any{"mongod"}
	if !e08Blank(r.MongoConf) {
		command = []any{"mongod", "--config", "/etc/mongo/mongod.conf"}
	}

	switch r.SSLMode {
	case "allow":
		command = append(command, "--tlsMode=allowTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames")
	case "prefer":
		command = append(command, "--tlsMode=preferTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames")
	case "require":
		command = append(command, "--tlsMode=requireTLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames")
	case "verify-full":
		command = append(command, "--tlsMode=requireTLS", "--tlsAllowInvalidHostnames")
	}

	return append(command,
		"--tlsCAFile", "/etc/mongo/certs/ca.pem",
		"--tlsCertificateKeyFile", MongoCertificateMountPath,
	)
}

// e10MongoHealthCheckTest is the probe of a MongoDB container. The shell is
// chosen when the check runs: images before MongoDB 5 have only the legacy
// mongo shell. ping needs no authentication and passes on members that are not
// the writable primary.
func (r MongoResource) e10MongoHealthCheckTest() []any {
	mongosh := r.e10MongoHealthCheckShell(false)
	mongo := r.e10MongoHealthCheckShell(true)

	return []any{"CMD-SHELL", "if command -v mongosh >/dev/null 2>&1; then " + mongosh + "; else " + mongo + "; fi"}
}

func (r MongoResource) e10MongoHealthCheckShell(legacy bool) string {
	command := []string{"mongosh"}
	if legacy {
		command[0] = "mongo"
	}
	command = append(command, "--quiet", "--host", r.UUID)
	command = append(command, r.HealthCheckPortArguments(r.MongoConf, "--port")...)

	if r.EnableSSL {
		if legacy {
			command = append(command, "--ssl", "--sslCAFile", "/etc/mongo/certs/ca.pem")
		} else {
			command = append(command, "--tls", "--tlsCAFile", "/etc/mongo/certs/ca.pem")
		}
		if r.SSLMode == "verify-full" {
			if legacy {
				command = append(command, "--sslPEMKeyFile", MongoCertificateMountPath)
			} else {
				command = append(command, "--tlsCertificateKeyFile", MongoCertificateMountPath)
			}
		}
	}

	command = append(command, "--eval", "quit(db.adminCommand({ ping: 1 }).ok === 1 ? 0 : 1)")

	quoted := make([]string, len(command))
	for index, part := range command {
		quoted[index] = e08EscapeShellValue(part)
	}

	return strings.Join(quoted, " ")
}
