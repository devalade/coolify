package docker_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/internal/docker"
)

type p03Fixtures struct {
	ParseImage []struct {
		Input string          `json:"input"`
		Want  p03ImageFixture `json:"want"`
	} `json:"parse_image"`

	RegistryNormalize []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"registry_normalize"`

	RegistryFromImage []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"registry_from_image"`

	RegistryParseConfig []struct {
		Config *string `json:"config"`
		Want   []struct {
			Registry string  `json:"registry"`
			Source   string  `json:"source"`
			Username *string `json:"username"`
		} `json:"want"`
	} `json:"registry_parse_config"`

	RegistrySingleConfig []struct {
		Config   *string `json:"config"`
		Registry string  `json:"registry"`
		Want     struct {
			Status string  `json:"status"`
			Config *string `json:"config"`
		} `json:"want"`
	} `json:"registry_single_config"`

	ParseEngineVersion []struct {
		Input *string `json:"input"`
		Want  *string `json:"want"`
	} `json:"parse_engine_version"`

	EngineVersionFromJSON []struct {
		Input *string `json:"input"`
		Want  *string `json:"want"`
	} `json:"engine_version_from_json"`

	StopTimeoutOption []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"stop_timeout_option"`

	CheckMinimumVersion []struct {
		Version string  `json:"version"`
		Minimum string  `json:"minimum"`
		Want    *string `json:"want"`
	} `json:"check_minimum_version"`

	EscapeShellValue []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"escape_shell_value"`

	DockerStopCommand []struct {
		Timeout    int     `json:"timeout"`
		Containers string  `json:"containers"`
		Version    *string `json:"version"`
		Want       string  `json:"want"`
	} `json:"docker_stop_command"`

	DockerRemoveWithTimeout []struct {
		Container string `json:"container"`
		Timeout   int    `json:"timeout"`
		KillAfter int    `json:"killAfter"`
		Want      string `json:"want"`
	} `json:"docker_remove_with_timeout"`

	DockerRemoveCommand []struct {
		Container string `json:"container"`
		Want      string `json:"want"`
	} `json:"docker_remove_command"`

	DockerIgnoreError []struct {
		Command      string `json:"command"`
		IgnoredError string `json:"ignoredError"`
		Want         string `json:"want"`
	} `json:"docker_ignore_error"`

	DockerNetworkRemove []struct {
		Network string `json:"network"`
		Want    string `json:"want"`
	} `json:"docker_network_remove"`

	DockerReadonlyMount []struct {
		Source string `json:"source"`
		Target string `json:"target"`
		Want   string `json:"want"`
	} `json:"docker_readonly_mount"`

	ComposeProjectMounts []struct {
		Project string `json:"project"`
		Want    string `json:"want"`
	} `json:"compose_project_mounts"`

	ExecuteInDocker []struct {
		Container string `json:"container"`
		Command   string `json:"command"`
		Want      string `json:"want"`
	} `json:"execute_in_docker"`

	DockerConfigPrefix []struct {
		NonRoot bool   `json:"nonRoot"`
		Want    string `json:"want"`
	} `json:"docker_config_prefix"`

	BuildContainerStatusCommand []struct {
		Swarm     bool   `json:"swarm"`
		Container string `json:"container"`
		Want      string `json:"want"`
	} `json:"build_container_status_command"`

	ContainerLogsCommand []struct {
		Swarm      bool   `json:"swarm"`
		Container  string `json:"container"`
		Lines      any    `json:"lines"`
		Timestamps bool   `json:"timestamps"`
		Want       string `json:"want"`
	} `json:"container_logs_command"`

	NormalizeLogLines []struct {
		Label string `json:"label"`
		Input any    `json:"input"`
		Want  any    `json:"want"`
	} `json:"normalize_log_lines"`

	ParseLogTimestamp []struct {
		Label string `json:"label"`
		Input any    `json:"input"`
		Want  bool   `json:"want"`
	} `json:"parse_log_timestamp"`

	EscapeEnvVariables []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"escape_env_variables"`

	EscapeDollarSign []struct {
		Input string `json:"input"`
		Want  string `json:"want"`
	} `json:"escape_dollar_sign"`

	EscapeBashEnv []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"escape_bash_env"`

	EscapeComposeEnvFile []struct {
		Input              *string `json:"input"`
		AllowInterpolation bool    `json:"allowInterpolation"`
		Want               string  `json:"want"`
	} `json:"escape_compose_env_file"`

	EscapeBashDouble []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"escape_bash_double"`

	InjectComposeFlags []struct {
		Command     string `json:"command"`
		ComposePath string `json:"composePath"`
		EnvPath     string `json:"envPath"`
		Want        string `json:"want"`
	} `json:"inject_compose_flags"`

	InjectBuildArgs []struct {
		Command   string `json:"command"`
		BuildArgs string `json:"buildArgs"`
		Want      string `json:"want"`
	} `json:"inject_build_args"`

	RailpackBuilderLocked []struct {
		Command string `json:"command"`
		Want    string `json:"want"`
	} `json:"railpack_builder_locked"`

	RailpackBuilderBootstrap []struct {
		Want string `json:"want"`
	} `json:"railpack_builder_bootstrap"`

	RailpackBuilderPrune []struct {
		Want string `json:"want"`
	} `json:"railpack_builder_prune"`

	RailpackBuildxVolume []struct {
		IsDev       bool   `json:"isDev"`
		IsLocalhost bool   `json:"isLocalhost"`
		Want        string `json:"want"`
	} `json:"railpack_buildx_volume"`

	RailpackBuilderHelper []struct {
		Volume  string `json:"volume"`
		Image   string `json:"image"`
		Command string `json:"command"`
		Want    string `json:"want"`
	} `json:"railpack_builder_helper"`

	ParseContainerJSON []struct {
		Input string           `json:"input"`
		Want  []map[string]any `json:"want"`
	} `json:"parse_container_json"`

	ParseLabels []struct {
		Input string            `json:"input"`
		Want  map[string]string `json:"want"`
	} `json:"parse_labels"`

	ParseEnv []struct {
		Input string            `json:"input"`
		Want  map[string]string `json:"want"`
	} `json:"parse_env"`

	ComposeVolumeTargets []struct {
		Input any       `json:"input"`
		Want  *[]string `json:"want"`
	} `json:"compose_volume_targets"`

	ComposeRemovedVolumes []struct {
		Mounts   string            `json:"mounts"`
		Services map[string]any    `json:"services"`
		UUID     string            `json:"uuid"`
		Storage  []string          `json:"storage"`
		Want     map[string]string `json:"want"`
	} `json:"compose_removed_volumes"`

	DockerfilePort []struct {
		Input string `json:"input"`
		Want  *int   `json:"want"`
	} `json:"dockerfile_port"`

	FirstComposePort []struct {
		Service map[string]any `json:"service"`
		Want    *int           `json:"want"`
	} `json:"first_compose_port"`

	ComposeServicePort []struct {
		Compose *string `json:"compose"`
		Service *string `json:"service"`
		Want    *int    `json:"want"`
	} `json:"compose_service_port"`

	ComposeServicePorts []struct {
		Compose *string `json:"compose"`
		Service *string `json:"service"`
		Want    []int   `json:"want"`
	} `json:"compose_service_ports"`

	StripCustomFields []struct {
		Input map[string]any `json:"input"`
		Want  map[string]any `json:"want"`
	} `json:"strip_custom_fields"`

	DockerRunCompose []struct {
		Input *string        `json:"input"`
		Want  map[string]any `json:"want"`
	} `json:"docker_run_compose"`

	UnsupportedRunOptions []struct {
		Input *string  `json:"input"`
		Want  []string `json:"want"`
	} `json:"unsupported_run_options"`

	SeccompMountFlags []struct {
		Input *string `json:"input"`
		Want  string  `json:"want"`
	} `json:"seccomp_mount_flags"`

	ContainerOwnerUUID []struct {
		Labels map[string]string `json:"labels"`
		Type   string            `json:"type"`
		Want   *string           `json:"want"`
	} `json:"container_owner_uuid"`

	IsContainerOfType []struct {
		Labels map[string]string `json:"labels"`
		Type   string            `json:"type"`
		Want   bool              `json:"want"`
	} `json:"is_container_of_type"`

	DockerPsByOwner []struct {
		Type          string    `json:"type"`
		UUID          string    `json:"uuid"`
		ExtraFilters  []string  `json:"extraFilters"`
		Format        string    `json:"format"`
		All           bool      `json:"all"`
		LegacyFilters *[]string `json:"legacyFilters"`
		Want          []string  `json:"want"`
	} `json:"docker_ps_by_owner"`

	ContainerIDsByOwner []struct {
		Type          string    `json:"type"`
		UUID          string    `json:"uuid"`
		ExtraFilters  []string  `json:"extraFilters"`
		All           bool      `json:"all"`
		LegacyFilters *[]string `json:"legacyFilters"`
		Want          string    `json:"want"`
	} `json:"container_ids_by_owner"`

	FilterSubContainers []struct {
		Containers []map[string]any `json:"containers"`
		Name       string           `json:"name"`
		Want       []map[string]any `json:"want"`
	} `json:"filter_sub_containers"`

	SelectServingContainer []struct {
		Containers []map[string]any `json:"containers"`
		Want       map[string]any   `json:"want"`
	} `json:"select_serving_container"`

	GeneratedContainerName []struct {
		Consistent         bool    `json:"consistent"`
		CustomInternalName *string `json:"customInternalName"`
		CustomPrefix       *string `json:"customPrefix"`
		PullRequestID      int     `json:"pullRequestId"`
		Want               string  `json:"want"`
	} `json:"generated_container_name"`

	IsGeneratedContainerName []struct {
		Input string `json:"input"`
		Want  bool   `json:"want"`
	} `json:"is_generated_container_name"`

	IsDatabaseImage []struct {
		Image         *string        `json:"image"`
		ServiceConfig map[string]any `json:"serviceConfig"`
		Want          bool           `json:"want"`
	} `json:"is_database_image"`
}

type p03ImageFixture struct {
	Registry       string `json:"registry"`
	Name           string `json:"name"`
	Tag            string `json:"tag"`
	Hash           bool   `json:"hash"`
	FullWithHash   string `json:"full_with_hash"`
	FullWithoutTag string `json:"full_without_tag"`
}

func p03LoadFixtures(t *testing.T) p03Fixtures {
	t.Helper()

	raw, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var loaded p03Fixtures
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("decode p03Fixtures: %v", err)
	}

	return loaded
}

func value(input *string) string {
	if input == nil {
		return ""
	}

	return *input
}

// The p03Fixtures come from the PHP implementation by testdata/gen_fixtures.php, so
// a failure here is a behaviour difference.
func TestPHPFixtures(t *testing.T) {
	f := p03LoadFixtures(t)

	t.Run("parse image", func(t *testing.T) {
		for _, test := range f.ParseImage {
			image := docker.ParseImage(test.Input)
			got := p03ImageFixture{
				Registry:       image.Registry,
				Name:           image.Name,
				Tag:            image.Tag,
				Hash:           image.Hash,
				FullWithHash:   image.FullNameWithHash(),
				FullWithoutTag: image.FullNameWithoutTag(),
			}
			if got != test.Want {
				t.Errorf("ParseImage(%q) = %+v, want %+v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("registry normalize", func(t *testing.T) {
		for _, test := range f.RegistryNormalize {
			if got := docker.NormalizeRegistry(test.Input); got != test.Want {
				t.Errorf("NormalizeRegistry(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("registry from image", func(t *testing.T) {
		for _, test := range f.RegistryFromImage {
			if got := docker.RegistryFromImage(test.Input); got != test.Want {
				t.Errorf("RegistryFromImage(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("registry parse config", func(t *testing.T) {
		for _, test := range f.RegistryParseConfig {
			parsed := docker.ParseRegistryConfig(test.Config)
			got := []struct {
				Registry string  `json:"registry"`
				Source   string  `json:"source"`
				Username *string `json:"username"`
			}{}
			for registry, login := range parsed {
				got = append(got, struct {
					Registry string  `json:"registry"`
					Source   string  `json:"source"`
					Username *string `json:"username"`
				}{Registry: registry, Source: login.Source, Username: login.Username})
			}
			p03SortRegistryLogins(got)
			if !p03EqualJSON(got, test.Want) {
				t.Errorf("ParseRegistryConfig(%q) = %+v, want %+v", value(test.Config), got, test.Want)
			}
		}
	})

	t.Run("registry single config", func(t *testing.T) {
		for _, test := range f.RegistrySingleConfig {
			result := docker.SingleRegistryConfig(test.Config, test.Registry)
			if result.Status != test.Want.Status || !p03EqualStringPointers(result.Config, test.Want.Config) {
				t.Errorf("SingleRegistryConfig(%q, %q) = %+v, want %+v", value(test.Config), test.Registry, result, test.Want)
			}
		}
	})

	t.Run("parse engine version", func(t *testing.T) {
		for _, test := range f.ParseEngineVersion {
			if got := docker.ParseEngineVersion(test.Input); !p03EqualStringPointers(got, test.Want) {
				t.Errorf("ParseEngineVersion(%q) = %v, want %v", value(test.Input), p03Printable(got), p03Printable(test.Want))
			}
		}
	})

	t.Run("engine version from json", func(t *testing.T) {
		for _, test := range f.EngineVersionFromJSON {
			if got := docker.EngineVersionFromJSON(test.Input); !p03EqualStringPointers(got, test.Want) {
				t.Errorf("EngineVersionFromJSON(%q) = %v, want %v", value(test.Input), p03Printable(got), p03Printable(test.Want))
			}
		}
	})

	t.Run("stop timeout option", func(t *testing.T) {
		for _, test := range f.StopTimeoutOption {
			if got := docker.StopTimeoutOption(test.Input); got != test.Want {
				t.Errorf("StopTimeoutOption(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("check minimum version", func(t *testing.T) {
		for _, test := range f.CheckMinimumVersion {
			if got := docker.CheckMinimumEngineVersion(test.Version, test.Minimum); !p03EqualStringPointers(got, test.Want) {
				t.Errorf("CheckMinimumEngineVersion(%q, %q) = %v, want %v", test.Version, test.Minimum, p03Printable(got), p03Printable(test.Want))
			}
		}
	})

	t.Run("escape shell value", func(t *testing.T) {
		for _, test := range f.EscapeShellValue {
			if got := docker.EscapeShellValue(test.Input); got != test.Want {
				t.Errorf("EscapeShellValue(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("docker stop command", func(t *testing.T) {
		for _, test := range f.DockerStopCommand {
			if got := docker.DockerStopCommand(test.Timeout, test.Containers, test.Version); got != test.Want {
				t.Errorf("DockerStopCommand(%d, %q, %q) = %q, want %q", test.Timeout, test.Containers, value(test.Version), got, test.Want)
			}
		}
	})

	t.Run("docker remove with timeout", func(t *testing.T) {
		for _, test := range f.DockerRemoveWithTimeout {
			if got := docker.RemoveContainerCommandWithTimeout(test.Container, test.Timeout, test.KillAfter); got != test.Want {
				t.Errorf("RemoveContainerCommandWithTimeout(%q, %d, %d) = %q, want %q", test.Container, test.Timeout, test.KillAfter, got, test.Want)
			}
		}
	})

	t.Run("docker remove command", func(t *testing.T) {
		for _, test := range f.DockerRemoveCommand {
			if got := docker.RemoveContainerCommand(test.Container); got != test.Want {
				t.Errorf("RemoveContainerCommand(%q) = %q, want %q", test.Container, got, test.Want)
			}
		}
	})

	t.Run("docker ignore error", func(t *testing.T) {
		for _, test := range f.DockerIgnoreError {
			if got := docker.IgnoreDockerError(test.Command, test.IgnoredError); got != test.Want {
				t.Errorf("IgnoreDockerError(%q, %q) = %q, want %q", test.Command, test.IgnoredError, got, test.Want)
			}
		}
	})

	t.Run("docker network remove", func(t *testing.T) {
		for _, test := range f.DockerNetworkRemove {
			if got := docker.RemoveNetworkCommand(test.Network); got != test.Want {
				t.Errorf("RemoveNetworkCommand(%q) = %q, want %q", test.Network, got, test.Want)
			}
		}
	})

	t.Run("docker readonly mount", func(t *testing.T) {
		for _, test := range f.DockerReadonlyMount {
			if got := docker.ReadOnlyFileMountOption(test.Source, test.Target); got != test.Want {
				t.Errorf("ReadOnlyFileMountOption(%q, %q) = %q, want %q", test.Source, test.Target, got, test.Want)
			}
		}
	})

	t.Run("compose project mounts", func(t *testing.T) {
		for _, test := range f.ComposeProjectMounts {
			if got := docker.ComposeProjectMountsCommand(test.Project); got != test.Want {
				t.Errorf("ComposeProjectMountsCommand(%q) = %q, want %q", test.Project, got, test.Want)
			}
		}
	})

	t.Run("execute in docker", func(t *testing.T) {
		for _, test := range f.ExecuteInDocker {
			if got := docker.ExecuteInDocker(test.Container, test.Command); got != test.Want {
				t.Errorf("ExecuteInDocker(%q, %q) = %q, want %q", test.Container, test.Command, got, test.Want)
			}
		}
	})

	t.Run("docker config prefix", func(t *testing.T) {
		for _, test := range f.DockerConfigPrefix {
			if got := docker.DockerConfigPrefix(test.NonRoot); got != test.Want {
				t.Errorf("DockerConfigPrefix(%v) = %q, want %q", test.NonRoot, got, test.Want)
			}
		}
	})

	t.Run("build container status command", func(t *testing.T) {
		for _, test := range f.BuildContainerStatusCommand {
			if got := docker.BuildContainerStatusCommand(test.Swarm, test.Container); got != test.Want {
				t.Errorf("BuildContainerStatusCommand(%v, %q) = %q, want %q", test.Swarm, test.Container, got, test.Want)
			}
		}
	})

	t.Run("container logs command", func(t *testing.T) {
		for _, test := range f.ContainerLogsCommand {
			lines := docker.AllLogLines
			if number, ok := test.Lines.(float64); ok {
				lines = int(number)
			}
			if got := docker.ContainerLogsCommand(test.Swarm, test.Container, lines, test.Timestamps); got != test.Want {
				t.Errorf("ContainerLogsCommand(%v, %q, %v, %v) = %q, want %q", test.Swarm, test.Container, test.Lines, test.Timestamps, got, test.Want)
			}
		}
	})

	t.Run("normalize log lines", func(t *testing.T) {
		for _, test := range f.NormalizeLogLines {
			want := docker.AllLogLines
			if number, ok := test.Want.(float64); ok {
				want = int(number)
			}
			if got := docker.NormalizeLogLines(test.Input, 100, 10000); got != want {
				t.Errorf("NormalizeLogLines(%v) = %d, want %d", test.Input, got, want)
			}
		}
	})

	t.Run("parse log timestamp", func(t *testing.T) {
		for _, test := range f.ParseLogTimestamp {
			if got := docker.ParseLogTimestampFlag(test.Input); got != test.Want {
				t.Errorf("ParseLogTimestampFlag(%v) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("escape env variables", func(t *testing.T) {
		for _, test := range f.EscapeEnvVariables {
			if got := docker.EscapeEnvVariables(test.Input); got != test.Want {
				t.Errorf("EscapeEnvVariables(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("escape dollar sign", func(t *testing.T) {
		for _, test := range f.EscapeDollarSign {
			if got := docker.EscapeDollarSign(test.Input); got != test.Want {
				t.Errorf("EscapeDollarSign(%q) = %q, want %q", test.Input, got, test.Want)
			}
		}
	})

	t.Run("escape bash env", func(t *testing.T) {
		for _, test := range f.EscapeBashEnv {
			if got := docker.EscapeBashEnvValue(test.Input); got != test.Want {
				t.Errorf("EscapeBashEnvValue(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("escape compose env file", func(t *testing.T) {
		for _, test := range f.EscapeComposeEnvFile {
			if got := docker.EscapeComposeEnvFileValue(test.Input, test.AllowInterpolation); got != test.Want {
				t.Errorf("EscapeComposeEnvFileValue(%q, %v) = %q, want %q", value(test.Input), test.AllowInterpolation, got, test.Want)
			}
		}
	})

	t.Run("escape bash double", func(t *testing.T) {
		for _, test := range f.EscapeBashDouble {
			if got := docker.EscapeBashDoubleQuoted(test.Input); got != test.Want {
				t.Errorf("EscapeBashDoubleQuoted(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("inject compose flags", func(t *testing.T) {
		for _, test := range f.InjectComposeFlags {
			if got := docker.InjectComposeFlags(test.Command, test.ComposePath, test.EnvPath); got != test.Want {
				t.Errorf("InjectComposeFlags(%q) = %q, want %q", test.Command, got, test.Want)
			}
		}
	})

	t.Run("inject build args", func(t *testing.T) {
		for _, test := range f.InjectBuildArgs {
			if got := docker.InjectComposeBuildArgs(test.Command, test.BuildArgs); got != test.Want {
				t.Errorf("InjectComposeBuildArgs(%q, %q) = %q, want %q", test.Command, test.BuildArgs, got, test.Want)
			}
		}
	})

	t.Run("railpack builder scripts", func(t *testing.T) {
		for _, test := range f.RailpackBuilderLocked {
			if got := docker.RailpackBuilderLockedScript(test.Command); got != test.Want {
				t.Errorf("RailpackBuilderLockedScript(%q) = %q, want %q", test.Command, got, test.Want)
			}
		}
		if got := docker.RailpackBuilderBootstrapScript(); len(f.RailpackBuilderBootstrap) != 1 || got != f.RailpackBuilderBootstrap[0].Want {
			t.Errorf("RailpackBuilderBootstrapScript() = %q", got)
		}
		if got := docker.RailpackBuilderPruneScript(); len(f.RailpackBuilderPrune) != 1 || got != f.RailpackBuilderPrune[0].Want {
			t.Errorf("RailpackBuilderPruneScript() = %q", got)
		}
		for _, test := range f.RailpackBuildxVolume {
			if got := docker.RailpackBuildxMetadataVolume(test.IsDev, test.IsLocalhost); got != test.Want {
				t.Errorf("RailpackBuildxMetadataVolume(%v, %v) = %q, want %q", test.IsDev, test.IsLocalhost, got, test.Want)
			}
		}
		for _, test := range f.RailpackBuilderHelper {
			if got := docker.RailpackBuilderHelperCommand(test.Volume, test.Image, test.Command); got != test.Want {
				t.Errorf("RailpackBuilderHelperCommand(%q, %q, %q) = %q, want %q", test.Volume, test.Image, test.Command, got, test.Want)
			}
		}
	})

	t.Run("parse container json", func(t *testing.T) {
		for _, test := range f.ParseContainerJSON {
			if got := docker.ParseContainerJSONLines(test.Input); !p03EqualJSON(got, test.Want) {
				t.Errorf("ParseContainerJSONLines(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("parse labels", func(t *testing.T) {
		for _, test := range f.ParseLabels {
			if got := docker.ParseLabels(test.Input); !p03EqualJSON(got, test.Want) {
				t.Errorf("ParseLabels(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("parse env", func(t *testing.T) {
		for _, test := range f.ParseEnv {
			if got := docker.ParseEnv(test.Input); !p03EqualJSON(got, test.Want) {
				t.Errorf("ParseEnv(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("compose volume targets", func(t *testing.T) {
		for _, test := range f.ComposeVolumeTargets {
			got, ok := docker.ComposeServiceVolumeTargets(test.Input)
			if (test.Want != nil) != ok {
				t.Errorf("ComposeServiceVolumeTargets(%v) ok = %v, want %v", test.Input, ok, test.Want != nil)
				continue
			}
			if test.Want != nil && !p03EqualStrings(got, *test.Want) {
				t.Errorf("ComposeServiceVolumeTargets(%v) = %v, want %v", test.Input, got, *test.Want)
			}
		}
	})

	t.Run("compose removed volumes", func(t *testing.T) {
		for _, test := range f.ComposeRemovedVolumes {
			got := docker.ComposeContainersWithRemovedVolumes(test.Mounts, test.Services, test.UUID, test.Storage)
			if !p03EqualJSON(got, test.Want) {
				t.Errorf("ComposeContainersWithRemovedVolumes() = %v, want %v", got, test.Want)
			}
		}
	})

	t.Run("dockerfile port", func(t *testing.T) {
		for _, test := range f.DockerfilePort {
			if got := docker.PortFromDockerfile(test.Input); !p03EqualIntPointers(got, test.Want) {
				t.Errorf("PortFromDockerfile(%q) = %s, want %s", test.Input, p03PrintableInt(got), p03PrintableInt(test.Want))
			}
		}
	})

	t.Run("first compose port", func(t *testing.T) {
		for _, test := range f.FirstComposePort {
			if got := docker.FirstComposeServicePort(test.Service); !p03EqualIntPointers(got, test.Want) {
				t.Errorf("FirstComposeServicePort(%v) = %s, want %s", test.Service, p03PrintableInt(got), p03PrintableInt(test.Want))
			}
		}
	})

	t.Run("compose service port", func(t *testing.T) {
		for _, test := range f.ComposeServicePort {
			if got := docker.ComposeServicePort(test.Compose, test.Service); !p03EqualIntPointers(got, test.Want) {
				t.Errorf("ComposeServicePort(%q, %q) = %s, want %s", value(test.Compose), value(test.Service), p03PrintableInt(got), p03PrintableInt(test.Want))
			}
		}
	})

	t.Run("compose service ports", func(t *testing.T) {
		for _, test := range f.ComposeServicePorts {
			if got := docker.ComposeServicePorts(test.Compose, test.Service); !p03EqualInts(got, test.Want) {
				t.Errorf("ComposeServicePorts(%q, %q) = %v, want %v", value(test.Compose), value(test.Service), got, test.Want)
			}
		}
	})

	t.Run("strip custom fields", func(t *testing.T) {
		for _, test := range f.StripCustomFields {
			if got := docker.StripCoolifyCustomFields(test.Input); !p03EqualJSON(got, test.Want) {
				t.Errorf("StripCoolifyCustomFields(%v) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("docker run compose", func(t *testing.T) {
		for _, test := range f.DockerRunCompose {
			if got := docker.DockerRunOptionsToCompose(test.Input); !p03EqualJSON(got, test.Want) {
				t.Errorf("DockerRunOptionsToCompose(%q) = %v, want %v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("unsupported run options", func(t *testing.T) {
		for _, test := range f.UnsupportedRunOptions {
			if got := docker.UnsupportedDockerRunOptions(test.Input); !p03EqualStrings(got, test.Want) {
				t.Errorf("UnsupportedDockerRunOptions(%q) = %v, want %v", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("seccomp mount flags", func(t *testing.T) {
		for _, test := range f.SeccompMountFlags {
			if got := docker.SeccompProfileMountFlags(test.Input); got != test.Want {
				t.Errorf("SeccompProfileMountFlags(%q) = %q, want %q", value(test.Input), got, test.Want)
			}
		}
	})

	t.Run("container owner uuid", func(t *testing.T) {
		for _, test := range f.ContainerOwnerUUID {
			if got := docker.ContainerOwnerUUID(test.Labels, test.Type); !p03EqualStringPointers(got, test.Want) {
				t.Errorf("ContainerOwnerUUID(%v, %q) = %v, want %v", test.Labels, test.Type, p03Printable(got), p03Printable(test.Want))
			}
		}
	})

	t.Run("is container of type", func(t *testing.T) {
		for _, test := range f.IsContainerOfType {
			if got := docker.IsContainerOfType(test.Labels, test.Type); got != test.Want {
				t.Errorf("IsContainerOfType(%v, %q) = %v, want %v", test.Labels, test.Type, got, test.Want)
			}
		}
	})

	t.Run("docker ps by owner", func(t *testing.T) {
		for _, test := range f.DockerPsByOwner {
			got := docker.DockerPsByOwnerCommands(test.Type, test.UUID, test.ExtraFilters, test.Format, test.All, p03LegacyFilters(test.LegacyFilters))
			if !p03EqualStrings(got, test.Want) {
				t.Errorf("DockerPsByOwnerCommands(%q, %q) = %v, want %v", test.Type, test.UUID, got, test.Want)
			}
		}
	})

	t.Run("container ids by owner", func(t *testing.T) {
		for _, test := range f.ContainerIDsByOwner {
			got := docker.ContainerIDsByOwnerScript(test.Type, test.UUID, test.ExtraFilters, test.All, p03LegacyFilters(test.LegacyFilters))
			if got != test.Want {
				t.Errorf("ContainerIDsByOwnerScript(%q, %q) = %q, want %q", test.Type, test.UUID, got, test.Want)
			}
		}
	})

	t.Run("filter sub containers", func(t *testing.T) {
		for _, test := range f.FilterSubContainers {
			if got := docker.FilterServiceSubContainersByName(test.Containers, test.Name); !p03EqualJSON(got, test.Want) {
				t.Errorf("FilterServiceSubContainersByName(%q) = %v, want %v", test.Name, got, test.Want)
			}
		}
	})

	t.Run("select serving container", func(t *testing.T) {
		for _, test := range f.SelectServingContainer {
			if got := docker.SelectServingContainer(test.Containers); !p03EqualJSON(got, test.Want) {
				t.Errorf("SelectServingContainer(%v) = %v, want %v", test.Containers, got, test.Want)
			}
		}
	})

	t.Run("generated container name", func(t *testing.T) {
		for _, test := range f.GeneratedContainerName {
			got := docker.GeneratedApplicationContainerName(test.Consistent, value(test.CustomInternalName), "app-uuid", value(test.CustomPrefix), p03FixturesNow(), test.PullRequestID)
			if got != test.Want {
				t.Errorf("GeneratedApplicationContainerName(%v, %q, %q, %d) = %q, want %q", test.Consistent, value(test.CustomInternalName), value(test.CustomPrefix), test.PullRequestID, got, test.Want)
			}
		}
	})

	t.Run("is generated container name", func(t *testing.T) {
		for _, test := range f.IsGeneratedContainerName {
			if got := docker.IsGeneratedContainerName(test.Input); got != test.Want {
				t.Errorf("IsGeneratedContainerName(%q) = %v, want %v", test.Input, got, test.Want)
			}
		}
	})

	t.Run("is database image", func(t *testing.T) {
		for _, test := range f.IsDatabaseImage {
			if got := docker.IsDatabaseImage(test.Image, test.ServiceConfig); got != test.Want {
				t.Errorf("IsDatabaseImage(%v, %v) = %v, want %v", value(test.Image), test.ServiceConfig, got, test.Want)
			}
		}
	})
}

func TestRegistryCommands(t *testing.T) {
	login := docker.RegistryLoginCommand("ghcr.io", "us'er", "p@ss")
	wantLogin := "echo 'cEBzcw==' | base64 -d | docker --config \"$HOME/.docker\" login --username 'us'\\''er' --password-stdin 'ghcr.io'"
	if login != wantLogin {
		t.Errorf("RegistryLoginCommand() = %q, want %q", login, wantLogin)
	}

	hubLogin := docker.RegistryLoginCommand(docker.DockerHub, "user", "secret")
	if !p03StringsHasSuffix(hubLogin, "--password-stdin") {
		t.Errorf("RegistryLoginCommand(hub) = %q, want no registry argument", hubLogin)
	}

	if got := docker.RegistryCheckLoginCommand("quay.io"); got != "docker --config \"$HOME/.docker\" login 'quay.io' </dev/null" {
		t.Errorf("RegistryCheckLoginCommand() = %q", got)
	}

	if got := docker.RegistryLogoutCommand(docker.DockerHub); got != "docker --config \"$HOME/.docker\" logout" {
		t.Errorf("RegistryLogoutCommand(hub) = %q", got)
	}
}

func p03SortRegistryLogins(logins []struct {
	Registry string  `json:"registry"`
	Source   string  `json:"source"`
	Username *string `json:"username"`
}) {
	sort.Slice(logins, func(left, right int) bool { return logins[left].Registry < logins[right].Registry })
}

func p03LegacyFilters(filters *[]string) []string {
	if filters == nil {
		return nil
	}

	return *filters
}

func p03EqualStringPointers(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}

	return *left == *right
}

func p03EqualIntPointers(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}

	return *left == *right
}

func p03EqualInts(left, right []int) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}

	return reflect.DeepEqual(left, right)
}

func p03EqualStrings(left, right []string) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}

	return reflect.DeepEqual(left, right)
}

// p03EqualJSON compares decoded JSON values after one round trip, so PHP numbers
// that Go holds as int compare equal to the float64 of the fixture.
func p03EqualJSON(left, right any) bool {
	return reflect.DeepEqual(p03NormalizeJSON(left), p03NormalizeJSON(right))
}

func p03NormalizeJSON(value any) any {
	if value == nil {
		return nil
	}

	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Map:
		if reflected.IsNil() {
			return map[string]any{}
		}
	case reflect.Slice:
		if reflected.IsNil() {
			return []any{}
		}
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return value
	}

	return decoded
}

func p03Printable(value *string) string {
	if value == nil {
		return "<nil>"
	}

	return *value
}

func p03PrintableInt(value *int) string {
	if value == nil {
		return "<nil>"
	}

	return strconv.Itoa(*value)
}

func p03StringsHasSuffix(value, suffix string) bool {
	return strings.HasSuffix(value, suffix)
}

func p03FixturesNow() time.Time {
	return time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
}
