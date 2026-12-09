package golden_test

import (
	"context"
	"testing"

	"app/internal/database"
	"app/internal/resourceops"
	"app/internal/serviceops"
	"app/tests/golden"
)

// TestResourceDeleteGoldenTranscripts is the gate of E-26: a resource delete
// (application, preview, database, service) and a deferred container removal
// produce the transcript that the PHP jobs recorded.
func TestResourceDeleteGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("resource-delete")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no resource-delete fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			server := e26Server(fixture)
			transport := &e13Transport{
				user:    server.User,
				ip:      server.IP,
				nonRoot: server.User != "root",
				replies: fixture.ServerReplies,
			}

			ctx := context.Background()
			var runErr error
			switch fixture.Operation {
			case "container.remove":
				runErr = resourceops.RemoveContainer(ctx, transport, server, fixture.Raw.String("container"), 60, 10)
			case "resource.delete":
				if fixture.Raw.Map("options").Bool("delete_from_coolify_only") {
					// DeleteResourceJob makes no remote call on this path.
					break
				}
				runErr = resourceops.Delete(ctx, transport, e26Target(t, fixture), e26Options(fixture))
			default:
				t.Fatalf("unknown operation %q", fixture.Operation)
			}

			transcript, err := golden.Decode(transport.processes, map[string]string{server.IP: server.Name})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			var errorText *string
			if runErr != nil {
				text := runErr.Error()
				errorText = &text
			}
			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				Error:     errorText,
			}
			golden.AssertMatchesExpected(t, document, "resource-delete", testCase.Name, fixture.Compare)
		})
	}
}

func e26Server(fixture *golden.Fixture) resourceops.Server {
	server := fixture.Server
	settings := server.Map("settings")
	user := server.String("user")
	if user == "" {
		user = "root"
	}

	return resourceops.Server{
		ID:            1,
		UUID:          server.String("uuid"),
		Name:          server.String("name"),
		IP:            server.String("ip"),
		User:          user,
		DockerVersion: e26StringPointer(settings.String("docker_version")),
		IsFunctional:  true,
		IsSwarm:       settings.Bool("is_swarm_manager") || settings.Bool("is_swarm_worker"),
	}
}

func e26Options(fixture *golden.Fixture) resourceops.Options {
	options := fixture.Raw.Map("options")

	return resourceops.Options{
		DeleteVolumes:           e26Option(options, "delete_volumes"),
		DeleteConnectedNetworks: e26Option(options, "delete_connected_networks"),
		DeleteConfigurations:    e26Option(options, "delete_configurations"),
	}
}

func e26Option(options golden.Map, key string) bool {
	if _, ok := options.Get(key); !ok {
		return true
	}

	return options.Bool(key)
}

func e26Target(t *testing.T, fixture *golden.Fixture) resourceops.RemoteTarget {
	t.Helper()

	kind := fixture.Raw.Map("resource").String("kind")
	if kind == "" {
		kind = "application"
	}
	server := e26Server(fixture)

	switch kind {
	case "preview":
		preview := fixture.Raw.Map("preview")
		target := e26ApplicationTarget(fixture, server)
		target.Preview = &resourceops.Preview{
			PullRequestID:      int(preview.Int("pull_request_id")),
			ComposeVolumeNames: e26Strings(preview.List("compose_volume_names")),
		}

		return target
	case "database":
		databaseFixture := fixture.Database
		dbServer := database.Server{
			UUID:          server.UUID,
			Name:          server.Name,
			IP:            server.IP,
			User:          server.User,
			DockerVersion: server.DockerVersion,
			IsFunctional:  server.IsFunctional,
		}
		target := &resourceops.DatabaseTarget{
			Database: database.LifecycleTarget{
				Type:     "standalone-" + databaseFixture.String("type"),
				UUID:     databaseFixture.String("uuid"),
				Name:     databaseFixture.String("name"),
				Server:   dbServer,
				IsPublic: databaseFixture.Bool("is_public"),
			},
		}
		for _, item := range fixture.Raw.List("persistent_storages") {
			storage, ok := item.(golden.Map)
			if !ok {
				t.Fatalf("persistent storage must be a mapping")
			}
			target.Database.PersistentStorages = append(target.Database.PersistentStorages, database.PersistentStorage{
				Name:      storage.String("name"),
				MountPath: storage.String("mount_path"),
			})
		}

		return target
	case "service":
		return &resourceops.ServiceTarget{Service: e26Service(t, fixture, server)}
	}

	return e26ApplicationTarget(fixture, server)
}

func e26ApplicationTarget(fixture *golden.Fixture, server resourceops.Server) *resourceops.ApplicationTarget {
	application := fixture.Application
	target := resourceops.NewApplicationTarget(application.String("uuid"), application.String("name"), application.String("build_pack"), server)
	if grace := int(application.Int("stop_grace_period")); grace > 0 {
		target.StopGracePeriodSeconds = grace
	}
	for _, item := range fixture.Raw.List("persistent_storages") {
		storage, ok := item.(golden.Map)
		if !ok {
			continue
		}
		target.PersistentStorages = append(target.PersistentStorages, resourceops.Storage{
			Name:                   storage.String("name"),
			HostPath:               e26StringPointer(storage.String("host_path")),
			IsPreviewSuffixEnabled: e26OptionDefault(storage, "is_preview_suffix_enabled"),
		})
	}
	for _, item := range fixture.Raw.List("previews") {
		preview, ok := item.(golden.Map)
		if !ok {
			continue
		}
		target.Previews = append(target.Previews, resourceops.Preview{PullRequestID: int(preview.Int("pull_request_id"))})
	}

	return target
}

func e26OptionDefault(mapping golden.Map, key string) bool {
	if _, ok := mapping.Get(key); !ok {
		return true
	}

	return mapping.Bool(key)
}

func e26Service(t *testing.T, fixture *golden.Fixture, server resourceops.Server) serviceops.Service {
	t.Helper()

	serviceFixture := fixture.Raw.Map("service")
	network := fixture.Destination.String("network")
	if network == "" {
		network = "coolify"
	}
	service := serviceops.Service{
		UUID:                   serviceFixture.String("uuid"),
		Name:                   serviceFixture.String("name"),
		ComposeRaw:             serviceFixture.String("docker_compose_raw"),
		ConnectToDockerNetwork: serviceFixture.Bool("connect_to_docker_network"),
		ProjectName:            fixture.Project.String("name"),
		EnvironmentName:        fixture.Project.String("environment"),
		Network:                network,
		Server: serviceops.Server{
			IP:            server.IP,
			Name:          server.Name,
			User:          server.User,
			DockerVersion: server.DockerVersion,
			IsFunctional:  server.IsFunctional,
		},
	}
	if service.EnvironmentName == "" {
		service.EnvironmentName = "production"
	}

	for _, item := range serviceFixture.List("applications") {
		part, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("application must be a mapping")
		}
		service.Applications = append(service.Applications, serviceops.Application{UUID: part.String("uuid"), Name: part.String("name")})
	}
	for _, item := range serviceFixture.List("databases") {
		part, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("database must be a mapping")
		}
		service.Databases = append(service.Databases, serviceops.Database{UUID: part.String("uuid"), Name: part.String("name")})
	}
	for _, item := range fixture.Raw.List("persistent_storages") {
		storage, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("persistent storage must be a mapping")
		}
		owner := storage.String("owner")
		for index := range service.Applications {
			if service.Applications[index].Name == owner {
				service.Applications[index].PersistentStorages = append(service.Applications[index].PersistentStorages, serviceops.PersistentStorage{
					Name:      storage.String("name"),
					MountPath: storage.String("mount_path"),
				})
			}
		}
		for index := range service.Databases {
			if service.Databases[index].Name == owner {
				service.Databases[index].PersistentStorages = append(service.Databases[index].PersistentStorages, serviceops.PersistentStorage{
					Name:      storage.String("name"),
					MountPath: storage.String("mount_path"),
				})
			}
		}
	}

	return service
}

func e26StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func e26Strings(items []any) []string {
	values := make([]string, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok {
			values = append(values, value)
		}
	}

	return values
}
