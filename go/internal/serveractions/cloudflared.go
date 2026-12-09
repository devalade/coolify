package serveractions

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// CloudflaredDirectory is where ConfigureCloudflared writes the Compose file.
const CloudflaredDirectory = "/data/coolify/cloudflared"

// ErrCloudflaredConfigurationMissing is returned when UpdateCloudflared finds
// no Compose file on the server.
var ErrCloudflaredConfigurationMissing = errors.New("The cloudflared configuration was not found on the server. Configure the tunnel again with the automated setup.")

// CloudflaredComposeFile is the Compose file of the tunnel container. The
// layout follows Symfony Yaml::dump($config, 12, 2), so the base64 payload
// stays the same as the PHP file.
func CloudflaredComposeFile(token string) string {
	return `services:
  coolify-cloudflared:
    container_name: coolify-cloudflared
    image: 'cloudflare/cloudflared:latest'
    restart: unless-stopped
    network_mode: host
    command: 'tunnel run'
    environment:
      - ` + symfonyYAMLScalar("TUNNEL_TOKEN="+token) + `
      - 'TUNNEL_METRICS=127.0.0.1:60123'
    healthcheck:
      test:
        - CMD
        - cloudflared
        - tunnel
        - '--metrics'
        - '127.0.0.1:60123'
        - ready
      interval: 5s
      timeout: 30s
      retries: 5
      start_period: 120s
`
}

// ConfigureCloudflared prepares the Compose file and starts the tunnel
// container, as ConfigureCloudflared::handle() does.
func ConfigureCloudflared(ctx context.Context, exec Executor, token string) error {
	content := CloudflaredComposeFile(token)
	commands := []string{
		"mkdir -p " + CloudflaredDirectory,
		"cd " + CloudflaredDirectory,
		"echo '" + base64Encode(content) + "' | base64 -d | tee docker-compose.yml > /dev/null",
		"echo Pulling latest Cloudflare Tunnel image.",
		"docker compose pull",
		"echo Stopping existing Cloudflare Tunnel container.",
		"docker rm -f coolify-cloudflared || true",
		"echo Starting new Cloudflare Tunnel container.",
		"docker compose up --wait --wait-timeout 180 --remove-orphans || " + remoteCommandWithTimeout("docker logs coolify-cloudflared", 30),
	}

	_, err := exec.Execute(ctx, commands, ExecOptions{})

	return err
}

// UpdateCloudflared pulls the latest cloudflared image and recreates the
// container from its existing Compose file. The recreate runs detached,
// because Coolify usually reaches the server through this tunnel.
func UpdateCloudflared(ctx context.Context, exec Executor) error {
	directory, err := cloudflaredConfigurationDirectory(ctx, exec)
	if err != nil {
		return err
	}

	_, err = exec.Execute(ctx, []string{
		"cd " + directory,
		"echo Pulling latest Cloudflare Tunnel image.",
		"docker compose pull",
		"echo Recreating the Cloudflare Tunnel container in the background. SSH through the tunnel reconnects in a few seconds.",
		"nohup setsid sh -c 'sleep 2; docker compose up -d --force-recreate --remove-orphans' > /dev/null 2>&1 < /dev/null &",
	}, ExecOptions{})

	return err
}

// cloudflaredConfigurationDirectory reads the directory of the Compose file.
// Older Coolify versions wrote it to /tmp, which some systems clear on reboot.
func cloudflaredConfigurationDirectory(ctx context.Context, exec Executor) (string, error) {
	output, err := exec.Execute(ctx, []string{
		"for dir in " + CloudflaredDirectory + " /tmp/cloudflared; do if [ -f \"$dir/docker-compose.yml\" ]; then echo \"$dir\"; break; fi; done",
	}, ExecOptions{})
	if err != nil {
		return "", err
	}
	directory := strings.TrimSpace(output)
	if directory == "" {
		return "", ErrCloudflaredConfigurationMissing
	}

	return directory, nil
}

// symfonyYAMLScalar renders one plain scalar the way Symfony wraps it: quoted
// when the value needs it, plain otherwise.
func symfonyYAMLScalar(value string) string {
	if symfonyNeedsQuoting(value) {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}

	return value
}

var (
	yamlPlainValue = regexp.MustCompile(`^[A-Za-z0-9_./+=@-]+$`)
	yamlReserved   = regexp.MustCompile(`(?i)^(true|false|null|yes|no|on|off|~)$|^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$`)
)

func symfonyNeedsQuoting(value string) bool {
	if value == "" || !yamlPlainValue.MatchString(value) || yamlReserved.MatchString(value) {
		return true
	}

	// A plain scalar may not start with an indicator that YAML reads as syntax.
	first := value[0]
	if strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", rune(first)) {
		return true
	}

	return false
}
