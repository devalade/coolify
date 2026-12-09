package database

// ClickhouseComposeFile is the docker-compose.yml of a ClickHouse database, as
// the PHP StartClickhouse action builds it.
func ClickhouseComposeFile(r ClickhouseResource, environment []string, user, password string) (string, error) {
	container := r.UUID
	service := OrderedMap{
		{Key: "image", Value: r.Image},
		{Key: "container_name", Value: container},
		{Key: "environment", Value: e08Strings(environment)},
		{Key: "restart", Value: RestartMode},
		{Key: "networks", Value: []any{r.Network}},
		{Key: "ulimits", Value: OrderedMap{{Key: "nofile", Value: OrderedMap{
			{Key: "soft", Value: 262144},
			{Key: "hard", Value: 262144},
		}}}},
		{Key: "labels", Value: r.e08Labels()},
		{Key: "healthcheck", Value: r.HealthCheck.Configuration([]any{
			"CMD", "clickhouse-client", "--user", user, "--password", password, "--query", "SELECT 1",
		})},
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

	volumes := make([]any, 0, len(r.PersistentStorages)+len(r.FileStorages))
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
	if len(volumes) > 0 {
		service.Set("volumes", volumes)
	}

	service = e08ApplyCustomDockerRunOptions(service, r.CustomDockerRunOptions, r.Network)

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
