package database

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"app/internal/docker"
)

// DatabaseProxyConfigVersion is the version of the generated proxy
// configuration. The PHP StartDatabaseProxy raises it when the configuration
// changes, so status checks recreate an older proxy.
const DatabaseProxyConfigVersion = "3"

// DatabaseProxyConfigVersionLabel is the label that holds that version.
const DatabaseProxyConfigVersionLabel = "coolify.databaseProxyConfigVersion"

// DatabaseProxyDir is the directory of the public proxy of a database
// (database_proxy_dir()).
func DatabaseProxyDir(uuid string) string {
	return DatabaseConfigurationDir + "/" + uuid + "/proxy"
}

// StartDatabaseProxy starts the TCP proxy that publishes a public database on
// its public port. The proxy is an nginx stream server in front of the
// container, so the database itself stays on the private network.
func StartDatabaseProxy(ctx context.Context, transport Transport, resource Resource) error {
	if resource.PublicPort == nil || *resource.PublicPort == 0 {
		return nil
	}
	internalPort, err := e08InternalDatabasePort(resource.Type, resource.EnableSSL)
	if err != nil {
		return err
	}
	directory := DatabaseProxyDir(resource.UUID)
	proxyContainer := resource.UUID + "-proxy"

	ipv6Enabled := false
	if output, inspectErr := transport.Run(ctx, []string{"docker network inspect " + e08EscapeShellValue(resource.Network) + " --format '{{.EnableIPv6}}'"}); inspectErr == nil {
		ipv6Enabled = strings.TrimSpace(output) == "true"
	}

	nginx := e08ProxyNginxConfiguration(int(*resource.PublicPort), ipv6Enabled, resource.UUID, internalPort, resource.PublicPortTimeout)
	compose, err := e08ProxyComposeFile(resource, directory, proxyContainer)
	if err != nil {
		return fmt.Errorf("build the compose file of the proxy of database %s: %w", resource.UUID, err)
	}

	composeFile := directory + "/docker-compose.yaml"
	commands := []string{
		"mkdir -p " + directory,
		"echo '" + e08Base64(nginx) + "' | base64 -d | tee " + directory + "/nginx.conf > /dev/null",
		"echo '" + e08Base64(compose) + "' | base64 -d | tee " + composeFile + " > /dev/null",
		// Pass -f so Compose uses only the file that Coolify wrote.
		"docker compose --project-directory " + directory + " -f " + composeFile + " pull",
		// Remove the old proxy only after the pull, so a failed pull keeps it
		// running.
		docker.RemoveContainerCommand(proxyContainer),
		"docker compose --project-directory " + directory + " -f " + composeFile + " up -d",
	}
	if _, err := transport.Run(ctx, commands); err != nil {
		return err
	}

	return nil
}

// e08InternalDatabasePort is the container port that the proxy forwards to.
func e08InternalDatabasePort(databaseType string, sslEnabled bool) (int, error) {
	switch databaseType {
	case "standalone-mariadb", "standalone-mysql":
		return 3306, nil
	case "standalone-postgresql", "standalone-supabase/postgres":
		return 5432, nil
	case "standalone-redis", "standalone-keydb", "standalone-dragonfly":
		if sslEnabled {
			return 6380, nil
		}

		return 6379, nil
	case "standalone-clickhouse":
		return 9000, nil
	case "standalone-mongodb":
		return 27017, nil
	}

	return 0, fmt.Errorf("unsupported database type: %s", databaseType)
}

// e08ProxyNginxConfiguration is the nginx stream configuration of the proxy.
// The upstream is a variable so nginx resolves it through Docker's DNS on new
// connections; a literal host would keep the address of a restarted database.
func e08ProxyNginxConfiguration(publicPort int, ipv6Enabled bool, container string, internalPort int, timeout *int32) string {
	listen := "listen " + strconv.Itoa(publicPort) + ";"
	if ipv6Enabled {
		listen += "\n        listen [::]:" + strconv.Itoa(publicPort) + ";"
	}
	proxyTimeout := 3600
	if timeout != nil && *timeout >= 1 {
		proxyTimeout = int(*timeout)
	}
	upstream := "set $upstream " + container + ":" + strconv.Itoa(internalPort) + ";\n        proxy_pass $upstream;"

	return "user  nginx;\n" +
		"worker_processes  2;\n" +
		"\n" +
		"error_log  /var/log/nginx/error.log;\n" +
		"\n" +
		"events {\n" +
		"    worker_connections  1024;\n" +
		"}\n" +
		"stream {\n" +
		"   resolver 127.0.0.11 valid=10s;\n" +
		"   server {\n" +
		"        " + listen + "\n" +
		"        " + upstream + "\n" +
		"        proxy_timeout " + strconv.Itoa(proxyTimeout) + "s;\n" +
		"   }\n" +
		"}"
}

// e08ProxyComposeFile is the docker-compose.yaml of the proxy container.
func e08ProxyComposeFile(resource Resource, directory, proxyContainer string) (string, error) {
	service := OrderedMap{
		{Key: "image", Value: "nginx:stable-alpine"},
		{Key: "container_name", Value: proxyContainer},
		{Key: "restart", Value: RestartMode},
		{Key: "labels", Value: OrderedMap{{Key: DatabaseProxyConfigVersionLabel, Value: DatabaseProxyConfigVersion}}},
		{Key: "ports", Value: []any{strconv.Itoa(int(*resource.PublicPort)) + ":" + strconv.Itoa(int(*resource.PublicPort))}},
		{Key: "networks", Value: []any{resource.Network}},
		{Key: "volumes", Value: []any{OrderedMap{
			{Key: "type", Value: "bind"},
			{Key: "source", Value: directory + "/nginx.conf"},
			{Key: "target", Value: "/etc/nginx/nginx.conf"},
		}}},
		{Key: "healthcheck", Value: OrderedMap{
			{Key: "test", Value: []any{"CMD", "stat", "/etc/nginx/nginx.conf"}},
			{Key: "interval", Value: "5s"},
			{Key: "timeout", Value: "5s"},
			{Key: "retries", Value: 3},
			{Key: "start_period", Value: "1s"},
		}},
	}

	compose := OrderedMap{
		{Key: "services", Value: OrderedMap{{Key: proxyContainer, Value: service}}},
		{Key: "networks", Value: OrderedMap{{Key: resource.Network, Value: OrderedMap{
			{Key: "external", Value: true},
			{Key: "name", Value: resource.Network},
			{Key: "attachable", Value: true},
		}}}},
	}

	return DumpYAML(compose, 2, 4)
}
