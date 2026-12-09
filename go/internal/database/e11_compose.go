package database

import "regexp"

// e11StartCommand is the image command of the container: the engine binary
// with its configuration file, password and TLS arguments.
func e11StartCommand(r E11Resource, kind e11Kind, password string, fromSecretManager bool) string {
	argument := e11PasswordArgument(r, password, fromSecretManager)
	server := "redis-server"
	if kind == e11Keydb {
		server = "keydb-server"
	}

	var command string
	switch {
	case kind == e11Dragonfly:
		command = "dragonfly --requirepass " + argument
	case e11HasConfiguration(r, kind):
		_, target := e11ConfigurationFile(kind)
		command = server + " " + target
		if !e11ConfigurationHasRequirePass(r.Conf) {
			command += " --requirepass " + argument
		}
	default:
		command = server + " --requirepass " + argument + " --appendonly yes"
	}

	if r.EnableSSL {
		command += " " + e11TLSArguments(kind)
	}

	return command
}

// e11TLSArguments are the TLS options of the command, after the password.
func e11TLSArguments(kind e11Kind) string {
	directory := e11CertificateDir(kind)
	if kind == e11Dragonfly {
		return "--tls --tls_cert_file " + directory + "/server.crt" +
			" --tls_key_file " + directory + "/server.key" +
			" --tls_ca_cert_file " + directory + "/coolify-ca.crt"
	}

	return "--tls-port 6380" +
		" --tls-cert-file " + directory + "/server.crt" +
		" --tls-key-file " + directory + "/server.key" +
		" --tls-ca-cert-file " + directory + "/coolify-ca.crt" +
		" --tls-auth-clients optional"
}

// e11HealthCheckTest is the probe command of the container.
//
// Redis pings with the server password and requires PONG, because redis-cli
// exits 0 on error replies (NOAUTH, LOADING). A custom redis.conf with its own
// requirepass has a password that Coolify does not know, so that check only
// requires that the server replies.
func e11HealthCheckTest(r E11Resource, kind e11Kind, password string) []any {
	switch kind {
	case e11Keydb:
		test := []any{"CMD", "keydb-cli"}
		if !e11ConfigurationHasRequirePass(r.Conf) {
			test = append(test, "--pass", password)
		}
		for _, argument := range e11PortArguments(r.Conf, "-p") {
			test = append(test, argument)
		}

		return append(test, "ping")
	case e11Dragonfly:
		test := []any{"CMD", "redis-cli", "-a", password}
		if r.EnableSSL {
			directory := e11CertificateDir(e11Dragonfly)
			test = append(test,
				"--tls",
				"--cacert", directory+"/coolify-ca.crt",
				"--cert", directory+"/server.crt",
				"--key", directory+"/server.key",
			)
		}

		return append(test, "ping")
	}

	port := e11PortArguments(r.Conf, "-p")
	if e11ConfigurationHasRequirePass(r.Conf) {
		test := append([]any{"CMD", "redis-cli"}, e08Strings(port)...)

		return append(test, "ping")
	}
	test := append([]any{"CMD", "redis-cli"}, e08Strings(port)...)
	test = append(test, "-a", password, "--no-auth-warning")
	// redis-cli gained -e (exit on error) in 6.2, so older images rely on the
	// reply text only.
	if !e11RedisImageExitsOnError(r.Image) {
		test = append(test, "-e")
	}

	return append(test, "ping")
}

// e11RedisImageExitsOnError reports whether the redis-cli of the image
// supports -e.
func e11RedisImageExitsOnError(image string) bool {
	return e11OldRedisImagePattern.MatchString(image)
}

var e11OldRedisImagePattern = regexp.MustCompile(`(^|/)redis:([0-5]|6\.[01])\b`)

// e11ComposeFile is the docker-compose.yml of a Redis-family database, as the
// PHP StartRedis, StartKeydb and StartDragonfly actions build it.
func e11ComposeFile(r E11Resource, kind e11Kind, environment []string, password string, fromSecretManager bool) (string, error) {
	container := r.UUID
	service := OrderedMap{
		{Key: "image", Value: r.Image},
		{Key: "command", Value: e11StartCommand(r, kind, password, fromSecretManager)},
		{Key: "container_name", Value: container},
		{Key: "environment", Value: e08Strings(environment)},
		{Key: "restart", Value: RestartMode},
		{Key: "networks", Value: []any{r.Network}},
		{Key: "labels", Value: e11Labels(r)},
		{Key: "healthcheck", Value: r.HealthCheck.Configuration(e11HealthCheckTest(r, kind, password))},
		{Key: "mem_limit", Value: r.LimitsMemory},
		{Key: "memswap_limit", Value: r.LimitsMemorySwap},
		{Key: "mem_swappiness", Value: r.LimitsMemorySwappiness},
		{Key: "mem_reservation", Value: r.LimitsMemoryReservation},
		{Key: "cpus", Value: e08Float(r.LimitsCpus)},
		{Key: "cpu_shares", Value: r.LimitsCpuShares},
	}

	if r.LimitsCpuset != nil {
		service.Set("cpuset", *r.LimitsCpuset)
	}

	if len(r.PortsMappings) > 0 {
		service.Set("ports", e08Strings(r.PortsMappings))
	}

	volumes := make([]any, 0, len(r.PersistentStorages)+len(r.FileStorages)+2)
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
	// StartKeydb binds its configuration before the CA certificate, StartRedis
	// after it.
	if kind == e11Keydb && e11HasConfiguration(r, kind) {
		volumes = append(volumes, e11ConfigurationVolume(r, kind))
	}
	if r.EnableSSL {
		volumes = append(volumes, e11CAVolume(kind))
	}
	if kind == e11Redis && e11HasConfiguration(r, kind) {
		volumes = append(volumes, e11ConfigurationVolume(r, kind))
	}
	if len(volumes) > 0 {
		service.Set("volumes", volumes)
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

	service = e08ApplyCustomDockerRunOptions(service, r.CustomDockerRunOptions, r.Network)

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

// e11ConfigurationVolume mounts the engine configuration file into the
// container.
func e11ConfigurationVolume(r E11Resource, kind e11Kind) OrderedMap {
	name, target := e11ConfigurationFile(kind)

	return OrderedMap{
		{Key: "type", Value: "bind"},
		{Key: "source", Value: e11ConfigurationDir(r) + "/" + name},
		{Key: "target", Value: target},
		{Key: "read_only", Value: true},
	}
}

// e11CAVolume mounts the shared CA certificate into the container.
func e11CAVolume(kind e11Kind) OrderedMap {
	return OrderedMap{
		{Key: "type", Value: "bind"},
		{Key: "source", Value: BaseConfigurationDir + "/ssl/coolify-ca.crt"},
		{Key: "target", Value: e11CertificateDir(kind) + "/coolify-ca.crt"},
		{Key: "read_only", Value: true},
	}
}
