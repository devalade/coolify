package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/database"
	"app/tests/golden"
)

// TestMySQLDatabaseStartMatchesThePHPTranscript is the gate of E-09: the Go
// start of a standalone MySQL or MariaDB database, including the SSL, custom
// configuration, public proxy and non-root variants, produces the transcript
// that the PHP app recorded.
func TestMySQLDatabaseStartMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		isMysql := strings.HasPrefix(testCase.Name, "mysql")
		isMariadb := strings.HasPrefix(testCase.Name, "mariadb")
		if !isMysql && !isMariadb {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			resource, hostNames := e09FixtureResource(t, fixture)

			start := func(transport database.Transport) error {
				if isMysql {
					_, err := database.StartMysql(context.Background(), transport, e09MysqlResource(resource, fixture))

					return err
				}
				_, err := database.StartMariadb(context.Background(), transport, e09MariadbResource(resource, fixture))

				return err
			}

			transport := &e08Transport{
				t:       t,
				user:    resource.Server.User,
				ip:      resource.Server.IP,
				nonRoot: resource.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			if err := start(transport); err != nil {
				t.Fatalf("start: %v", err)
			}

			transcript, err := golden.Decode(transport.processes, hostNames)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				HTTP:      []golden.HTTPCall{},
			}
			golden.AssertMatchesExpected(t, document, "databases", testCase.Name, fixture.Compare)
		})
	}
	if ran == 0 {
		t.Fatal("no mysql or mariadb database fixture found")
	}
}

// e09MysqlResource builds the MySQL resource of a fixture.
func e09MysqlResource(resource database.Resource, fixture *golden.Fixture) database.MysqlResource {
	return database.MysqlResource{
		Resource:          resource,
		MysqlRootPassword: fixture.Database.String("mysql_root_password"),
		MysqlUser:         fixture.Database.String("mysql_user"),
		MysqlDatabase:     fixture.Database.String("mysql_database"),
		MysqlPassword:     fixture.Database.String("mysql_password"),
		MysqlConf:         e08StringPointer(fixture.Database.String("mysql_conf")),
	}
}

// e09MariadbResource builds the MariaDB resource of a fixture.
func e09MariadbResource(resource database.Resource, fixture *golden.Fixture) database.MariadbResource {
	return database.MariadbResource{
		Resource:            resource,
		MariadbRootPassword: fixture.Database.String("mariadb_root_password"),
		MariadbUser:         fixture.Database.String("mariadb_user"),
		MariadbDatabase:     fixture.Database.String("mariadb_database"),
		MariadbPassword:     fixture.Database.String("mariadb_password"),
		MariadbConf:         e08StringPointer(fixture.Database.String("mariadb_conf")),
	}
}

// e09FixtureResource builds the shared resource that the start engine sees from
// a fixture, including the default persistent volume of the engine and the CA
// certificate of the server.
func e09FixtureResource(t *testing.T, fixture *golden.Fixture) (database.Resource, map[string]string) {
	t.Helper()

	serverFixture := fixture.Server
	databaseFixture := fixture.Database
	projectFixture := fixture.Project

	server := database.Server{
		UUID:         serverFixture.String("uuid"),
		Name:         serverFixture.String("name"),
		IP:           serverFixture.String("ip"),
		User:         serverFixture.String("user"),
		IsFunctional: true,
	}
	if server.User == "" {
		server.User = "root"
	}

	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}

	resource := database.Resource{
		Type:            "standalone-" + databaseFixture.String("type"),
		Now:             fixture.Now,
		UUID:            databaseFixture.String("uuid"),
		Name:            databaseFixture.String("name"),
		Image:           databaseFixture.String("image"),
		ProjectName:     projectFixture.String("name"),
		EnvironmentName: projectFixture.String("environment"),
		Network:         network,
		Server:          server,

		LimitsMemory:            e08DefaultString(databaseFixture, "limits_memory", "0"),
		LimitsMemorySwap:        e08DefaultString(databaseFixture, "limits_memory_swap", "0"),
		LimitsMemorySwappiness:  int32(e08DefaultInt(databaseFixture, "limits_memory_swappiness", 60)),
		LimitsMemoryReservation: e08DefaultString(databaseFixture, "limits_memory_reservation", "0"),
		LimitsCpus:              e08DefaultString(databaseFixture, "limits_cpus", "0"),
		LimitsCpuShares:         int32(e08DefaultInt(databaseFixture, "limits_cpu_shares", 1024)),

		HealthCheck: database.HealthCheck{
			Enabled:     e08DefaultBool(databaseFixture, "health_check_enabled", true),
			Interval:    int32(e08DefaultInt(databaseFixture, "health_check_interval", 15)),
			Timeout:     int32(e08DefaultInt(databaseFixture, "health_check_timeout", 5)),
			Retries:     int32(e08DefaultInt(databaseFixture, "health_check_retries", 5)),
			StartPeriod: int32(e08DefaultInt(databaseFixture, "health_check_start_period", 5)),
		},

		EnableSSL: databaseFixture.Bool("enable_ssl"),
		IsPublic:  databaseFixture.Bool("is_public"),
	}
	if resource.EnvironmentName == "" {
		resource.EnvironmentName = "production"
	}
	if value := databaseFixture.String("ports_mappings"); value != "" {
		resource.PortsMappings = strings.Split(value, ",")
	}
	if port, ok := databaseFixture.Get("public_port"); ok {
		if number, isNumber := e08Int32(port); isNumber {
			resource.PublicPort = &number
		}
	}
	if timeout, ok := databaseFixture.Get("public_port_timeout"); ok {
		if number, isNumber := e08Int32(timeout); isNumber {
			resource.PublicPortTimeout = &number
		}
	}
	if cpuset := databaseFixture.String("limits_cpuset"); cpuset != "" {
		resource.LimitsCpuset = &cpuset
	}
	if options := databaseFixture.String("custom_docker_run_options"); options != "" {
		resource.CustomDockerRunOptions = &options
	}

	resource.PersistentStorages = []database.PersistentStorage{{
		Name:      databaseFixture.String("type") + "-data-" + resource.UUID,
		MountPath: "/var/lib/mysql",
	}}
	resource.IncludeCoolifyDefaultVariables = e08DefaultBool(databaseFixture, "include_coolify_default_variables", true)

	caCertificate, err := database.GenerateCACertificate("Coolify CA Certificate", fixture.Now)
	if err != nil {
		t.Fatalf("generate the CA certificate: %v", err)
	}
	resource.CACertificate = &caCertificate

	return resource, map[string]string{server.IP: server.Name}
}
