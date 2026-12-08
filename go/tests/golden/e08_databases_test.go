package golden_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/database"
	"app/internal/ssh"
	"app/tests/golden"
)

// e08BatchShell is the remote shell that the SSH runner starts for a batch.
const e08BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e08Transport records every batch that a database start sends, answers the
// scripted replies of the fixture, and applies the sudo prefix of a non-root
// server exactly as the SSH runner does.
type e08Transport struct {
	t         *testing.T
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e08Transport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")
	command := "ssh -i '/tmp/e08-key' -- '" + t.user + "'@'" + t.ip + "' '" + e08BatchShell + "'"
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	for _, reply := range t.replies {
		if strings.Contains(command+"\n"+script, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

// TestPostgresDatabaseStartMatchesThePHPTranscript is the gate of E-08: the Go
// start of a standalone PostgreSQL database, including the SSL, custom
// configuration, public proxy and non-root variants, produces the transcript
// that the PHP app recorded.
func TestPostgresDatabaseStartMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !strings.HasPrefix(testCase.Name, "postgresql") {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			resource, hostNames := e08PostgresResource(t, fixture)

			transport := &e08Transport{
				t:       t,
				user:    resource.Server.User,
				ip:      resource.Server.IP,
				nonRoot: resource.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			if _, err := database.StartPostgres(context.Background(), transport, resource); err != nil {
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
		t.Fatal("no postgresql database fixture found")
	}
}

// e08PostgresResource builds the resource that the start engine sees from a
// fixture, including the default persistent volume of the PostgreSQL image and
// the CA certificate of the server.
func e08PostgresResource(t *testing.T, fixture *golden.Fixture) (database.Resource, map[string]string) {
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
		Type:            "standalone-postgresql",
		Now:             fixture.Now,
		UUID:            databaseFixture.String("uuid"),
		Name:            databaseFixture.String("name"),
		Image:           databaseFixture.String("image"),
		ProjectName:     projectFixture.String("name"),
		EnvironmentName: projectFixture.String("environment"),
		Network:         network,
		Server:          server,

		PostgresUser:     databaseFixture.String("postgres_user"),
		PostgresPassword: databaseFixture.String("postgres_password"),
		PostgresDatabase: databaseFixture.String("postgres_db"),
		PostgresConf:     e08StringPointer(databaseFixture.String("postgres_conf")),
		PostgresInitdb:   e08StringPointer(databaseFixture.String("postgres_initdb_args")),
		PostgresAuth:     e08StringPointer(databaseFixture.String("postgres_host_auth_method")),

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
	if resource.PostgresUser == "" {
		resource.PostgresUser = "postgres"
	}
	if resource.PostgresDatabase == "" {
		resource.PostgresDatabase = "postgres"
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
		Name:      "postgres-data-" + resource.UUID,
		MountPath: e08PostgresDataMountPath(resource.Image),
	}}
	resource.IncludeCoolifyDefaultVariables = e08DefaultBool(databaseFixture, "include_coolify_default_variables", true)

	caCertificate, err := database.GenerateCACertificate("Coolify CA Certificate", fixture.Now)
	if err != nil {
		t.Fatalf("generate the CA certificate: %v", err)
	}
	resource.CACertificate = &caCertificate

	return resource, map[string]string{server.IP: server.Name}
}

// e08PostgresDataMountPath is the data mount of the image version: 18 and later
// mount the parent directory of the cluster.
func e08PostgresDataMountPath(image string) string {
	if strings.Contains(image, ":18") || strings.Contains(image, ":pg18") {
		return "/var/lib/postgresql"
	}

	return "/var/lib/postgresql/data"
}

func e08StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func e08DefaultString(fixture golden.Map, key, fallback string) string {
	if value := fixture.String(key); value != "" {
		return value
	}

	return fallback
}

func e08DefaultInt(fixture golden.Map, key string, fallback int) int {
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

func e08DefaultBool(fixture golden.Map, key string, fallback bool) bool {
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

func e08Int32(value any) (int32, bool) {
	switch number := value.(type) {
	case int64:
		return int32(number), true
	case float64:
		return int32(number), true
	case int:
		return int32(number), true
	}

	return 0, false
}
