package serverops_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/serverops"
)

func TestSupportedOSFromOSRelease(t *testing.T) {
	cases := []struct {
		name    string
		release string
		group   string
		ok      bool
	}{
		{name: "ubuntu", release: "ID=ubuntu\nID_LIKE=debian\n", group: "ubuntu debian raspbian pop", ok: true},
		{name: "manjaro by id like", release: "ID=manjaro\nID_LIKE=arch\n", group: "arch", ok: true},
		{name: "quoted values", release: "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\n", group: "centos fedora rhel ol rocky amzn almalinux", ok: true},
		{name: "alpine", release: "ID=alpine\n", group: "alpine", ok: true},
		{name: "amazon linux 2", release: "ID=amzn\nVERSION_ID=\"2\"\n", ok: false},
		{name: "amazon linux 2023", release: "ID=amzn\nVERSION_ID=\"2023\"\n", group: "centos fedora rhel ol rocky amzn almalinux", ok: true},
		{name: "unknown", release: "ID=gentoo\n", ok: false},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			group, ok := serverops.SupportedOSFromOSRelease(test.release)
			if ok != test.ok {
				t.Fatalf("ok = %v, want %v", ok, test.ok)
			}
			if group != test.group {
				t.Fatalf("group = %q, want %q", group, test.group)
			}
		})
	}
}

func TestInstallCommandsPerFamily(t *testing.T) {
	cases := []struct {
		family serverops.OSFamily
		last   string
		want   string
	}{
		{family: serverops.OSDebian, last: "apt-get update -y", want: "echo 'Prerequisites installed successfully.'"},
		{family: serverops.OSRhel, last: "command -v xargs >/dev/null || dnf install -y findutils", want: "echo 'Prerequisites installed successfully.'"},
		{family: serverops.OSSles, last: "zypper update -y", want: "echo 'Prerequisites installed successfully.'"},
		{family: serverops.OSArch, last: "pacman -Syu --noconfirm --needed curl wget git jq", want: "echo 'Prerequisites installed successfully.'"},
		{family: serverops.OSAlpine, last: "command -v jq >/dev/null || apk add jq", want: "echo 'Prerequisites installed successfully.'"},
	}

	for _, test := range cases {
		commands, err := serverops.PrerequisitesInstallCommands(test.family)
		if err != nil {
			t.Fatalf("%s: %v", test.family, err)
		}
		if !contains(commands, test.last) {
			t.Errorf("%s commands do not contain %q", test.family, test.last)
		}
		if commands[len(commands)-1] != test.want {
			t.Errorf("%s ends with %q, want %q", test.family, commands[len(commands)-1], test.want)
		}
	}

	if _, err := serverops.PrerequisitesInstallCommands("gentoo"); err == nil {
		t.Error("an unknown family is accepted")
	}
}

func TestDockerInstallCommands(t *testing.T) {
	debian, err := serverops.DockerInstallCommands(serverops.OSDebian, serverops.DockerInstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if debian[0] != "echo 'Installing Docker Engine...'" {
		t.Fatalf("first command is %q", debian[0])
	}
	if debian[len(debian)-1] != "echo 'Done!'" {
		t.Fatalf("last command is %q", debian[len(debian)-1])
	}
	joined := strings.Join(debian, "\n")
	for _, want := range []string{"https://get.docker.com", "/etc/docker/daemon.json", "systemctl restart docker", "docker network inspect"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the Debian batch does not contain %q", want)
		}
	}

	alpine, err := serverops.DockerInstallCommands(serverops.OSAlpine, serverops.DockerInstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(alpine, "\n"), "rc-service docker restart") {
		t.Error("the Alpine batch does not restart Docker with OpenRC")
	}

	swarm, err := serverops.DockerInstallCommands(serverops.OSDebian, serverops.DockerInstallOptions{Swarm: true})
	if err != nil {
		t.Fatal(err)
	}
	if swarm[len(swarm)-1] != "docker network create --attachable --driver overlay coolify-overlay >/dev/null 2>&1 || true" {
		t.Fatalf("the swarm batch ends with %q", swarm[len(swarm)-1])
	}

	development, err := serverops.DockerInstallCommands(serverops.OSDebian, serverops.DockerInstallOptions{Development: true})
	if err != nil {
		t.Fatal(err)
	}
	if development[len(development)-1] != "ls -l /tmp" {
		t.Fatalf("the development batch ends with %q", development[len(development)-1])
	}
}

func TestSysboxKernelAndDaemonConfig(t *testing.T) {
	for kernel, want := range map[string]bool{
		"5.15.0-91-generic": true,
		"5.12.0":            true,
		"6.1.0":             true,
		"5.11.22":           false,
		"4.19.0":            false,
		"not a kernel":      false,
	} {
		if got := serverops.SysboxKernelSupported(kernel); got != want {
			t.Errorf("SysboxKernelSupported(%q) = %v, want %v", kernel, got, want)
		}
	}

	if config, err := serverops.SysboxDaemonConfig(`{"bip":"172.17.0.1/16","default-address-pools":[{"base":"10.0.0.0/8","size":8}]}`, ""); err != nil || config != "" {
		t.Fatalf("config = %q, err = %v, want no change", config, err)
	}

	config, err := serverops.SysboxDaemonConfig("", "172.17.0.1 172.17.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config, `"bip": "172.17.0.1/16"`) {
		t.Errorf("the config has no bip: %s", config)
	}
	if !strings.Contains(config, `"192.168.0.0/16"`) {
		t.Errorf("the config has no default address pools: %s", config)
	}
	if !strings.HasSuffix(config, "\n") {
		t.Error("the config does not end with a newline")
	}

	if _, err := serverops.SysboxDaemonConfig("", "not a bridge"); err == nil {
		t.Error("an unreadable bridge is accepted")
	}
	if _, err := serverops.SysboxDaemonConfig("{not json", ""); err == nil {
		t.Error("invalid JSON is accepted")
	}
}

func TestIoOperationsRunInOrder(t *testing.T) {
	exec := &recordedExecutor{
		outputs: map[string]string{
			"cat /etc/os-release":            "ID=debian\n",
			"command -v git":                 "/usr/bin/git",
			"command -v curl":                "/usr/bin/curl",
			"command -v jq":                  "/usr/bin/jq",
			"command -v docker":              "/usr/bin/docker",
			"docker version":                 "Client",
			"docker compose version":         "Docker Compose",
			"docker version --format json":   `{"Server":{"Version":"27.3.1"}}`,
			"docker compose version --short": "2.30.3",
		},
	}

	if err := serverops.ValidateServer(context.Background(), exec, "root"); err != nil {
		t.Fatalf("ValidateServer: %v", err)
	}

	want := []string{"ls /", "cat /etc/os-release", "command -v git", "command -v curl", "command -v jq", "command -v docker", "docker version"}
	if len(exec.calls) != len(want)+4 {
		t.Fatalf("calls = %q", exec.calls)
	}
	for index, command := range want {
		if exec.calls[index] != command {
			t.Fatalf("call %d = %q, want %q", index, exec.calls[index], command)
		}
	}
	if !strings.Contains(exec.calls[7], "docker network inspect") {
		t.Fatalf("call 7 = %q, want the proxy network", exec.calls[7])
	}
	if exec.calls[8] != "docker compose version" {
		t.Fatalf("call 8 = %q, want docker compose version", exec.calls[8])
	}
	if exec.calls[9] != "docker version --format json" {
		t.Fatalf("call 9 = %q, want docker version --format json", exec.calls[9])
	}
	if exec.calls[10] != "docker compose version --short" {
		t.Fatalf("call 10 = %q, want docker compose version --short", exec.calls[10])
	}
}

func TestPlainMessage(t *testing.T) {
	got := serverops.PlainMessage(`A<br>B <a target="_blank" href="https://example.com">link</a> &amp; C`)
	if got != `A B link & C` {
		t.Fatalf("PlainMessage = %q", got)
	}
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}

	return false
}

// recordedExecutor answers commands from a table and keeps their order.
type recordedExecutor struct {
	outputs map[string]string
	calls   []string
}

func (e *recordedExecutor) Execute(_ context.Context, commands []string, _ serverops.ExecOptions) (string, error) {
	for _, command := range commands {
		e.calls = append(e.calls, command)
	}
	output, ok := e.outputs[commands[0]]
	if !ok {
		return "", nil
	}

	return output, nil
}
