package docker

import "strings"

var p03DatabaseDockerImages = []string{
	"bitnami/mariadb",
	"bitnami/mongodb",
	"bitnami/redis",
	"bitnamilegacy/mariadb",
	"bitnamilegacy/mongodb",
	"bitnamilegacy/redis",
	"bitnamisecure/mariadb",
	"bitnamisecure/mongodb",
	"bitnamisecure/redis",
	"mysql",
	"bitnami/mysql",
	"bitnamilegacy/mysql",
	"bitnamisecure/mysql",
	"mysql/mysql-server",
	"mariadb",
	"postgis/postgis",
	"postgres",
	"bitnami/postgresql",
	"bitnamilegacy/postgresql",
	"bitnamisecure/postgresql",
	"supabase/postgres",
	"elestio/postgres",
	"mongo",
	"redis",
	"memcached",
	"couchdb",
	"neo4j",
	"influxdb",
	"clickhouse/clickhouse-server",
	"timescaledb/timescaledb",
	"timescaledb",
	"timescaledb-ha",
	"pgvector/pgvector",
}

var p03KnownApplicationImages = []string{
	"supertokens/supertokens-mysql",
	"supertokens/supertokens-postgresql",
	"supertokens/supertokens-mongodb",
	"registry.supertokens.io/supertokens/supertokens-mysql",
	"registry.supertokens.io/supertokens/supertokens-postgresql",
	"registry.supertokens.io/supertokens/supertokens-mongodb",
	"registry.supertokens.io/supertokens",
	"metabase/metabase",
	"amancevice/superset",
	"nocodb/nocodb",
	"ghcr.io/umami-software/umami",
	"infisical/infisical",
	"postgrest/postgrest",
	"supabase/postgres-meta",
	"bluewaveuptime/uptime_redis",
}

// IsDatabaseImage reports whether an image is a database. A Compose service
// config makes the guess more precise.
func IsDatabaseImage(image *string, serviceConfig map[string]any) bool {
	if image == nil {
		return false
	}

	imageName := *image
	if !strings.Contains(imageName, ":") {
		imageName += ":latest"
	}
	if colon := strings.Index(imageName, ":"); colon >= 0 {
		imageName = imageName[:colon]
	}

	baseImageName := imageName
	if slash := strings.LastIndex(baseImageName, "/"); slash >= 0 {
		baseImageName = baseImageName[slash+1:]
	}

	known := false
	for _, databaseImage := range p03DatabaseDockerImages {
		baseName := databaseImage
		if slash := strings.LastIndex(baseName, "/"); slash >= 0 {
			baseName = baseName[slash+1:]
		}
		if baseImageName == baseName {
			known = true
			break
		}
	}
	if !known {
		return false
	}
	if serviceConfig != nil {
		return IsDatabaseImageWithContext(imageName, serviceConfig)
	}

	return true
}

// IsDatabaseImageWithContext uses the Compose service to tell a database apart
// from an application image that happens to contain a database name.
func IsDatabaseImageWithContext(imageName string, serviceConfig map[string]any) bool {
	for _, pattern := range p03KnownApplicationImages {
		if strings.Contains(imageName, pattern) {
			return false
		}
	}

	databasePorts := []string{"3306", "5432", "27017", "6379", "8086", "9200", "7687", "8123"}
	hasStandardDatabasePort := false
	for _, port := range p03List(serviceConfig["ports"]) {
		portText := p03String(port)
		for _, databasePort := range databasePorts {
			if strings.Contains(portText, databasePort) {
				hasStandardDatabasePort = true
				break
			}
		}
		if hasStandardDatabasePort {
			break
		}
	}

	hasDatabaseEnv := false
	hasApplicationEnv := false
	for _, variable := range p03List(serviceConfig["environment"]) {
		upper := strings.ToUpper(p03String(variable))
		if p03ContainsAny(upper, []string{"MYSQL_ROOT_PASSWORD", "POSTGRES_PASSWORD", "MONGO_INITDB_ROOT_PASSWORD", "REDIS_PASSWORD"}) {
			hasDatabaseEnv = true
		}
		if p03ContainsAny(upper, []string{"SERVICE_FQDN", "API_KEYS", "APP_", "APPLICATION_"}) {
			hasApplicationEnv = true
		}
	}

	healthcheck, _ := serviceConfig["healthcheck"].(map[string]any)
	healthcheckText := ""
	switch test := healthcheck["test"].(type) {
	case []any:
		parts := make([]string, 0, len(test))
		for _, part := range test {
			parts = append(parts, p03String(part))
		}
		healthcheckText = strings.Join(parts, " ")
	case string:
		healthcheckText = test
	}

	hasDatabaseHealthcheck := false
	hasApplicationHealthcheck := false
	if healthcheckText != "" {
		upper := strings.ToUpper(healthcheckText)
		if p03ContainsAny(upper, []string{"PG_ISREADY", "MYSQLADMIN PING", "MONGO", "REDIS-CLI PING"}) {
			hasDatabaseHealthcheck = true
		}
		if p03ContainsAny(upper, []string{"CURL", "WGET", "HTTP://", "HTTPS://", "/HEALTH", "/API/", "/HELLO"}) {
			hasApplicationHealthcheck = true
		}
	}

	dependsOnDatabases := false
	switch dependsOn := serviceConfig["depends_on"].(type) {
	case map[string]any:
		for serviceName := range dependsOn {
			if p03ContainsAny(serviceName, []string{"mysql", "postgres", "mongo", "redis", "mariadb"}) {
				dependsOnDatabases = true
				break
			}
		}
	case []any:
		for _, serviceName := range dependsOn {
			if p03ContainsAny(p03String(serviceName), []string{"mysql", "postgres", "mongo", "redis", "mariadb"}) {
				dependsOnDatabases = true
				break
			}
		}
	}

	switch {
	case hasApplicationEnv && dependsOnDatabases:
		return false
	case hasApplicationHealthcheck:
		return false
	case hasStandardDatabasePort && hasDatabaseHealthcheck:
		return true
	case hasDatabaseEnv:
		return true
	case dependsOnDatabases:
		return false
	}

	return true
}

func p03ContainsAny(value string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}

	return false
}
