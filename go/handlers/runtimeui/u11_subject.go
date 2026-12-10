// Package runtimeui holds the runtime screens that an application, a service
// and a standalone database share (task U-11): the container logs, the web
// terminal target picker, the container metrics, and the traffic analytics.
// The resource packages load their record into a U11Subject; the endpoints
// here do the rest, so the three resource kinds cannot drift apart.
package runtimeui

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// The resource kinds of a subject.
const (
	U11KindApplication = "application"
	U11KindDatabase    = "database"
	U11KindService     = "service"
)

// u11ContainerNamePattern is ValidationPatterns::CONTAINER_NAME_PATTERN.
var u11ContainerNamePattern = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// U11ValidContainerName is ValidationPatterns::isValidContainerName().
func U11ValidContainerName(name string) bool {
	return u11ContainerNamePattern.MatchString(name)
}

// U11ServicePart is one application or database container of a service stack.
type U11ServicePart struct {
	Name              string
	Kind              string
	Running           bool
	IncludeTimestamps bool
}

// U11Subject is the resource that a runtime screen shows.
type U11Subject struct {
	Kind      string
	Morph     string
	ID        int64
	UUID      string
	Name      string
	Status    string
	CanUpdate bool
	BuildPack string

	// PrimaryServer is the server of the destination. Servers lists it first,
	// then the additional servers of an application.
	PrimaryServer *models.Server
	Servers       []*models.Server

	// Parts are the containers of a service stack.
	Parts []U11ServicePart

	// Domains explain the Sentinel keys of the traffic page.
	Domains U11Domains

	IncludeTimestamps bool
	RedactAll         bool
	LockedValues      []string

	// SaveTimestamps stores the "show timestamps" flag. For a service the
	// container names the part whose flag changes.
	SaveTimestamps func(ctx context.Context, container string, value bool) error
}

// U11Loader loads the subject of a route and authorizes viewing it.
type U11Loader func(r *web.Request) (*U11Subject, *web.Response)

// U11Remote runs one batch of commands on a server. The tests replace
// U11RemoteFor to answer without SSH.
type U11Remote = serverops.Executor

// U11RemoteFor opens the SSH transport of a server.
var U11RemoteFor = func(ctx context.Context, server *models.Server) (U11Remote, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return nil, err
	}

	return u11SSHRemote{runner: ssh.NewRunner(ssh.DefaultOptions()), target: target}, nil
}

type u11SSHRemote struct {
	runner *ssh.Runner
	target ssh.Target
}

// Execute runs the commands on the server.
func (e u11SSHRemote) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// U11LoadServer reads a server with its settings, which the destination
// relation of the resource screens does not load.
func U11LoadServer(ctx context.Context, id int64) (*models.Server, error) {
	server, err := model.Query[models.Server]().WhereEq("id", id).With("settings").First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", id, err)
	}

	return &server, nil
}

// U11Deny answers a user who may not read the screen.
func U11Deny() *web.Response {
	return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "This action is unauthorized."})
}

// canReadLogs is GetLogs::canReadLogs(): container output can contain secrets,
// so only a user who can update the resource may read it.
func (s *U11Subject) canReadLogs() bool {
	return s.CanUpdate
}

// functionalServers are the servers of the subject that Coolify can reach.
func (s *U11Subject) functionalServers() []*models.Server {
	servers := make([]*models.Server, 0, len(s.Servers))
	for _, server := range s.Servers {
		if server != nil && server.IsFunctional() {
			servers = append(servers, server)
		}
	}

	return servers
}

// serverByUUID finds one of the servers of the subject.
func (s *U11Subject) serverByUUID(uuid string) *models.Server {
	for _, server := range s.Servers {
		if server != nil && server.UUID == uuid {
			return server
		}
	}

	return nil
}

// u11Error is the JSON error body of the data endpoints.
func u11Error(status int, message string) *web.Response {
	return web.JSON(map[string]any{"error": message}).WithStatus(status)
}

// U11LogsPage are the props of a logs screen; the containers load afterwards.
type U11LogsPage struct {
	Kind          string `json:"kind"`
	Base          string `json:"base"`
	PullRequestID string `json:"pullRequestId"`
	Service       string `json:"service"`
}

// U11TerminalPage are the props of a terminal screen.
type U11TerminalPage struct {
	Base string `json:"base"`
}

// U11MetricsPage are the props of a metrics screen.
type U11MetricsPage struct {
	Base         string `json:"base"`
	Availability string `json:"availability"`
	Interval     int    `json:"interval"`
	Intervals    []int  `json:"intervals"`
	Live         bool   `json:"live"`
	ServerUUID   string `json:"serverUuid"`
}

// U11MetricsPageOf builds the props of the metrics screen. Ranges up to an
// hour refresh live; longer ones load once.
func U11MetricsPageOf(subject *U11Subject, base, interval string) U11MetricsPage {
	page := U11MetricsPage{
		Base:         base,
		Availability: subject.metricsAvailability(),
		Interval:     U11MetricInterval(interval),
		Intervals:    U11MetricIntervals,
	}
	page.Live = page.Interval <= 60
	if subject.PrimaryServer != nil {
		page.ServerUUID = subject.PrimaryServer.UUID
	}

	return page
}

// U11TrafficPage are the props of a traffic screen.
type U11TrafficPage struct {
	Base       string `json:"base"`
	Enabled    bool   `json:"enabled"`
	Range      string `json:"range"`
	ServerUUID string `json:"serverUuid"`
}

// U11TrafficPageOf builds the props of the traffic screen.
func U11TrafficPageOf(subject *U11Subject, base, rangeKey string) U11TrafficPage {
	page := U11TrafficPage{Base: base, Enabled: U11TrafficEnabled(subject), Range: U11TrafficRange(rangeKey)}
	if subject.PrimaryServer != nil {
		page.ServerUUID = subject.PrimaryServer.UUID
	}

	return page
}
