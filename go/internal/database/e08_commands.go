package database

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/docker"
	"app/internal/ssh"
)

// Transport runs a batch of command lines on the server of a resource. The
// real transport sends them over SSH on stdin; the golden test records them.
// A transport applies the sudo prefix of a non-root server itself, so the
// commands that an engine builds are the same for every server.
type Transport interface {
	// Run executes the lines as one batch and returns the standard output.
	Run(ctx context.Context, lines []string) (string, error)
}

// SSHTransport is the production transport: one batch through the SSH runner
// of P-01, which also applies the sudo prefix of a non-root server.
type SSHTransport struct {
	Runner  *ssh.Runner
	Target  ssh.Target
	Timeout time.Duration
}

// Run runs the lines as one batch.
func (t SSHTransport) Run(ctx context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	result, err := t.Runner.Run(ctx, t.Target, lines, ssh.RunOptions{Timeout: t.Timeout})
	if err != nil {
		message := strings.TrimSpace(result.Stderr)
		if message == "" {
			message = err.Error()
		}

		return result.Stdout, fmt.Errorf("run the database commands on %s: %s", t.Target.Host, message)
	}

	return result.Stdout, nil
}

func e08EscapeShellValue(value string) string {
	return docker.EscapeShellValue(value)
}

func e08EscapeDollarSign(value string) string {
	return docker.EscapeDollarSign(value)
}

func e08EscapeEnvVariables(value string) string {
	return docker.EscapeEnvVariables(value)
}

// e08PortOptionPattern matches a "port=", "port:" or "port " line of an engine
// configuration, as the PHP healthCheckPortArguments trait does.
var e08PortOptionPattern = regexp.MustCompile(`(?mi)^\s*port\s*[=:\s]\s*["']?(\d+)`)

// e08Labels are the labels of a standalone database container.
func (r Resource) e08Labels() []any {
	name := e08Slug(r.Name, "-")
	labels := []any{
		"coolify.managed=true",
		"coolify.type=database",
		"coolify.databaseUuid=" + r.UUID,
		"coolify.resourceName=" + name,
		"coolify.serviceName=" + name,
		"coolify.projectName=" + e08Slug(r.ProjectName, "-"),
		"coolify.environmentName=" + e08Slug(r.EnvironmentName, "-"),
		"coolify.database.subType=" + r.Type,
	}

	return labels
}

// e08Readme is the README.md that every start writes next to the Compose file.
func e08Readme(name string, updatedAt time.Time) string {
	return fmt.Sprintf("Resource name: %s\nLatest Deployment Date: %s", name, updatedAt.UTC().Format("2006-01-02 15:04:05"))
}

// e08ErrNoCertificate is returned when SSL is on and the server has no CA.
var e08ErrNoCertificate = errors.New("the server has no CA certificate")
