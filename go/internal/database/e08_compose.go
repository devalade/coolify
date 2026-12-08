package database

import (
	"regexp"
	"sort"
	"strconv"

	"app/internal/docker"
)

// PostgresComposeFile is the docker-compose.yml of a PostgreSQL database, as
// the PHP StartPostgresql action builds it.
func PostgresComposeFile(r Resource) (string, error) {
	container := r.UUID
	service := OrderedMap{
		{Key: "image", Value: r.Image},
		{Key: "container_name", Value: container},
		{Key: "environment", Value: e08Strings(r.Environment())},
		{Key: "restart", Value: RestartMode},
		{Key: "networks", Value: []any{r.Network}},
		{Key: "labels", Value: r.e08Labels()},
		{Key: "healthcheck", Value: r.HealthCheck.Configuration(r.e08HealthCheckTest())},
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

	volumes := make([]any, 0, len(r.PersistentStorages)+len(r.FileStorages)+len(r.InitScripts)+1)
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
	for _, script := range r.InitScripts {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: r.ConfigurationDir() + "/docker-entrypoint-initdb.d/" + e08BaseName(script.Filename)},
			{Key: "target", Value: "/docker-entrypoint-initdb.d/" + e08BaseName(script.Filename)},
			{Key: "read_only", Value: true},
		})
	}

	command := []any{"postgres"}
	if r.PostgresConf != nil && *r.PostgresConf != "" {
		volumes = append(volumes, OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: r.ConfigurationDir() + "/custom-postgres.conf"},
			{Key: "target", Value: "/etc/postgresql/postgresql.conf"},
			{Key: "read_only", Value: true},
		})
		command = append(command, "-c", "config_file=/etc/postgresql/postgresql.conf")
	}

	if r.EnableSSL {
		command = append(command,
			"-c", "ssl=on",
			"-c", "ssl_cert_file=/var/lib/postgresql/certs/server.crt",
			"-c", "ssl_key_file=/var/lib/postgresql/certs/server.key",
		)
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

	if len(command) > 1 {
		// The Supabase image keeps its configuration in /etc/postgresql and
		// starts with "postgres -D /etc/postgresql". Keep that directory when
		// this command replaces the image CMD.
		if (r.PostgresConf == nil || *r.PostgresConf == "") && e08IsSupabaseImage(r.Image) {
			command = append([]any{"postgres", "-D", "/etc/postgresql"}, command[1:]...)
		}
		service.Set("command", command)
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

// e08HealthCheckTest is the probe command of a PostgreSQL container.
func (r Resource) e08HealthCheckTest() []any {
	test := []any{"CMD", "psql"}
	if host := e08PostgresClientHost(r.Image); host != "" {
		test = append(test, "-h", host)
	}
	for _, argument := range r.HealthCheckPortArguments(r.PostgresConf, "-p") {
		test = append(test, argument)
	}
	test = append(test,
		"-U", r.resolvedPostgresUser(),
		"-d", r.resolvedPostgresDatabase(),
		"-c", "SELECT 1",
	)

	return test
}

// e08ApplyCustomDockerRunOptions merges the custom `docker run` options of the
// resource into the service. The IP options replace the network list, as the
// PHP generateCustomDockerRunOptionsForDatabases does.
func e08ApplyCustomDockerRunOptions(service OrderedMap, options *string, network string) OrderedMap {
	converted := docker.DockerRunOptionsToCompose(options)
	if len(converted) == 0 {
		return service
	}

	if ipv4, ok := e08FirstOption(converted, "ip"); ok {
		service.Delete("networks")
		addresses := OrderedMap{{Key: "ipv4_address", Value: ipv4}}
		service.Set("networks", OrderedMap{{Key: network, Value: addresses}})
	}
	if ipv6, ok := e08FirstOption(converted, "ip6"); ok {
		if existing, present := e08FindEntry(service, "networks"); present {
			if addresses, isMap := existing.(OrderedMap); isMap {
				if perNetwork, hasNetwork := e08FindEntry(addresses, network); hasNetwork {
					if addressMap, isMap := perNetwork.(OrderedMap); isMap {
						addressMap.Set("ipv6_address", ipv6)
						service.Set("networks", OrderedMap{{Key: network, Value: addressMap}})
					}
				}
			}
		} else {
			service.Set("networks", OrderedMap{{Key: network, Value: OrderedMap{{Key: "ipv6_address", Value: ipv6}}}})
		}
	}
	delete(converted, "ip")
	delete(converted, "ip6")

	keys := make([]string, 0, len(converted))
	for key := range converted {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		service.Set(key, converted[key])
	}

	return service
}

func e08FindEntry(mapping OrderedMap, key string) (any, bool) {
	for _, entry := range mapping {
		if entry.Key == key {
			return entry.Value, true
		}
	}

	return nil, false
}

func e08FirstOption(options map[string]any, key string) (string, bool) {
	value := options[key]
	switch typed := value.(type) {
	case []string:
		if len(typed) > 0 {
			return typed[0], true
		}
	case []any:
		if len(typed) > 0 {
			if text, ok := typed[0].(string); ok {
				return text, true
			}
		}
	}

	return "", false
}

func e08Strings(values []string) []any {
	items := make([]any, len(values))
	for index, value := range values {
		items[index] = value
	}

	return items
}

func e08Float(value string) float64 {
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}

	return number
}

func e08BaseName(path string) string {
	for index := len(path) - 1; index >= 0; index-- {
		if path[index] == '/' {
			return path[index+1:]
		}
	}

	return path
}

// e08IsSupabaseImage reports whether the image is a Supabase PostgreSQL image,
// which keeps its configuration in /etc/postgresql.
func e08IsSupabaseImage(image string) bool {
	return e08SupabaseImagePattern.MatchString(image)
}

// e08PostgresClientHost is the host that the clients inside the container use.
// Supabase images accept socket logins only from a few users, so the health
// check connects over 127.0.0.1.
func e08PostgresClientHost(image string) string {
	if e08IsSupabaseImage(image) {
		return "127.0.0.1"
	}

	return ""
}

var e08SupabaseImagePattern = regexp.MustCompile(`(^|/)supabase/postgres(:|@|$)`)
