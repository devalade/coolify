package serverops

import (
	"encoding/base64"
	"errors"

	"app/internal/proxy"
)

// dockerDaemonConfig is the daemon configuration that Coolify merges into the
// existing one: bounded json-file logs. The indentation is part of the PHP
// string, so the base64 payload stays compatible.
const dockerDaemonConfig = "{\n            \"log-driver\": \"json-file\",\n            \"log-opts\": {\n              \"max-size\": \"10m\",\n              \"max-file\": \"3\"\n            }\n          }"

var dockerDaemonConfigBase64 = base64.StdEncoding.EncodeToString([]byte(dockerDaemonConfig))

// ErrUnsupportedOS is returned when an install cannot run on this OS.
var ErrUnsupportedOS = errors.New("Server OS type is not supported for automated installation. Please install prerequisites manually.")

// PrerequisitesInstallCommands installs git, curl and jq with the package
// manager of the OS family.
func PrerequisitesInstallCommands(family OSFamily) ([]string, error) {
	switch family {
	case OSDebian:
		return []string{
			"echo 'Installing Prerequisites...'",
			"apt-get update -y",
			"command -v curl >/dev/null || apt install -y curl",
			"command -v wget >/dev/null || apt install -y wget",
			"command -v git >/dev/null || apt install -y git",
			"command -v jq >/dev/null || apt install -y jq",
			"echo 'Prerequisites installed successfully.'",
		}, nil
	case OSRhel:
		return []string{
			"echo 'Installing Prerequisites...'",
			"command -v curl >/dev/null || dnf install -y curl",
			"command -v wget >/dev/null || dnf install -y wget",
			"command -v git >/dev/null || dnf install -y git",
			"command -v jq >/dev/null || dnf install -y jq",
			// Minimal Amazon Linux images have no xargs.
			"command -v xargs >/dev/null || dnf install -y findutils",
			"echo 'Prerequisites installed successfully.'",
		}, nil
	case OSSles:
		return []string{
			"echo 'Installing Prerequisites...'",
			"zypper update -y",
			"command -v curl >/dev/null || zypper install -y curl",
			"command -v wget >/dev/null || zypper install -y wget",
			"command -v git >/dev/null || zypper install -y git",
			"command -v jq >/dev/null || zypper install -y jq",
			"echo 'Prerequisites installed successfully.'",
		}, nil
	case OSArch:
		// A full upgrade avoids the partial-upgrade breakage of Arch;
		// --needed skips packages that are already installed.
		return []string{
			"echo 'Installing Prerequisites for Arch Linux...'",
			"pacman -Syu --noconfirm --needed curl wget git jq",
			"echo 'Prerequisites installed successfully.'",
		}, nil
	case OSAlpine:
		return []string{
			"echo 'Installing Prerequisites for Alpine Linux...'",
			`sed -i '/^#.*\/community/s/^#//' /etc/apk/repositories 2>/dev/null || true`,
			"apk update",
			"command -v bash >/dev/null || apk add bash",
			"command -v curl >/dev/null || apk add curl",
			"command -v wget >/dev/null || apk add wget",
			"command -v git >/dev/null || apk add git",
			"command -v jq >/dev/null || apk add jq",
			"echo 'Prerequisites installed successfully.'",
		}, nil
	default:
		return nil, ErrUnsupportedOS
	}
}

// DockerInstallOptions change the Docker install commands.
type DockerInstallOptions struct {
	// Swarm creates the attachable overlay network of a swarm server instead
	// of the bridge network of the proxy.
	Swarm bool
	// Development replaces the real install with echo commands for the local
	// development host (id 0 in a local environment).
	Development bool
}

// DockerInstallCommands returns the batch that installs Docker Engine and
// Compose and configures the daemon.
func DockerInstallCommands(family OSFamily, options DockerInstallOptions) ([]string, error) {
	if options.Development {
		return []string{
			"echo 'Installing Docker Engine...'",
			"echo 'Configuring Docker Engine (merging existing configuration with the required)...'",
			"sleep 4",
			"echo 'Restarting Docker Engine...'",
			"ls -l /tmp",
		}, nil
	}

	install, err := dockerInstallCommand(family)
	if err != nil {
		return nil, err
	}

	commands := []string{
		"echo 'Installing Docker Engine...'",
		install,
		"echo 'Configuring Docker Engine (merging existing configuration with the required)...'",
		`test -s /etc/docker/daemon.json && cp /etc/docker/daemon.json "/etc/docker/daemon.json.original-$(date +"%Y%m%d-%H%M%S")"`,
		"test ! -s /etc/docker/daemon.json && echo '" + dockerDaemonConfigBase64 + "' | base64 -d | tee /etc/docker/daemon.json > /dev/null",
		"echo '" + dockerDaemonConfigBase64 + "' | base64 -d | tee /etc/docker/daemon.json.coolify > /dev/null",
		"jq . /etc/docker/daemon.json.coolify | tee /etc/docker/daemon.json.coolify.pretty > /dev/null",
		"mv /etc/docker/daemon.json.coolify.pretty /etc/docker/daemon.json.coolify",
		"jq -s '.[0] * .[1]' /etc/docker/daemon.json.coolify /etc/docker/daemon.json | tee /etc/docker/daemon.json.appended > /dev/null",
		"mv /etc/docker/daemon.json.appended /etc/docker/daemon.json",
		"echo 'Restarting Docker Engine...'",
	}
	commands = append(commands, dockerServiceCommands(family == OSAlpine)...)

	if options.Swarm {
		return append(commands, "docker network create --attachable --driver overlay coolify-overlay >/dev/null 2>&1 || true"), nil
	}

	return append(commands,
		proxy.DockerProxyNetworkEnsureCommand("coolify"),
		"echo 'Done!'",
	), nil
}

func dockerInstallCommand(family OSFamily) (string, error) {
	switch family {
	case OSDebian:
		return `curl -fsSL https://get.docker.com | sh || (. /etc/os-release && DOCKER_CODENAME="${UBUNTU_CODENAME:-$VERSION_CODENAME}" && case "$ID:$DOCKER_CODENAME: $ID_LIKE " in raspbian:trixie:*) DOCKER_REPO=debian ;; *" ubuntu "*) DOCKER_REPO=ubuntu ;; *) DOCKER_REPO=$ID ;; esac && install -m 0755 -d /etc/apt/keyrings && curl -fsSL https://download.docker.com/linux/${DOCKER_REPO}/gpg -o /etc/apt/keyrings/docker.asc && chmod a+r /etc/apt/keyrings/docker.asc && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/${DOCKER_REPO} ${DOCKER_CODENAME} stable" > /etc/apt/sources.list.d/docker.list && apt-get update && apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin)`, nil
	case OSRhel:
		// Docker has no repository for Amazon Linux, so it gets Docker from its
		// own repository and the Compose plugin from GitHub.
		return "sh -c '. /etc/os-release; if [ \"$ID\" = amzn ]; then " +
			"dnf install -y docker && " +
			"mkdir -p /usr/local/lib/docker/cli-plugins && " +
			"curl -fsSL \"https://github.com/docker/compose/releases/latest/download/docker-compose-linux-$(uname -m)\" -o /usr/local/lib/docker/cli-plugins/docker-compose && " +
			"chmod +x /usr/local/lib/docker/cli-plugins/docker-compose; " +
			"else curl -fsSL https://get.docker.com | sh || (" +
			"dnf config-manager --add-repo https://download.docker.com/linux/centos/docker-ce.repo && " +
			"dnf install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin && " +
			"systemctl start docker && " +
			"systemctl enable docker" +
			"); fi'", nil
	case OSSles:
		return `curl -fsSL https://get.docker.com | sh || (zypper addrepo https://download.docker.com/linux/sles/docker-ce.repo && zypper refresh && zypper install -y --no-confirm docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin && systemctl start docker && systemctl enable docker)`, nil
	case OSArch:
		return "pacman -Syu --noconfirm --needed docker docker-compose && systemctl enable docker.service && systemctl start docker.service", nil
	case OSAlpine:
		return "apk update && apk add docker docker-cli-buildx docker-cli-compose && mkdir -p /etc/docker", nil
	default:
		return "curl -fsSL https://get.docker.com | sh", nil
	}
}

func dockerServiceCommands(openRC bool) []string {
	if openRC {
		return []string{
			"rc-update add docker default",
			"rc-service docker restart",
		}
	}

	return []string{
		"systemctl enable docker >/dev/null 2>&1 || true",
		"systemctl restart docker",
	}
}
