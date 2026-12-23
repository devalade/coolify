package jobs

// E-01b: the production view of internal/deploy. The engine works on plain
// structs; this file maps the rows of the PHP schema onto them, keeps the
// deployment row up to date, and queues the follow-up jobs (the next queued
// deployment, the GitHub status sync, and the preview comment).

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/containerfiles"
	"app/internal/deploy"
	"app/internal/serveractions"
	"app/internal/ssh"
	"app/models"
)

// e01bDeploymentQueue is the Queue of the engine, backed by the
// application_deployment_queues row. Status is read from the row, so a cancel
// that arrives while the job runs is seen at the next step.
type e01bDeploymentQueue struct {
	ctx context.Context
	row *models.ApplicationDeploymentQueue
}

// e01bNewDeploymentQueue builds the queue of one deployment row.
func e01bNewDeploymentQueue(ctx context.Context, row *models.ApplicationDeploymentQueue) *e01bDeploymentQueue {
	return &e01bDeploymentQueue{ctx: ctx, row: row}
}

func (q *e01bDeploymentQueue) Status() deploy.Status {
	status, err := db.Table("application_deployment_queues").
		WhereEq("id", q.row.ID).
		Value[string](q.ctx, "status")
	if err != nil || status == "" {
		return deploy.Status(q.row.Status)
	}

	return deploy.Status(status)
}

// SetStatus writes the status and the end time of a final one. A cancel wins
// over the in-progress transition, as the conditional update of the PHP job.
func (q *e01bDeploymentQueue) SetStatus(status deploy.Status) error {
	now := time.Now().UTC()
	values := db.Values{"status": string(status), "updated_at": now}
	if status.IsFinal() {
		values["finished_at"] = now
	}
	query := db.Table("application_deployment_queues").WhereEq("id", q.row.ID)
	if status == deploy.StatusInProgress {
		query = query.WhereNe("status", string(deploy.StatusCancelled))
	}
	if _, err := query.Update(q.ctx, values); err != nil {
		return fmt.Errorf("set deployment %s to %s: %w", q.row.DeploymentUUID, status, err)
	}
	q.row.Status = models.ApplicationDeploymentStatus(status)
	if status.IsFinal() {
		q.row.FinishedAt = &now
	}
	// The PHP model dispatches the GitHub sync on every status change. A
	// failure there must not stop the deployment.
	if err := H01DispatchGithubDeploymentSync(q.ctx, q.row); err != nil {
		slog.WarnContext(q.ctx, "could not queue the GitHub deployment sync", "deployment_uuid", q.row.DeploymentUUID, "error", err)
	}

	return nil
}

func (q *e01bDeploymentQueue) SetDeployStartedAt(at time.Time) error {
	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", q.row.ID).
		Update(q.ctx, db.Values{"deploy_started_at": at, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("record the deploy start of deployment %s: %w", q.row.DeploymentUUID, err)
	}
	q.row.DeployStartedAt = &at

	return nil
}

func (q *e01bDeploymentQueue) DeployStartedAt() *time.Time {
	return q.row.DeployStartedAt
}

func (q *e01bDeploymentQueue) SetFinishedAt(at time.Time) error {
	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", q.row.ID).
		Update(q.ctx, db.Values{"finished_at": at, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("record the end of deployment %s: %w", q.row.DeploymentUUID, err)
	}
	q.row.FinishedAt = &at

	return nil
}

func (q *e01bDeploymentQueue) SetBuildServerID(id int64) error {
	buildServerID := int32(id)
	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", q.row.ID).
		Update(q.ctx, db.Values{"build_server_id": buildServerID, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("record the build server of deployment %s: %w", q.row.DeploymentUUID, err)
	}
	q.row.BuildServerID = &buildServerID

	return nil
}

func (q *e01bDeploymentQueue) AppendLog(entry deploy.LogEntry) error {
	entries := []deploy.LogEntry{}
	if q.row.Logs != nil && strings.TrimSpace(*q.row.Logs) != "" {
		if err := json.Unmarshal([]byte(*q.row.Logs), &entries); err != nil {
			entries = []deploy.LogEntry{}
		}
	}
	entry.Order = len(entries) + 1
	entries = append(entries, entry)
	encoded, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encode the log of deployment %s: %w", q.row.DeploymentUUID, err)
	}
	payload := string(encoded)
	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", q.row.ID).
		Update(q.ctx, db.Values{"logs": payload, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("write the log of deployment %s: %w", q.row.DeploymentUUID, err)
	}
	q.row.Logs = &payload

	return nil
}

// e01bDeploymentView is the engine and its queue of one deployment.
type e01bDeploymentView struct {
	Engine *deploy.Engine
	Queue  *e01bDeploymentQueue
}

// e01bLoadDeployment returns the deployment row, or nil when it is already
// final and the job has nothing to do.
func e01bLoadDeployment(ctx context.Context, id int64) (*models.ApplicationDeploymentQueue, error) {
	row, err := model.Find[models.ApplicationDeploymentQueue](ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load deployment %d: %w", id, err)
	}

	return &row, nil
}

// E01BTransportFactory opens the transport of a deployment. A test replaces it
// so the deployment runs against a target without a reachable SSH port. The
// production factory writes the server key where SSH reads it.
var E01BTransportFactory = func(server *models.Server) (deploy.Transport, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}
	timeout := e01bDeployTimeout(server)

	return deploy.SSHTransport{
		Runner:  ssh.NewRunner(ssh.DefaultOptions()),
		Target:  e15SSHTarget(server, keyPath),
		Timeout: timeout,
	}, nil
}

// e01bDeployTimeout is the timeout of a deployment of the server, an hour when the
// server has no dynamic timeout.
func e01bDeployTimeout(server *models.Server) time.Duration {
	if server != nil && server.Settings != nil && server.Settings.DynamicTimeout > 0 {
		return time.Duration(server.Settings.DynamicTimeout) * time.Second
	}

	return time.Hour
}

// e01bBuildView maps the deployment row and its application onto the engine.
// It returns the queue even when it fails, so the caller records the failure.
func e01bBuildView(ctx context.Context, row *models.ApplicationDeploymentQueue) (*e01bDeploymentView, error) {
	applicationID, err := strconv.ParseInt(row.ApplicationID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("read the application id of deployment %s: %w", row.DeploymentUUID, err)
	}
	application, err := model.Query[models.Application]().
		With("settings", "environment.project", "private_key").
		Find(ctx, applicationID)
	if err != nil {
		return nil, fmt.Errorf("load application %d of deployment %s: %w", applicationID, row.DeploymentUUID, err)
	}
	if application.Environment == nil || application.Environment.Project == nil {
		return nil, fmt.Errorf("application %d has no environment", application.ID)
	}
	teamID := application.Environment.Project.TeamID

	queueView := e01bNewDeploymentQueue(ctx, row)
	view := &e01bDeploymentView{Queue: queueView}

	server, err := e01bServerOf(ctx, &application, row)
	if err != nil {
		return view, err
	}
	destination, err := e01bDestinationOf(ctx, &application, row)
	if err != nil {
		return view, err
	}

	preview, err := e01bPreviewOf(ctx, &application, row)
	if err != nil {
		return view, err
	}

	variables, err := e01bVariablesOf(ctx, &application, row, server)
	if err != nil {
		return view, err
	}

	transport, err := E01BTransportFactory(server)
	if err != nil {
		return view, err
	}

	appKey := config.From(ctx).App.Key
	engine := deploy.NewEngine(
		e01bApplication(&application, row, preview, variables),
		e01bServer(server),
		deploy.Destination{Network: destination.Network},
		e01bDeployment(row, &application),
		deploy.Versions{Coolify: j04CoolifyVersion(), Helper: containerfiles.HelperVersion(ctx)},
		time.Now().UTC(),
		queueView,
		transport,
		e01bHooks(ctx, &application, row, preview, teamID),
	)
	engine.AppKey = appKey
	engine.SecretsHashKey = appKey
	engine.Preview = preview
	e01dWireHooks(ctx, engine, &application, row, server, teamID)
	view.Engine = engine

	return view, nil
}

// e01bServerOf loads the deployment server, or the destination server when the
// row names none.
func e01bServerOf(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue) (*models.Server, error) {
	if row.ServerID != nil {
		server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, int64(*row.ServerID))
		if err != nil {
			return nil, fmt.Errorf("load server %d of deployment %s: %w", *row.ServerID, row.DeploymentUUID, err)
		}

		return &server, nil
	}
	server, err := application.DestinationServer(ctx)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("application %d has no destination server", application.ID)
	}
	loaded, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, server.ID)
	if err != nil {
		return nil, fmt.Errorf("load destination server %d: %w", server.ID, err)
	}

	return &loaded, nil
}

// e01bDestinationOf loads the Docker network of the deployment.
func e01bDestinationOf(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue) (models.StandaloneDocker, error) {
	destinationID := application.DestinationID
	if row.DestinationID != nil && *row.DestinationID != "" {
		if parsed, err := strconv.ParseInt(*row.DestinationID, 10, 64); err == nil {
			destinationID = &parsed
		}
	}
	if destinationID == nil {
		return models.StandaloneDocker{}, fmt.Errorf("application %d has no destination", application.ID)
	}

	if application.DestinationType != nil && *application.DestinationType == `App\Models\SwarmDocker` {
		swarm, err := model.Find[models.SwarmDocker](ctx, *destinationID)
		if err != nil {
			return models.StandaloneDocker{}, fmt.Errorf("load the Swarm destination %d: %w", *destinationID, err)
		}

		return models.StandaloneDocker{ID: swarm.ID, Network: swarm.Network, ServerID: swarm.ServerID}, nil
	}

	destination, err := model.Find[models.StandaloneDocker](ctx, *destinationID)
	if err != nil {
		return models.StandaloneDocker{}, fmt.Errorf("load the destination %d: %w", *destinationID, err)
	}

	return destination, nil
}

// e01bPreviewOf loads the preview row of a pull request deployment.
func e01bPreviewOf(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue) (*deploy.Preview, error) {
	if row.PullRequestID == 0 {
		return nil, nil
	}
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", row.PullRequestID).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return &deploy.Preview{PullRequestID: row.PullRequestID}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the preview %d of application %d: %w", row.PullRequestID, application.ID, err)
	}

	view := &deploy.Preview{
		PullRequestID: preview.PullRequestID,
		URLTemplate:   application.PreviewURLTemplate,
	}
	if preview.FQDN != nil {
		view.FQDN = *preview.FQDN
	}
	if preview.DomainPortOverrides != nil {
		view.DomainPortOverrides = preview.DomainPortOverrides.V
	}
	if preview.DockerComposeDomains != nil {
		view.DockerComposeDomains = *preview.DockerComposeDomains
	}

	return view, nil
}

// e01bVariablesOf loads the environment variables of the deployment with their
// shared references resolved.
func e01bVariablesOf(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue, server *models.Server) ([]deploy.EnvironmentVariable, error) {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", application.ID).
		WhereEq("is_preview", row.PullRequestID != 0).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of application %d: %w", application.ID, err)
	}

	scope := models.SharedVariableScope{EnvironmentID: application.EnvironmentID}
	if application.Environment != nil {
		scope.ProjectID = application.Environment.ProjectID
	}
	if application.Environment != nil && application.Environment.Project != nil {
		scope.TeamID = application.Environment.Project.TeamID
	}
	if server != nil {
		serverID := server.ID
		scope.ServerID = &serverID
	}

	result := make([]deploy.EnvironmentVariable, 0, len(variables))
	for index := range variables {
		variable := &variables[index]
		value, err := variable.RealValue(ctx, scope, false)
		if err != nil {
			return nil, fmt.Errorf("resolve environment variable %s of application %d: %w", variable.Key, application.ID, err)
		}
		result = append(result, deploy.EnvironmentVariable{
			Key:         variable.Key,
			Value:       value,
			IsRuntime:   variable.IsRuntime,
			IsBuildtime: variable.IsBuildtime,
			IsLiteral:   variable.IsLiteral,
		})
	}

	return result, nil
}

// e01bHooks wires the side effects that the engine calls back into the
// application.
func e01bHooks(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue, preview *deploy.Preview, teamID int64) deploy.Hooks {
	hooks := deploy.Hooks{
		// The transport factory writes the server key where SSH reads it, so
		// the engine needs no separate key hook.
		SaveCommitMessage: func(ctx context.Context, message string) error {
			return e01bSaveCommitMessage(ctx, row, message)
		},
		SaveGitSSHKnownHosts: func(ctx context.Context, lines []string) error {
			return e01bSaveKnownHosts(ctx, application, lines)
		},
		StatusChanged: func(ctx context.Context, status deploy.Status) error {
			return event.Dispatch(ctx, events.ApplicationStatusChanged{TeamID: &teamID})
		},
		NextDeployment: func(ctx context.Context) error {
			return E01BStartQueuedDeployments(ctx, application.ID, e01bInt64PtrValue(row.ServerID))
		},
	}
	if row.PullRequestID != 0 && preview != nil {
		applicationID := application.ID
		previewID := int64(0)
		loaded, err := model.Query[models.ApplicationPreview]().
			WhereEq("application_id", application.ID).
			WhereEq("pull_request_id", row.PullRequestID).
			WhereNull("deleted_at").
			First(ctx)
		if err == nil {
			previewID = loaded.ID
		}
		deploymentUUID := row.DeploymentUUID
		hooks.PreviewStatus = func(ctx context.Context, status string, _ string) error {
			if previewID == 0 {
				return nil
			}
			_, err := queue.Dispatch(ctx, ApplicationPullRequestUpdate{
				ApplicationID:  applicationID,
				PreviewID:      previewID,
				Status:         status,
				DeploymentUUID: deploymentUUID,
			})

			return err
		}
	}
	return hooks
}

func e01bSaveCommitMessage(ctx context.Context, row *models.ApplicationDeploymentQueue, message string) error {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return nil
	}
	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", row.ID).
		Update(ctx, db.Values{"commit_message": trimmed, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("store the commit message of deployment %s: %w", row.DeploymentUUID, err)
	}
	row.CommitMessage = &trimmed

	return nil
}

func e01bSaveKnownHosts(ctx context.Context, application *models.Application, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	knownHosts := strings.Join(lines, "\n")
	if _, err := db.Table("applications").
		WhereEq("id", application.ID).
		Update(ctx, db.Values{"git_ssh_known_hosts": knownHosts, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("store the Git host keys of application %d: %w", application.ID, err)
	}
	application.GitSSHKnownHosts = &knownHosts

	return nil
}

// e01bApplication maps an application row onto the engine.
func e01bApplication(application *models.Application, row *models.ApplicationDeploymentQueue, preview *deploy.Preview, variables []deploy.EnvironmentVariable) deploy.Application {
	composeParsingVersion, _ := strconv.Atoi(application.ComposeParsingVersion)
	if composeParsingVersion == 0 {
		composeParsingVersion = 5
	}
	baseDirectory := application.BaseDirectory
	if baseDirectory == "" {
		baseDirectory = "/"
	}

	view := deploy.Application{
		UUID:                            application.UUID,
		Name:                            application.Name,
		FQDN:                            e01bStringValue(application.FQDN),
		BuildPack:                       string(application.BuildPack),
		DockerRegistryImageName:         e01bStringValue(application.DockerRegistryImageName),
		DockerRegistryImageTag:          e01bStringValue(application.DockerRegistryImageTag),
		PortsExposes:                    e01bStringValue(application.PortsExposes),
		PortsMappings:                   e01bStringValue(application.PortsMappings),
		BaseDirectory:                   baseDirectory,
		DockerComposeLocation:           e01bStringValue(application.DockerComposeLocation),
		DockerfileLocation:              e01bStringValue(application.DockerfileLocation),
		DockerfileTargetBuild:           e01bStringValue(application.DockerfileTargetBuild),
		LimitsMemory:                    application.LimitsMemory,
		LimitsMemorySwap:                application.LimitsMemorySwap,
		LimitsMemoryReservation:         application.LimitsMemoryReservation,
		LimitsMemorySwappiness:          application.LimitsMemorySwappiness,
		LimitsCpus:                      application.LimitsCpus,
		LimitsCpuset:                    application.LimitsCpuset,
		LimitsCpuShares:                 application.LimitsCPUShares,
		HealthCheckEnabled:              application.HealthCheckEnabled,
		HealthCheckStartPeriod:          application.HealthCheckStartPeriod,
		HealthCheckInterval:             application.HealthCheckInterval,
		HealthCheckRetries:              application.HealthCheckRetries,
		HealthCheckTimeout:              application.HealthCheckTimeout,
		HealthCheckPath:                 application.HealthCheckPath,
		HealthCheckPort:                 e01bStringValue(application.HealthCheckPort),
		HealthCheckHost:                 application.HealthCheckHost,
		HealthCheckMethod:               application.HealthCheckMethod,
		HealthCheckScheme:               application.HealthCheckScheme,
		HealthCheckType:                 application.HealthCheckType,
		HealthCheckCommand:              e01bStringValue(application.HealthCheckCommand),
		HealthCheckReturnCode:           int(application.HealthCheckReturnCode),
		HealthCheckResponseText:         e01bStringValue(application.HealthCheckResponseText),
		CustomLabels:                    e01bStringValue(application.CustomLabels),
		CustomNetworkAliases:            e01bList(application.CustomNetworkAliases),
		CustomDockerRunOptions:          e01bStringValue(application.CustomDockerRunOptions),
		PreDeploymentCommand:            e01bStringValue(application.PreDeploymentCommand),
		PostDeploymentCommand:           e01bStringValue(application.PostDeploymentCommand),
		Redirect:                        application.Redirect,
		ComposeParsingVersion:           composeParsingVersion,
		GitRepository:                   application.GitRepository,
		GitBranch:                       application.GitBranch,
		PrivateKeyID:                    application.PrivateKeyID,
		InstallCommand:                  e01bStringValue(application.InstallCommand),
		BuildCommand:                    e01bStringValue(application.BuildCommand),
		StartCommand:                    e01bStringValue(application.StartCommand),
		EnvironmentVariables:            variables,
		PreviewURLTemplate:              application.PreviewURLTemplate,
		StaticImage:                     application.StaticImage,
		CustomNginxConfiguration:        e01bStringValue(application.CustomNginxConfiguration),
		DockerComposeRaw:                e01bStringValue(application.DockerComposeRaw),
		DockerComposeCustomStartCommand: e01bStringValue(application.DockerComposeCustomStartCommand),
		DockerComposeCustomBuildCommand: e01bStringValue(application.DockerComposeCustomBuildCommand),
		DockerComposeDomains:            e01bStringValue(application.DockerComposeDomains),
		Environment: deploy.Environment{
			Name:        e01bEnvironmentName(application),
			ProjectName: e01bProjectName(application),
		},
		Settings: e01bApplicationSettings(application),
	}
	view.HTTPBasicAuth = e01bHTTPBasicAuth(application)
	view.NoindexDomains = application.NoindexDomainsList()
	if application.DomainPortOverrides != nil {
		view.DomainPortOverrides = application.DomainPortOverrides.V
	}
	if application.PreDeploymentCommandContainer != nil {
		view.PreDeploymentCommandContainer = *application.PreDeploymentCommandContainer
	}
	if application.PostDeploymentCommandContainer != nil {
		view.PostDeploymentCommandContainer = *application.PostDeploymentCommandContainer
	}
	if preview != nil {
		view.PreviewURLTemplate = preview.URLTemplate
	}

	return view
}

// e01bHTTPBasicAuth maps the basic auth columns of the application.
func e01bHTTPBasicAuth(application *models.Application) deploy.HTTPBasicAuth {
	auth := deploy.HTTPBasicAuth{
		Enabled:            application.IsHTTPBasicAuthEnabled,
		Username:           application.HTTPBasicAuthUsername,
		Argon2id:           application.HTTPBasicAuthHashAlgorithm == models.HTTPBasicAuthArgon2id,
		BcryptCost:         int(application.HTTPBasicAuthBcryptCost),
		Argon2idMemoryCost: int(application.HTTPBasicAuthArgon2idMemoryCost),
		Argon2idTimeCost:   int(application.HTTPBasicAuthArgon2idTimeCost),
	}
	if application.HTTPBasicAuthPassword != nil {
		password := application.HTTPBasicAuthPassword.Value
		auth.Password = &password
	}

	return auth
}

// e01bApplicationSettings maps the application settings row onto the engine,
// using the column defaults when the row does not exist.
func e01bApplicationSettings(application *models.Application) deploy.ApplicationSettings {
	if application.Settings == nil {
		return deploy.DefaultApplicationSettings()
	}
	stored := application.Settings
	settings := deploy.ApplicationSettings{
		IsStatic:                       stored.IsStatic,
		ForceHTTPS:                     stored.IsForceHTTPSEnabled,
		Gzip:                           stored.IsGzipEnabled,
		Stripprefix:                    stored.IsStripprefixEnabled,
		PermanentRedirect:              stored.IsPermanentRedirectEnabled,
		IsContainerLabelReadonly:       stored.IsContainerLabelReadonlyEnabled,
		IsContainerLabelEscape:         stored.IsContainerLabelEscapeEnabled,
		IncludeCoolifyDefaultVariables: stored.IncludeCoolifyDefaultVariables,
		IncludeSourceCommitInBuild:     stored.IncludeSourceCommitInBuild,
		IncludeNetworkHostsInBuild:     stored.IncludeNetworkHostsInBuild,
		IsConsistentContainerName:      stored.IsConsistentContainerNameEnabled,
		DisableBuildCache:              stored.DisableBuildCache,
		UseBuildSecrets:                stored.UseBuildSecrets,
		IsPreserveRepository:           stored.IsPreserveRepositoryEnabled,
		IsBuildServerEnabled:           stored.IsBuildServerEnabled,
		IsGitShallowClone:              stored.IsGitShallowCloneEnabled,
		IsGitSubmodules:                stored.IsGitSubmodulesEnabled,
		IsGitLfs:                       stored.IsGitLfsEnabled,
		InjectBuildArgsToDockerfile:    stored.InjectBuildArgsToDockerfile,
		IsSPA:                          stored.IsSpa,
		RollingUpdateDrainSeconds:      int(stored.RollingUpdateDrainSeconds),
		IsEnvSortingEnabled:            stored.IsEnvSortingEnabled,
	}
	settings.CustomInternalName = e01bStringValue(stored.CustomInternalName)
	settings.CustomContainerNamePrefix = e01bStringValue(stored.CustomContainerNamePrefix)
	if stored.StopGracePeriod != nil {
		seconds := int(*stored.StopGracePeriod)
		settings.StopGracePeriod = &seconds
	}

	return settings
}

// e01bServer maps a server row onto the engine.
func e01bServer(server *models.Server) deploy.Server {
	proxy := string(server.ProxyType())
	if proxy == "" {
		proxy = string(models.ProxyTraefik)
	}
	view := deploy.Server{
		UUID:       server.UUID,
		Name:       server.Name,
		IP:         server.IP,
		User:       server.User,
		Port:       int(server.Port),
		Functional: server.IsFunctional(),
		IsSwarm:    server.IsSwarm(),
		Proxy:      proxy,
	}
	if view.User == "" {
		view.User = "root"
	}
	if server.Settings != nil {
		view.Settings.GenerateExactLabels = server.Settings.GenerateExactLabels
		view.Settings.IsTrafficAnalyticsEnabled = server.Settings.IsTrafficAnalyticsEnabled
		view.Settings.TraefikCertificateResolver = e01bStringValue(server.Settings.TraefikCertificateResolver)
		view.Settings.CaddySupportsLogAppend = serveractions.CaddySupportsLogAppend(server)
		view.Settings.CaddySupportsBasicAuth = serveractions.CaddySupportsBasicAuthDirective(server)
		view.Settings.CaddySupportsArgon2idBasicAuth = serveractions.CaddySupportsArgon2idBasicAuth(server)
	}

	return view
}

// e01bDeployment maps a deployment row onto the engine.
func e01bDeployment(row *models.ApplicationDeploymentQueue, application *models.Application) deploy.Deployment {
	view := deploy.Deployment{
		ID:                     row.ID,
		UUID:                   row.DeploymentUUID,
		ApplicationUUID:        application.UUID,
		Commit:                 row.Commit,
		PullRequestID:          row.PullRequestID,
		GitType:                e01bStringValue(row.GitType),
		RestartOnly:            row.RestartOnly,
		ForceRebuild:           row.ForceRebuild,
		Rollback:               row.Rollback,
		OnlyThisServer:         row.OnlyThisServer,
		DockerRegistryImageTag: e01bStringValue(row.DockerRegistryImageTag),
		ParentDeploymentUUID:   e01bStringValue(row.ParentDeploymentUUID),
		UpdatedAt:              time.Now().UTC(),
	}
	if row.BuildServerID != nil {
		id := int64(*row.BuildServerID)
		view.BuildServerID = &id
	}

	return view
}

// E01BStartQueuedDeployments is start_next_queued_deployments(): it starts
// every queued deployment of the application and server that can run now. The
// finished deployment's server is the one whose build slot just freed up.
func E01BStartQueuedDeployments(ctx context.Context, applicationID int64, finishedServerID int64) error {
	application, err := model.Query[models.Application]().
		With("settings", "environment.project").
		Find(ctx, applicationID)
	if err != nil {
		return fmt.Errorf("load application %d for its next deployment: %w", applicationID, err)
	}
	destination, err := application.DestinationServer(ctx)
	if err != nil {
		return err
	}

	serverIDs := []int64{}
	if destination != nil {
		serverIDs = append(serverIDs, destination.ID)
	}
	if finishedServerID != 0 {
		serverIDs = append(serverIDs, finishedServerID)
	}
	queued, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(applicationID)).
		WhereEq("status", string(models.DeploymentQueued)).
		OrderBy("created_at").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the queued deployments of application %d: %w", applicationID, err)
	}
	for index := range queued {
		if queued[index].ServerID != nil {
			serverIDs = append(serverIDs, int64(*queued[index].ServerID))
		}
	}
	serverIDs = e01bUniqueInt64(serverIDs)
	if len(serverIDs) == 0 {
		return nil
	}

	candidates, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("server_id", serverIDs).
		WhereEq("status", string(models.DeploymentQueued)).
		OrderBy("created_at").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the queued deployments of servers %v: %w", serverIDs, err)
	}

	for index := range candidates {
		started, err := e01bStartQueuedDeployment(ctx, &candidates[index])
		if err != nil {
			slog.WarnContext(ctx, "could not start a queued deployment", "deployment_uuid", candidates[index].DeploymentUUID, "error", err)

			continue
		}
		if !started {
			continue
		}
		if err := E01BQueueDeploymentJob(ctx, candidates[index].ID); err != nil {
			return err
		}
	}

	return nil
}

// e01bStartQueuedDeployment moves one queued deployment to in progress when the
// application and server have a free slot. The row locks make the check and the
// write atomic, as the PHP helper does.
func e01bStartQueuedDeployment(ctx context.Context, deployment *models.ApplicationDeploymentQueue) (bool, error) {
	if deployment.ServerID == nil {
		return false, nil
	}
	applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return false, fmt.Errorf("read the application id of deployment %s: %w", deployment.DeploymentUUID, err)
	}

	started := false
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.Application]().WhereEq("id", applicationID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock application %d: %w", applicationID, err)
		}
		server, err := model.Query[models.Server]().With("settings").WhereEq("id", *deployment.ServerID).LockForUpdate().First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return fmt.Errorf("lock server %d: %w", *deployment.ServerID, err)
		}

		running, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", deployment.ApplicationID).
			WhereEq("pull_request_id", deployment.PullRequestID).
			WhereEq("status", string(models.DeploymentInProgress)).
			Count(ctx)
		if err != nil {
			return fmt.Errorf("count the running deployments of application %d: %w", applicationID, err)
		}
		concurrent := 2
		if server.Settings != nil && server.Settings.ConcurrentBuilds > 0 {
			concurrent = int(server.Settings.ConcurrentBuilds)
		}
		active, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("server_id", server.ID).
			WhereEq("status", string(models.DeploymentInProgress)).
			Count(ctx)
		if err != nil {
			return fmt.Errorf("count the running deployments of server %d: %w", server.ID, err)
		}
		if running > 0 || active >= concurrent {
			return nil
		}

		updated, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("id", deployment.ID).
			WhereEq("status", string(models.DeploymentQueued)).
			Update(ctx, db.Values{"status": string(models.DeploymentInProgress), "updated_at": time.Now().UTC()})
		if err != nil {
			return fmt.Errorf("start deployment %s: %w", deployment.DeploymentUUID, err)
		}
		started = updated == 1

		return nil
	})

	return started, err
}

// E01BQueueDeploymentJob queues the deployment job of a row.
func E01BQueueDeploymentJob(ctx context.Context, deploymentQueueID int64) error {
	if deploymentQueueID == 0 {
		return nil
	}
	if _, err := queue.Dispatch(ctx, ApplicationDeployment{DeploymentQueueID: deploymentQueueID}); err != nil {
		return fmt.Errorf("queue deployment job %d: %w", deploymentQueueID, err)
	}

	return nil
}

// E01BCleanupCancelledDeployment is CleanupCancelledDeployment: it removes the
// helper container of a cancelled deployment on its servers and clears the
// process id of the row.
func E01BCleanupCancelledDeployment(ctx context.Context, deployment *models.ApplicationDeploymentQueue, teamID int64) error {
	serverIDs := []int64{}
	if deployment.BuildServerID != nil {
		serverIDs = append(serverIDs, int64(*deployment.BuildServerID))
	}
	if deployment.ServerID != nil {
		serverIDs = append(serverIDs, int64(*deployment.ServerID))
	}
	if len(serverIDs) == 0 {
		return nil
	}

	servers, err := model.Query[models.Server]().
		With("settings", "private_key").
		WhereEq("team_id", teamID).
		WhereIn("id", serverIDs).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the servers of deployment %s: %w", deployment.DeploymentUUID, err)
	}

	queueView := e01bNewDeploymentQueue(ctx, deployment)
	var firstErr error
	stopped := false
	for index := range servers {
		server := &servers[index]
		transport, err := E01BTransportFactory(server)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}

			continue
		}
		output, err := transport.Run(ctx, []string{"docker ps -a --filter name=" + deployment.DeploymentUUID + " --format '{{.Names}}'"})
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("list the helper container of %s on %s: %w", deployment.DeploymentUUID, server.Name, err)
			}

			continue
		}
		if strings.TrimSpace(output) == "" {
			continue
		}
		if _, err := transport.Run(ctx, []string{"docker rm -f " + deployment.DeploymentUUID}); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("remove the helper container of %s on %s: %w", deployment.DeploymentUUID, server.Name, err)
			}

			continue
		}
		stopped = true
	}
	if stopped {
		_ = queueView.AppendLog(deploy.LogEntry{Output: "Deployment container stopped.", Type: "stdout"})
	} else if firstErr == nil {
		_ = queueView.AppendLog(deploy.LogEntry{Output: "Deployment container not yet started. Will be cancelled when job checks status.", Type: "stdout"})
	}

	if _, err := db.Table("application_deployment_queues").
		WhereEq("id", deployment.ID).
		Update(ctx, db.Values{"current_process_id": nil, "updated_at": time.Now().UTC()}); err != nil && firstErr == nil {
		firstErr = fmt.Errorf("clear the process id of deployment %s: %w", deployment.DeploymentUUID, err)
	}
	deployment.CurrentProcessID = nil

	return firstErr
}

// e01bWorkerName is gethostname() of the PHP job.
func e01bWorkerName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "go-worker"
	}

	return name
}

// e01bAttemptID returns the queue job id when the context belongs to an
// attempt. AttemptOf panics outside a job, so a direct Handle call in a test
// gets no id.
func e01bAttemptID(ctx context.Context) (id string) {
	defer func() {
		if recover() != nil {
			id = ""
		}
	}()
	attempt := queue.AttemptOf(ctx)

	return string(attempt.ID())
}

// e01bFailUnbuildable records a deployment that could not be built at all,
// such as one whose server row disappeared.
func e01bFailUnbuildable(ctx context.Context, queueView *e01bDeploymentQueue, err error) error {
	if queueView == nil {
		return err
	}
	if queueView.Status().IsFinal() {
		return nil
	}
	_ = queueView.AppendLog(deploy.LogEntry{Output: strings.TrimSpace(err.Error()), Type: "stderr"})
	_ = queueView.SetStatus(deploy.StatusFailed)

	return nil
}

func e01bStringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func e01bInt64PtrValue(value *int32) int64 {
	if value == nil {
		return 0
	}

	return int64(*value)
}

func e01bList(value *string) []string {
	if value == nil {
		return nil
	}
	parts := strings.FieldsFunc(*value, func(r rune) bool { return r == ',' || r == '\n' })

	return parts
}

func e01bEnvironmentName(application *models.Application) string {
	if application.Environment == nil {
		return "production"
	}

	return application.Environment.Name
}

func e01bProjectName(application *models.Application) string {
	if application.Environment == nil || application.Environment.Project == nil {
		return ""
	}

	return application.Environment.Project.Name
}

func e01bUniqueInt64(values []int64) []int64 {
	seen := make(map[int64]bool, len(values))
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}

	return result
}
