// Package deploy runs the application deployment pipeline: it loads a queued
// deployment, drives the helper container on the server, writes the generated
// Compose file and the .env, starts the containers, and records the status and
// the log of the deployment.
//
// E-01 ports the core (queue, helper container, clone, env, logs, status,
// cancel) and the docker image build pack. The other build packs are separate
// tasks that add a step to the same pipeline.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Status is the status of one queued deployment, as the PHP enum stores it.
type Status string

const (
	StatusQueued     Status = "queued"
	StatusInProgress Status = "in_progress"
	StatusFinished   Status = "finished"
	StatusFailed     Status = "failed"
	StatusCancelled  Status = "cancelled-by-user"
	StatusSkipped    Status = "skipped"
)

// IsFinal reports whether a deployment in this status does not run anymore, so
// it has an end time.
func (s Status) IsFinal() bool {
	return s == StatusFinished || s == StatusFailed || s == StatusCancelled || s == StatusSkipped
}

// ErrCancelled is the sentinel a cancelled deployment returns.
var ErrCancelled = errors.New("deployment cancelled by user")

// DeploymentError is an error that the user sees in the deployment log.
type DeploymentError struct {
	Message string
	Code    int
	Cause   error
}

func (e *DeploymentError) Error() string {
	return e.Message
}

func (e *DeploymentError) Unwrap() error {
	return e.Cause
}

func e01NewDeploymentError(format string, args ...any) *DeploymentError {
	return &DeploymentError{Message: fmt.Sprintf(format, args...)}
}

// LogEntry is one line of the deployment log. The columns match the JSON
// objects that the PHP model writes to application_deployment_queue.logs.
type LogEntry struct {
	Command   *string   `json:"command"`
	Output    string    `json:"output"`
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Hidden    bool      `json:"hidden"`
	Batch     int       `json:"batch"`
	Order     int       `json:"order"`
}

// Queue is the storage of one deployment: its status, its log, and the timestamps
// that the pipeline sets. The production implementation writes the existing
// application_deployment_queue row; the tests use MemoryQueue.
type Queue interface {
	Status() Status
	SetStatus(Status) error
	SetDeployStartedAt(time.Time) error
	DeployStartedAt() *time.Time
	SetFinishedAt(time.Time) error
	SetBuildServerID(int64) error
	AppendLog(LogEntry) error
}

// MemoryQueue keeps the deployment state in memory.
type MemoryQueue struct {
	State         Status
	DeployStarted *time.Time
	FinishedAt    *time.Time
	BuildServerID *int64
	Logs          []LogEntry
}

// NewMemoryQueue returns a queue in the given status.
func NewMemoryQueue(status Status) *MemoryQueue {
	return &MemoryQueue{State: status}
}

// Status returns the current status.
func (q *MemoryQueue) Status() Status { return q.State }

// SetStatus stores a new status.
func (q *MemoryQueue) SetStatus(status Status) error {
	q.State = status

	return nil
}

// SetDeployStartedAt records when the deploy phase started.
func (q *MemoryQueue) SetDeployStartedAt(at time.Time) error {
	q.DeployStarted = &at

	return nil
}

// DeployStartedAt returns when the deploy phase started, nil before it did.
func (q *MemoryQueue) DeployStartedAt() *time.Time {
	return q.DeployStarted
}

// SetFinishedAt records the end of the deployment.
func (q *MemoryQueue) SetFinishedAt(at time.Time) error {
	q.FinishedAt = &at

	return nil
}

// SetBuildServerID records the build server of the deployment.
func (q *MemoryQueue) SetBuildServerID(id int64) error {
	q.BuildServerID = &id

	return nil
}

// AppendLog appends one entry, numbering it in order.
func (q *MemoryQueue) AppendLog(entry LogEntry) error {
	entry.Order = len(q.Logs) + 1
	q.Logs = append(q.Logs, entry)

	return nil
}

// LastVisibleOutput is the output of the last log line the user sees, which is
// the error that a failed deployment shows.
func (q *MemoryQueue) LastVisibleOutput() string {
	for i := len(q.Logs) - 1; i >= 0; i-- {
		if !q.Logs[i].Hidden {
			return q.Logs[i].Output
		}
	}

	return ""
}

// Server is one host that runs a deployment.
type Server struct {
	UUID       string
	Name       string
	IP         string
	User       string
	Port       int
	Functional bool
	IsSwarm    bool
	Proxy      string
	// DockerVersion is the version that detectBuildKitCapabilities() reads. It
	// decides between `docker stop --time` and `--timeout`.
	DockerVersion string
	Settings      ServerSettings
}

// IsNonRoot reports whether the SSH user is not root, so commands need sudo.
func (s Server) IsNonRoot() bool {
	return s.User != "" && s.User != "root"
}

// ServerSettings are the server settings that the pipeline reads.
type ServerSettings struct {
	GenerateExactLabels        bool
	TraefikCertificateResolver string
	IsTrafficAnalyticsEnabled  bool
	CaddySupportsLogAppend     bool
	// CaddySupportsBasicAuth is Server::caddySupportsBasicAuthDirective().
	CaddySupportsBasicAuth         bool
	CaddySupportsArgon2idBasicAuth bool
}

// Destination is the Docker network of the deployment.
type Destination struct {
	Network string
}

// Environment is the project and environment of the application.
type Environment struct {
	Name        string
	ProjectName string
}

// ApplicationSettings are the application settings that the pipeline reads.
type ApplicationSettings struct {
	IsStatic                       bool
	ForceHTTPS                     bool
	Gzip                           bool
	Stripprefix                    bool
	PermanentRedirect              bool
	IsContainerLabelReadonly       bool
	IsContainerLabelEscape         bool
	IncludeCoolifyDefaultVariables bool
	IncludeSourceCommitInBuild     bool
	IncludeNetworkHostsInBuild     bool
	IsConsistentContainerName      bool
	CustomInternalName             string
	CustomContainerNamePrefix      string
	DisableBuildCache              bool
	UseBuildSecrets                bool
	IsPreserveRepository           bool
	IsBuildServerEnabled           bool
	StopGracePeriod                *int
	// E-02: the Git import flags and the Dockerfile ARG injection of the build packs.
	IsGitShallowClone           bool
	IsGitSubmodules             bool
	IsGitLfs                    bool
	InjectBuildArgsToDockerfile bool
	// E-04: the static build pack writes the nginx configuration of a single-page
	// application instead of the default static one.
	IsSPA bool
	// RollingUpdateDrainSeconds is how long the old containers keep running
	// after the new one is healthy, so the proxy can route to it.
	RollingUpdateDrainSeconds int
	// E-05: the Compose build fingerprint reads the sorting of the environment
	// variables of the application.
	IsEnvSortingEnabled bool
}

// DefaultApplicationSettings are the column defaults of application_settings.
func DefaultApplicationSettings() ApplicationSettings {
	return ApplicationSettings{
		ForceHTTPS:                     true,
		Gzip:                           true,
		Stripprefix:                    true,
		IsContainerLabelReadonly:       true,
		IsContainerLabelEscape:         true,
		IncludeCoolifyDefaultVariables: true,
		IncludeNetworkHostsInBuild:     true,
		IsGitShallowClone:              true,
		IsGitSubmodules:                true,
		IsGitLfs:                       true,
		InjectBuildArgsToDockerfile:    true,
		RollingUpdateDrainSeconds:      5,
	}
}

// Application is the application that a deployment deploys.
type Application struct {
	UUID string
	Name string
	FQDN string

	BuildPack               string
	DockerRegistryImageName string
	DockerRegistryImageTag  string
	PortsExposes            string
	PortsMappings           string
	BaseDirectory           string
	DockerComposeLocation   string
	DockerfileLocation      string
	DockerfileTargetBuild   string
	LimitsMemory            string
	LimitsMemorySwap        string
	LimitsMemoryReservation string
	LimitsMemorySwappiness  int32
	LimitsCpus              string
	LimitsCpuset            *string
	LimitsCpuShares         int32
	HealthCheckEnabled      bool
	HealthCheckStartPeriod  int32
	HealthCheckInterval     int32
	HealthCheckRetries      int32

	// E-02 reads the rest of the health check columns to build the CMD-SHELL of
	// the Dockerfile build pack.
	HealthCheckTimeout             int32
	HealthCheckPath                string
	HealthCheckPort                string
	HealthCheckHost                string
	HealthCheckMethod              string
	HealthCheckScheme              string
	HealthCheckType                string
	HealthCheckCommand             string
	HealthCheckReturnCode          int
	HealthCheckResponseText        string
	CustomLabels                   string
	CustomNetworkAliases           []string
	CustomDockerRunOptions         string
	PreDeploymentCommand           string
	PreDeploymentCommandContainer  string
	PostDeploymentCommand          string
	PostDeploymentCommandContainer string
	Redirect                       string
	ComposeParsingVersion          int
	GitRepository                  string
	GitBranch                      string
	GitSource                      string
	PrivateKeyID                   *int64
	InstallCommand                 string
	BuildCommand                   string
	StartCommand                   string
	EnvironmentVariables           []EnvironmentVariable

	// HTTPBasicAuth and NoindexDomains become labels of the proxy.
	HTTPBasicAuth       HTTPBasicAuth
	NoindexDomains      []string
	DomainPortOverrides map[string]int

	// E-07: the preview URL template and the custom labels a preview keeps.
	PreviewURLTemplate  string
	PreviewCustomLabels []string

	// E-04: the static build pack copies the repository into the image of this
	// web server, with an optional custom nginx configuration.
	StaticImage              string
	CustomNginxConfiguration string

	// E-05: the Compose build pack reads the Compose file of the repository and
	// the custom commands that replace its build and start commands.
	DockerComposeRaw                string
	DockerComposeCustomStartCommand string
	DockerComposeCustomBuildCommand string
	// DockerComposeDomains is the stored per-service domain JSON that the
	// SERVICE_URL_ and SERVICE_FQDN_ variables are generated from.
	DockerComposeDomains string

	Environment Environment
	Settings    ApplicationSettings
}

// HTTPBasicAuth is the basic auth of an application. The stored password may
// be missing, which turns the protection off as in PHP.
type HTTPBasicAuth struct {
	Enabled  bool
	Username *string
	Password *string
	// Argon2id is set when the application asks for Argon2id hashes.
	Argon2id           bool
	BcryptCost         int
	Argon2idMemoryCost int
	Argon2idTimeCost   int
}

// EnvironmentVariable is one stored variable of the application.
type EnvironmentVariable struct {
	Key         string
	Value       string
	IsRuntime   bool
	IsBuildtime bool
	IsLiteral   bool
}

// Deployment is one row of application_deployment_queue.
type Deployment struct {
	ID                     int64
	UUID                   string
	ApplicationUUID        string
	Commit                 string
	PullRequestID          int32
	GitType                string
	RestartOnly            bool
	ForceRebuild           bool
	Rollback               bool
	OnlyThisServer         bool
	DockerRegistryImageTag string
	BuildServerID          *int64
	ParentDeploymentUUID   string
	UpdatedAt              time.Time
}

// Versions are the Coolify and helper versions of the run.
type Versions struct {
	Coolify string
	Helper  string
}

// Hooks are the side effects of the pipeline that belong to other engines. A
// nil hook is a no-op, so the golden test records only the remote work.
type Hooks struct {
	// StorePrivateKey writes the server key where SSH reads it.
	StorePrivateKey func(ctx context.Context) error
	// ImageScan is the deployment image scan gate (E-21c). Nil keeps it off.
	ImageScan ImageScan
	// NextDeployment starts the next queued deployment of the application.
	NextDeployment func(ctx context.Context) error
	// CancelledDeployment is the multi-server side effect of a cancel.
	CancelledDeployment func(ctx context.Context) error
	// ContainersStatus asks for a refresh of the container status.
	ContainersStatus func(ctx context.Context) error
	// StatusChanged broadcasts the new status to the team.
	StatusChanged func(ctx context.Context, status Status) error
	// SaveCommitMessage records the commit message of the checkout.
	SaveCommitMessage func(ctx context.Context, message string) error
	// SaveGitSSHKnownHosts stores the host keys that SSH added on first use.
	SaveGitSSHKnownHosts func(ctx context.Context, lines []string) error
	// PreviewStatus posts the status comment of a preview deployment (E-07).
	PreviewStatus func(ctx context.Context, status string, deploymentUUID string) error
	// MaintenancePage updates the maintenance routes of the application after a
	// deployment, as syncMaintenancePage() does, because the domains can change
	// with a deployment. It does nothing unless the application is in
	// maintenance mode. Nil skips it.
	MaintenancePage func(ctx context.Context) error
	// RequiresBuild answers whether the pending configuration changed in a way
	// that needs a new image, so a found image is not reused. Nil keeps the
	// pre-E-01d behavior and reuses the image.
	RequiresBuild func(ctx context.Context) (bool, error)
}

// ImageScan is the image scan gate that a deployment runs before it starts the
// new containers. E-21c implements it.
type ImageScan interface {
	ApplyStartPin(ctx context.Context) error
	CheckGate(ctx context.Context, image string) error
	LinkReusedScans(ctx context.Context)
	RememberDockerfileBaseImage(ctx context.Context, dockerfile string) error
	ForgetStaleComposeImageOverrides(ctx context.Context)
	PinnedImage() *string
	StartPinned() bool
	DispatchScanAfterStart(ctx context.Context) error
	RefreshSecurity(ctx context.Context)
}

// HelperImage is the image of the deployment helper container.
const HelperImage = "docker.io/coollabsio/coolify-helper"

// e01RestartMode is the restart policy that Coolify writes into every Compose file.
const e01RestartMode = "unless-stopped"

// e01DefaultStopGracePeriodSeconds is the stop timeout when the setting is unset.
const e01DefaultStopGracePeriodSeconds = 30

// e01HostCABundlePaths are the system CA bundles of the supported distributions,
// in the order that the helper checks them.
var e01HostCABundlePaths = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

const (
	e01HelperHostCABundlePath = "/etc/ssl/certs/coolify-host-ca-certificates.crt"
	e01HelperCABundlePath     = "/etc/ssl/certs/ca-certificates.crt"
	e01HelperDockerConfig     = "/root/.docker"
	e01ContainerRemoveTimeout = "__COOLIFY_CONTAINER_REMOVE_TIMEOUT__"
)
