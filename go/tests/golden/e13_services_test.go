package golden_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"app/internal/compose"
	"app/internal/serviceops"
	"app/internal/ssh"
	"app/tests/golden"
)

// e13BatchShell is the remote shell that the SSH runner starts for a batch.
const e13BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e13EnvTempPattern is the random name of the environment file before it is
// moved to .env. Both stacks write it to <env.tmp>, like the upload temporary
// names of the shared normalizer.
var e13EnvTempPattern = regexp.MustCompile(`[a-z0-9]{24}\.env\.tmp`)

// e13Transport records every batch and file write that a service action sends,
// answers the scripted replies, and applies the sudo prefix of a non-root
// server exactly as the SSH runner does.
type e13Transport struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e13Transport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")
	command := t.sshCommand(e13BatchShell)
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	for _, reply := range t.replies {
		if strings.Contains(command+"\n"+script, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

func (t *e13Transport) WriteFile(_ context.Context, path, content string) error {
	remote := "tee '" + strings.ReplaceAll(path, "'", `'\''`) + "' > /dev/null"
	if t.nonRoot {
		remote = "sudo " + remote
	}
	command := t.sshCommand(remote)
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &content})

	return nil
}

func (t *e13Transport) sshCommand(remote string) string {
	quoted := "'" + strings.ReplaceAll(remote, "'", `'\''`) + "'"

	return "ssh -i '/tmp/e13-key' -- '" + t.user + "'@'" + t.ip + "' " + quoted
}

// TestServiceGoldenTranscripts is the gate of E-13: starting, restarting,
// stopping and deleting a service stack produces the transcript that the PHP
// actions recorded, including a non-root server, the predefined network and a
// generated domain.
func TestServiceGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("services")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no service fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			service := e13Service(t, fixture)
			transport := &e13Transport{
				user:    service.Server.User,
				ip:      service.Server.IP,
				nonRoot: service.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			errorText, generated := e13Run(t, fixture.Operation, service, transport)

			transcript, err := golden.Decode(transport.processes, map[string]string{service.Server.IP: service.Server.Name})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, generated)
			transcript = e13NormalizeEnvTemp(transcript)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				Error:     errorText,
			}
			mode := fixture.Compare
			if mode == "" {
				// The Compose file is compared as data: a YAML dump of another
				// stack writes the same document with another key order.
				mode = "semantic"
			}
			golden.AssertMatchesExpected(t, document, "services", testCase.Name, mode)
		})
	}
}

// e13Run runs the operation of a fixture and returns the message the user sees
// and the ids that the run generated.
func e13Run(t *testing.T, operation string, service *serviceops.Service, transport *e13Transport) (*string, []string) {
	t.Helper()

	ctx := context.Background()
	var err error
	generated := []string{}

	switch operation {
	case "service.start":
		var result serviceops.StartResult
		result, err = serviceops.Start(ctx, transport, service, serviceops.StartOptions{})
		generated = e13GeneratedParts(service, result)
	case "service.restart":
		var result serviceops.StartResult
		result, err = serviceops.Start(ctx, transport, service, serviceops.StartOptions{StopBeforeStart: true})
		generated = e13GeneratedParts(service, result)
	case "service.stop":
		err = serviceops.Stop(ctx, transport, service, serviceops.StopOptions{})
	case "service.delete":
		// The Delete button goes through DeleteResourceJob: stop, remove the
		// containers and volumes, then the rows.
		err = serviceops.Stop(ctx, transport, service, serviceops.StopOptions{DeleteConnectedNetworks: true})
		if err == nil {
			err = serviceops.Delete(ctx, transport, service, serviceops.DeleteOptions{
				DeleteVolumes:           true,
				DeleteConnectedNetworks: true,
				DeleteConfigurations:    true,
			})
		}
	default:
		t.Fatalf("unknown operation %q", operation)
	}

	if err == nil {
		return nil, generated
	}
	text := err.Error()

	return &text, generated
}

// e13GeneratedParts returns the part uuids that the first parse generated. The
// parts of a fixture are fixed, so their uuids stay as they are.
func e13GeneratedParts(service *serviceops.Service, result serviceops.StartResult) []string {
	if len(service.Applications)+len(service.Databases) > 0 {
		return nil
	}

	return result.PartUUIDs
}

// e13Service builds the service that the actions see from a fixture.
func e13Service(t *testing.T, fixture *golden.Fixture) *serviceops.Service {
	t.Helper()

	serverFixture := fixture.Server
	user := serverFixture.String("user")
	if user == "" {
		user = "root"
	}
	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}

	serviceFixture := fixture.Raw.Map("service")
	projectFixture := fixture.Project
	service := &serviceops.Service{
		UUID:                   serviceFixture.String("uuid"),
		Name:                   serviceFixture.String("name"),
		ComposeRaw:             serviceFixture.String("docker_compose_raw"),
		ConnectToDockerNetwork: serviceFixture.Bool("connect_to_docker_network"),
		ProjectName:            projectFixture.String("name"),
		EnvironmentName:        projectFixture.String("environment"),
		Network:                network,
		Server: serviceops.Server{
			IP:           serverFixture.String("ip"),
			Name:         serverFixture.String("name"),
			User:         user,
			Proxy:        serverFixture.String("proxy"),
			Settings:     e13ServerSettings(serverFixture.Map("settings")),
			IsFunctional: true,
		},
	}
	if service.EnvironmentName == "" {
		service.EnvironmentName = "production"
	}

	for _, item := range serviceFixture.List("environment_variables") {
		variable, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("environment variable %d must be a mapping", len(service.EnvironmentVariables)+1)
		}
		service.EnvironmentVariables = append(service.EnvironmentVariables, serviceops.Variable{
			Key:   variable.String("key"),
			Value: e13StringPointer(variable.String("value")),
		})
	}

	volumeOwner := ""
	for _, item := range serviceFixture.List("applications") {
		part, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("application must be a mapping")
		}
		if volumeOwner == "" {
			volumeOwner = part.String("name")
		}
		service.Applications = append(service.Applications, serviceops.Application{
			UUID: part.String("uuid"),
			Name: part.String("name"),
		})
	}
	for _, item := range serviceFixture.List("databases") {
		part, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("database must be a mapping")
		}
		if volumeOwner == "" {
			volumeOwner = part.String("name")
		}
		service.Databases = append(service.Databases, serviceops.Database{
			UUID: part.String("uuid"),
			Name: part.String("name"),
		})
	}

	for _, item := range serviceFixture.List("persistent_volumes") {
		volume, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("persistent volume must be a mapping")
		}
		storage := serviceops.PersistentStorage{Name: volume.String("name"), MountPath: volume.String("mount_path")}
		for index := range service.Applications {
			if service.Applications[index].Name == volumeOwner {
				service.Applications[index].PersistentStorages = append(service.Applications[index].PersistentStorages, storage)
			}
		}
		for index := range service.Databases {
			if service.Databases[index].Name == volumeOwner {
				service.Databases[index].PersistentStorages = append(service.Databases[index].PersistentStorages, storage)
			}
		}
	}

	return service
}

// e13NormalizeEnvTemp replaces the random name of the environment file. The
// name is not a database id, so the shared normalizer leaves it in.
func e13NormalizeEnvTemp(transcript golden.Transcript) golden.Transcript {
	replace := func(value string) string {
		return e13EnvTempPattern.ReplaceAllString(value, "<env.tmp>")
	}

	for index := range transcript.Calls {
		call := &transcript.Calls[index]
		call.Via = replace(call.Via)
		call.Host = replace(call.Host)
		call.Script = replace(call.Script)
		call.Command = replace(call.Command)
		call.Input = replace(call.Input)
		call.Upload = replace(call.Upload)
	}
	for index := range transcript.Files {
		file := &transcript.Files[index]
		file.Path = replace(file.Path)
		file.Content = replace(file.Content)
	}

	return transcript
}

// e13ServerSettings maps the fixture server settings that the Compose parser
// and the start commands read.
func e13ServerSettings(settings golden.Map) compose.ServerSettings {
	return compose.ServerSettings{
		WildcardDomain:           settings.String("wildcard_domain"),
		GenerateExactLabels:      settings.Bool("generate_exact_labels"),
		IsTrafficAnalyticsEnabl:  settings.Bool("is_traffic_analytics_enabled"),
		TraefikCertificateResol:  settings.String("traefik_certificate_resolver"),
		IsLogdrainCloudwatch:     settings.Bool("is_logdrain_cloudwatch_enabled"),
		IsLogdrainNewrelic:       settings.Bool("is_logdrain_newrelic_enabled"),
		IsLogdrainAxiom:          settings.Bool("is_logdrain_axiom_enabled"),
		IsLogdrainCustom:         settings.Bool("is_logdrain_custom_enabled"),
		LogdrainCloudwatchRegion: settings.String("logdrain_cloudwatch_region"),
		LogdrainCloudwatchGroup:  settings.String("logdrain_cloudwatch_group"),
		LogdrainCloudwatchPrefix: settings.String("logdrain_cloudwatch_prefix"),
	}
}

func e13StringPointer(value string) *string {
	return &value
}
