package serverops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SysboxRuntime is the Docker runtime name that Sysbox registers.
const SysboxRuntime = "sysbox-runc"

// SysboxVersion and SysboxChecksums mirror github_runner.sysbox in
// config/constants.php.
const SysboxVersion = "0.7.1"

// SysboxChecksums are the release checksums per architecture.
var SysboxChecksums = map[string]string{
	"amd64": "9d6d5484f980d0a17f86c492c1262015c2afb66280bdb97215b79fde6a0261c5",
	"arm64": "04ca894ae0b53f0fa54eaacc173ce40363c9a95ea5450f773716a84ef650a69b",
}

// SysboxMinimumKernel is the oldest kernel with id-mapped mounts, which makes
// shiftfs unnecessary.
const SysboxMinimumKernel = "5.12"

// DockerDaemonConfigPath is where Docker reads its daemon configuration.
const DockerDaemonConfigPath = "/etc/docker/daemon.json"

var (
	sysboxBridgePattern = regexp.MustCompile(`\A(\d{1,3}(?:\.\d{1,3}){3}) \d{1,3}(?:\.\d{1,3}){3}/(\d{1,2})\z`)
	sysboxKernelPattern = regexp.MustCompile(`\A(\d+)\.(\d+)`)
)

// SysboxInstalledCommand prints the Docker runtimes when the Sysbox services
// run and FUSE 3 is available.
func SysboxInstalledCommand() string {
	return "systemctl is-active --quiet sysbox-mgr sysbox-fs && test -x /usr/bin/fusermount3 && docker info --format '{{range $name, $runtime := .Runtimes}}{{$name}} {{end}}'"
}

// SysboxIsInstalled reports whether the server lists the Sysbox runtime.
func SysboxIsInstalled(ctx context.Context, exec Executor) bool {
	output, err := exec.Execute(ctx, []string{SysboxInstalledCommand()}, ExecOptions{NoSudo: true})
	if err != nil {
		return false
	}
	for _, runtime := range strings.Split(strings.TrimSpace(output), " ") {
		if runtime == SysboxRuntime {
			return true
		}
	}

	return false
}

// SysboxKernelSupported reports whether a uname -r value is at least
// SysboxMinimumKernel.
func SysboxKernelSupported(kernel string) bool {
	match := sysboxKernelPattern.FindStringSubmatch(kernel)
	if match == nil {
		return false
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return false
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return false
	}
	requiredMajor := 5
	requiredMinor := 12

	return major > requiredMajor || (major == requiredMajor && minor >= requiredMinor)
}

// SysboxDaemonConfig sets "bip" and "default-address-pools" to the values the
// Docker daemon already uses, so the Sysbox package only reloads Docker and
// does not restart running containers. It returns nil when both keys are
// already set.
//
// bridge is "<gateway> <subnet>" of the default bridge network, for example
// "172.17.0.1 172.17.0.0/16".
func SysboxDaemonConfig(current string, bridge string) (string, error) {
	config := map[string]json.RawMessage{}
	if strings.TrimSpace(current) != "" {
		if err := json.Unmarshal([]byte(current), &config); err != nil {
			return "", fmt.Errorf("%s is not a valid JSON object. Fix it, then install Sysbox again", DockerDaemonConfigPath)
		}
	}

	hasBip := isFilledJSON(config["bip"])
	hasAddressPools := isFilledJSON(config["default-address-pools"])
	if hasBip && hasAddressPools {
		return "", nil
	}

	if !hasBip {
		match := sysboxBridgePattern.FindStringSubmatch(strings.TrimSpace(bridge))
		if match == nil {
			return "", errors.New("Could not read the address of the default Docker bridge network.")
		}
		value, err := json.Marshal(match[1] + "/" + match[2])
		if err != nil {
			return "", err
		}
		config["bip"] = value
	}

	if !hasAddressPools {
		value, err := json.Marshal(sysboxAddressPools())
		if err != nil {
			return "", err
		}
		config["default-address-pools"] = value
	}

	// Sysbox checks both keys with a regex that expects one key per indented
	// line.
	encoded, err := json.MarshalIndent(config, "", "    ")
	if err != nil {
		return "", err
	}

	return string(encoded) + "\n", nil
}

// SysboxInstallCommands returns the batch that installs the pinned Sysbox
// package and saves the network settings in the daemon configuration.
func SysboxInstallCommands(architecture string, daemonConfig *string) ([]string, error) {
	checksum, ok := SysboxChecksums[architecture]
	if !ok {
		return nil, fmt.Errorf("Sysbox packages are not available for the %s architecture", architecture)
	}
	packagePath := "/tmp/sysbox-ce_" + SysboxVersion + "_" + architecture + ".deb"
	url := "https://github.com/nestybox/sysbox/releases/download/v" + SysboxVersion + "/sysbox-ce_" + SysboxVersion + ".linux_" + architecture + ".deb"
	apt := "DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300"

	commands := []string{"echo 'Installing Sysbox " + SysboxVersion + ".'"}
	if daemonConfig != nil {
		commands = append(commands,
			"echo 'Saving the current Docker network settings in "+DockerDaemonConfigPath+" so that Docker does not restart.'",
			"mkdir -p /etc/docker",
			"cp "+DockerDaemonConfigPath+" "+DockerDaemonConfigPath+".before-sysbox 2>/dev/null || true",
			"echo "+base64.StdEncoding.EncodeToString([]byte(*daemonConfig))+" | base64 -d | tee "+DockerDaemonConfigPath+" > /dev/null",
		)
	}

	return append(commands,
		"echo 'Downloading the Sysbox package.'",
		"curl -fsSL -o "+packagePath+" "+url,
		"echo '"+checksum+"  "+packagePath+"' | sha256sum -c -",
		"echo 'Installing the Sysbox package. Docker reloads its configuration, running containers are not restarted.'",
		apt+" update",
		// Sysbox needs fusermount3, but its "fuse" dependency is satisfied by
		// FUSE 2 on Debian 12.
		apt+" install -y fuse3 "+packagePath,
		"rm -f "+packagePath,
		"systemctl is-active --quiet sysbox-mgr sysbox-fs",
		"test -x /usr/bin/fusermount3",
		"docker info --format '{{range $name, $runtime := .Runtimes}}{{$name}} {{end}}' | grep -qw "+SysboxRuntime,
		"echo 'Sysbox is installed.'",
	), nil
}

// InstallSysbox installs Sysbox on a Debian or Ubuntu server.
func InstallSysbox(ctx context.Context, exec Executor) error {
	if _, err := exec.Execute(ctx, []string{"command -v apt-get || true"}, ExecOptions{}); err != nil {
		return err
	}

	architecture, err := exec.Execute(ctx, []string{"dpkg --print-architecture"}, ExecOptions{})
	if err != nil {
		return err
	}
	architecture = strings.TrimSpace(architecture)
	if architecture != "amd64" && architecture != "arm64" {
		return fmt.Errorf("Sysbox packages are not available for the %s architecture", architecture)
	}

	kernel, err := exec.Execute(ctx, []string{"uname -r"}, ExecOptions{})
	if err != nil {
		return err
	}
	kernel = strings.TrimSpace(kernel)
	if !SysboxKernelSupported(kernel) {
		return fmt.Errorf("Sysbox needs Linux kernel %s or newer. This server runs %s", SysboxMinimumKernel, kernel)
	}

	currentConfig, _ := exec.Execute(ctx, []string{"cat " + DockerDaemonConfigPath + " 2>/dev/null || true"}, ExecOptions{})
	bridge, err := exec.Execute(ctx, []string{"docker network inspect bridge --format '{{range .IPAM.Config}}{{.Gateway}} {{.Subnet}}{{end}}'"}, ExecOptions{})
	if err != nil {
		return err
	}

	daemonConfig, err := SysboxDaemonConfig(currentConfig, bridge)
	if err != nil {
		return err
	}

	commands, err := SysboxInstallCommands(architecture, stringPointerOrNil(daemonConfig))
	if err != nil {
		return err
	}
	_, err = exec.Execute(ctx, commands, ExecOptions{})

	return err
}

func sysboxAddressPools() []map[string]any {
	pools := make([]map[string]any, 0, 16)
	for octet := 17; octet <= 31; octet++ {
		pools = append(pools, map[string]any{"base": fmt.Sprintf("172.%d.0.0/16", octet), "size": 16})
	}
	pools = append(pools, map[string]any{"base": "192.168.0.0/16", "size": 20})

	return pools
}

func isFilledJSON(value json.RawMessage) bool {
	if len(value) == 0 {
		return false
	}
	trimmed := strings.TrimSpace(string(value))

	return trimmed != "" && trimmed != "null" && trimmed != `""` && trimmed != "{}" && trimmed != "[]"
}
