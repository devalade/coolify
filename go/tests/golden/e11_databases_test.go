package golden_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"app/internal/database"
	"app/internal/ssh"
	"app/tests/golden"
)

// e11BatchShell is the remote shell that the SSH runner starts for a batch.
const e11BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e11Transport records every batch that a database start sends, answers the
// scripted replies of the fixture, and applies the sudo prefix of a non-root
// server exactly as the SSH runner does.
type e11Transport struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e11Transport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")
	command := "ssh -i '/tmp/e11-key' -- '" + t.user + "'@'" + t.ip + "' '" + e11BatchShell + "'"
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	for _, reply := range t.replies {
		if strings.Contains(command+"\n"+script, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

// TestRedisFamilyDatabaseStartMatchesThePHPTranscript is the gate of E-11: the
// Go start of a standalone Redis, KeyDB and Dragonfly database, including the
// SSL, custom configuration, public proxy and non-root variants, produces the
// transcript that the PHP app recorded.
func TestRedisFamilyDatabaseStartMatchesThePHPTranscript(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !e11Case(testCase.Name) {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			resource, hostNames := e11Resource(t, fixture)

			transport := &e11Transport{
				user:    resource.Server.User,
				ip:      resource.Server.IP,
				nonRoot: resource.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			if err := e11Start(context.Background(), transport, resource); err != nil {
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
		t.Fatal("no redis family database fixture found")
	}
}

// e11Case reports whether a fixture case belongs to this task.
func e11Case(name string) bool {
	return strings.HasPrefix(name, "redis") ||
		strings.HasPrefix(name, "keydb") ||
		strings.HasPrefix(name, "dragonfly")
}

// e11Start runs the start of the engine of the resource.
func e11Start(ctx context.Context, transport database.Transport, resource database.E11Resource) error {
	var err error
	switch resource.Type {
	case database.E11RedisType:
		_, err = database.StartRedis(ctx, transport, resource)
	case database.E11KeydbType:
		_, err = database.StartKeydb(ctx, transport, resource)
	case database.E11DragonflyType:
		_, err = database.StartDragonfly(ctx, transport, resource)
	default:
		return fmt.Errorf("unexpected database type %q", resource.Type)
	}

	return err
}

// e11Resource builds the resource that the start engine sees from a fixture,
// including the default persistent volume of the engine image and the CA
// certificate of the server.
func e11Resource(t *testing.T, fixture *golden.Fixture) (database.E11Resource, map[string]string) {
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

	resourceType, prefix, passwordKey, confKey := e11FixtureType(t, databaseFixture.String("type"))

	resource := database.E11Resource{
		Type:            resourceType,
		Now:             fixture.Now,
		UUID:            databaseFixture.String("uuid"),
		Name:            databaseFixture.String("name"),
		Image:           databaseFixture.String("image"),
		ProjectName:     projectFixture.String("name"),
		EnvironmentName: projectFixture.String("environment"),
		Network:         network,
		Server:          server,

		Password: databaseFixture.String(passwordKey),

		LimitsMemory:            e11DefaultString(databaseFixture, "limits_memory", "0"),
		LimitsMemorySwap:        e11DefaultString(databaseFixture, "limits_memory_swap", "0"),
		LimitsMemorySwappiness:  int32(e11DefaultInt(databaseFixture, "limits_memory_swappiness", 60)),
		LimitsMemoryReservation: e11DefaultString(databaseFixture, "limits_memory_reservation", "0"),
		LimitsCpus:              e11DefaultString(databaseFixture, "limits_cpus", "0"),
		LimitsCpuShares:         int32(e11DefaultInt(databaseFixture, "limits_cpu_shares", 1024)),

		HealthCheck: database.HealthCheck{
			Enabled:     e11DefaultBool(databaseFixture, "health_check_enabled", true),
			Interval:    int32(e11DefaultInt(databaseFixture, "health_check_interval", 15)),
			Timeout:     int32(e11DefaultInt(databaseFixture, "health_check_timeout", 5)),
			Retries:     int32(e11DefaultInt(databaseFixture, "health_check_retries", 5)),
			StartPeriod: int32(e11DefaultInt(databaseFixture, "health_check_start_period", 5)),
		},

		EnableSSL: databaseFixture.Bool("enable_ssl"),
		IsPublic:  databaseFixture.Bool("is_public"),
	}
	if resource.EnvironmentName == "" {
		resource.EnvironmentName = "production"
	}
	if confKey != "" {
		resource.Conf = e11StringPointer(databaseFixture.String(confKey))
	}
	if value := databaseFixture.String("ports_mappings"); value != "" {
		resource.PortsMappings = strings.Split(value, ",")
	}
	if port, ok := databaseFixture.Get("public_port"); ok {
		if number, isNumber := e11Int32(port); isNumber {
			resource.PublicPort = &number
		}
	}
	if timeout, ok := databaseFixture.Get("public_port_timeout"); ok {
		if number, isNumber := e11Int32(timeout); isNumber {
			resource.PublicPortTimeout = &number
		}
	}
	if cpuset := databaseFixture.String("limits_cpuset"); cpuset != "" {
		resource.LimitsCpuset = &cpuset
	}
	if options := databaseFixture.String("custom_docker_run_options"); options != "" {
		resource.CustomDockerRunOptions = &options
	}

	for _, item := range databaseFixture.List("environment_variables") {
		variable, isMap := item.(golden.Map)
		if !isMap {
			continue
		}
		resource.EnvironmentVariables = append(resource.EnvironmentVariables, database.E11Variable{
			Key:   variable.String("key"),
			Value: variable.String("value"),
		})
	}
	// Redis keeps its password in the REDIS_PASSWORD variable, which decides
	// the stored password too.
	if resource.Password == "" {
		for _, variable := range resource.EnvironmentVariables {
			if variable.Key == "REDIS_PASSWORD" {
				resource.Password = variable.Value

				break
			}
		}
	}

	resource.PersistentStorages = []database.PersistentStorage{{
		Name:      prefix + "-data-" + resource.UUID,
		MountPath: "/data",
	}}
	resource.IncludeCoolifyDefaultVariables = e11DefaultBool(databaseFixture, "include_coolify_default_variables", true)

	caCertificate, err := database.GenerateCACertificate("Coolify CA Certificate", fixture.Now)
	if err != nil {
		t.Fatalf("generate the CA certificate: %v", err)
	}
	resource.CACertificate = &caCertificate

	return resource, map[string]string{server.IP: server.Name}
}

// e11FixtureType returns the resource type, the volume prefix, and the
// password and configuration keys of a fixture database type.
func e11FixtureType(t *testing.T, fixtureType string) (resourceType, volumePrefix, passwordKey, confKey string) {
	t.Helper()

	switch fixtureType {
	case "redis":
		return database.E11RedisType, "redis", "", "redis_conf"
	case "keydb":
		return database.E11KeydbType, "keydb", "keydb_password", "keydb_conf"
	case "dragonfly":
		return database.E11DragonflyType, "dragonfly", "dragonfly_password", ""
	default:
		t.Fatalf("unexpected database type %q", fixtureType)
	}

	return "", "", "", ""
}

func e11StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func e11DefaultString(fixture golden.Map, key, fallback string) string {
	if value := fixture.String(key); value != "" {
		return value
	}

	return fallback
}

func e11DefaultInt(fixture golden.Map, key string, fallback int) int {
	value, ok := fixture.Get(key)
	if !ok {
		return fallback
	}
	number, isNumber := e11Int32(value)
	if !isNumber {
		return fallback
	}

	return int(number)
}

func e11DefaultBool(fixture golden.Map, key string, fallback bool) bool {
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

func e11Int32(value any) (int32, bool) {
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
