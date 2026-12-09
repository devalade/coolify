// Package resourceops deletes a resource from Coolify and from its server: an
// application, a pull request preview, a service stack, or a standalone
// database. It is the Go port of DeleteResourceJob's remote half and of
// RemoveContainerJob, without the database rows, which the job in package jobs
// removes.
package resourceops

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"app/internal/database"
	"app/internal/docker"
	"app/internal/serviceops"
)

// Transport runs one batch of commands on the server. The production
// implementation is the SSH runner of P-01, which also applies the sudo prefix
// of a non-root server.
type Transport interface {
	Run(ctx context.Context, lines []string) (string, error)
	// WriteFile is unused here, but it lets a service target reuse the E-13
	// transport through the same value.
	WriteFile(ctx context.Context, path, content string) error
}

// Server is the SSH target of a resource.
type Server struct {
	ID            int64
	UUID          string
	Name          string
	IP            string
	User          string
	DockerVersion *string
	IsFunctional  bool
	IsSwarm       bool
}

// Storage is one volume of a resource. A storage with a host path is not a
// Docker volume, but Coolify still asks Docker to remove its name, as PHP does.
type Storage struct {
	Name string
	// SharedWithAnotherResource keeps the volume: another resource uses it.
	SharedWithAnotherResource bool
	// HostPath and IsPreviewSuffixEnabled are read by a preview delete.
	HostPath               *string
	IsPreviewSuffixEnabled bool
}

// Options select what a delete removes from the server.
type Options struct {
	DeleteVolumes           bool
	DeleteConnectedNetworks bool
	DeleteConfigurations    bool
}

// ApplicationConfigDir is where the files of an application live on a server.
const ApplicationConfigDir = "/data/coolify/applications"

// ServiceConfigDir is where the files of a service stack live on a server.
const ServiceConfigDir = "/data/coolify/services"

// Preview is one pull request preview of an application.
type Preview struct {
	PullRequestID int
	// ComposeVolumeNames are the volumes of the preview Compose file that
	// Coolify generated. The caller computes them with the compose parser
	// (P-07); an empty list skips that cleanup.
	ComposeVolumeNames []string
}

// ApplicationTarget deletes an application or one of its previews.
type ApplicationTarget struct {
	UUID      string
	Name      string
	BuildPack string
	// Server is the destination server, followed by the additional servers.
	Server            Server
	AdditionalServers []Server
	// StopGracePeriodSeconds is the time docker waits before it kills the
	// container. PHP defaults to 30.
	StopGracePeriodSeconds int
	PersistentStorages     []Storage
	// Previews are every preview of the application, including the trashed
	// ones, because their folders were left on the server.
	Previews []Preview
	// Preview is set when this target deletes one preview instead of the
	// application.
	Preview *Preview
}

// NewApplicationTarget returns a target with the PHP defaults.
func NewApplicationTarget(uuid, name, buildPack string, server Server) *ApplicationTarget {
	return &ApplicationTarget{
		UUID:                   uuid,
		Name:                   name,
		BuildPack:              buildPack,
		Server:                 server,
		StopGracePeriodSeconds: 30,
	}
}

// ServiceTarget deletes a service stack. E-13 owns the commands; this target
// only feeds the job's options into them.
type ServiceTarget struct {
	Service serviceops.Service
}

// DatabaseTarget deletes one standalone database. E-08 and E-12 own the stop,
// the container and the proxy; this target applies the delete options around
// them.
type DatabaseTarget struct {
	Database database.LifecycleTarget
}

// RemoteTarget is one resource whose server side a delete removes.
type RemoteTarget interface {
	DeleteRemote(ctx context.Context, transport Transport, options Options) error
}

// Delete removes the remote side of a resource. The caller removes the rows of
// Coolify, also when this returns an error, as PHP does: a resource can always
// be deleted from Coolify.
func Delete(ctx context.Context, transport Transport, target RemoteTarget, options Options) error {
	return target.DeleteRemote(ctx, transport, options)
}

// RemoveContainer removes one container after a stop or a rolling update left it
// behind, bounded by the host timeout tool. It is RemoveContainerJob::handle().
func RemoveContainer(ctx context.Context, transport Transport, server Server, containerName string, timeoutSeconds, killAfterSeconds int) error {
	if transport == nil {
		return errors.New("remove container: no remote transport")
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	if killAfterSeconds <= 0 {
		killAfterSeconds = 10
	}
	if _, err := transport.Run(ctx, []string{docker.RemoveContainerCommandWithTimeout(containerName, timeoutSeconds, killAfterSeconds)}); err != nil {
		return err
	}

	return nil
}

var e26UUIDPattern = regexp.MustCompile(`\A[a-zA-Z0-9_-]+\z`)

// ApplicationWorkdir is Application::workdir().
func ApplicationWorkdir(uuid string) string {
	return ApplicationConfigDir + "/" + uuid
}

// ApplicationDeploymentWorkdir is Application::deploymentWorkdir().
func ApplicationDeploymentWorkdir(uuid string, pullRequestID int) string {
	workdir := ApplicationWorkdir(uuid)
	if pullRequestID == 0 {
		return workdir
	}

	return workdir + "-pr-" + strconv.Itoa(pullRequestID)
}

// ServiceWorkdir is Service::workdir().
func ServiceWorkdir(uuid string) string {
	return ServiceConfigDir + "/" + uuid
}

// e26Quoted joins the values as separately quoted shell arguments.
func e26Quoted(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, docker.EscapeShellValue(value))
	}

	return strings.Join(quoted, " ")
}
