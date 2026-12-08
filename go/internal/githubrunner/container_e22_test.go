package githubrunner

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"app/internal/ssh"
	"app/models"
)

// e22ContainerCase is one recorded command set of the PHP GithubRunnerContainer
// (testdata/e22/record.php).
type e22ContainerCase struct {
	ExecutionUUID     string   `json:"execution_uuid"`
	DockerMode        string   `json:"docker_mode"`
	AllowPullRequests bool     `json:"allow_pull_requests"`
	RunnerImage       *string  `json:"runner_image"`
	CPULimit          *string  `json:"cpu_limit"`
	MemoryLimit       *string  `json:"memory_limit"`
	User              string   `json:"user"`
	Name              string   `json:"name"`
	DindName          string   `json:"dind_name"`
	UsesDind          bool     `json:"uses_dind"`
	Prepare           []string `json:"prepare"`
	DockerReady       string   `json:"docker_ready"`
	Start             []string `json:"start"`
	Cleanup           []string `json:"cleanup"`
	List              string   `json:"list"`
	Hook              string   `json:"hook"`
	HookSudoCommands  []string `json:"hook_sudo_commands"`
}

// TestE22ContainerCommandsMatchPhp is the gate for the command builder: every
// docker mode, a custom image, and a non-root server must produce exactly the
// commands the PHP GithubRunnerContainer sends.
func TestE22ContainerCommandsMatchPhp(t *testing.T) {
	cases := map[string]e22ContainerCase{}
	contents, err := os.ReadFile(filepath.Join("testdata", "e22", "container.json"))
	if err != nil {
		t.Fatalf("read the recorded commands: %v", err)
	}
	if err := json.Unmarshal(contents, &cases); err != nil {
		t.Fatalf("decode the recorded commands: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("the fixture has no case")
	}

	for name, want := range cases {
		name, want := name, want
		t.Run(name, func(t *testing.T) {
			execution := &models.GithubRunnerExecution{UUID: want.ExecutionUUID}
			config := &models.GithubRunnerConfig{
				DockerMode:        models.GithubRunnerDockerMode(want.DockerMode),
				AllowPullRequests: want.AllowPullRequests,
				CPULimit:          want.CPULimit,
				MemoryLimit:       want.MemoryLimit,
				RunnerImage:       want.RunnerImage,
			}
			server := &models.Server{User: want.User}
			container := &Container{Execution: execution, Config: config, Server: server}

			if got := container.Name(); got != want.Name {
				t.Errorf("name = %q, PHP sent %q", got, want.Name)
			}
			if got := container.DindName(); got != want.DindName {
				t.Errorf("dind name = %q, PHP sent %q", got, want.DindName)
			}
			if got := container.UsesDind(); got != want.UsesDind {
				t.Errorf("uses dind = %v, PHP says %v", got, want.UsesDind)
			}
			e22AssertLines(t, "prepare", want.Prepare, container.PrepareCommands())
			if got := container.DockerReadyCommand(); got != want.DockerReady {
				t.Errorf("docker ready = %q, PHP sent %q", got, want.DockerReady)
			}
			e22AssertLines(t, "start", want.Start, container.StartCommands("SECRET-JIT"))
			e22AssertLines(t, "cleanup", want.Cleanup, CleanupCommands(want.ExecutionUUID))
			if got := ListCommand(); got != want.List {
				t.Errorf("list = %q, PHP sent %q", got, want.List)
			}
			if got := PullRequestHookScript(); got != want.Hook {
				t.Errorf("hook = %q, PHP has %q", got, want.Hook)
			}

			if want.User != "root" {
				e22AssertLines(t, "sudo start", want.HookSudoCommands, ssh.SudoLines(container.StartCommands("SECRET-JIT"), want.User))
			}
		})
	}
}

// TestE22HookRefusesPullRequestJobs runs the hook the way an Actions runner
// does: a pull request event must fail the job before any step runs, and an
// unknown event fails closed.
func TestE22HookRefusesPullRequestJobs(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}

	cases := map[string]int{
		"pull_request":                1,
		"pull_request_target":         1,
		"pull_request_review":         1,
		"pull_request_review_comment": 1,
		"":                            1,
		"push":                        0,
		"workflow_dispatch":           0,
		"schedule":                    0,
		"merge_group":                 0,
	}

	for event, want := range cases {
		event, want := event, want
		t.Run("event="+event, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "job-started.sh")
			if err := os.WriteFile(path, []byte(PullRequestHookScript()), 0o600); err != nil {
				t.Fatalf("write the hook: %v", err)
			}

			command := exec.Command("bash", path)
			command.Env = append(os.Environ(), "GITHUB_EVENT_NAME="+event)
			err := command.Run()

			exitCode := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatalf("run the hook: %v", err)
				}
				exitCode = exit.ExitCode()
			}
			if exitCode != want {
				t.Fatalf("exit code = %d, PHP expects %d", exitCode, want)
			}
		})
	}
}

func e22AssertLines(t *testing.T, label string, want, got []string) {
	t.Helper()

	if !reflect.DeepEqual(want, got) {
		t.Errorf("%s =\n%v\nPHP sent\n%v", label, got, want)
	}
}
