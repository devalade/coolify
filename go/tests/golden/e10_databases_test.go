package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/database"
	"app/models"
	"app/tests/golden"
)

// TestMongoDatabaseStartMatchesThePHPTranscript is the gate of E-10 for
// MongoDB: the Go start of a standalone MongoDB database produces the
// transcript that the PHP app recorded, including the SSL, custom
// configuration, public proxy and non-root variants.
func TestMongoDatabaseStartMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "mongodb") {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			resource := e10MongoResource(t, fixture)

			transport := &e08Transport{
				t:       t,
				user:    resource.Server.User,
				ip:      resource.Server.IP,
				nonRoot: resource.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			if _, err := database.StartMongo(context.Background(), transport, resource); err != nil {
				t.Fatalf("start: %v", err)
			}

			e10AssertTranscript(t, fixture, transport, testCase.Name, map[string]string{resource.Server.IP: resource.Server.Name})
		})
	}
	if ran == 0 {
		t.Fatal("no mongodb database fixture found")
	}
}

// TestClickhouseDatabaseStartMatchesThePHPTranscript is the gate of E-10 for
// ClickHouse, including the public proxy and non-root variants.
func TestClickhouseDatabaseStartMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "clickhouse") {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			resource := e10ClickhouseResource(t, fixture)

			transport := &e08Transport{
				t:       t,
				user:    resource.Server.User,
				ip:      resource.Server.IP,
				nonRoot: resource.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			if _, err := database.StartClickhouse(context.Background(), transport, resource); err != nil {
				t.Fatalf("start: %v", err)
			}

			e10AssertTranscript(t, fixture, transport, testCase.Name, map[string]string{resource.Server.IP: resource.Server.Name})
		})
	}
	if ran == 0 {
		t.Fatal("no clickhouse database fixture found")
	}
}

// e10AssertTranscript compares what the transport recorded with the expected
// transcript of the fixture.
func e10AssertTranscript(t *testing.T, fixture *golden.Fixture, transport *e08Transport, caseName string, hostNames map[string]string) {
	t.Helper()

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
	golden.AssertMatchesExpected(t, document, "databases", caseName, fixture.Compare)
}

// e10MongoResource builds the MongoDB resource that the start engine sees from
// a fixture, including the default volumes of the image and the CA certificate
// of the server.
func e10MongoResource(t *testing.T, fixture *golden.Fixture) database.MongoResource {
	t.Helper()

	databaseFixture := fixture.Database
	resource := database.MongoResource{
		Resource:      e10FixtureResource("standalone-mongodb", fixture),
		MongoUser:     e10DefaultString(databaseFixture, "mongo_initdb_root_username", "root"),
		MongoPassword: databaseFixture.String("mongo_initdb_root_password"),
		MongoDatabase: e10DefaultString(databaseFixture, "mongo_initdb_database", "default"),
		MongoConf:     e10StringPointer(databaseFixture.String("mongo_conf")),
		SSLMode:       e10DefaultString(databaseFixture, "ssl_mode", "require"),
	}

	resource.PersistentStorages = []database.PersistentStorage{
		{Name: "mongodb-configdb-" + resource.UUID, MountPath: "/data/configdb"},
		{Name: "mongodb-db-" + resource.UUID, MountPath: "/data/db"},
	}
	resource.CACertificate = e10FixtureCACertificate(t, fixture)

	return resource
}

// e10ClickhouseResource builds the ClickHouse resource that the start engine
// sees from a fixture, including the default data volume of the image.
func e10ClickhouseResource(t *testing.T, fixture *golden.Fixture) database.ClickhouseResource {
	t.Helper()

	databaseFixture := fixture.Database
	resource := database.ClickhouseResource{
		Resource:           e10FixtureResource("standalone-clickhouse", fixture),
		ClickhouseUser:     e10DefaultString(databaseFixture, "clickhouse_admin_user", "default"),
		ClickhousePassword: databaseFixture.String("clickhouse_admin_password"),
		ClickhouseDatabase: e10DefaultString(databaseFixture, "clickhouse_db", "default"),
	}

	resource.PersistentStorages = []database.PersistentStorage{
		{Name: "clickhouse-data-" + resource.UUID, MountPath: models.StandaloneClickhouseDataDirectory},
	}

	return resource
}

// e10FixtureResource fills the fields that every engine shares from a fixture.
func e10FixtureResource(resourceType string, fixture *golden.Fixture) database.Resource {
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
	environmentName := projectFixture.String("environment")
	if environmentName == "" {
		environmentName = "production"
	}

	resource := database.Resource{
		Type:            resourceType,
		Now:             fixture.Now,
		UUID:            databaseFixture.String("uuid"),
		Name:            databaseFixture.String("name"),
		Image:           databaseFixture.String("image"),
		ProjectName:     projectFixture.String("name"),
		EnvironmentName: environmentName,
		Network:         network,
		Server:          server,

		LimitsMemory:            e10DefaultString(databaseFixture, "limits_memory", "0"),
		LimitsMemorySwap:        e10DefaultString(databaseFixture, "limits_memory_swap", "0"),
		LimitsMemorySwappiness:  int32(e10DefaultInt(databaseFixture, "limits_memory_swappiness", 60)),
		LimitsMemoryReservation: e10DefaultString(databaseFixture, "limits_memory_reservation", "0"),
		LimitsCpus:              e10DefaultString(databaseFixture, "limits_cpus", "0"),
		LimitsCpuShares:         int32(e10DefaultInt(databaseFixture, "limits_cpu_shares", 1024)),

		HealthCheck: database.HealthCheck{
			Enabled:     e10DefaultBool(databaseFixture, "health_check_enabled", true),
			Interval:    int32(e10DefaultInt(databaseFixture, "health_check_interval", 15)),
			Timeout:     int32(e10DefaultInt(databaseFixture, "health_check_timeout", 5)),
			Retries:     int32(e10DefaultInt(databaseFixture, "health_check_retries", 5)),
			StartPeriod: int32(e10DefaultInt(databaseFixture, "health_check_start_period", 5)),
		},

		EnableSSL: databaseFixture.Bool("enable_ssl"),
		IsPublic:  databaseFixture.Bool("is_public"),

		IncludeCoolifyDefaultVariables: e10DefaultBool(databaseFixture, "include_coolify_default_variables", true),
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

	return resource
}

// e10FixtureCACertificate generates the CA certificate that every fixture
// server has.
func e10FixtureCACertificate(t *testing.T, fixture *golden.Fixture) *database.Certificate {
	t.Helper()

	certificate, err := database.GenerateCACertificate("Coolify CA Certificate", fixture.Now)
	if err != nil {
		t.Fatalf("generate the CA certificate: %v", err)
	}

	return &certificate
}

func e10StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func e10DefaultString(fixture golden.Map, key, fallback string) string {
	if value := fixture.String(key); value != "" {
		return value
	}

	return fallback
}

func e10DefaultInt(fixture golden.Map, key string, fallback int) int {
	value, ok := fixture.Get(key)
	if !ok {
		return fallback
	}
	number, isNumber := e08Int32(value)
	if !isNumber {
		return fallback
	}

	return int(number)
}

func e10DefaultBool(fixture golden.Map, key string, fallback bool) bool {
	value, ok := fixture.Get(key)
	if !ok {
		return fallback
	}
	flag, isFlag := value.(bool)
	if !isFlag {
		return fallback
	}

	return flag
}
