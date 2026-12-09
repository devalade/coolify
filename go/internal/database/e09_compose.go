package database

// e09ComposeOptions is what differs between the MySQL and MariaDB Compose
// files. Everything else is the same service that the PHP StartMysql and
// StartMariadb build.
type e09ComposeOptions struct {
	Environment []string
	HealthCheck []any
	// ConfFile is the custom configuration inside the resource directory. It
	// is mounted read-only when set.
	ConfFile *string
	// SSLCommand replaces the image CMD when SSL is on.
	SSLCommand []any
}

// MysqlComposeFile is the docker-compose.yml of a MySQL database, as the PHP
// StartMysql action builds it.
func MysqlComposeFile(r MysqlResource) (string, error) {
	options := e09ComposeOptions{
		Environment: r.Environment(),
		HealthCheck: []any{
			"CMD", "mysqladmin", "ping", "-h", "localhost", "-u", "root", "-p" + r.healthCheckRootPassword(),
		},
		ConfFile: r.MysqlConf,
		SSLCommand: []any{
			"mysqld",
			"--ssl-cert=" + e09MySQLCertsMountPath + "/server.crt",
			"--ssl-key=" + e09MySQLCertsMountPath + "/server.key",
			"--ssl-ca=" + e09MySQLCertsMountPath + "/coolify-ca.crt",
			"--require-secure-transport=1",
		},
	}

	return e09ComposeFile(r.Resource, options)
}

// MariadbComposeFile is the docker-compose.yml of a MariaDB database, as the
// PHP StartMariadb action builds it.
func MariadbComposeFile(r MariadbResource) (string, error) {
	options := e09ComposeOptions{
		Environment: r.Environment(),
		HealthCheck: []any{
			"CMD", "healthcheck.sh", "--connect", "--innodb_initialized",
		},
		ConfFile: r.MariadbConf,
		SSLCommand: []any{
			"mariadbd",
			"--ssl-cert=" + e09MySQLCertsMountPath + "/server.crt",
			"--ssl-key=" + e09MySQLCertsMountPath + "/server.key",
			"--ssl-ca=" + e09MySQLCertsMountPath + "/coolify-ca.crt",
			"--require-secure-transport=1",
		},
	}

	return e09ComposeFile(r.Resource, options)
}

// e09ComposeFile builds the service that MySQL and MariaDB share: the
// database container, its network, its volumes and the labels.
func e09ComposeFile(r Resource, options e09ComposeOptions) (string, error) {
	container := r.UUID
	service := OrderedMap{
		{Key: "image", Value: r.Image},
		{Key: "container_name", Value: container},
		{Key: "environment", Value: e08Strings(options.Environment)},
		{Key: "restart", Value: RestartMode},
		{Key: "networks", Value: []any{r.Network}},
		{Key: "labels", Value: r.e08Labels()},
		{Key: "healthcheck", Value: r.HealthCheck.Configuration(options.HealthCheck)},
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
	if r.EnableSSL {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: BaseConfigurationDir + "/ssl/coolify-ca.crt"},
			{Key: "target", Value: e09MySQLCertsMountPath + "/coolify-ca.crt"},
			{Key: "read_only", Value: true},
		})
	}
	if !e08Blank(options.ConfFile) {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: r.ConfigurationDir() + "/custom-config.cnf"},
			{Key: "target", Value: e09CustomConfigMountPath},
			{Key: "read_only", Value: true},
		})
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

	if len(volumes) > 0 {
		service.Set("volumes", volumes)
	}

	service = e08ApplyCustomDockerRunOptions(service, r.CustomDockerRunOptions, r.Network)

	if r.EnableSSL && len(options.SSLCommand) > 0 {
		service.Set("command", options.SSLCommand)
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
